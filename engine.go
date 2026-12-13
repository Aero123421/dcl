package main

import (
	"crypto/sha256"
	_ "embed"
	"fmt"
	"strings"
	"unicode/utf8"
)

//go:embed examples/before.txt
var before string

//go:embed examples/after.txt
var after string

type Span struct {
	ID        string `json:"id"`
	Start     int    `json:"start_byte"`
	End       int    `json:"end_byte"`
	Line      int    `json:"line"`
	Column    int    `json:"column"`
	EndLine   int    `json:"end_line"`
	EndColumn int    `json:"end_column"`
	Text      string `json:"text,omitempty"`
}
type Result struct {
	Match       *Span   `json:"match,omitempty"`
	Percent     float64 `json:"percent"`
	Action      string  `json:"action"`
	Kind        string  `json:"kind,omitempty"`
	Status      string  `json:"status,omitempty"`
	Hint        string  `json:"hint,omitempty"`
	CacheKey    string  `json:"input_sha256,omitempty"`
	Reused      bool    `json:"reused,omitempty"`
	Rule        string  `json:"rule"`
	Probability float64 `json:"probability"`
	Threshold   float64 `json:"threshold"`
	Flag        bool    `json:"flag"`
}
type Row struct {
	Support       string `json:"support,omitempty"`
	Anchor        string `json:"anchor,omitempty"`
	Unit          string `json:"unit"`
	FactID        string `json:"fact_id,omitempty"`
	ReferenceLine int    `json:"reference_line,omitempty"`
	Span
	Results []Result `json:"results,omitempty"`
}
type Report struct {
	ScoreKind    string             `json:"score_kind,omitempty"`
	Provider     string             `json:"provider"`
	Complete     bool               `json:"complete"`
	ModelDigest  string             `json:"model_digest,omitempty"`
	EvidenceHash string             `json:"evidence_sha256,omitempty"`
	Usage        DecisionUsage      `json:"usage"`
	DurationMS   int64              `json:"duration_ms"`
	Plans        *PlanSummary       `json:"plan,omitempty"`
	ByRule       map[string]Summary `json:"by_rule,omitempty"`
	Reused       int                `json:"reused,omitempty"`
	Gate         bool               `json:"gate,omitempty"`
	Reason       string             `json:"reason,omitempty"`
	Status       string             `json:"status"`
	PolicyHash   string             `json:"policy_sha256"`
	UnitCount    int                `json:"unit_count"`
	Schema       int                `json:"schema_version"`
	Mode         string             `json:"mode"`
	Model        string             `json:"model,omitempty"`
	Preset       string             `json:"preset"`

	SourceHash string `json:"source_sha256"`
	Unit       string `json:"unit"`
	Questions  int    `json:"questions"`
	Requests   int    `json:"requests"`
	Flagged    *int   `json:"flagged_units,omitempty"`
	Rows       []Row  `json:"units"`
}
type Grid [][]float64

func pos(s string, off int) (int, int) {
	prefix := s[:off]
	return 1 + strings.Count(prefix, "\n"), 1 + utf8.RuneCountInString(prefix[strings.LastIndexByte(prefix, '\n')+1:])
}
func span(s string, i, start, end int) Span {
	l, c := pos(s, start)
	el, ec := pos(s, end)
	return Span{fmt.Sprintf("S%d", i), start, end, l, c, el, ec, s[start:end]}
}

func fixture(revised, focus bool) (string, []Span, Grid) {
	src := before
	scores := Grid{{.03, .02, .01}, {.04, .01, .02}, {.98, .05, .06}, {.01, .91, .04}, {.04, .03, .87}}
	target := ""
	if revised {
		src = after
		scores = Grid{{.03, .02, .01}, {.04, .01, .02}, {.02, .04, .03}}
	} else if focus {
		phrase := "every environment"
		idx := strings.Index(src, phrase)
		target = fmt.Sprintf("%d:%d", idx, idx+len(phrase))
		scores = Grid{{.96, .01, .02}}
	}
	spans, _ := split(src, "sentence", target)
	return src, spans, scores
}
func hash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
func report(src string, p Preset, spans []Span, grid Grid, mode, model string, batches int, includeText bool) Report {

	rep := Report{
		Schema: 1, Mode: mode, Model: model, Preset: p.Name, Status: "planned",
		UnitCount: len(spans), SourceHash: hash([]byte(src)), Unit: p.Unit,
		Requests: batches, Questions: len(spans) * len(p.Checks),
	}
	flagged := 0
	for i, s := range spans {
		if !includeText {
			s.Text = ""
		}
		row := Row{Span: s, Unit: p.Unit, Anchor: hash([]byte(spans[i].Text))}
		hit := false
		if grid != nil {
			for j, r := range p.Checks {
				x := grid[i][j]
				flag := x >= r.Threshold
				row.Results = append(row.Results, Result{Rule: r.ID, Probability: x, Threshold: r.Threshold, Flag: flag, Action: action(r)})
				hit = hit || flag
			}
		}
		if hit {
			flagged++
		}
		rep.Rows = append(rep.Rows, row)
	}
	if grid != nil {
		rep.Flagged = &flagged
		rep.Status = "pass"
		if flagged > 0 {
			rep.Status = "revise"
		}
	}
	return rep
}

// Keep only actionable results by default so the writer spends fewer tokens.
func (r *Report) compact() {
	rows := make([]Row, 0)
	for _, row := range r.Rows {
		results := make([]Result, 0)
		for _, res := range row.Results {
			if res.Flag && res.Action != "observe" || (row.Support == "insufficient" && res.Kind == "support") || res.Status == "uncertain" {
				results = append(results, res)
			}
		}
		if len(results) > 0 {
			row.Results = results
			rows = append(rows, row)
		}
	}
	r.Rows = rows
}
