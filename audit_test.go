package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sample(t *testing.T) Preset {
	t.Helper()
	p, e := loadPreset("security-report")
	if e != nil {
		t.Fatal(e)
	}
	return p
}

func TestPositions(t *testing.T) {
	src := "  初回。次回！\r\n   Test v3.1 with Dr. May. Same. Same."
	spans, e := split(src, "sentence", "")
	if e != nil {
		t.Fatal(e)
	}
	want := []string{"初回。", "次回！", "Test v3.1 with Dr. May.", "Same.", "Same."}
	if len(spans) != len(want) {
		t.Fatalf("%v", spans)
	}
	for i, s := range spans {
		if s.Text != want[i] || src[s.Start:s.End] != s.Text {
			t.Fatal(s)
		}
	}
	if spans[1].Column != 6 || spans[2].Line != 2 || spans[2].Column != 4 || spans[3].Start == spans[4].Start {
		t.Fatal(spans)
	}
	if _, e := split(src, "sentence", "3:4"); e == nil {
		t.Fatal("allowed split UTF-8")
	}
	if got, e := split(before, "sentence", "107:124"); e != nil || got[0].Text != "every environment" || got[0].Column != 32 {
		t.Fatal(got)
	}
}
func TestSplitModes(t *testing.T) {
	for mode, n := range map[string]int{"line": 3, "paragraph": 2, "document": 1, "sentence": 4} {
		s, err := split("One. Two.\r\nThree.\r\n \r\nFour.", mode, "")
		if err != nil || len(s) != n {
			t.Fatal(mode, s, err)
		}
	}
	for _, s := range []string{"  ", strings.Repeat("Hello.\n", unitLimit+1)} {
		if _, e := split(s, "sentence", ""); e == nil {
			t.Fatal("bad size accepted")
		}
	}
}
func TestReport(t *testing.T) {
	p := sample(t)
	for _, revised := range []bool{true, false} {
		src, u, m := fixture(revised, false)
		r := report(src, p, u, m, "demo", "fixture", 0, false)
		r.compact()
		if revised && (r.Status != "pass" || len(r.Rows) != 0) {
			t.Fatal(r)
		}
		if !revised && (r.Status != "revise" || len(r.Rows) != 3 || r.Rows[0].Results[0].Probability != .98) {
			t.Fatal(r)
		}
		b, _ := json.Marshal(r)
		if bytes.Contains(b, []byte("text")) {
			t.Fatal("text exposed")
		}
	}
	src, u, _ := fixture(false, false)
	r := report(src, p, u, nil, "dry-run", "nimble", 1, false)
	if r.Flagged != nil || r.Status != "planned" || r.Questions != 15 {
		t.Fatal(r)
	}
}
func TestStrictPresets(t *testing.T) {
	orig := string(standard)
	for _, s := range []string{
		orig + "{}",
		strings.Replace(orig, `"version": 1`, `"version":1,"Version":1`, 1),
		strings.Replace(orig, `"version": 1`, `"version":1,"endpoint":"other"`, 1),
		strings.Replace(orig, `"repeat"`, `"scope"`, 1),
		strings.Replace(orig, "security-report", "../file", 1),
		strings.Replace(orig, "0.8", "1.01", 1),
	} {
		if _, e := parsePreset([]byte(s)); e == nil {
			t.Fatal("bad preset accepted")
		}
	}
}
func TestRegistration(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("AppData", home)
	p := sample(t)
	p.Name = "my-rule"
	if err := register(p); err != nil {
		t.Fatal(err)
	}
	if err := register(p); err == nil {
		t.Fatal("overwrote registered rule")
	}
	if r, e := loadPreset(p.Name); e != nil || r.Name != p.Name {
		t.Fatal(r, e)
	}
}
func TestPin(t *testing.T) {
	p := legacyTestPolicy(sample(t))
	pin := p.fingerprint()
	path := filepath.Join(t.TempDir(), "policy.json")
	b, _ := json.MarshalIndent(p, "", "  ")
	if e := os.WriteFile(path, b, 0600); e != nil {
		t.Fatal(e)
	}
	q, e := getPolicy(path)
	if e != nil || q.fingerprint() != pin {
		t.Fatal("pin drift")
	}
	q.Preset.Checks[0].Threshold = .99
	if q.fingerprint() == pin {
		t.Fatal("threshold changed without fingerprint change")
	}
	q = p
	q.Model = "clef"
	if q.fingerprint() == pin {
		t.Fatal("model not included")
	}
	for _, args := range [][]string{
		{"check", "--local", "--policy", path, "--unit", "document", "examples/before.txt"},
		{"check", "--local", "--policy", path, "--bytes", "0:1", "examples/before.txt"},
		{"check", "--local", "--expect-policy", "wrong", "examples/before.txt"},
		{"check", "--local", "--max-questions", "1", "examples/before.txt"},
		{"check", "--local", "--model", "clef:cloud", "examples/before.txt"},
		{"check", "examples/before.txt"},
	} {
		if _, e := run(args); e == nil {
			t.Fatal(args)
		}
	}
}
func TestBudget(t *testing.T) {
	p := legacyTestPolicy(sample(t))
	s := strings.Repeat("One sentence.\n", 17)
	out, e := prepare(s, p, runOptions{})
	jobs := out.jobs
	if e != nil || len(jobs) != 2 || len(jobs[0].keys) != 48 || len(jobs[1].keys) != 3 {
		t.Fatal(e, len(jobs))
	}
	if p.guard(51, 2) != nil || p.guard(51, 5) == nil || p.guard(193, 1) == nil {
		t.Fatal("budget guard")
	}
	p.Model = "clef:cloud"
	if _, e := prepare(s, p, runOptions{}); e == nil {
		t.Fatal("cloud selection")
	}
	p.Model = "nimble"
	p.Format = "plain"
	if _, e := prepare(strings.Repeat("\"", 32768), p, runOptions{}); e == nil {
		t.Fatal("oversize body")
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func fakeBody(v string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(v))}
}
func TestLocalContract(t *testing.T) {
	p := sample(t)
	src, _, _ := fixture(false, false)
	pol := legacyTestPolicy(p)
	out, e := prepare(src, pol, runOptions{})
	jobs := out.jobs
	if e != nil || len(jobs) != 1 {
		t.Fatal(e)
	}
	c := client()
	if c.Transport.(*http.Transport).Proxy != nil || c.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Fatal("unsafe transport")
	}
	c.Transport = transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != endpoint || req.Method != "POST" || req.Header.Get("Authorization") != "" {
			t.Fatal("bad request")
		}
		var q request
		if e := json.NewDecoder(req.Body).Decode(&q); e != nil || q.Model != "nimble" || len(q.Questions) != 15 || !strings.Contains(q.State, "every environment") {
			t.Fatal("request schema", e)
		}
		m := map[string]any{}
		for k, v := range q.Questions {
			if v.Type != "noul" || !strings.Contains(v.Instructions, out.report.Rows[jobs[0].keys[k].row].ID) {
				t.Fatal(k, v)
			}
			x := 0.0
			if k == "q2_0" {
				x = .8
			}
			m[k] = map[string]any{"type": "noul", "noul": x}
		}
		b, _ := json.Marshal(map[string]any{"model": "nimble", "answers": m})
		return fakeBody(string(b)), nil
	})
	rep, e := executePlan(context.Background(), c, "", pol, out)
	if e != nil || rep.Rows[2].Results[0].Probability != .80 {
		t.Fatal(e, rep)
	}
	rep.compact()
	if rep.Status != "revise" || len(rep.Rows) != 1 || rep.Rows[0].ID != "S3" {
		t.Fatal(rep)
	}
}
func TestNoPartialPass(t *testing.T) {
	q := request{"nimble", "sample", map[string]question{"x": {"noul", "Is this true?"}}}
	body, _ := json.Marshal(q)
	for _, v := range []string{
		`{}`, `{"x":{"type":"noul","noul":null}}`, `{"x":{"type":"noul","noul":2}}`,
		`{"x":{"type":"choice","noul":0.5}}`, `{"y":{"type":"noul","noul":0}}`,
		`{"x":{"type":"noul","noul":0.7,"noul":0.1}}`, `{"x":{"type":"noul","noul":-0.1}}`,
	} {
		c := client()
		c.Transport = transport(func(*http.Request) (*http.Response, error) {
			return fakeBody(fmt.Sprintf(`{"model":"nimble","answers":%s}`, v)), nil
		})
		if g, _, e := decide(context.Background(), c, "ollama", "nimble", "", body); e == nil || g != nil {
			t.Fatal("missing or invalid data treated as pass", v)
		}
	}
}

// Existing 1.0 contract tests exercise the original loopback adapter.
func legacyTestPolicy(p Preset) Policy {
	pol := defaultPolicy(p)
	pol.Provider, pol.Model = "ollama", "nimble"
	return pol
}
