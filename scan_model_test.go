package main

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"testing"
)

func TestScanModesAndLimits(t *testing.T) {
	for _, flags := range []string{
		"--provider jev", "--provider google --offline", "--provider ollama --allow-cloud",
		"--local --offline", "--format auto", "--prompt hello", "--threshold NaN",
		"--model laya --refine 0.95", "--model laya --context -1",
		"--model laya --window 32 --step 33", "--model laya --min-window 300",
		"--model laya --max-questions 65537", "--local --max-requests 4097",
	} {
		if _, err := parseScan(append(strings.Fields(flags), "-")); err == nil {
			t.Errorf("accepted %s", flags)
		}
	}
	isolated(t)
	for _, provider := range []string{"local", "openai", "google", "jev", "ollama"} {
		args := []string{"scan", "--json", "--dry-run", "--provider", provider, "--window", "32", "--step", "16"}
		if provider == "local" {
			args = append(args, "--model", "laya")
		}
		src := "a" + strings.Repeat("\n", 1000) + "b"
		b := mustRun(t, []byte(src), append(args, "-")...)
		var report scanReport
		if err := json.Unmarshal(b, &report); err != nil || report.Status != "planned" || report.Plan == nil || report.Plan.Initial != 2 || report.Requests != 0 || report.Questions != 0 || report.Complete || (report.Plan.InitialBytes == 0) != (provider == "local") {
			t.Errorf("%s: %s, %v", provider, b, err)
		}
	}
}

func TestScanBodyAndNarrowing(t *testing.T) {
	o, err := parseScan([]string{"--local", "--max-requests", "120", "--window", "64", "--min-window", "8", "--context", "7", "--prompt", "対象に強調があるか", "--text", "-"})
	if err != nil {
		t.Fatal(err)
	}
	src := "見出し" + strings.Repeat("界", 31) + "強調🌱" + strings.Repeat("あ", 30) + "末尾"
	region := segRange{len("見出し"), len(src) - len("末尾")}
	root := scanTarget{region, region}
	idx := newScanIndex(src)
	r := scanReport{}
	var targets []string
	judge := func(b []byte) (float64, error) {
		var q request
		var state struct{ Target, Before, After string }
		if json.Unmarshal(b, &q) != nil || json.Unmarshal([]byte(q.State), &state) != nil || !strings.HasSuffix(q.Questions["slop"].Instructions, o.prompt) || strings.Contains(q.State, "見出し") || strings.Contains(q.State, "末尾") {
			t.Fatal(string(b))
		}
		targets = append(targets, state.Target)
		if !strings.Contains(state.Target, "強調🌱") {
			return 0, nil
		}
		if len([]rune(state.Target)) > 8 {
			return .67, nil
		}
		return .95, nil
	}
	if err := scanRounds(src, idx, []scanTarget{root}, o, &r, judge); err != nil {
		t.Fatal(err)
	}
	if r.Questions <= 1 || r.Requests != len(targets) || len(r.Findings) != 1 {
		t.Fatal(r)
	}
	m := r.Findings[0]
	if m.Score != .95 || m.LastChar-m.StartChar+1 != 8 || m.Text != src[m.Start:m.End] || !strings.Contains(m.Text, "強調🌱") || !slices.Contains(targets, m.Text) {
		t.Fatal(m)
	}
	checkSchemaFields(t, scanSchema()["properties"].(shape)["findings"].(shape)["items"].(shape), m)
}

func TestScanRefinementBudgetAndParent(t *testing.T) {
	o, _ := parseScan([]string{"--local", "--max-requests", "3", "-"})
	src := strings.Repeat("a", 32)
	rg := segRange{0, len(src)}
	roots := []scanTarget{{rg, rg}}
	for _, cap := range []int{3, 4} {
		o.maxR = cap
		r := scanReport{}
		calls := 0
		err := scanRounds(src, newScanIndex(src), roots, o, &r, func(b []byte) (float64, error) {
			calls++
			if calls == 1 {
				return .88, nil
			}
			return .1, nil
		})
		if err != nil || calls != r.Requests || len(r.Findings) != 1 || r.Findings[0].Score != .88 || r.Findings[0].End != len(src) {
			t.Fatal(err, r)
		}
		if cap == 3 && (calls != 1 || r.Reason != "refinement_budget") || cap == 4 && (calls != 4 || r.Reason != "") {
			t.Fatal(cap, r)
		}
	}
	if err := scanRounds(src, newScanIndex(src), roots, o, &scanReport{}, func([]byte) (float64, error) { return math.NaN(), nil }); err == nil {
		t.Fatal("NaN")
	}
}

func TestScanSeparateNearbyHits(t *testing.T) {
	o, _ := parseScan([]string{"--local", "--window", "16", "--step", "15", "--min-window", "16", "-"})
	src := "A" + strings.Repeat("x", 29) + "B"
	r := scanReport{}
	region := segRange{0, len(src)}
	err := scanRounds(src, newScanIndex(src), []scanTarget{{segRange{0, 16}, region}, {segRange{15, 31}, region}}, o, &r, func([]byte) (float64, error) { return .9, nil })
	if err != nil || len(r.Findings) != 2 {
		t.Fatal(err, r)
	}
}
