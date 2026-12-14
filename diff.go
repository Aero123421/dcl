package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
)

const diffSyntax = "dcl diff [--json] [--max-revisions 2] BEFORE AFTER [LATER...]"
const usageSyntax = "dcl usage [--json] [--input-per-million USD --output-per-million USD] REPORT..."

// Read only the fields needed by offline consumers. A saved report is
// untrusted data, never an authorization to skip a final live gate.
type savedAudit struct {
	Schema      int    `json:"schema_version"`
	Status      string `json:"status"`
	Mode        string `json:"mode"`
	Provider    string `json:"provider"`
	Model       string `json:"model"`
	ModelDigest string `json:"model_digest"`
	Policy      string `json:"policy_sha256"`
	Evidence    string `json:"evidence_sha256"`
	Source      string `json:"source_sha256"`
	Unit        string `json:"unit"`
	Complete    bool   `json:"complete"`
	Questions   *int64 `json:"questions"`
	Requests    *int64 `json:"requests"`
	Reused      int64  `json:"reused"`
	DurationMS  int64  `json:"duration_ms"`
	Usage       struct {
		Known  bool   `json:"known"`
		Input  *int64 `json:"input_tokens"`
		Output *int64 `json:"output_tokens"`
		Model  string `json:"model"`
	} `json:"usage"`
	Rows []struct {
		ID            string `json:"id"`
		FactID        string `json:"fact_id"`
		ReferenceLine int    `json:"reference_line"`
		Unit          string `json:"unit"`
		Anchor        string `json:"anchor"`
		Text          string `json:"text"`
		Line          int    `json:"line"`
		Column        int    `json:"column"`
		Start         int    `json:"start_byte"`
		End           int    `json:"end_byte"`
		Results       []struct {
			Match       *Span    `json:"match"`
			Rule        string   `json:"rule"`
			Action      string   `json:"action"`
			Flag        *bool    `json:"flag"`
			Probability *float64 `json:"probability"`
		} `json:"results"`
	} `json:"units"`
}

var auditIdent = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.:/-]{0,191}$`)

// Process one report at a time, without retaining draft excerpts.
func visitAudits(paths []string, fn func(savedAudit) error) error {
	stdin := false
	for _, path := range paths {
		if path == "-" && stdin {
			return errors.New("only one report may use stdin")
		}
		stdin = stdin || path == "-"
	}
	const limit = reportLimit
	for i, path := range paths {
		var b []byte
		var err error
		if path == "-" {
			b, err = bounded(os.Stdin, limit)
		} else {
			b, err = readPath(path, limit)
		}
		if err != nil {
			return fmt.Errorf("report %d: %w", i+1, err)
		}
		var r savedAudit
		if !uniqueJSON(b) || json.Unmarshal(b, &r) != nil || !r.valid() {
			return fmt.Errorf("invalid audit report at input %d", i+1)
		}
		if err := fn(r); err != nil {
			return err
		}
	}
	return nil
}

func (r savedAudit) valid() bool {
	if (r.Schema != 1 && r.Schema != 2) || !validDigest(r.Policy) || !validDigest(r.Source) || (r.Evidence != "" && !validDigest(r.Evidence)) || (r.ModelDigest != "" && !validDigest(r.ModelDigest)) {
		return false
	}
	if r.Questions == nil || r.Requests == nil || *r.Questions < 0 || *r.Requests < 0 || r.DurationMS < 0 || r.Reused < 0 {
		return false
	}
	if r.Usage.Known && (r.Usage.Input == nil || r.Usage.Output == nil) ||
		r.Usage.Input != nil && *r.Usage.Input < 0 || r.Usage.Output != nil && *r.Usage.Output < 0 ||
		r.Usage.Model != "" && !auditIdent.MatchString(r.Usage.Model) {
		return false
	}
	switch r.Mode {
	case "demo":
		return r.Status == "pass" || r.Status == "revise"
	case "dry-run":
		return r.Status == "planned"
	case "local", "cloud":
		return (r.Status == "pass" || r.Status == "revise" || r.Status == "incomplete") && auditIdent.MatchString(r.Provider) && auditIdent.MatchString(r.Model)
	}
	return false
}

type auditKey struct{ Unit, Rule, Anchor string }
type auditHit struct {
	ID            string   `json:"id"`
	FactID        string   `json:"fact_id,omitempty"`
	ReferenceLine int      `json:"reference_line,omitempty"`
	Line          int      `json:"line,omitempty"`
	Column        int      `json:"column,omitempty"`
	Start         *int     `json:"start_byte,omitempty"`
	End           *int     `json:"end_byte,omitempty"`
	Flag          bool     `json:"flag"`
	Action        string   `json:"action"`
	Probability   *float64 `json:"probability,omitempty"`
}

func (h auditHit) moved(other auditHit) bool {
	if h.Line != other.Line || (h.Start == nil) != (other.Start == nil) {
		return true
	}
	return h.Start != nil && (*h.Start != *other.Start || *h.End != *other.End)
}

type auditIndex map[auditKey][]auditHit

func indexAudit(r savedAudit) (auditIndex, error) {
	entries := auditIndex{}
	for _, row := range r.Rows {
		unit := row.Unit
		if unit == "" {
			unit = r.Unit
		}
		if !auditIdent.MatchString(row.ID) || !auditIdent.MatchString(unit) || unit == "range" || row.Start < 0 || row.End < row.Start || row.Line < 0 || row.Column < 0 || row.ReferenceLine < 0 {
			return nil, errors.New("invalid audit location")
		}
		anchor := row.Anchor
		switch {
		case unit == "fact":
			if row.FactID == "" {
				row.FactID = row.ID
			}
			if !auditIdent.MatchString(row.FactID) {
				return nil, errors.New("invalid fact identifier")
			}
			anchor = "fact:" + row.FactID
		case row.FactID != "" || row.ReferenceLine != 0:
			return nil, errors.New("unexpected fact reference")
		case anchor != "":
			if !validDigest(anchor) {
				return nil, errors.New("invalid unit anchor")
			}
		case row.Text != "":
			anchor = hash([]byte(row.Text))
		default:
			anchor = r.Source + ":" + row.ID
		}
		for _, res := range row.Results {
			if res.Flag == nil || !auditIdent.MatchString(res.Rule) || res.Probability != nil && (*res.Probability < 0 || *res.Probability > 1) {
				return nil, errors.New("invalid audit finding")
			}
			if m := res.Match; m != nil && (unit == "fact" || m.ID != row.ID || m.Start < row.Start || m.End <= m.Start || m.End > row.End || m.Line < row.Line || m.Line < 1 || m.Column < 1 || m.Line == row.Line && m.Column < row.Column) {
				return nil, errors.New("invalid match location")
			}
			action := res.Action
			if action == "" {
				action = "block"
			}
			if action != "block" && action != "warn" && action != "observe" {
				return nil, errors.New("unknown audit action")
			}
			key := auditKey{unit, res.Rule, anchor}
			h := auditHit{ID: row.ID, Flag: *res.Flag, Action: action, Probability: res.Probability}
			if unit == "fact" {
				h.FactID, h.ReferenceLine = row.FactID, row.ReferenceLine
			} else {
				h.Line, h.Column = row.Line, row.Column
				if row.End > row.Start {
					h.Start = &row.Start
					h.End = &row.End
				}
				if m := res.Match; m != nil {
					h.Line, h.Column, h.Start, h.End = m.Line, m.Column, &m.Start, &m.End
				}
			}
			entries[key] = append(entries[key], h)
		}
	}
	return entries, nil
}

type auditChange struct {
	Unit   string    `json:"unit"`
	Rule   string    `json:"rule"`
	Change string    `json:"change"`
	Before *auditHit `json:"before,omitempty"`
	After  *auditHit `json:"after,omitempty"`
}
type diffOutput struct {
	Kind         string         `json:"kind"`
	From         string         `json:"from_sha256"`
	To           string         `json:"to_sha256"`
	FromStatus   string         `json:"from_status"`
	ToStatus     string         `json:"to_status"`
	Policy       string         `json:"policy_sha256"`
	Revisions    int            `json:"revisions"`
	MaxRevisions int            `json:"max_revisions"`
	Next         string         `json:"next"`
	Reason       string         `json:"reason"`
	Counts       map[string]int `json:"counts"`
	Changes      []auditChange  `json:"changes"`
}

func (d *diffOutput) add(k auditKey, change string, b, a *auditHit) {
	d.Changes = append(d.Changes, auditChange{k.Unit, k.Rule, change, b, a})
	d.Counts[change]++
}

func compareLast(before, after savedAudit, revisions, limit int, repeated bool) (diffOutput, error) {
	d := diffOutput{
		Kind: "diff", From: before.Source, To: after.Source, Policy: after.Policy, FromStatus: before.Status, ToStatus: after.Status,
		Revisions: revisions, MaxRevisions: limit, Counts: map[string]int{}, Changes: []auditChange{}, Next: "stop",
	}
	left, e := indexAudit(before)
	if e != nil {
		return d, e
	}
	right, e := indexAudit(after)
	if e != nil {
		return d, e
	}
	keys := make([]auditKey, 0, len(left)+len(right))
	for k := range left {
		keys = append(keys, k)
	}
	for k := range right {
		if _, ok := left[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.Unit != b.Unit {
			return a.Unit < b.Unit
		}
		if a.Rule != b.Rule {
			return a.Rule < b.Rule
		}
		return a.Anchor < b.Anchor
	})
	for _, k := range keys {
		a, b := left[k], right[k]
		// Two identical sentences may have different context. Do not align such
		// occurrences by array index or a nearest-line heuristic.
		if len(a) > 1 || len(b) > 1 {
			for i := range a {
				if a[i].Flag {
					d.add(k, "ambiguous", &a[i], nil)
				}
			}
			for i := range b {
				if b[i].Flag {
					d.add(k, "ambiguous", nil, &b[i])
				}
			}
			continue
		}
		switch {
		case len(a) == 0:
			if b[0].Flag {
				d.add(k, "appeared", nil, &b[0])
			}
		case len(b) == 0:
			if a[0].Flag {
				d.add(k, "not_observed", &a[0], nil)
			}
		case a[0].Flag && b[0].Flag:
			kind := "persisting"
			if a[0].moved(b[0]) {
				kind = "moved"
			}
			d.add(k, kind, &a[0], &b[0])
		case a[0].Flag:
			d.add(k, "cleared", &a[0], &b[0])
		case b[0].Flag:
			d.add(k, "appeared", &a[0], &b[0])
		}
	}
	previous, blockers, newBlockers, regression := 0, 0, 0, false
	for _, c := range d.Changes {
		if c.Before != nil && c.Before.Flag && c.Before.Action == "block" {
			previous++
		}
		if c.After == nil || !c.After.Flag || c.After.Action != "block" {
			continue
		}
		blockers++
		if c.Before == nil || !c.Before.Flag || c.Before.Action != "block" {
			newBlockers++
			if c.Unit == "fact" || c.Rule == "_protected" || c.Rule == "_coverage" || c.Rule == "_conflict" || c.Rule == "_unsupported" {
				regression = true
			}
		}
	}
	switch {
	case after.Mode == "demo":
		d.Reason = "demo_only"
	case after.Source == before.Source:
		d.Reason = "unchanged_draft"
	case repeated:
		d.Reason = "repeated_draft"
	case regression:
		d.Reason = "new_evidence_block"
	case after.Status == "pass" && blockers == 0:
		d.Next, d.Reason = "gate", "no_blocking_findings"
	case revisions >= limit:
		d.Reason = "revision_limit"
	case after.Status != "revise" || blockers == 0:
		d.Reason = "inconsistent_report"
	case newBlockers == 0 && previous == blockers:
		d.Reason = "repeated_blockers"
	case newBlockers > 0:
		d.Next, d.Reason = "revise", "new_blockers"
	default:
		d.Next, d.Reason = "revise", "remaining_blockers"
	}
	return d, nil
}

func diffReports(paths []string, maxRevisions int) (diffOutput, error) {
	if len(paths) < 2 || maxRevisions < 1 {
		return diffOutput{}, errors.New(diffSyntax)
	}
	var prev, last savedAudit
	var observedModel string
	seen := map[string]bool{}
	repeated := false
	e := visitAudits(paths, func(r savedAudit) error {
		if r.Mode == "dry-run" || r.Unit == "range" || r.Rows == nil || r.Status == "incomplete" || (!r.Complete && r.Mode != "demo") {
			return errors.New("diff needs complete whole-document audits or a pair of demos")
		}
		if last.Source != "" && (r.Mode != last.Mode || r.Schema != last.Schema || r.Policy != last.Policy || r.Evidence != last.Evidence ||
			r.Provider != last.Provider || r.Model != last.Model || r.ModelDigest != last.ModelDigest || (r.Usage.Model != "" && observedModel != "" && r.Usage.Model != observedModel) || r.Unit != last.Unit) {
			return errors.New("diff requires the same policy, evidence, mode and model identity")
		}
		if r.Usage.Model != "" {
			observedModel = r.Usage.Model
		}
		if _, err := indexAudit(r); err != nil {
			return err
		}
		repeated = seen[r.Source]
		seen[r.Source] = true
		prev, last = last, r
		return nil
	})
	if e != nil {
		return diffOutput{}, e
	}
	return compareLast(prev, last, len(paths)-1, maxRevisions, repeated)
}

func diffCmd(args []string) (int, error) {
	f := flag.NewFlagSet("diff", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	limit := f.Int("max-revisions", 2, "")
	machine := f.Bool("json", true, "")
	e := f.Parse(args)
	if e == flag.ErrHelp {
		fmt.Println(diffSyntax)
		return 0, nil
	}
	if e != nil || !*machine || *limit < 1 || f.NArg() < 2 {
		return 2, errors.New(diffSyntax)
	}
	d, e := diffReports(f.Args(), *limit)
	if e != nil {
		return 2, e
	}
	return 0, emit(d)
}
