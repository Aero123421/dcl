package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLongDraftAndBudget(t *testing.T) {
	var src strings.Builder
	for i := 1; i <= 1500; i++ {
		fmt.Fprintf(&src, "- 第%d項の処理を確認しました。\r\n", i)
	}
	input := []byte(src.String())
	var report Report
	out := mustRun(t, input, "check", "--offline", "--all", "--text", "-")
	if err := json.Unmarshal(out, &report); err != nil || report.UnitCount != 1500 || report.Questions != 4500 || report.Rows[1499].Line != 1500 || report.Rows[1499].Column != 3 {
		t.Fatalf("long draft: %v, %d units, %d questions", err, report.UnitCount, report.Questions)
	}
	assertSegPositions(t, src.String(), []Span{report.Rows[1499].Span})
	for _, args := range [][]string{{"--offline", "--max-questions", "192"}, {"--dry-run", "--provider", "jev", "-p", "examples/local-review.json"}} {
		_, err := command(t, input, append(append([]string{"check"}, args...), "-")...)
		var fail *failure
		if !errors.As(err, &fail) || fail.Code != "budget_exceeded" || fail.Details["sent"] != 0 {
			t.Fatal(err)
		}
	}
	out = mustRun(t, input, "check", "--dry-run", "--provider", "jev", "-p", "examples/local-review.json", "--max-questions", "65536", "--max-requests", "4096", "-")
	if err := json.Unmarshal(out, &report); err != nil || report.Status != "planned" || report.Requests != 3000 {
		t.Fatal(err, report.Requests)
	}
	for _, args := range [][]string{{"--max-questions", "65537"}, {"--max-requests", "4097"}} {
		if _, err := command(t, input, "check", "--offline", args[0], args[1], "-"); err == nil {
			t.Fatal(args)
		}
	}
	if _, err := command(t, []byte(strings.Repeat("x", draftLimit+1)), "check", "--offline", "-"); err == nil {
		t.Fatal("excess bytes accepted")
	}
}

func TestFormatIndependentCheck(t *testing.T) {
	path := filepath.Join(t.TempDir(), "note.TXT")
	src := "# Heading\r\n> Quote\n\n    Indented\r\n\nBody."
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	policy := path + ".json"
	if err := os.WriteFile(policy, mustRun(t, nil, "policy", "--format", "markdown", "--unit", "line"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args []string
		want int
	}{
		{[]string{"--unit", "line", path}, 1},
		{[]string{"--unit", "line", "--format", "txt", path}, 4},
		{[]string{"--unit", "line", "--format", "txt", "-"}, 4},
		{[]string{"--policy", policy, path}, 1},
	} {
		var r Report
		out := mustRun(t, []byte(src), append([]string{"check", "--offline", "--all", "--text"}, tc.args...)...)
		if err := json.Unmarshal(out, &r); err != nil || len(r.Rows) != tc.want {
			t.Fatalf("%v: %v %d", tc.args, err, len(r.Rows))
		}
		for _, row := range r.Rows {
			assertSegPositions(t, src, []Span{row.Span})
		}
	}
	spans, err := splitFormat("\uFEFF本文。\r\n次。", "sentence", "", "plain")
	if err != nil || len(spans) != 2 || spans[0].Start != 3 || spans[0].Text != "本文。" || spans[1].Line != 2 {
		t.Fatal(spans, err)
	}
}
