package main

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type diffDoc = map[string]any

func testAuditDoc(source string, rows ...diffDoc) diffDoc {
	if rows == nil {
		rows = []diffDoc{}
	}
	return diffDoc{
		"schema_version": 2, "status": "revise", "mode": "local", "complete": true,
		"provider": "ollama", "model": "nimble", "model_digest": hash([]byte("version1")),
		"policy_sha256": hash([]byte("same")), "source_sha256": hash([]byte(source)),
		"questions": 4, "requests": 1, "duration_ms": 80, "unit": "sentence", "units": rows,
		"usage": diffDoc{"input_tokens": 500, "output_tokens": 10, "known": true},
	}
}
func testAuditRow(id, anchor string, start int, hit bool) diffDoc {
	return diffDoc{"unit": "sentence", "id": id, "anchor": hash([]byte(anchor)), "text": "private draft",
		"start_byte": start, "end_byte": start + 8, "line": start + 1,
		"results": []diffDoc{{"rule": "scope", "flag": hit, "probability": map[bool]float64{true: 0.9, false: 0.3}[hit], "action": "block"}}}
}
func testAuditFile(t *testing.T, r diffDoc) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "audit.json")
	b, e := json.Marshal(r)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, b, 0600); e != nil {
		t.Fatal(e)
	}
	return path
}
func TestDiffStableTargets(t *testing.T) {
	before := testAuditFile(t, testAuditDoc("v1", testAuditRow("S1", "first", 0, true), testAuditRow("S2", "second", 9, true), testAuditRow("S3", "third", 18, true)))
	after := testAuditFile(t, testAuditDoc("v2", testAuditRow("S1", "new", 0, true), testAuditRow("S2", "first", 10, true), testAuditRow("S3", "third", 19, false)))
	got, e := diffReports([]string{before, after}, 2)
	if e != nil || len(got.Changes) != 4 || got.Next != "revise" {
		t.Fatal(got, e)
	}
	for _, key := range []string{"moved", "appeared", "not_observed", "cleared"} {
		if got.Counts[key] != 1 {
			t.Fatal(got)
		}
	}
	b, e := json.Marshal(got)
	if e != nil || strings.Contains(string(b), "private draft") || !strings.Contains(string(b), `"start_byte":0`) {
		t.Fatal(string(b), e)
	}
	// Compact reports cannot establish resolution of a disappeared target.
	compact := testAuditDoc("v3")
	compact["status"] = "pass"
	got, e = diffReports([]string{before, testAuditFile(t, compact)}, 2)
	if e != nil || got.Next != "gate" || got.Counts["not_observed"] != 3 || got.Counts["cleared"] != 0 {
		t.Fatal(got, e)
	}
}
func TestDiffStops(t *testing.T) {
	first := testAuditFile(t, testAuditDoc("v1", testAuditRow("S1", "same", 0, true)))
	second := testAuditFile(t, testAuditDoc("v2", testAuditRow("S2", "same", 2, true)))
	third := testAuditFile(t, testAuditDoc("v3", testAuditRow("S2", "new", 5, true)))
	fact := testAuditRow("F1", "one", 0, true)
	fact["unit"] = "fact"
	fact["fact_id"] = "scope"
	fact["results"] = []diffDoc{{"rule": "_coverage", "flag": true, "probability": 0.99, "action": "block"}}
	missing := testAuditFile(t, testAuditDoc("v4", fact))
	for _, tc := range []struct {
		paths  []string
		reason string
	}{
		{[]string{first, first}, "unchanged_draft"},
		{[]string{first, second, first}, "repeated_draft"},
		{[]string{first, second}, "repeated_blockers"},
		{[]string{first, second, third}, "revision_limit"},
		{[]string{first, missing}, "new_evidence_block"},
	} {
		got, e := diffReports(tc.paths, 2)
		if e != nil || got.Next != "stop" || got.Reason != tc.reason {
			t.Fatal(tc.reason, got, e)
		}
	}
}
func TestDiffDisallowsMismatches(t *testing.T) {
	a := testAuditFile(t, testAuditDoc("a"))
	for k, v := range map[string]any{
		"mode": "cloud", "provider": "changed", "model": "other", "model_digest": hash([]byte("version2")),
		"complete": false, "unit": "range", "status": "incomplete", "source_sha256": "bad",
		"policy_sha256": hash([]byte("other")), "evidence_sha256": hash([]byte("new evidence")),
	} {
		b := testAuditDoc("b")
		b[k] = v
		if _, e := diffReports([]string{a, testAuditFile(t, b)}, 2); e == nil {
			t.Fatal(k, "accepted")
		}
	}
	if _, e := diffReports([]string{"-", "-"}, 2); e == nil {
		t.Fatal("stdin repeated")
	}
	first, third := testAuditDoc("first"), testAuditDoc("third")
	first["usage"] = diffDoc{"model": "one"}
	third["usage"] = diffDoc{"model": "another"}
	if _, e := diffReports([]string{testAuditFile(t, first), a, testAuditFile(t, third)}, 2); e == nil {
		t.Fatal("provider revision changed across an unreported run")
	}
}
func TestDiffRepeatedText(t *testing.T) {
	a := testAuditFile(t, testAuditDoc("v1", testAuditRow("S1", "a", 0, true), testAuditRow("S2", "a", 9, true)))
	b := testAuditFile(t, testAuditDoc("v2", testAuditRow("S3", "a", 18, true)))
	got, e := diffReports([]string{a, b}, 2)
	if e != nil || got.Counts["ambiguous"] != 3 || len(got.Changes) != 3 {
		t.Fatal(got, e)
	}
}
func TestDiffFactReference(t *testing.T) {
	before := testAuditDoc("v1")
	before["status"] = "pass"
	fact := diffDoc{
		"unit": "fact", "id": "F_order", "fact_id": "order", "reference_line": 7, "draft_span": nil,
		"results": []diffDoc{{"rule": "_coverage", "flag": true, "probability": 0.87, "action": "block"}},
	}
	after := testAuditDoc("v2", fact)
	before["evidence_sha256"], after["evidence_sha256"] = hash([]byte("facts")), hash([]byte("facts"))
	got, e := diffReports([]string{testAuditFile(t, before), testAuditFile(t, after)}, 2)
	if e != nil || got.Reason != "new_evidence_block" || len(got.Changes) != 1 {
		t.Fatal(got, e)
	}
	hit := got.Changes[0].After
	if hit == nil || hit.ID != "F_order" || hit.FactID != "order" || hit.ReferenceLine != 7 || hit.Line != 0 || hit.Start != nil || hit.End != nil {
		t.Fatal(hit)
	}
}

func TestDiffInputValidation(t *testing.T) {
	for _, args := range [][]string{{}, {"one"}, {"--max-revisions", "0", "one", "two"}, {"--json=false", "one", "two"}} {
		if code, err := diffCmd(args); code != 2 || err == nil {
			t.Fatal(args, code, err)
		}
	}
	row := testAuditRow("S1", "example", 0, true)
	path := testAuditFile(t, testAuditDoc("a", row))
	for name, value := range map[string]any{"id": "bad\n", "start_byte": -1, "anchor": "not a digest", "unit": "range"} {
		bad := testAuditRow("S1", "example", 0, true)
		bad[name] = value
		if _, err := diffReports([]string{path, testAuditFile(t, testAuditDoc("b", bad))}, 2); err == nil {
			t.Fatal(name, "accepted")
		}
	}
	if _, err := summarizeUsage([]string{path, "-", "-"}, nil); err == nil {
		t.Fatal("accepted multiple stdin inputs")
	}
}
func TestUsagePlanningAndPricing(t *testing.T) {
	path := testAuditFile(t, testAuditDoc("first"))
	demo := testAuditDoc("demo")
	demo["mode"] = "demo"
	plan := testAuditDoc("plan")
	plan["mode"] = "dry-run"
	plan["status"] = "planned"
	price := &usageRate{input: 1, output: 2}
	got, e := summarizeUsage([]string{path, path, testAuditFile(t, demo), testAuditFile(t, plan)}, price)
	if e != nil || got.Runs != 2 || got.KnownInput != 1000 || got.KnownOutput != 20 || got.EstimatedUSD == nil || math.Abs(*got.EstimatedUSD-0.00104) > 1e-14 {
		t.Fatal(got, e)
	}
	if got.Plans != 1 || got.PlannedQuestions != 4 || got.PlannedRequests != 1 || got.Demos != 1 || len(got.Groups) != 1 || got.Groups[0].Requests != 2 || got.Groups[0].DurationMS != 160 {
		t.Fatal(got)
	}
	missing := testAuditDoc("second")
	delete(missing, "usage")
	got, e = summarizeUsage([]string{path, testAuditFile(t, missing)}, price)
	if e != nil || got.Unknown != 1 || got.EstimatedUSD != nil || got.KnownInput != 500 {
		t.Fatal(got, e)
	}
	missing["questions"], missing["requests"], missing["reused"] = 0, 0, 4
	got, e = summarizeUsage([]string{path, testAuditFile(t, missing)}, price)
	if e != nil || got.Unknown != 0 || got.Reused != 4 || got.Groups[0].Reused != 4 || got.EstimatedUSD == nil || math.Abs(*got.EstimatedUSD-0.00052) > 1e-14 {
		t.Fatal(got, e)
	}
}
func TestUsageInvalidData(t *testing.T) {
	path := testAuditFile(t, testAuditDoc("first"))
	second := testAuditDoc("second")
	second["model"] = "clef"
	inputs := []string{path, testAuditFile(t, second)}
	got, e := summarizeUsage(inputs, nil)
	if e != nil || len(got.Groups) != 2 || got.Groups[0].Model != "clef" || got.EstimatedUSD != nil {
		t.Fatal(got, e)
	}
	if _, e := summarizeUsage(inputs, &usageRate{1, 2}); e == nil {
		t.Fatal("mixed prices")
	}
	for _, x := range []float64{-1, math.NaN(), math.Inf(1)} {
		if _, e := summarizeUsage([]string{path}, &usageRate{x, 2}); e == nil {
			t.Fatal("invalid rates")
		}
	}
	overflow := testAuditDoc("overflow")
	overflow["duration_ms"] = int64(math.MaxInt64)
	if _, e := summarizeUsage([]string{path, testAuditFile(t, overflow)}, nil); e == nil {
		t.Fatal("overflow")
	}
	if _, e := usageCmd([]string{"--input-per-million", "1", path}); e == nil {
		t.Fatal("partial price")
	}
	invalid := testAuditDoc("invalid")
	invalid["usage"] = diffDoc{"known": true, "input_tokens": 100}
	if _, e := summarizeUsage([]string{testAuditFile(t, invalid)}, nil); e == nil {
		t.Fatal("missing count")
	}
}
