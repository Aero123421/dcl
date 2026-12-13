package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func storeTestFile(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "input.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestClauseUnits(t *testing.T) {
	src := "今回は、試した（A、B）のみ。 It took 1,200 ms, including `a, b`; I did not time the rest."
	u, err := split(src, "clause", "")
	exp := []string{"今回は、", "試した（A、B）のみ。", "It took 1,200 ms,", "including `a, b`;", "I did not time the rest."}
	if err != nil || len(u) != len(exp) {
		t.Fatal(err, u)
	}
	for i, r := range u {
		if r.Text != exp[i] || src[r.Start:r.End] != exp[i] {
			t.Fatal(r)
		}
	}
}
func TestFoldBudgetAndUnits(t *testing.T) {
	p := legacyTestPolicy(sample(t))
	for _, sep := range []string{" ", "\n", "\r\n"} {
		src := strings.Repeat("I tested the patch on one"+sep+"setup. All three runs passed.\n", 24)
		m, e := planDraft(src, p)
		if e != nil || m.Questions != 144 || m.Requests != 3 || m.UnitCount != 48 {
			t.Fatal(m.Questions, m.Requests, m.UnitCount, e)
		}
	}
	p.MaxQuestions = 10
	_, e := planDraft(before, p)
	var fail *failure
	if !errors.As(e, &fail) || fail.Code != "budget_exceeded" || fail.Details["required_questions"] != 15 || fail.Details["sent"] != 0 {
		t.Fatal(e)
	}
}

func TestActionAndPercent(t *testing.T) {
	p := legacyTestPolicy(sample(t))
	p.Preset.Checks[0].Action = "observe"
	p.Preset.Checks[1].Action = "warn"
	p.Preset.Checks[2].Unit = "paragraph"
	r, e := planDraft("A test passed. Another failed.", p)
	if e != nil || len(r.Rows) != 3 || r.Questions != 5 {
		t.Fatal(r, e)
	}
	r.Rows[0].Results[0].Probability = .956789
	r.Rows[0].Results[1].Probability = .8
	r.Rows[1].Results[1].Probability = .7999999
	summarize(&r)
	if r.Status != "pass" || r.ByRule["filler"].FlaggedPercent != 50 || r.Rows[0].Results[0].Percent != 95.68 || *r.Flagged != 1 {
		t.Fatal(r)
	}
	r.Rows[2].Results[0].Probability = .95
	summarize(&r)
	redact(&r, false, false)
	if r.Status != "revise" || len(r.Rows) != 2 || len(r.Rows[0].Results) != 1 || r.Rows[0].Results[0].Action != "warn" || r.Rows[0].Text != "" || r.Rows[1].Unit != "paragraph" {
		t.Fatal(r)
	}
}

func TestEvidenceStates(t *testing.T) {
	p := legacyTestPolicy(examplePreset())
	ev, e := parseEvidence([]byte("Two attempts passed.\n\nOther setups remain untested."), false)
	if e != nil || ev.Facts[1].ID != "f3" || ev.Facts[1].Line != 3 {
		t.Fatal(ev, e)
	}
	p.EvidenceHash = ev.Hash
	ev.Facts[0].Optional = true
	for _, tc := range []struct {
		rule          string
		v             float64
		want, support string
	}{
		{"", 0, "pass", "supported"}, {"_unsupported", .5, "incomplete", "insufficient"}, {"_unsupported", .85, "incomplete", "insufficient"},
		{"_conflict", .9, "revise", "contradicted"}, {"_coverage", .9, "revise", "supported"}, {"_nonclaim", .99, "pass", "not_applicable"}, {"_coverage", .5, "incomplete", "supported"},
	} {
		plan, e := prepare("Two attempts passed.", p, runOptions{ev: ev})
		if e != nil || plan.report.Questions != 5 || plan.report.Requests != 2 || plan.report.UnitCount != 2 {
			t.Fatal(e, plan.report)
		}
		r := plan.report
		for _, row := range r.Rows {
			for j, v := range row.Results {
				if v.Rule == tc.rule {
					row.Results[j].Probability = tc.v
				}
			}
		}
		summarize(&r)
		if r.Status != tc.want || r.Rows[0].Support != tc.support || r.Complete == (tc.want == "incomplete") {
			t.Fatal(tc, r)
		}
		redact(&r, false, false)
		if tc.want != "pass" && len(r.Rows) == 0 {
			t.Fatal("missing finding", tc)
		}
		b, _ := json.Marshal(r)
		if bytes.Contains(b, []byte("attempts")) || bytes.Contains(b, []byte("Other setups")) {
			t.Fatal("content leaked")
		}
		if tc.rule == "_coverage" && (!bytes.Contains(b, []byte(`"draft_span":null`)) || r.Rows[0].FactID != "f3" || r.Rows[0].ReferenceLine != 3) {
			t.Fatal(string(b))
		}
	}
}

func TestPermissionAndPinGuards(t *testing.T) {
	isolated(t)
	ev := storeTestFile(t, []byte(jsonString(evidenceTemplate())))
	policy := storeTestFile(t, mustRun(t, nil, "policy", "--provider", "ollama", "--evidence", ev))
	p, err := getPolicy(policy)
	if err != nil {
		t.Fatal(err)
	}
	path := "examples/before.txt"
	base := []string{"gate", "--policy", policy, "--expect-policy", p.fingerprint(), "--local"}
	for _, args := range [][]string{
		{"check", "--allow-cloud", path}, {"check", "--local", "--provider", "google", path},
		{"check", "--dry-run", "--local", path}, {"check", "--provider", "openai", path},
		{"check", "--provider", "jev", "--allow-cloud", "--evidence", ev, path},
		{"check", "--policy", policy, "--dry-run", "--evidence", "examples/before.txt", path},
		{"gate", "--local", path}, {"gate", "--policy", policy, "--local", "--expect-policy", strings.Repeat("0", 64), "--evidence", ev, path},
		append(base, path), append(base, "--bytes", "0:3", path), append(base, "--dry-run", path), append(base, "--reuse", "a.json", path),
	} {
		if _, err := run(args); err == nil {
			t.Fatal(args)
		}
	}
	for _, provider := range []string{"ollama", "google", "openai", "jev"} {
		b := mustRun(t, nil, "check", "--provider", provider, "--dry-run", "--evidence", ev, "--all", path)
		if bytes.Contains(b, []byte(`"probability":`)) || bytes.Contains(b, []byte("configurations")) || !bytes.Contains(b, []byte(`"status":"planned"`)) {
			t.Fatal(string(b))
		}
	}
}
func TestProtectBeforeSending(t *testing.T) {
	orig := "Run `first`.\n\n> Unmodified\n"
	pol := legacyTestPolicy(sample(t))
	pol.ProtectedHash = protectedDigest(orig)
	if _, e := prepare("Write `first`.\n\n> Unmodified\n", pol, runOptions{}); e != nil {
		t.Fatal(e)
	}
	for _, src := range []string{"Write `second`.\n\n> Unmodified\n", "Run `first`.\n", "Run `first`.\n\n> Modified\n"} {
		_, err := prepare(src, pol, runOptions{})
		var diag *failure
		if !errors.As(err, &diag) || diag.Exit != 1 || diag.Code != "protected_changed" {
			t.Fatal(err)
		}
	}
}

func TestModelIdentityAndLiveGate(t *testing.T) {
	pol := legacyTestPolicy(sample(t))
	first := strings.Repeat("a", 64)
	second := strings.Repeat("b", 64)
	for _, tc := range []struct {
		pin, before, after, want string
		post                     int
	}{
		{first, first, first, "pass", 1}, {first, second, second, "model_mismatch", 0}, {"", first, second, "model_drift", 1},
	} {
		pol.ModelDigest = tc.pin
		out, e := prepare("This is a test.", pol, runOptions{gate: true})
		if e != nil {
			t.Fatal(e)
		}
		c := client()
		reads, posts := 0, 0
		c.Transport = transport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/api/tags" && r.Method == "GET" {
				digest := tc.before
				if reads != 0 {
					digest = tc.after
				}
				reads++
				return fakeBody(`{"models":[{"name":"nimble:latest","digest":"` + digest + `"}]}`), nil
			}
			posts++
			return fakeBody(`{"model":"nimble","answers":{"q0_0":{"type":"noul","noul":0.1},"q0_1":{"type":"noul","noul":0.1},"q0_2":{"type":"noul","noul":0.1}},"usage":{"input_tokens":3,"output_tokens":4}}`), nil
		})
		r, e := executePlan(context.Background(), c, "", pol, out)
		if posts != tc.post {
			t.Fatal(posts)
		}
		if tc.want == "pass" {
			if e != nil || !r.Gate || !r.Complete || reads != 2 || r.Status != "pass" || !r.Usage.Known || r.Usage.InputTokens != 3 || r.ModelDigest != first {
				t.Fatal(r, e)
			}
		} else if e == nil || errorJSON(e)["code"] != tc.want {
			t.Fatal(e)
		}
	}
}
func TestContextSensitiveReuse(t *testing.T) {
	pol := legacyTestPolicy(sample(t))
	pol.MaxRequests = 10
	pol.Preset.Checks[0].Context = "self"
	pol.Preset.Checks[1].Context = "previous"
	orig := "Test one. Test two. Test three."
	r, e := planDraft(orig, pol)
	if e != nil || r.Requests != 7 {
		t.Fatal(e, r.Requests)
	}
	r.Mode = "local"
	summarize(&r)
	data, _ := json.Marshal(r)
	cache, e := reuseScores(storeTestFile(t, data), pol, Evidence{})
	if e != nil {
		t.Fatal(e)
	}
	m, e := prepare("Test one. Test four. Test three.", pol, runOptions{reuse: cache})
	if e != nil || m.report.Reused != 3 || m.report.Questions != 6 || m.report.Rows[2].Results[1].Reused || !m.report.Rows[2].Results[0].Reused {
		t.Fatal(e, m.report)
	}
	m, e = prepare(orig, pol, runOptions{reuse: cache})
	if e != nil || m.report.Reused != 9 || len(m.jobs) != 0 {
		t.Fatal(e, m.report)
	}
	if _, e := prepare(orig, pol, runOptions{reuse: cache, gate: true}); e == nil {
		t.Fatal("cache accepted for gate")
	}
	pol.Preset.Checks[0].Threshold = .99
	if _, e := reuseScores(storeTestFile(t, data), pol, Evidence{}); e == nil {
		t.Fatal("policy mismatch")
	}
}
func TestStrictFacts(t *testing.T) {
	for _, data := range []string{`{"version":1,"facts":[]}`, `{"version":1,"facts":[{"id":"a","text":"x","optional":null}]}`, `{"version":1,"facts":[{"id":"a","text":"x","id":"b"}]}`, `{"version":1,"facts":[{"ID":"a","text":"text"}]}`, `{"version":1,"facts":[{"id":"a","text":"x"},{"id":"a","text":"y"}]}`} {
		if _, e := parseEvidence([]byte(data), true); e == nil {
			t.Fatal(data)
		}
	}
}

func TestNumericPins(t *testing.T) {
	reference := "I measured 25 ms, then 3.5 s. Rate 90%."
	p := legacyTestPolicy(sample(t))
	p.NumbersHash = numbersDigest(reference)
	for _, src := range []string{"25 s then 3.5 s. Rate 90%.", "25 ms then 3.5 s.", "3.5 s then 25 ms. Rate 90%.", "25 ms then 3.5 s. Rate 99%."} {
		_, e := prepare(src, p, runOptions{})
		if e == nil || errorJSON(e)["code"] != "numbers_changed" {
			t.Fatal(src, e)
		}
	}
	if _, err := prepare("Times were 25 ms and 3.5 s. Rate 90%.", p, runOptions{}); err != nil {
		t.Fatal(err)
	}
	raw := storeTestFile(t, []byte(reference))
	frozen := mustRun(t, nil, "policy", "--protect-numbers-from", raw, "--protect-from", raw)
	loaded, e := getPolicy(storeTestFile(t, frozen))
	if e != nil || loaded.NumbersHash != p.NumbersHash || loaded.ProtectedHash == "" || bytes.Contains(frozen, []byte("25 ms")) {
		t.Fatal(e)
	}
}
func TestScopePlanning(t *testing.T) {
	p := legacyTestPolicy(examplePreset())
	for _, tc := range []struct {
		unit, focus string
		raw         bool
	}{{"sentence", "", false}, {"document", "", true}, {"clause", "0:2", true}} {
		p.Preset.Unit = tc.unit
		out, e := prepare("Hi there. Good day.", p, runOptions{focus: tc.focus})
		if e != nil || out.report.Plans.RawDocument != tc.raw || out.report.Plans.Destination != endpoint {
			t.Fatal(e, out.report)
		}
	}
}
