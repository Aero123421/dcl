package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestEvalExecutionPermissions(t *testing.T) {
	p := sample(t)
	for _, tc := range []struct {
		cmd, flags, want string
		dry              bool
	}{
		{"eval", "", "local:builtin", true},
		{"eval", "--dry-run --offline", "local:builtin", true},
		{"eval", "--local", "local:builtin", false},
		{"eval", "--offline", "local:builtin", false},
		{"eval", "--offline --profile builtin", "local:builtin", false},
		{"benchmark", "--providers local --offline", "local:builtin", false},
		{"eval", "--provider ollama --local", "ollama:nimble", false},
		{"eval", "--model nimble --local", "ollama:nimble", false},
		{"eval", "--provider local --model builtin --local", "local:builtin", false},
	} {
		o := evalArgs(t, tc.cmd, strings.Fields(tc.flags)...)
		pols, err := o.policies(p)
		if err != nil || len(pols) != 1 || pols[0].Provider+":"+pols[0].Model != tc.want || o.dry != tc.dry {
			t.Fatalf("%s %s selected %v / %v", tc.cmd, tc.flags, pols, err)
		}
	}
	for _, args := range []string{
		"--providers local,google --offline", "--providers ollama --offline",
		"--providers local,ollama --offline --dry-run", "--providers local,openai --local",
		"--providers local --allow-cloud", "--providers local: --offline", "--providers local,local:builtin --offline",
		"--providers google --offline --allow-cloud", "--providers jev --offline --local",
	} {
		o, e := parseEvalFlags("benchmark", strings.Fields(args))
		if e == nil {
			_, e = o.policies(p)
		}
		if e == nil {
			t.Fatalf("unexpected execution mode allowed: %s", args)
		}
	}
}

func TestEvalOfflineBuiltinStable(t *testing.T) {
	o := evalArgs(t, "eval", "--offline", "--repeat", "2", "--all")
	out, e := conductEval(t.Context(), "eval", o, sample(t), planDraft, runDraft)
	if e != nil {
		t.Fatal(e)
	}
	if out.Status != "completed" || out.Requests != 0 || out.Questions != 360 || out.Pairs != 18 || len(out.Results) != 1 {
		t.Fatalf("invalid local eval result %#v", out)
	}
	res := out.Results[0]
	if res.Provider != "local" || res.ScoreKind != "heuristic" || !validDigest(res.ModelDigest) || len(res.Targets) != 72 || res.Metrics == nil {
		t.Fatalf("missing eval provenance or targets: %v", res)
	}
	overall := res.Metrics.Overall
	if overall.Pairs != 36 || overall.FlipTrials != 36 || overall.Flips != 0 || overall.FlipRate == nil || *overall.FlipRate != 0 {
		t.Fatalf("unstable local metrics %#v", overall)
	}
	// Compare against every target, even if the score stayed on the same side of its threshold.
	for i, v := range res.Targets[:36] {
		w := res.Targets[i+36]
		if v.ID != w.ID || v.UnitID != w.UnitID || v.Probability != w.Probability || v.Expected != w.Expected || v.Flagged != w.Flagged {
			t.Fatal("inconsistent repeated scores")
		}
	}
	data, err := json.Marshal(out)
	if err != nil || strings.Contains(string(data), "I tested") || strings.Contains(string(data), "\"text\"") {
		t.Fatal("unexpected eval output")
	}
}

func TestEvalLocalBudgetBeforeInference(t *testing.T) {
	o := evalArgs(t, "benchmark", "--providers", "local,openai", "--allow-cloud", "--max-questions", "359")
	run := func(context.Context, string, Policy) (Report, error) {
		t.Fatal("inference before preflight")
		return Report{}, nil
	}
	out, err := conductEval(t.Context(), "benchmark", o, sample(t), planDraft, run)
	var f *failure
	if !errors.As(err, &f) || f.Code != "budget_exceeded" || out.Questions != 360 || out.Requests != 36 || out.Results[0].ScoreKind != "heuristic" || out.Results[1].ScoreKind != "p_yes" {
		t.Fatalf("wrong mixed plan %v %v", out, err)
	}
}

func TestEvalNoPartialResults(t *testing.T) {
	o := evalArgs(t, "benchmark", "--providers", "local,google", "--allow-cloud", "--cases", evalCaseFile(t, evalPairExample))
	for _, change := range []func(*Report){
		func(r *Report) { r.SourceHash = "" },
		func(r *Report) { r.Status = "planned" },
		func(r *Report) { r.ScoreKind = "heuristic" },
		func(r *Report) { r.Plans = nil },
		func(r *Report) { r.Mode = "local" },
		func(r *Report) { r.ModelDigest = "wrong" },
		func(r *Report) { r.Reused = 1 },
		func(r *Report) { r.Rows[1].Results[0].Threshold = 0 },
	} {
		mock := evalMockRun(func(int) float64 { return 0.5 })
		n := 0
		run := func(ctx context.Context, src string, p Policy) (Report, error) {
			r, e := mock(ctx, src, p)
			n++
			if n == 4 {
				change(&r)
			}
			return r, e
		}
		out, e := conductEval(t.Context(), "benchmark", o, sample(t), planDraft, run)
		if e == nil || len(out.Results) != 0 || n != 4 {
			t.Fatalf("partial or invalid benchmark %v/%v (%d calls)", out, e, n)
		}
	}
}

func TestEvalCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	o := evalArgs(t, "eval", "--offline")
	out, err := conductEval(ctx, "eval", o, sample(t), planDraft, nil)
	if !errors.Is(err, context.Canceled) || len(out.Results) != 0 {
		t.Fatalf("cancelled eval: %v / %v", out, err)
	}
}
