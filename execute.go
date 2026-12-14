package main

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"
)

func planDraft(src string, pol Policy) (Report, error) {
	out, e := prepare(src, pol, runOptions{})
	return out.report, e
}
func runDraft(ctx context.Context, src string, pol Policy) (Report, error) {
	out, e := prepare(src, pol, runOptions{})
	if e != nil {
		return Report{}, e
	}
	return live(ctx, pol, out)
}
func lookupDigest(c *http.Client, model string) (string, error) {
	inventory := tuiInspectOllama(c.Transport)
	for _, x := range inventory.Models {
		if x.Name == model && validDigest(x.Digest) {
			return x.Digest, nil
		}
	}
	return "", fault("model_inventory", "preflight", "local model digest unavailable, check dcl doctor --local")
}
func live(ctx context.Context, p Policy, out jobPlan) (Report, error) {
	if p.Provider == "local" {
		return executeLocal(ctx, p, out)
	}
	c := client()
	defer c.CloseIdleConnections()
	key := ""
	if len(out.jobs) > 0 {
		var err error
		key, err = apiKey(p.Provider)
		if err != nil {
			return Report{}, fault("auth_unavailable", "auth", err.Error())
		}
	}
	return executePlan(ctx, c, key, p, out)
}

// executePlan never sees credentials until all bounds, pins and input
// permissions have passed. Any missing model output invalidates the audit.
func executePlan(ctx context.Context, c *http.Client, key string, p Policy, out jobPlan) (Report, error) {
	start := time.Now()
	rep := out.report
	rep.Mode = "local"
	if isCloud(p) {
		rep.Mode = "cloud"
	}
	verify := p.Provider == "ollama" && (rep.Gate || p.ModelDigest != "")
	if verify {
		digest, err := lookupDigest(c, p.Model)
		if err != nil {
			return Report{}, err
		}
		if p.ModelDigest != "" && digest != p.ModelDigest {
			return Report{}, fault("model_mismatch", "preflight", "local model differs from policy")
		}
		rep.ModelDigest = digest
	}
	usage := DecisionUsage{Known: len(out.jobs) > 0}
	for i, j := range out.jobs {
		ans, u, err := decide(ctx, c, p.Provider, p.Model, key, j.body)
		if err != nil {
			return Report{}, err
		}
		if i > 0 && u.Model != usage.Model {
			return Report{}, fault("model_drift", "provider", "model changed within the audit")
		}
		usage.Model = u.Model
		if !u.Known {
			usage.Known = false
		}
		if u.InputTokens > math.MaxInt-usage.InputTokens || u.OutputTokens > math.MaxInt-usage.OutputTokens {
			return Report{}, fault("usage_overflow", "provider", "invalid usage counters")
		}
		usage.InputTokens += u.InputTokens
		usage.OutputTokens += u.OutputTokens
		for id, idx := range j.keys {
			v, ok := ans[id]
			if !ok {
				return Report{}, fault("incomplete", "provider", "missing question result")
			}
			rep.Rows[idx.row].Results[idx.col].Probability = v
		}
	}
	if verify {
		after, err := lookupDigest(c, p.Model)
		if err != nil || after != rep.ModelDigest {
			return Report{}, fault("model_drift", "provider", "local model identity could not be confirmed")
		}
	}
	rep.Usage = usage
	rep.DurationMS = time.Since(start).Milliseconds()
	summarize(&rep)
	return rep, nil
}

func percent(v float64) float64 { return math.Round(v*10000) / 100 }

// Ambiguous evidence is not an instruction to rewrite. Only strong negative
// answers to both gap checks count as implicit support for a factual sentence.
func classifySupport(results []Result) string {
	var conflict, gap, nonclaim float64
	n := 0
	for _, v := range results {
		switch v.Rule {
		case "_conflict":
			conflict = v.Probability
		case "_unsupported":
			gap = v.Probability
		case "_nonclaim":
			nonclaim = v.Probability
		default:
			continue
		}
		n++
	}
	if n == 0 {
		return ""
	}
	if n != 3 {
		return "insufficient"
	}
	if conflict >= .8 {
		return "contradicted"
	}
	if conflict > .2 || gap > .2 {
		return "insufficient"
	}
	if nonclaim >= .8 {
		return "not_applicable"
	}
	if nonclaim > .2 {
		return "insufficient"
	}
	return "supported"
}

func summarize(rep *Report) {
	rep.ByRule = map[string]Summary{}
	count := 0
	block, missing := false, false
	for i := range rep.Rows {
		row := &rep.Rows[i]
		flagged := false
		row.Support = classifySupport(row.Results)
		if row.Support == "insufficient" {
			missing = true
			flagged = true
		}
		for j := range row.Results {
			v := &row.Results[j]
			v.Flag = v.Probability >= v.Threshold
			v.Percent = percent(v.Probability)
			v.Status = "clear"
			if v.Flag {
				v.Status = "flagged"
			}
			switch v.Rule {
			case "_coverage":
				v.Status = "covered"
				if v.Flag {
					v.Status = "missing_or_partial"
				} else if v.Probability > .2 {
					v.Status = "uncertain"
					missing = true
					flagged = true
				}
			case "_conflict":
				v.Status = "no_conflict"
				if v.Flag {
					v.Status = "contradicted"
				}
			case "_unsupported":
				v.Status = "no_gap"
				if v.Flag {
					v.Status = "insufficient"
				}
			}
			if v.Flag && v.Action != "observe" {
				flagged = true
				if v.Action == "block" && v.Rule != "_unsupported" {
					block = true
				}
			}
			z := rep.ByRule[v.Rule]
			z.Count++
			z.Action = v.Action
			if v.Flag {
				z.Flagged++
			}
			z.FlaggedPercent = percent(float64(z.Flagged) / float64(z.Count))
			z.Peak = max(z.Peak, v.Probability)
			z.Mean += (v.Probability - z.Mean) / float64(z.Count)
			rep.ByRule[v.Rule] = z
		}
		if flagged {
			count++
		}
	}
	rep.Flagged = &count
	rep.Complete = !missing && rep.Unit != "range"
	rep.Status = "pass"
	if block {
		rep.Status = "revise"
	}
	if missing {
		rep.Status = "incomplete"
		rep.Reason = "insufficient_evidence"
	}
	if rep.Unit == "range" {
		rep.Reason = "partial_scope"
	}
}

func reuseScores(path string, pol Policy, ev Evidence) (map[string]float64, error) {
	if path == "" {
		return nil, nil
	}
	var r Report
	b, err := readPath(path, reportLimit)
	if err != nil || !uniqueJSON(b) || json.Unmarshal(b, &r) != nil || !r.Complete || r.Schema != 2 || r.Unit == "range" || r.PolicyHash != pol.fingerprint() || r.EvidenceHash != ev.Hash || r.Provider != pol.Provider || r.Model != pol.Model || r.Mode != "local" && r.Mode != "cloud" || r.Status != "revise" && r.Status != "pass" {
		return nil, fault("reuse_mismatch", "input", "need a matching full report, use --all on the previous check")
	}
	if len(r.Rows) != r.UnitCount || r.Plans == nil || r.Plans.FullQuestions != r.Questions+r.Reused || r.ModelDigest != pol.ModelDigest || isCloud(pol) != (r.Mode == "cloud") {
		return nil, errors.New("expected a complete matching --all report")
	}
	var saved struct {
		Rows []struct {
			Results []struct {
				Value *float64 `json:"probability"`
			} `json:"results"`
		} `json:"units"`
	}
	if json.Unmarshal(b, &saved) != nil {
		return nil, errors.New("invalid previous results")
	}
	count := 0
	for _, row := range saved.Rows {
		for _, x := range row.Results {
			count++
			if x.Value == nil {
				return nil, errors.New("missing previous probability")
			}
		}
	}
	if count != r.Plans.FullQuestions {
		return nil, errors.New("incomplete previous results")
	}
	scores := map[string]float64{}
	ambiguous := map[string]bool{}
	for _, row := range r.Rows {
		for _, v := range row.Results {
			if v.Status == "" || !validDigest(v.CacheKey) || v.Probability < 0 || v.Probability > 1 {
				return nil, errors.New("invalid previous results")
			}
			if old, ok := scores[v.CacheKey]; ok && old != v.Probability {
				ambiguous[v.CacheKey] = true
			}
			scores[v.CacheKey] = v.Probability
		}
	}
	if len(scores) == 0 {
		return nil, errors.New("no reusable results, save a check with --all")
	}
	for k := range ambiguous {
		delete(scores, k)
	}
	return scores, nil
}

func redact(rep *Report, all, text bool) {
	for i := range rep.Rows {
		row := &rep.Rows[i]
		if !text || row.Unit == "fact" {
			row.Text = ""
			for _, res := range row.Results {
				if res.Match != nil {
					res.Match.Text = ""
				}
			}
		}
		if !all {
			for j := range row.Results {
				row.Results[j].CacheKey = ""
			}
		}
	}
	if !all && rep.Status != "planned" {
		rep.compact()
	}
	if rep.Status == "planned" && !all {
		for i := range rep.Rows {
			rep.Rows[i].Results = nil
		}
	}
}

// For an omission the source identifies the required fact. No fictional
// location in the draft is emitted.
func (r Row) MarshalJSON() ([]byte, error) {
	type alias Row
	if r.Unit != "fact" {
		return json.Marshal(alias(r))
	}
	o := map[string]any{"unit": "fact", "id": r.ID, "anchor": r.Anchor, "fact_id": r.FactID, "draft_span": nil}
	if r.ReferenceLine > 0 {
		o["reference_line"] = r.ReferenceLine
	}
	if len(r.Results) > 0 {
		o["results"] = r.Results
	}
	return json.Marshal(o)
}
func (r Result) MarshalJSON() ([]byte, error) {
	type alias Result
	if r.Status != "" || r.Kind == "" {
		return json.Marshal(alias(r))
	}
	// Planning produces no probability, including for reused entries.
	return json.Marshal(map[string]any{"rule": r.Rule, "action": r.Action, "kind": r.Kind, "threshold": r.Threshold, "reused": r.Reused})
}
func isCloud(p Policy) bool { return p.Provider != "local" && !strings.EqualFold(p.Provider, "ollama") }
