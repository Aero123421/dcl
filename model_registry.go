package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"unicode/utf8"
)

// Only the user's registry maps a name to trusted code. Policies and presets
// never supply paths to the worker, interpreter, native library or weights.
type localModel struct {
	Name    string `json:"name"`
	Runtime string `json:"runtime"`
	Path    string `json:"path"`
	Library string `json:"library,omitempty"`
	Python  string `json:"python"`
	Digest  string `json:"digest"`
}

const (
	registryRecordLimit = 32 << 10
	maxModelEntries     = 4096
	maxModelBytes       = 32 << 30
)

var (
	pyName           = regexp.MustCompile(`(?i)^python(3([.][0-9]{1,2})?t?)?([.]exe)?$`)
	libName          = regexp.MustCompile(`(?i)[.](dylib|dll|so([.][0-9]+)*)$`)
	winDevice        = regexp.MustCompile(`^(con|prn|aux|nul|com[1-9]|lpt[1-9])$`)
	errRegistry      = fault("model_registry", "model", "cannot access private model registry, check configuration directory and permissions")
	errModelRecord   = fault("model_record", "model", "model registration is invalid, remove and register a trusted copy")
	errModelMissing  = fault("model_missing", "model", "unknown local model, see dcl model list")
	errModelPath     = fault("model_path", "model", "expected readable local model files and trusted runtime paths, see dcl model help")
	errModelTree     = fault("model_files", "model", "model folder is incomplete or contains unsupported files, links or excessive data, see MODEL.md")
	errModelConflict = fault("model_exists", "model", "model name already registered, choose another name")
	errModelName     = fault("model_name", "model", "choose a lowercase model name with up to 40 characters, builtin is reserved")
)

func validLocalModelName(name string) bool {
	return idRE.MatchString(name) && !winDevice.MatchString(name)
}

func builtinLocalModel() localModel {
	return localModel{Name: "builtin", Runtime: "builtin", Digest: hash([]byte("dcl-builtin-v1"))}
}

// Anchor every registry operation to the selected user directory. Refuse
// symlinked registry components, including redirects inside the config tree.
func openModelStore(create bool) (*os.Root, error) {
	base, e := os.UserConfigDir()
	if e != nil || !filepath.IsAbs(base) {
		return nil, errRegistry
	}
	if create && os.MkdirAll(base, 0700) != nil {
		return nil, errRegistry
	}
	root, e := os.OpenRoot(base)
	if e != nil {
		if !create && errors.Is(e, os.ErrNotExist) {
			return nil, errModelMissing
		}
		return nil, errRegistry
	}
	for _, dir := range []string{"dcl", "models"} {
		if create {
			if e = root.Mkdir(dir, 0700); e != nil && !errors.Is(e, os.ErrExist) {
				root.Close()
				return nil, errRegistry
			}
		}
		st, err := root.Lstat(dir)
		if err != nil {
			root.Close()
			if !create && errors.Is(err, os.ErrNotExist) {
				return nil, errModelMissing
			}
			return nil, errRegistry
		}
		if !st.IsDir() || runtime.GOOS != "windows" && (st.Mode().Perm()&0022 != 0 || dir == "models" && st.Mode().Perm()&0077 != 0) {
			root.Close()
			return nil, errRegistry
		}
		next, err := root.OpenRoot(dir)
		root.Close()
		if err != nil {
			return nil, errRegistry
		}
		root = next
	}
	return root, nil
}

func validModelPath(path string) bool {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || len(path) > 4096 || !utf8.ValidString(path) || strings.ContainsAny(path, "\x00\r\n") {
		return false
	}
	if runtime.GOOS == "windows" {
		v := filepath.VolumeName(path)
		if len(v) != 2 || v[1] != ':' || strings.Contains(path[len(v):], ":") {
			return false
		}
	}
	return true
}

func validModelRecord(m localModel) bool {
	if !validLocalModelName(m.Name) || m.Name == "builtin" || !validModelPath(m.Path) {
		return false
	}
	if m.Python != "" && (!validModelPath(m.Python) || !pyName.MatchString(filepath.Base(m.Python))) {
		return false
	}
	switch m.Runtime {
	case "mlx":
		return m.Library == "" && m.Python != ""
	case "liblayax":
		return validModelPath(m.Library) && libName.MatchString(filepath.Base(m.Library))
	}
	return false
}

func readModelRecord(root *os.Root, name string) (localModel, error) {
	path := name + ".json"
	info, e := root.Lstat(path)
	if errors.Is(e, os.ErrNotExist) {
		return localModel{}, errModelMissing
	}
	if e != nil || !info.Mode().IsRegular() || info.Size() > registryRecordLimit || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return localModel{}, errModelRecord
	}
	f, e := root.Open(path)
	if e != nil {
		return localModel{}, errModelRecord
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !os.SameFile(info, st) {
		return localModel{}, errModelRecord
	}
	b, e := bounded(f, registryRecordLimit)
	if e != nil || !uniqueJSON(b) {
		return localModel{}, errModelRecord
	}
	var m localModel
	if _, ok := checkedFields(b, "name", "runtime", "python", "path", "library", "digest"); !ok || json.Unmarshal(b, &m) != nil || m.Name != name || !validModelRecord(m) || !validDigest(m.Digest) {
		return localModel{}, errModelRecord
	}
	return m, nil
}

func registeredLocalModel(name string) (localModel, error) {
	if name == "builtin" {
		return builtinLocalModel(), nil
	}
	if !validLocalModelName(name) {
		return localModel{}, errModelName
	}
	root, e := openModelStore(false)
	if e != nil {
		return localModel{}, e
	}
	defer root.Close()
	return readModelRecord(root, name)
}

// The TUI and non-executing plans never hash gigabytes of weights.
func localModelDigest(name string) (string, error) {
	m, e := registeredLocalModel(name)
	return m.Digest, e
}

// Re-read the pinned files immediately before the subprocess is launched.
func resolveLocalModel(name string) (localModel, error) {
	m, e := registeredLocalModel(name)
	if e != nil || name == "builtin" {
		return m, e
	}
	digest, e := hashLocalModel(m)
	if e != nil {
		return localModel{}, e
	}
	if digest != m.Digest {
		return localModel{}, fault("model_changed", "model", "registered files have changed, verify the files and register a trusted copy under a new name")
	}
	return m, nil
}

// Never follow a link in a model directory. Keep each allocation and read
// bounded, including for a mistakenly selected large home directory.
func modelFiles(root *os.Root, backend string) ([]string, error) {
	n := 0
	var names []string
	present := make(map[string]bool)
	var walk func(string, int) error
	walk = func(dir string, depth int) error {
		if depth > 12 {
			return errModelTree
		}
		f, e := root.Open(dir)
		if e != nil {
			return errModelTree
		}
		children, e := f.ReadDir(maxModelEntries + 1 - n)
		f.Close()
		if e != nil && !errors.Is(e, io.EOF) {
			return errModelTree
		}
		n += len(children)
		if n > maxModelEntries {
			return errModelTree
		}
		for _, d := range children {
			path := filepath.Join(dir, d.Name())
			if !utf8.ValidString(path) || len(path) > 4096 || strings.ContainsAny(path, "\x00\r\n") || d.Type()&os.ModeSymlink != 0 {
				return errModelTree
			}
			if d.IsDir() {
				if e := walk(path, depth+1); e != nil {
					return e
				}
				continue
			}
			if !d.Type().IsRegular() {
				return errModelTree
			}
			switch strings.ToLower(filepath.Ext(path)) {
			case ".json", ".safetensors", ".model", ".tiktoken", ".txt", ".md", ".jinja", ".jinja2", ".gitattributes", ".gitignore", ".metadata", ".lock":
			default:
				if d.Name() != "LICENSE" && d.Name() != "NOTICE" && d.Name() != ".DS_Store" {
					return errModelTree
				}
			}
			present[filepath.ToSlash(path)] = true
			names = append(names, path)
		}
		return nil
	}
	if e := walk(".", 0); e != nil {
		return nil, e
	}
	required := []string{"rl_agent_config.json", "model.safetensors", "encoder/config.json", "tokenizer/tokenizer.json", "tokenizer/tokenizer_config.json"}
	if backend == "mlx" {
		required = []string{"config.json", "tokenizer.json", "calibration.json", "processor_config.json"}
		found := false
		for f := range present {
			if !strings.Contains(f, "/") && strings.HasSuffix(f, ".safetensors") {
				found = true
			}
		}
		if !found {
			return nil, errModelTree
		}
	}
	for _, name := range required {
		if !present[name] {
			return nil, errModelTree
		}
	}
	sort.Strings(names)
	return names, nil
}

func hashModelFile(root *os.Root, path string, remaining *int64) (string, error) {
	st, e := root.Lstat(path)
	if e != nil || !st.Mode().IsRegular() || st.Size() < 0 || st.Size() > *remaining || (st.Size() == 0 && filepath.Ext(path) == ".safetensors") {
		return "", errModelTree
	}
	f, e := root.Open(path)
	if e != nil {
		return "", errModelPath
	}
	defer f.Close()
	if check, err := f.Stat(); err != nil || !os.SameFile(st, check) {
		return "", errModelPath
	}
	h := sha256.New()
	n, e := io.Copy(h, io.LimitReader(f, st.Size()+1))
	after, err := f.Stat()
	if e != nil || n != st.Size() || err != nil || st.Size() != after.Size() || !st.ModTime().Equal(after.ModTime()) {
		return "", errModelPath
	}
	*remaining -= n
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashLocalModel(m localModel) (string, error) {
	if !validModelRecord(m) {
		return "", errModelRecord
	}
	if st, e := os.Lstat(m.Path); e != nil || !st.IsDir() {
		return "", errModelPath
	}
	root, e := os.OpenRoot(m.Path)
	if e != nil {
		return "", errModelPath
	}
	defer root.Close()
	names, e := modelFiles(root, m.Runtime)
	if e != nil {
		return "", e
	}
	h := sha256.New()
	m.Digest = ""
	metadata, _ := json.Marshal(m)
	fmt.Fprintf(h, "dcl-worker-v1\x00%s\x00", metadata)
	remaining := int64(maxModelBytes)
	for _, name := range names {
		dig, e := hashModelFile(root, name, &remaining)
		if e != nil {
			return "", e
		}
		fmt.Fprintf(h, "%s\x00%s\x00", filepath.ToSlash(name), dig)
	}
	for _, p := range []string{m.Python, m.Library} {
		if p == "" {
			continue
		}
		// Keep the invocation path unchanged for virtual environments.
		resolved, e := filepath.EvalSymlinks(p)
		if e != nil || !validModelPath(resolved) || (p == m.Library && resolved != p) {
			return "", errModelPath
		}
		info, e := os.Stat(resolved)
		if e != nil || !info.Mode().IsRegular() || info.Size() == 0 || p == m.Python && runtime.GOOS != "windows" && info.Mode().Perm()&0111 == 0 {
			return "", errModelPath
		}
		src, e := os.OpenRoot(filepath.Dir(resolved))
		if e != nil {
			return "", errModelPath
		}
		dig, e := hashModelFile(src, filepath.Base(resolved), &remaining)
		src.Close()
		if e != nil {
			return "", errModelPath
		}
		fmt.Fprintf(h, "%s\x00%s\x00", resolved, dig)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func publishModel(root *os.Root, m localModel) error {
	b, e := json.Marshal(m)
	if e != nil || len(b) > registryRecordLimit {
		return errModelRecord
	}
	// Never write through an existing name, even when two adds race.
	tmp := ".new-" + rand.Text()
	f, e := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return errRegistry
	}
	defer root.Remove(tmp)
	if _, e = f.Write(b); e == nil {
		e = f.Sync()
	}
	if closeErr := f.Close(); e != nil || closeErr != nil {
		return errRegistry
	}
	e = root.Link(tmp, m.Name+".json")
	if errors.Is(e, os.ErrExist) {
		return errModelConflict
	}
	if e != nil {
		return errRegistry
	}
	return nil
}

func addModel(name string, args []string) (localModel, error) {
	if !validLocalModelName(name) || name == "builtin" {
		return localModel{}, errModelName
	}
	values := map[string]string{}
	for len(args) > 0 {
		key, raw, eq := strings.Cut(args[0], "=")
		args = args[1:]
		switch key {
		case "--runtime", "--path", "--python", "--library":
		default:
			return localModel{}, errModelSyntax
		}
		if !eq {
			if len(args) == 0 {
				return localModel{}, errModelSyntax
			}
			raw, args = args[0], args[1:]
		}
		if values[key] != "" || raw == "" || strings.HasPrefix(raw, "--") {
			return localModel{}, errModelSyntax
		}
		values[key] = raw
	}
	m := localModel{Name: name, Runtime: values["--runtime"], Path: values["--path"], Python: values["--python"], Library: values["--library"]}
	if m.Path == "" || m.Runtime != "mlx" && m.Runtime != "liblayax" || (m.Runtime == "liblayax") != (m.Library != "") {
		return localModel{}, errModelSyntax
	}
	var e error
	if m.Python == "" && m.Runtime == "mlx" {
		m.Python, e = exec.LookPath("python3")
		if e != nil && runtime.GOOS == "windows" {
			m.Python, e = exec.LookPath("python")
		}
		if e != nil {
			return localModel{}, fault("model_python", "model", "python3 not found, pass --python with a trusted Python interpreter path")
		}
	}
	for _, p := range []*string{&m.Path, &m.Python, &m.Library} {
		if *p == "" {
			continue
		}
		*p, e = filepath.Abs(*p)
		if e != nil {
			return localModel{}, errModelPath
		}
	}
	if m.Library != "" {
		// Pin the library file itself. Native and Python adapters then agree
		// on what to load even when the installation uses a versioned link.
		m.Library, e = filepath.EvalSymlinks(m.Library)
		if e != nil {
			return localModel{}, errModelPath
		}
	}
	if !validModelRecord(m) {
		return localModel{}, errModelPath
	}
	root, e := openModelStore(true)
	if e != nil {
		return localModel{}, e
	}
	defer root.Close()
	if _, e = root.Lstat(name + ".json"); !errors.Is(e, os.ErrNotExist) {
		if e == nil {
			return localModel{}, errModelConflict
		}
		return localModel{}, errRegistry
	}
	m.Digest, e = hashLocalModel(m)
	if e != nil {
		return localModel{}, e
	}
	if e = publishModel(root, m); e != nil {
		return localModel{}, e
	}
	return m, nil
}

func removeModel(name string) error {
	if !validLocalModelName(name) || name == "builtin" {
		return errModelName
	}
	r, e := openModelStore(false)
	if e != nil {
		return e
	}
	defer r.Close()
	file := name + ".json"
	st, e := r.Lstat(file)
	if errors.Is(e, os.ErrNotExist) {
		return errModelMissing
	}
	if e != nil || !st.Mode().IsRegular() {
		return errModelRecord
	}
	if r.Remove(file) != nil {
		return errRegistry
	}
	return nil
}

type modelInfo struct {
	Name    string `json:"name"`
	Runtime string `json:"runtime,omitempty"`
	Digest  string `json:"digest,omitempty"`
	Adapter string `json:"adapter,omitempty"`
	Status  string `json:"status"`
}

func modelSummary(m localModel, status string) modelInfo {
	adapter := "native"
	if m.Runtime == "builtin" {
		status = "built_in"
		adapter = "builtin"
	} else if m.Python != "" {
		adapter = "python"
	}
	return modelInfo{Name: m.Name, Runtime: m.Runtime, Digest: m.Digest, Status: status, Adapter: adapter}
}

func modelList() ([]modelInfo, error) {
	list := []modelInfo{modelSummary(builtinLocalModel(), "")}
	root, e := openModelStore(false)
	if errors.Is(e, errModelMissing) {
		return list, nil
	}
	if e != nil {
		return list, e
	}
	defer root.Close()
	dir, e := root.Open(".")
	if e != nil {
		return list, errRegistry
	}
	defer dir.Close()
	files, e := dir.ReadDir(1025)
	if e != nil && !errors.Is(e, io.EOF) || len(files) > 1024 {
		return list, errRegistry
	}
	for _, f := range files {
		name, ok := strings.CutSuffix(f.Name(), ".json")
		if ok && validLocalModelName(name) && name != "builtin" {
			m, e := readModelRecord(root, name)
			if e != nil {
				list = append(list, modelInfo{Name: name, Status: "invalid"})
				continue
			}
			list = append(list, modelSummary(m, "registered"))
		}
	}
	entries := list[1:]
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return list, nil
}

func localModelNames() []string {
	list, _ := modelList()
	var names []string
	for _, m := range list {
		if m.Status != "invalid" {
			names = append(names, m.Name)
		}
	}
	return names
}

var errModelSyntax = errors.New("expected dcl model list | install laya | inspect NAME [--verify] | add NAME --runtime mlx|liblayax --path DIR [--python PATH] [--library FILE] | remove NAME --yes")

func modelCmd(args []string) error {
	machine := len(args) > 0 && args[len(args)-1] == "--json"
	if machine {
		args = args[:len(args)-1]
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "-h" || args[0] == "--help" || len(args) == 2 && (args[1] == "--help" || args[1] == "-h") {
		_, e := fmt.Fprintln(os.Stdout, `dcl model list
dcl model install laya      (online, about 700 MB, includes the native CPU library)
dcl model add NAME --runtime mlx --path DIR [--python PATH]
dcl model add NAME --runtime liblayax --path DIR --library FILE [--python PATH]
dcl model inspect NAME [--verify]
dcl model remove NAME --yes

Only install downloads files. The add command registers trusted local files without loading or running them.
LibLayaX runs natively unless --python selects the Python adapter. MLX requires Python.
Use --verify to rehash all files. Removal deletes only the registry entry.
See MODEL.md for file layouts and requirements.`)
		return e
	}
	switch {
	case len(args) == 2 && args[0] == "install" && args[1] == "laya":
		return installLayaCmd(machine)
	case len(args) == 1 && args[0] == "list":
		list, e := modelList()
		if e != nil {
			return e
		}
		return emit(list)
	case len(args) >= 2 && args[0] == "add":
		m, e := addModel(args[1], args[2:])
		if e != nil {
			return e
		}
		return emit(modelSummary(m, "registered"))
	case args[0] == "inspect" && (len(args) == 2 || len(args) == 3 && args[2] == "--verify"):
		lookup, status := registeredLocalModel, "registered"
		if len(args) == 3 {
			lookup, status = resolveLocalModel, "verified"
		}
		m, e := lookup(args[1])
		if e != nil {
			return e
		}
		return emit(modelSummary(m, status))
	case len(args) == 3 && args[0] == "remove" && args[2] == "--yes":
		if e := removeModel(args[1]); e != nil {
			return e
		}
		return emit(map[string]any{"removed": args[1], "files_deleted": false})
	}
	return errModelSyntax
}
