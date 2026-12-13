package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func evalArgs(t *testing.T, cmd string, args ...string) evalOptions {
	t.Helper()
	o, e := parseEvalFlags(cmd, args)
	if e != nil {
		t.Fatal(e)
	}
	return o
}

func TestEvalEmbeddedPlan(t *testing.T) {
	p := sample(t)
	for _, tc := range []struct {
		cmd       string
		args      []string
		providers int
	}{
		{"eval", nil, 1},
		{"eval", []string{"--provider", "openai", "--dry-run"}, 1},
		{"benchmark", []string{"-p", "security-report", "--providers", "ollama,openai,google,jev", "--dry-run"}, 4},
	} {
		o := evalArgs(t, tc.cmd, tc.args...)
		out, e := conductEval(context.Background(), tc.cmd, o, p, planDraft, nil)
		if e != nil {
			t.Fatal(e)
		}
		wantRequests := 36 * tc.providers
		if o.selection == "local" {
			wantRequests = 0
		}
		if out.Pairs != 18 || out.Labelled != 36 || len(out.Results) != tc.providers || out.Questions != 180*tc.providers || out.Requests != wantRequests || wantRequests > 0 && out.BodyBytes <= 0 || out.Status != "planned" {
			t.Fatalf("invalid plan: %+v", out)
		}
		b, e := json.Marshal(out)
		if e != nil || strings.Contains(string(b), "metrics") || strings.Contains(string(b), "meets_thresholds") || strings.Contains(string(b), "I tested") {
			t.Fatalf("invalid dry-run payload %s / %v", b, e)
		}
	}
}

func TestEvalPlainExample(t *testing.T) {
	p, e := loadPreset("plain-language")
	if e != nil {
		t.Fatal(e)
	}
	o := evalArgs(t, "eval", "-p", "plain-language", "--cases", "examples/eval-plain.json", "--dry-run")
	out, e := conductEval(context.Background(), "eval", o, p, planDraft, nil)
	if e != nil || out.Pairs != 4 || out.Questions != 24 || out.Requests != 0 {
		t.Fatalf("invalid plain-language plan: %+v / %v", out, e)
	}
}

func TestEvalNoLiveWorkUntilValidated(t *testing.T) {
	p := sample(t)
	for _, tc := range []struct {
		cmd  string
		args string
	}{
		{"eval", "--local --allow-cloud"},
		{"eval", "--allow-cloud"},
		{"eval", "--local --dry-run"},
		{"eval", "--provider google --allow-cloud --dry-run"},
		{"eval", "--provider google"},
		{"eval", "--provider jev --local"},
		{"eval", "--provider ollama --allow-cloud"},
		{"eval", "--provider ollama --model made-up --local"},
		{"eval", "--offline --profile builtin --provider google"},
		{"eval", "--offline --profile builtin --model builtin"},
		{"eval", "--repeat 0"},
		{"eval", "--max-questions -1"},
		{"eval", "--max-requests 50000"},
		{"eval", "--min-pair NaN"},
		{"eval", "--min-f1 1.1"},
		{"benchmark", "--providers ollama,google"},
		{"benchmark", "--providers ollama,ollama:nimble --local"},
		{"benchmark", "--providers openai,a --allow-cloud"},
	} {
		o, e := parseEvalFlags(tc.cmd, strings.Fields(tc.args))
		if e == nil {
			_, e = o.policies(p)
		}
		if e == nil {
			t.Errorf("accepted invalid options %s", tc.args)
		}
	}
	for _, args := range []string{"--providers ollama,google --max-requests 71", "--providers ollama,google --max-questions 359", "--providers openai --repeat 2 --max-questions 359"} {
		o := evalArgs(t, "benchmark", append(strings.Fields(args), "--allow-cloud")...)
		_, err := conductEval(context.Background(), "benchmark", o, p, planDraft, nil)
		var f *failure
		if !errors.As(err, &f) || f.Code != "budget_exceeded" {
			t.Errorf("missing aggregate budget guard, %v", err)
		}
	}
}

func evalCaseFile(t *testing.T, s string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "pairs.json")
	if e := os.WriteFile(path, []byte(s), 0600); e != nil {
		t.Fatal(e)
	}
	return path
}

const evalPairExample = `[{"id":"scope-1","lang":"en","rule":"scope","flag":["I tested Linux.","All systems work."],"allow":["I tested Linux.","Windows is untested."]}]`

func TestEvalRejectsInvalidPairs(t *testing.T) {
	p := sample(t)
	for _, bad := range []string{
		"[]", "null", evalPairExample + "{}", strings.Replace(evalPairExample, `"id":`, `"ID":"shadow","id":`, 1),
		strings.Replace(evalPairExample, `"rule":`, `"unknown":`, 1),
		strings.Replace(evalPairExample, `"rule":`, `"Rule":`, 1),
		strings.Replace(evalPairExample, `"scope"`, `"foo"`, 1),
		strings.Replace(evalPairExample, `"en"`, `"!"`, 1),
		strings.Replace(evalPairExample, "All systems work.", "Windows is untested.", 1),
		strings.Replace(evalPairExample, "All systems work.", "Two targets. Wrong boundaries.", 1),
		strings.Replace(evalPairExample, "All systems work.", "", 1),
		evalPairExample[:len(evalPairExample)-1] + "," + evalPairExample[1:],
	} {
		o := evalArgs(t, "eval", "--local", "--cases", evalCaseFile(t, bad))
		if _, e := conductEval(context.Background(), "eval", o, p, planDraft, nil); e == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	p.Checks[0].Unit = "paragraph"
	o := evalArgs(t, "eval", "--provider", "ollama", "--dry-run", evalCaseFile(t, evalPairExample))
	if _, e := conductEval(context.Background(), "eval", o, p, planDraft, nil); e != nil {
		t.Fatal(e)
	}
	p.Checks[0].Context = "evidence"
	if _, e := conductEval(context.Background(), "eval", o, p, planDraft, nil); e == nil {
		t.Error("accepted missing evidence")
	}
}

// Exercise the production planner and report summarizer. This stub replaces
// the model boundary only. It never initializes an HTTP client or reads keys.
func evalMockRun(predict func(int) float64) evalRunFn {
	i := 0
	return func(_ context.Context, src string, pol Policy) (Report, error) {
		r, e := planDraft(src, pol)
		if e != nil {
			return r, e
		}
		r.Mode = "local"
		if isCloud(pol) {
			r.Mode = "cloud"
		}
		scored := predict(i)
		i++
		for _, row := range r.Rows {
			for j := range row.Results {
				row.Results[j].Probability = 1
				if row.End == len(src) && row.Results[j].Rule == "scope" {
					row.Results[j].Probability = scored
				}
			}
		}
		r.Usage = DecisionUsage{InputTokens: 12, OutputTokens: 4, Known: pol.Provider == "ollama", Model: pol.Model}
		summarize(&r)
		return r, nil
	}
}

func TestEvalMeasuresAtThresholdAndGroups(t *testing.T) {
	p := sample(t)
	o := evalArgs(t, "benchmark", "--providers", "ollama,google", "--allow-cloud", "--cases", evalCaseFile(t, evalPairExample), "--repeat", "2", "--all", "--min-f1", "0.8", "--min-pair", "1")
	predictions := []float64{0.8, 0.79, 0.9, 0.1, 0.8, 0.1, 0.2, 0.9}
	out, e := conductEval(context.Background(), "benchmark", o, p, planDraft, evalMockRun(func(i int) float64 { return predictions[i] }))
	if e != nil {
		t.Fatal(e)
	}
	good, bad := out.Results[0], out.Results[1]
	if out.Status != "below_threshold" || !*good.Passed || *bad.Passed || good.Metrics.Overall.PairAccuracy != 1 || good.Metrics.Overall.F1 != 1 {
		t.Fatalf("bad gate %+v", out)
	}
	if !good.Tokens.Known || *good.Tokens.InputTokens != 48 || *good.Tokens.OutputTokens != 16 || bad.Tokens.Known || bad.Tokens.InputTokens != nil || bad.Tokens.OutputTokens != nil {
		t.Error("wrong usage")
	}
	for _, b := range []*evalCounts{&bad.Metrics.Overall, bad.Metrics.ByRule["scope"], bad.Metrics.ByLang["en"], bad.Metrics.ByRuleLang["scope"]["en"]} {
		if b == nil || b.Pairs != 2 || b.CorrectPairs != 1 || b.PairAccuracy != 0.5 || b.TP != 1 || b.FP != 1 || b.TN != 1 || b.FN != 1 || *b.Precision != 0.5 || b.Recall != 0.5 || b.F1 != 0.5 || b.Flips != 2 || b.FlipTrials != 2 || *b.FlipRate != 1 {
			t.Errorf("wrong metrics %+v", b)
		}
	}
	if len(bad.Targets) != 4 || bad.Targets[2].Repeat != 2 || !bad.Targets[2].Expected || bad.Targets[2].Flagged || bad.Targets[2].Threshold != 0.8 {
		t.Error("wrong target detail")
	} else if target := bad.Targets[2]; target.UnitID == "" || target.Start != len("I tested Linux.\n") || target.End != len("I tested Linux.\nAll systems work.") {
		t.Error("wrong target location")
	}
	b, e := json.Marshal(out)
	if e != nil || strings.Contains(string(b), "I tested") || strings.Contains(string(b), "All systems") {
		t.Error("output contains source text")
	}
}

func TestEvalEmbeddedGroupsStayIndependent(t *testing.T) {
	// Only scope gets the controls right. Every other rule always flags.
	mock := evalMockRun(func(i int) float64 { return float64(1 - i%2) })
	out, err := conductEval(context.Background(), "eval", evalArgs(t, "eval", "--local"), sample(t), planDraft, mock)
	if err != nil {
		t.Fatal(err)
	}
	m := out.Results[0].Metrics
	if m.Overall.Pairs != 18 || m.Overall.TP != 18 || m.Overall.FP != 12 || m.Overall.F1 != 0.75 || m.Overall.CorrectPairs != 6 {
		t.Errorf("incorrect micro totals %+v", m.Overall)
	}
	for _, lang := range []string{"en", "ja"} {
		if m.ByLang[lang].Pairs != 9 || m.ByLang[lang].CorrectPairs != 3 {
			t.Errorf("incorrect %s totals", lang)
		}
		for _, rule := range []string{"scope", "filler", "repeat"} {
			b := m.ByRuleLang[rule][lang]
			if m.ByRule[rule].Pairs != 6 || b.Pairs != 3 || (b.CorrectPairs == 3) != (rule == "scope") {
				t.Errorf("incorrect %s/%s totals", rule, lang)
			}
		}
	}
}

func TestEvalUnknownPrecisionAndIncomplete(t *testing.T) {
	p := sample(t)
	o := evalArgs(t, "eval", "--local", "--cases", evalCaseFile(t, evalPairExample), "--min-f1", "0.1")
	mock := evalMockRun(func(int) float64 { return 0 })
	out, e := conductEval(context.Background(), "eval", o, p, planDraft, mock)
	if e != nil {
		t.Fatal(e)
	}
	v := out.Results[0]
	if v.Metrics.Overall.Precision != nil || v.Metrics.Overall.F1 != 0 || v.Metrics.Overall.FlipRate != nil || v.Targets != nil || *v.Passed {
		t.Error("incorrect handling of absent positives")
	}
	for _, mutate := range []func(*Report){
		func(r *Report) { r.Complete = false },
		func(r *Report) { r.Rows = nil },
		func(r *Report) { r.Questions++ },
		func(r *Report) { r.Usage.InputTokens = -1 },
		func(r *Report) { r.Rows[len(r.Rows)-1].Results[0].Probability = 2 },
	} {
		run := func(ctx context.Context, src string, pol Policy) (Report, error) {
			r, e := mock(ctx, src, pol)
			mutate(&r)
			return r, e
		}
		if _, e := conductEval(context.Background(), "eval", o, p, planDraft, run); e == nil {
			t.Error("accepted incomplete evaluation")
		}
	}
}

func TestEvalLatency(t *testing.T) {
	v := evalLatency([]time.Duration{time.Millisecond * 3, time.Millisecond * 9, time.Millisecond, time.Millisecond * 4})
	if v.Median != 3.5 || v.Total != 17 || v.P95 != 9 {
		t.Errorf("wrong latency: %+v", v)
	}
}
