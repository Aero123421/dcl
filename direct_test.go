package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"
)

func directPolicy(t *testing.T) Policy {
	t.Helper()
	pr, e := loadPreset("security-report")
	if e != nil {
		t.Fatal(e)
	}
	p := defaultPolicy(pr)
	if e = bindLocal(&p); e != nil {
		t.Fatal(e)
	}
	return p
}
func requireDirectCode(t *testing.T, e error, want string) {
	t.Helper()
	var f *failure
	if !errors.As(e, &f) || f.Code != want {
		t.Fatalf("wanted %s, received %v", want, e)
	}
}

func TestDraftStream(t *testing.T) {
	p := directPolicy(t)
	var b bytes.Buffer
	in := "{\"id\":\"A\",\"text\":\"I tested one setup. This works in every environment.\"}\n{\"id\":\"B\",\"text\":\"試した構成は一つです。\"}"
	if e := sessionLoop(t.Context(), p, strings.NewReader(in), &b, true, false); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(b.String(), "every environment") || strings.Contains(b.String(), "試した") || bytes.Count(b.Bytes(), []byte("\n")) != 2 {
		t.Fatal("unexpected text or line count")
	}
	d := json.NewDecoder(&b)
	for i, id := range []string{"A", "B"} {
		var res struct {
			ID     string
			Exit   int
			Report Report
		}
		if e := d.Decode(&res); e != nil || res.Exit != 1-i || res.ID != id || !res.Report.Complete || res.Report.Gate || res.Report.Requests != 0 || res.Report.ScoreKind != "heuristic" {
			t.Fatalf("%s: %+v %v", id, res, e)
		}
		if i == 0 {
			m := res.Report.Rows[1].Results[0].Match
			if m == nil || m.Start != 34 || m.End != 51 || m.Text != "" {
				t.Fatalf("match %+v", m)
			}
		}
	}
}
func TestDraftStreamInvalid(t *testing.T) {
	p := directPolicy(t)
	for i, in := range []string{`{"id":"a","ID":"b","text":"test"}`, `{"id":"x","text":"ok","extra":true}`, `{"id":"a","text":"secret\u0000"}`, "\n", `{"id":"a","text":null}`, `{"id":"a","text":"` + strings.Repeat("z", draftLimit+1) + `"}`, `{"id":"x y","text":"abc"}`, strings.Repeat("a", 256<<10), "{\"text\":\"\xff\",\"id\":\"a\"}", `{"id":"x","text":"secret"}{}`} {
		var out bytes.Buffer
		e := sessionLoop(t.Context(), p, strings.NewReader(in), &out, false, true)
		requireDirectCode(t, e, "session_input")
		if out.Len() != 0 || strings.Contains(e.Error(), "secret") {
			t.Fatalf("unexpected stream disclosure in case %d", i)
		}
	}
}
func TestDraftCancelAndDirectIdentity(t *testing.T) {
	p := directPolicy(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Millisecond)
	defer cancel()
	r, w := io.Pipe()
	defer r.Close()
	defer w.Close()
	requireDirectCode(t, sessionLoop(ctx, p, r, io.Discard, false, false), "cancelled")
	plan, e := prepare("One sentence.", p, runOptions{})
	if e != nil {
		t.Fatal(e)
	}
	_, e = executeLocal(ctx, p, plan)
	requireDirectCode(t, e, "model_timeout")
	p.ModelDigest = strings.Repeat("0", 64)
	requireDirectCode(t, bindLocal(&p), "model_mismatch")
}
func TestDirectNoCloudEnv(t *testing.T) {
	for _, k := range []string{"DCL_OPENAI_API_KEY", "DCL_GOOGLE_API_KEY", "DCL_JEV_API_KEY", "HF_TOKEN", "HTTPS_PROXY", "PYTHONPATH", "LD_PRELOAD", "DYLD_INSERT_LIBRARIES"} {
		t.Setenv(k, "not-for-child")
	}
	if strings.Contains(strings.Join(runtimeEnv(), "\n"), "not-for-child") {
		t.Fatal("parent secret or path reached child")
	}
}
func TestDirectModeConflicts(t *testing.T) {
	for i, flags := range [][]string{{"--offline", "--allow-cloud"}, {"--offline", "--local"}, {"--offline", "--provider", "google"}, {"--offline", "--provider", "ollama"}, {"--offline", "--profile", "builtin", "--model", "builtin"}, {"--offline", "--evidence", "examples/evidence.json"}, {"--offline", "-p", "examples/report-review.json"}} {
		if n, err := auditCommand("check", append(flags, "examples/before.txt")); err == nil || n != 2 {
			t.Errorf("accepted conflicting options %d: %v", i, err)
		}
	}
}
func TestBuiltinReuseRecoversSpans(t *testing.T) {
	p := directPolicy(t)
	src := "I tested one setup. This works in every environment."
	rep, e := runDraft(t.Context(), src, p)
	if e != nil {
		t.Fatal(e)
	}
	saved := map[string]float64{}
	for _, row := range rep.Rows {
		for _, v := range row.Results {
			saved[v.CacheKey] = v.Probability
		}
	}
	check := func(s string, want int) (Report, error) {
		plan, e := prepare(s, p, runOptions{reuse: saved})
		if e != nil {
			t.Fatal(e)
		}
		if plan.report.Reused != want {
			t.Fatalf("wrong reuse %d, expected %d", plan.report.Reused, want)
		}
		return executeLocal(t.Context(), p, plan)
	}
	a, e := check(src, len(saved))
	if e != nil {
		t.Fatal(e)
	}
	v := a.Rows[1].Results[0]
	if !v.Reused || v.Match == nil || v.Match.Text != "every environment" {
		t.Fatal("lost position")
	}
	if _, e = check(src+"\n", 0); e != nil {
		t.Fatal(e)
	}
	saved[v.CacheKey] = 0
	_, e = check(src, len(saved))
	requireDirectCode(t, e, "reuse_mismatch")
}
func TestSendBudgetByProvider(t *testing.T) {
	p := directPolicy(t)
	for k, n := range map[string]int{"openai": 1, "google": 1, "jev": 1, "ollama": 3} {
		t.Run(k, func(t *testing.T) {
			p.Provider = k
			p.Model = defaultModel(k)
			p.ModelDigest = ""
			var draft strings.Builder
			for i := 0; i < 40; i++ {
				fmt.Fprintf(&draft, "Sample %d works.\n", i)
			}
			plan, e := prepare(draft.String(), p, runOptions{})
			if e != nil || plan.report.Questions != 120 || plan.report.Requests != n {
				t.Fatalf("plan %d questions / %d requests: %v", plan.report.Questions, plan.report.Requests, e)
			}
		})
	}
}
