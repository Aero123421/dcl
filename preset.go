package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

//go:embed examples/security-report.json
var standard []byte

//go:embed examples/plain-language.json
var plain []byte

type Rule struct {
	Action    string  `json:"action,omitempty"`
	Unit      string  `json:"unit,omitempty"`
	Context   string  `json:"context,omitempty"`
	Hint      string  `json:"hint,omitempty"`
	ID        string  `json:"id"`
	Label     string  `json:"label"`
	Threshold float64 `json:"threshold"`
	Prompt    string  `json:"prompt"`
}
type Preset struct {
	Version int    `json:"version"`
	Name    string `json:"name"`
	Unit    string `json:"unit"`
	Checks  []Rule `json:"checks"`
}

var idRE = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,39}$`)
var builtins = map[string][]byte{"security-report": standard, "plain-language": plain}

func bounded(r io.Reader, n int) ([]byte, error) {
	b, e := io.ReadAll(io.LimitReader(r, int64(n+1)))
	if e != nil || len(b) > n || !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return nil, fmt.Errorf("expected UTF-8 text of at most %d bytes", n)
	}
	return b, nil
}

func readPath(path string, limit int) ([]byte, error) {
	// Opening a named pipe as an ordinary file could block before Stat.
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return nil, errors.New("expected a readable regular file")
	}

	f, e := os.Open(path)
	if e != nil {
		return nil, errors.New("cannot open input file")
	}
	defer f.Close()
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || !os.SameFile(st, info) {
		return nil, errors.New("expected regular file")
	}
	return bounded(f, limit)
}

// Reject duplicate keys before decoding, including escaped or case-variant keys.
func uniqueJSON(data []byte) bool {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var scan func(int) bool
	scan = func(depth int) bool {
		if depth > 16 {
			return false
		}
		tok, err := d.Token()
		if err != nil {
			return false
		}
		switch tok {
		case json.Delim('{'), json.Delim('['):
			seen := map[string]bool{}
			for d.More() {
				if tok == json.Delim('{') {
					k, e := d.Token()
					s, ok := k.(string)
					s = strings.ToLower(s)
					if e != nil || !ok || seen[s] {
						return false
					}
					seen[s] = true
				}
				if !scan(depth + 1) {
					return false
				}
			}
			_, err = d.Token()
			return err == nil
		}
		return true
	}
	if !scan(0) {
		return false
	}
	_, err := d.Token()
	return err == io.EOF
}

func configDir() (string, error) {
	base, e := os.UserConfigDir()
	if e != nil || !filepath.IsAbs(base) {
		return "", errors.New("no user config directory")
	}
	return filepath.Join(base, "dcl", "presets"), nil
}

func loadPreset(name string) (Preset, error) {
	if name == "-" {
		b, err := bounded(os.Stdin, presetLimit)
		if err != nil {
			return Preset{}, err
		}
		return parsePreset(b)
	}
	if b, ok := builtins[name]; ok {
		return parsePreset(b)
	}
	path := name
	if idRE.MatchString(name) {
		dir, e := configDir()
		if e != nil {
			return Preset{}, e
		}
		path = filepath.Join(dir, name+".json")
	} else if !strings.HasSuffix(name, ".json") {
		return Preset{}, errors.New("supply a preset name or a .json file")
	}
	b, e := readPath(path, presetLimit)
	if e != nil {
		return Preset{}, e
	}
	p, e := parsePreset(b)
	if e == nil && idRE.MatchString(name) && p.Name != name {
		return Preset{}, errors.New("stored preset name mismatch")
	}
	return p, e
}

var errNameTaken = errors.New("preset name is already in use, choose a new name or reuse an identical definition with ensure")

func register(p Preset) error {
	if err := validatePreset(p); err != nil {
		return err
	}
	if _, ok := builtins[p.Name]; ok {
		return errNameTaken
	}
	dir, e := configDir()
	if e != nil {
		return e
	}
	if os.MkdirAll(dir, 0700) != nil {
		return errors.New("cannot create preset directory")
	}
	b, e := encodePreset(p)
	if e != nil {
		return e
	}
	// Publish the complete file atomically without replacing an existing name.
	// Parallel callers must never see a partially written definition.
	f, e := os.CreateTemp(dir, ".preset-*.tmp")
	if e != nil {
		return errors.New("cannot save preset")
	}
	defer os.Remove(f.Name())
	_, e = f.Write(b)
	closeErr := f.Close()
	if e != nil || closeErr != nil {
		return errors.New("cannot write preset")
	}
	path := filepath.Join(dir, p.Name+".json")
	e = os.Link(f.Name(), path)
	if errors.Is(e, os.ErrExist) {
		return errNameTaken
	}
	if e == nil {
		return nil
	}

	// On filesystems without hard links preserve the original exclusive-create
	// behavior. A simultaneous reader may need to retry on those volumes.
	fallback, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		return errNameTaken
	}
	if err != nil {
		return errors.New("cannot publish preset")
	}
	_, writeErr := fallback.Write(b)
	closeErr = fallback.Close()
	if writeErr != nil || closeErr != nil {
		os.Remove(path)
		return errors.New("cannot write preset")
	}
	return nil
}

func encodePreset(p Preset) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if e := enc.Encode(p); e != nil {
		return nil, errors.New("cannot encode preset")
	}
	if buf.Len() > presetLimit {
		return nil, issues{{Code: "encoding", Message: "Reduce the encoded definition to 48 KiB or less."}}
	}
	return buf.Bytes(), nil
}

// ensure is safe to retry. It never replaces a different definition.
func ensurePreset(p Preset) (string, error) {
	err := register(p)
	if err == nil {
		return "created", nil
	}
	if !errors.Is(err, errNameTaken) {
		return "", err
	}
	old, e := loadPreset(p.Name)
	if e != nil || !reflect.DeepEqual(p, old) {
		return "", errNameTaken
	}
	return "reused", nil
}

func presetCmd(args []string) error {
	if len(args) == 0 {
		return helpCmd([]string{"preset"})
	}
	if args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		return helpCmd(append([]string{"preset"}, args[1:]...))
	}
	if len(args) == 2 && (args[1] == "--help" || args[1] == "-h") {
		return helpCmd([]string{"preset"})
	}
	if len(args) == 2 && args[0] == "export" {
		return presetCmd([]string{"show", args[1]})
	}
	if len(args) == 3 && args[0] == "remove" && args[2] == "--yes" {
		name := args[1]
		if !idRE.MatchString(name) || builtins[name] != nil {
			return errors.New("only registered user presets can be removed")
		}
		dir, e := configDir()
		if e != nil {
			return e
		}
		path := filepath.Join(dir, name+".json")
		info, e := os.Lstat(path)
		if e != nil || !info.Mode().IsRegular() {
			return errors.New("no registered file by that name")
		}
		if os.Remove(path) != nil {
			return errors.New("cannot remove preset")
		}
		return emit(map[string]any{"removed": name})
	}
	if args[0] == "template" {
		return templateCmd(args[1:])
	}
	if len(args) == 1 && args[0] == "schema" {
		return emit(presetSchema())
	}
	switch {
	case len(args) == 1 && args[0] == "list":
		names := []string{"security-report", "plain-language"}
		dir, err := configDir()
		if err != nil {
			return err
		}
		files, e := os.ReadDir(dir)
		if e != nil && !errors.Is(e, os.ErrNotExist) {
			return errors.New("cannot list presets")
		}
		for _, f := range files {
			key, ok := strings.CutSuffix(f.Name(), ".json")
			if ok && f.Type().IsRegular() && idRE.MatchString(key) && builtins[key] == nil {
				names = append(names, key)
			}
		}
		sort.Strings(names)
		return emit(names)
	case len(args) == 2 && (args[0] == "show" || args[0] == "validate" || args[0] == "add" || args[0] == "ensure"):
		p, e := loadPreset(args[1])
		if e != nil {
			return e
		}
		if args[0] == "ensure" {
			action, err := ensurePreset(p)
			if err != nil {
				return err
			}
			return emit(map[string]any{"name": p.Name, "unit": p.Unit, "checks": len(p.Checks), "registered": true, "action": action})
		}
		if args[0] == "add" {
			if e := register(p); e != nil {
				return e
			}
		}
		if args[0] == "show" {
			return emit(p)
		}
		return emit(map[string]any{"name": p.Name, "unit": p.Unit, "checks": len(p.Checks), "valid": true, "registered": args[0] == "add"})
	}
	return errors.New("see dcl help preset, or use dcl preset list | show NAME | template | schema | validate, ensure or add FILE.json|-")
}
