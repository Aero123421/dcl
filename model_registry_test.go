package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

func modelFixture(t *testing.T) localModel {
	t.Helper()
	base := t.TempDir()
	for _, k := range []string{"HOME", "XDG_CONFIG_HOME", "AppData"} {
		t.Setenv(k, base)
	}
	m := localModel{Name: "desk", Runtime: "liblayax", Path: filepath.Join(base, "model files"), Python: filepath.Join(base, "python3"), Library: filepath.Join(base, "liblayax.so")}
	for _, f := range []string{"config.json", "tokenizer.json", "calibration.json", "processor_config.json", "rl_agent_config.json", "model.safetensors", "encoder/config.json", "tokenizer/tokenizer.json", "tokenizer/tokenizer_config.json"} {
		name := filepath.Join(m.Path, f)
		if e := os.MkdirAll(filepath.Dir(name), 0700); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(name, []byte("{}"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	for _, f := range []string{m.Python, m.Library} {
		if e := os.WriteFile(f, []byte("fixture"), 0700); e != nil {
			t.Fatal(e)
		}
	}
	return m
}

func modelFixtureArgs(m localModel) []string {
	a := []string{"--runtime", m.Runtime, "--path", m.Path}
	if m.Runtime == "liblayax" {
		a = append(a, "--library", m.Library)
	}
	if m.Python != "" {
		a = append(a, "--python", m.Python)
	}
	return a
}

func TestModelRegistryRoundTrip(t *testing.T) {
	m := modelFixture(t)
	if !slices.Equal(localModelNames(), []string{"builtin"}) {
		t.Fatal("expected builtin only")
	}
	b, e := resolveLocalModel("builtin")
	if e != nil || !validDigest(b.Digest) || b.Python != "" {
		t.Fatal("invalid builtin")
	}
	args := modelFixtureArgs(m)
	r, e := addModel(m.Name, args)
	if e != nil {
		t.Fatal(e)
	}
	if !validDigest(r.Digest) || r.Python != m.Python {
		t.Fatal("missing pin or interpreter path")
	}
	if _, e = addModel(m.Name, args); !errors.Is(e, errModelConflict) {
		t.Fatal("duplicate name accepted", e)
	}
	resolved, e := resolveLocalModel(m.Name)
	if e != nil || resolved != r {
		t.Fatal("registration mismatch", e)
	}
	if e = modelCmd([]string{"remove", m.Name}); e == nil {
		t.Fatal("unconfirmed removal")
	}
	if e = removeModel(m.Name); e != nil {
		t.Fatal(e)
	}
	if _, e = registeredLocalModel(m.Name); !errors.Is(e, errModelMissing) {
		t.Fatal("still registered")
	}
	if _, e = os.Stat(filepath.Join(m.Path, "model.safetensors")); e != nil {
		t.Fatal("removal deleted model assets")
	}
}

func TestModelRegistryNativeAndMLX(t *testing.T) {
	m := modelFixture(t)
	py := m.Python
	m.Python = ""
	t.Setenv("PATH", "")
	r, e := addModel("cpu", modelFixtureArgs(m))
	if e != nil || r.Python != "" || modelSummary(r, "registered").Adapter != "native" {
		t.Fatal("native liblayax unexpectedly needs Python", e)
	}
	if _, e := resolveLocalModel("cpu"); e != nil {
		t.Fatal(e)
	}
	m.Runtime = "mlx"
	m.Python = py
	if runtime.GOOS != "windows" {
		m.Python = filepath.Join(filepath.Dir(py), "python3.11")
		if e = os.Symlink(py, m.Python); e != nil {
			t.Fatal(e)
		}
	}
	r, e = addModel("apple", modelFixtureArgs(m))
	if e != nil || r.Python != m.Python || r.Library != "" {
		t.Fatal("MLX invocation lost virtualenv path", e)
	}
	if _, e = resolveLocalModel("apple"); e != nil {
		t.Fatal(e)
	}
	if !slices.Equal(localModelNames(), []string{"builtin", "apple", "cpu"}) {
		t.Fatal("list lost sorting or builtin")
	}
}

func TestModelRegistryRechecksEveryAsset(t *testing.T) {
	m := modelFixture(t)
	r, e := addModel("test", modelFixtureArgs(m))
	if e != nil {
		t.Fatal(e)
	}
	for _, f := range []string{filepath.Join(m.Path, "tokenizer/tokenizer.json"), filepath.Join(m.Path, "model.safetensors"), m.Library, m.Python} {
		before, e := os.ReadFile(f)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(f, []byte("modified"), 0600); e != nil {
			t.Fatal(e)
		}
		if pinned, err := localModelDigest("test"); err != nil || pinned != r.Digest {
			t.Fatal("reading a pin should not load model files", err)
		}
		if _, err := resolveLocalModel("test"); err == nil || diagnostic(err)["code"] != "model_changed" || strings.Contains(err.Error(), f) {
			t.Fatal("file change not reported safely", err)
		}
		if e = os.WriteFile(f, before, 0600); e != nil {
			t.Fatal(e)
		}
	}
	if _, e = resolveLocalModel("test"); e != nil {
		t.Fatal(e)
	}
}

func TestModelRegistryRejectsUnsupported(t *testing.T) {
	m := modelFixture(t)
	for _, id := range []string{"", "../xyz", "A", "con", "lpt1", "builtin", "abc.json", "esc\x1b", strings.Repeat("a", 41)} {
		if _, e := addModel(id, modelFixtureArgs(m)); e == nil {
			t.Fatal("accepted bad name")
		}
		if removeModel(id) == nil {
			t.Fatal("removed protected name")
		}
	}
	for _, args := range [][]string{
		{"--runtime", "mlx", "--path", m.Path, "--python", m.Library},
		{"--runtime", "mlx", "--path", m.Path, "--library", m.Library},
		{"--runtime", "liblayax", "--path", m.Path},
		{"--runtime", "raw", "--path", m.Path},
		append(modelFixtureArgs(m), "--path", m.Path),
		append(modelFixtureArgs(m), "--override"),
	} {
		if _, e := addModel("broken", args); e == nil {
			t.Fatal("accepted invalid request")
		}
	}
	for _, bad := range []string{"plugin.py", "weights.pkl", "plugin.dll", "script.sh"} {
		f := filepath.Join(m.Path, bad)
		if e := os.WriteFile(f, []byte("data"), 0600); e != nil {
			t.Fatal(e)
		}
		if _, e := addModel("bad", modelFixtureArgs(m)); !errors.Is(e, errModelTree) {
			t.Fatal("accepted extraneous code", e)
		}
		if e := os.Remove(f); e != nil {
			t.Fatal(e)
		}
	}
	if e := os.Remove(filepath.Join(m.Path, "model.safetensors")); e != nil {
		t.Fatal(e)
	}
	if _, e := addModel("bad", modelFixtureArgs(m)); !errors.Is(e, errModelTree) {
		t.Fatal("missing weights accepted", e)
	}
}

func TestModelRegistryRejectsSymlinksAndTamperedMetadata(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires unprivileged symbolic links")
	}
	m := modelFixture(t)
	if e := os.Symlink(m.Library, filepath.Join(m.Path, "linked.json")); e != nil {
		t.Fatal(e)
	}
	if _, e := addModel("bad", modelFixtureArgs(m)); !errors.Is(e, errModelTree) {
		t.Fatal("followed model link", e)
	}
	if e := os.Remove(filepath.Join(m.Path, "linked.json")); e != nil {
		t.Fatal(e)
	}
	r, e := addModel("test", modelFixtureArgs(m))
	if e != nil {
		t.Fatal(e)
	}
	root, e := openModelStore(false)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	b, _ := json.Marshal(r)
	for _, corrupt := range []string{strings.Replace(string(b), "{", "{\"name\":\"test\",", 1), strings.Replace(string(b), "{", "{\"launch\":\"bad\",", 1), strings.Replace(string(b), "test", "other", 1), strings.Repeat("A", registryRecordLimit+1)} {
		if e = root.WriteFile("test.json", []byte(corrupt), 0600); e != nil {
			t.Fatal(e)
		}
		if _, e := registeredLocalModel("test"); !errors.Is(e, errModelRecord) {
			t.Fatal("accepted bad record", e)
		}
	}
	if e = removeModel("test"); e != nil {
		t.Fatal(e)
	}
	if e = root.Symlink(m.Library, "test.json"); e != nil {
		t.Fatal(e)
	}
	if _, e = registeredLocalModel("test"); e == nil {
		t.Fatal("followed registry link")
	}
	if e = removeModel("test"); e == nil {
		t.Fatal("removed link")
	}
	if e = root.Remove("test.json"); e != nil {
		t.Fatal(e)
	}
	if e = root.WriteFile("test.json", b, 0600); e != nil {
		t.Fatal(e)
	}
	if e = root.Chmod("test.json", 0644); e != nil {
		t.Fatal(e)
	}
	if _, e = registeredLocalModel("test"); e == nil {
		t.Fatal("accepted public registration")
	}
}

func TestModelRegistryConcurrentAdd(t *testing.T) {
	m := modelFixture(t)
	answers := make(chan error, 8)
	var wg sync.WaitGroup
	for i := 0; i < cap(answers); i++ {
		wg.Add(1)
		go func() { defer wg.Done(); _, e := addModel("racing", modelFixtureArgs(m)); answers <- e }()
	}
	wg.Wait()
	close(answers)
	ok := 0
	for e := range answers {
		if e == nil {
			ok++
		} else if !errors.Is(e, errModelConflict) {
			t.Fatal(e)
		}
	}
	if ok != 1 {
		t.Fatalf("published %d copies", ok)
	}
	if _, e := resolveLocalModel("racing"); e != nil {
		t.Fatal(e)
	}
}
