package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// Command tests use isolated files for stdin and stdout. They run serially.
func command(t *testing.T, input []byte, args ...string) ([]byte, error) {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "in")
	if err := os.WriteFile(path, input, 0600); err != nil {
		t.Fatal(err)
	}
	in, e := os.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	out, e := os.Create(filepath.Join(dir, "out"))
	if e != nil {
		t.Fatal(e)
	}
	oldIn, oldOut := os.Stdin, os.Stdout
	os.Stdin, os.Stdout = in, out
	defer func() { os.Stdin, os.Stdout = oldIn, oldOut; in.Close(); out.Close() }()
	code, e := run(args)
	if e == nil && code != 0 {
		t.Errorf("unexpected exit %d from %v", code, args)
	}
	b, err := os.ReadFile(out.Name())
	if err != nil {
		t.Fatal(err)
	}
	if e != nil && len(b) > 0 {
		t.Fatalf("unexpected stdout on error for %v", args)
	}
	return b, e
}

func mustRun(t *testing.T, input []byte, args ...string) []byte {
	t.Helper()
	out, e := command(t, input, args...)
	if e != nil {
		t.Fatalf("%v: %v", args, e)
	}
	return out
}

func isolated(t *testing.T) {
	home := t.TempDir()
	for _, s := range []string{"XDG_CONFIG_HOME", "HOME", "AppData"} {
		t.Setenv(s, home)
	}
}

func TestGuideIsExecutable(t *testing.T) {
	isolated(t)
	for _, lang := range []string{"ja", "en"} {
		b := mustRun(t, nil, "help", "preset", "--lang", lang)
		_, rest, found := strings.Cut(string(b), "```json\n")
		raw, _, closed := strings.Cut(rest, "\n```")
		if !found || !closed || bytes.Contains(b, []byte("{{")) {
			t.Fatal("missing template")
		}
		if string(mustRun(t, nil, "preset", "template")) != raw+"\n" {
			t.Fatal("template drift")
		}
		mustRun(t, []byte(raw), "preset", "validate", "-")
		var kit struct {
			Guide    string `json:"guide_markdown"`
			Template Preset
			Schema   json.RawMessage
		}
		if json.Unmarshal(mustRun(t, nil, "help", "agent", "--lang", lang, "--json"), &kit) != nil || kit.Guide != string(b) || !reflect.DeepEqual(kit.Template, examplePreset()) {
			t.Fatal("bad authoring kit")
		}
		var a, c any
		if json.Unmarshal(kit.Schema, &a) != nil || json.Unmarshal(mustRun(t, nil, "preset", "schema"), &c) != nil || !reflect.DeepEqual(a, c) {
			t.Fatal("schema drift")
		}
	}
}

func TestHelpEntryPoints(t *testing.T) {
	doc := mustRun(t, nil, "help", "preset")
	for _, args := range [][]string{{"preset", "--help"}, {"help", "--markdown"}, {"help", "agent"}, {"help", "preset", "--format", "markdown"}, {"preset", "validate", "--help"}} {
		if !bytes.Equal(doc, mustRun(t, nil, args...)) {
			t.Fatal(args)
		}
	}
	for _, args := range [][]string{{"help", "unknown"}, {"help", "preset", "--lang", "unknown"}, {"help", "preset", "--format", "pdf"}, {"preset", "template", "--unit", "unknown"}, {"check", "--dry-run", "--provider", "ollama", "-p", "-", "-"}} {
		if _, e := command(t, nil, args...); e == nil {
			t.Fatal(args)
		}
	}
}

func TestAgentPipeline(t *testing.T) {
	isolated(t)
	b := mustRun(t, nil, "preset", "template", "--name", "example-qa", "--unit", "line")
	mustRun(t, b, "preset", "validate", "-")
	plan := mustRun(t, b, "check", "--dry-run", "--provider", "ollama", "-p", "-", "examples/before.txt")
	var result Report
	if json.Unmarshal(plan, &result) != nil || result.UnitCount != 5 || result.Questions != 5 || result.Preset != "example-qa" || result.Status != "planned" {
		t.Fatal(string(plan))
	}
	if bytes.Contains(mustRun(t, nil, "preset", "list"), []byte("example-qa")) {
		t.Fatal("dry-run wrote a preset")
	}
	for _, action := range []string{"created", "reused"} {
		got := mustRun(t, b, "preset", "ensure", "-")
		if !bytes.Contains(got, []byte(action)) {
			t.Fatal(string(got))
		}
	}
	other := bytes.Replace(b, []byte("0.8"), []byte("0.9"), 1)
	_, e := command(t, other, "preset", "ensure", "-")
	if !errors.Is(e, errNameTaken) {
		t.Fatal(e)
	}
	if !bytes.Equal(b, mustRun(t, nil, "preset", "show", "example-qa")) {
		t.Fatal("existing data overwritten")
	}
	if !bytes.Equal(plan, mustRun(t, nil, "check", "--dry-run", "--provider", "ollama", "-p", "example-qa", "examples/before.txt")) {
		t.Fatal("registered policy differs")
	}
	if !bytes.Equal(mustRun(t, b, "policy", "--provider", "ollama", "-p", "-"), mustRun(t, nil, "policy", "--provider", "ollama", "-p", "example-qa")) {
		t.Fatal("policy mismatch")
	}
}

func TestAgentErrorPaths(t *testing.T) {
	bad := []byte(`{"version":1,"name":"MixedCase","unit":"syllable","checks":[{"id":"x","label":"Label","threshold":90,"prompt":"confidential sample","endpoint":"private sample"},{"id":"x","label":"","threshold":"90%"}]}`)
	_, e := parsePreset(bad)
	var list issues
	if !errors.As(e, &list) {
		t.Fatal(e)
	}
	diagnoses, _ := json.Marshal(errorJSON(e))
	if bytes.Contains(diagnoses, []byte("sample")) {
		t.Fatal("value leaked")
	}
	expected := map[string]string{"/name": "name", "/unit": "enum", "/checks/0/threshold": "range", "/checks/0/endpoint": "unknown_field", "/checks/1/id": "duplicate_id", "/checks/1/label": "label", "/checks/1/threshold": "type", "/checks/1/prompt": "required"}
	got := map[string]string{}
	for _, d := range list {
		got[d.Path] = d.Code
	}
	if !reflect.DeepEqual(expected, got) {
		t.Fatal(got)
	}
}

func TestRepairLoop(t *testing.T) {
	isolated(t)
	b := bytes.Replace(mustRun(t, nil, "preset", "template"), []byte("0.8"), []byte("80"), 1)
	_, err := command(t, b, "preset", "ensure", "-")
	var list issues
	if !errors.As(err, &list) || len(list) != 1 || list[0].Path != "/checks/0/threshold" {
		t.Fatal(err)
	}
	if bytes.Contains(mustRun(t, nil, "preset", "list"), []byte("scope-review")) {
		t.Fatal("bad preset registered")
	}
	mustRun(t, bytes.Replace(b, []byte("80"), []byte("0.8"), 1), "preset", "ensure", "-")
}

func TestConcurrentEnsure(t *testing.T) {
	isolated(t)
	var wg sync.WaitGroup
	out := make(chan string, 12)
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			action, e := ensurePreset(examplePreset())
			if e != nil {
				t.Error(e)
			}
			out <- action
		}()
	}
	wg.Wait()
	close(out)
	count := map[string]int{}
	for action := range out {
		count[action]++
	}
	if count["created"] != 1 || count["reused"] != 11 {
		t.Fatal(count)
	}
}

func TestFieldAndSizeLimits(t *testing.T) {
	p := examplePreset()
	p.Checks[0].Label = strings.Repeat("日", 24)
	b, _ := json.Marshal(p)
	if _, e := parsePreset(b); e != nil {
		t.Fatal(e)
	}
	p.Checks[0].Label += "日"
	b, _ = json.Marshal(p)
	for _, bad := range [][]byte{b, []byte("{}{}"), []byte("```json\n{}\n```"), []byte("null"), []byte(`{"checks": [null]}`), bytes.Repeat([]byte(" "), presetLimit+1), bytes.Replace(standard, []byte("version"), []byte("Version"), 1)} {
		if _, e := parsePreset(bad); e == nil {
			t.Fatal("invalid data accepted")
		}
	}
}

func TestFeedbackExample(t *testing.T) {
	result := mustRun(t, nil, "check", "--dry-run", "--provider", "ollama", "-p", "examples/reviewer-feedback.json", "examples/reviewer-draft.txt")
	var r Report
	if json.Unmarshal(result, &r) != nil || r.Questions != 18 || r.Requests != 1 || r.Flagged != nil {
		t.Fatal(string(result))
	}
}
