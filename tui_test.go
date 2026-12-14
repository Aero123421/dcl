package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func tuiTestSession(t *testing.T, input string) (*tuiSession, *Policy, *bytes.Buffer) {
	t.Helper()
	dir := t.TempDir()
	for _, k := range []string{"HOME", "AppData", "XDG_CONFIG_HOME"} {
		t.Setenv(k, dir)
	}
	preset, err := loadPreset("security-report")
	if err != nil {
		t.Fatal(err)
	}
	p := defaultPolicy(preset)
	b := new(bytes.Buffer)
	ui := &tuiSession{
		in: bufio.NewScanner(strings.NewReader(input)), out: b, dir: dir,
		auth: func([]string) error { t.Fatal("unexpected credential request"); return nil },
	}
	return ui, &p, b
}
func TestTUIPolicy(t *testing.T) {
	u, p, b := tuiTestSession(t, "")
	list, err := tuiPresets()
	if err != nil {
		t.Fatal(err)
	}
	plain := strconv.Itoa(slices.Index(list, "plain-language") + 1)
	u.in = bufio.NewScanner(strings.NewReader("1\n" + plain + "\n2\n2\nnot-a-model\n\n3\n2\n4\n4097\n6\n-1\n220\ns\naudit.json\n"))
	name, e := u.menu(p)
	if e != nil || name != "audit.json" {
		t.Fatal(name, e)
	}
	if p.Preset.Name != "plain-language" || p.Provider != "openai" || p.Model != defaultModel("openai") || p.Format != "markdown" || p.MaxRequests != 6 || p.MaxQuestions != 220 {
		t.Fatal(p)
	}
	if !strings.Contains(b.String(), "--allow-cloud") || !strings.Contains(b.String(), "--dry-run") || !strings.Contains(b.String(), decisionEndpoint("openai")) {
		t.Fatal(b)
	}
	path := filepath.Join(u.dir, name)
	saved, e := getPolicy(path)
	if e != nil || saved.fingerprint() != p.fingerprint() {
		t.Fatal(e)
	}
	if runtime.GOOS != "windows" {
		fi, e := os.Stat(path)
		if e != nil || fi.Mode().Perm()&0077 != 0 {
			t.Fatal("policy permissions")
		}
	}
}
func TestTUIRegisteredPresetAndSave(t *testing.T) {
	u, p, b := tuiTestSession(t, "1\n"+strconv.Itoa(len(builtins)+1)+"\n4\n20\nq\ns\n../x.json\n\ncustom.json\n")
	p.Provider, p.Model = "ollama", "nimble"
	named := p.Preset
	named.Name = "japanese-report"
	if e := register(named); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(u.dir, "dcl-policy.json")
	if e := os.WriteFile(path, []byte("old"), 0600); e != nil {
		t.Fatal(e)
	}
	originalBudget := p.MaxRequests
	name, e := u.menu(p)
	if e != nil || name != "custom.json" || p.MaxRequests != originalBudget || p.Preset.Name != named.Name {
		t.Fatal(e, name, p)
	}
	old, e := os.ReadFile(path)
	if e != nil || string(old) != "old" {
		t.Fatal("overwrote existing file")
	}
	if !strings.Contains(b.String(), "--local") || !strings.Contains(b.String(), "file exists") || !strings.Contains(b.String(), "choose a local") {
		t.Fatal(b)
	}
}
func TestTUICredentialsRoutes(t *testing.T) {
	u, p, b := tuiTestSession(t, "5\n1\n1\n5\n2\n2\n5\n3\n3\nn\n5\n3\n3\nyes\nq\n")
	var calls []string
	u.auth = func(a []string) error {
		calls = append(calls, strings.Join(a, " "))
		return errors.New("sensitive failure")
	}
	name, e := u.menu(p)
	if e != nil || name != "" || strings.Join(calls, ",") != "status openai,login google,logout jev" || strings.Contains(b.String(), "sensitive") {
		t.Fatal(name, calls, e)
	}
}
func TestTUIIncompleteInput(t *testing.T) {
	for _, input := range []string{"", "s\n", "5\n2\n", "5\n2\n3\n", "4\n10\n"} {
		u, p, _ := tuiTestSession(t, input)
		if name, e := u.menu(p); !errors.Is(e, io.EOF) || name != "" {
			t.Fatal(name, e)
		}
		if _, e := os.Stat(filepath.Join(u.dir, "dcl-policy.json")); !errors.Is(e, os.ErrNotExist) {
			t.Fatal(e)
		}
	}
}
func TestTUICancelLogin(t *testing.T) {
	u, p, _ := tuiTestSession(t, "5\n1\n2\ns\n\n")
	u.auth = func(args []string) error {
		if !slices.Equal(args, []string{"login", "openai"}) {
			t.Fatal(args)
		}
		return errAuthCancelled
	}
	if name, e := u.menu(p); !errors.Is(e, io.EOF) || name != "" {
		t.Fatal(name, e)
	}
}

type tuiTransport func(*http.Request) (*http.Response, error)

func (f tuiTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestTUIDoctor(t *testing.T) {
	digest := strings.Repeat("a", 64)
	inv := tuiInspectOllama(tuiTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.URL.String() != "http://127.0.0.1:11434/api/tags" || r.Header.Get("Authorization") != "" || r.Body != nil {
			t.Fatal("unexpected inventory request")
		}
		data := `{"models":[{"name":"nimble:latest","digest":"sha256:` + digest + `"},{"name":"private-name"},{"name":"clef:cloud"},{"model":"tev1","digest":"private-name"}]}`
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	}))
	b, _ := json.Marshal(inv)
	if inv.State != "reachable" || len(inv.Models) != 2 || inv.Models[0].Digest != digest || bytes.Contains(b, []byte("private")) || bytes.Contains(b, []byte("cloud")) {
		t.Fatal(string(b))
	}
	calls := 0
	inv = tuiInspectOllama(tuiTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": {"https://example.invalid"}}, Body: io.NopCloser(strings.NewReader("ignored"))}, nil
	}))
	if calls != 1 || inv.State != "invalid_response" {
		t.Fatal(inv)
	}
	inv = tuiInspectOllama(tuiTransport(func(r *http.Request) (*http.Response, error) { return nil, errors.New("private error") }))
	if inv.State != "unreachable" {
		t.Fatal(inv)
	}
}

func TestTUIDoctorRejectsAmbiguousInventory(t *testing.T) {
	for _, data := range []string{
		`{"models":[{"name":"nimble"},{"name":"nimble:latest"}]}`,
		`{"models":[{"name":"nimble","model":"clef"}]}`,
		`{"models":[],"models":[{"name":"nimble"}]}`,
		`{"models":[{"name":"nimble"}]}` + strings.Repeat(" ", 1<<20),
	} {
		inv := tuiInspectOllama(tuiTransport(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
		}))
		if inv.State != "invalid_response" || len(inv.Models) != 0 {
			t.Fatal(inv)
		}
	}
}
