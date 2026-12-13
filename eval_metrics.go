package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"
)

// Each labelled pair has exactly one positive and one negative observation.
// Precision and flip rate are undefined when the relevant denominator is zero.
type evalCounts struct {
	TP           int      `json:"tp"`
	FP           int      `json:"fp"`
	TN           int      `json:"tn"`
	FN           int      `json:"fn"`
	Precision    *float64 `json:"precision"`
	Recall       float64  `json:"recall"`
	F1           float64  `json:"f1"`
	Pairs        int      `json:"pairs"`
	CorrectPairs int      `json:"correct_pairs"`
	PairAccuracy float64  `json:"pair_accuracy"`
	Flips        int      `json:"flips"`
	FlipTrials   int      `json:"flip_trials"`
	FlipRate     *float64 `json:"flip_rate"`
}

type evalGroups map[string]*evalCounts

type evalMetrics struct {
	Overall    evalCounts            `json:"overall"`
	ByRule     evalGroups            `json:"by_rule"`
	ByLang     evalGroups            `json:"by_language"`
	ByRuleLang map[string]evalGroups `json:"by_rule_language"`
}

func (g evalGroups) bucket(key string) *evalCounts {
	if g[key] == nil {
		g[key] = &evalCounts{}
	}
	return g[key]
}

func (m *evalMetrics) observePair(x evalItem, positive, negative bool, trials, flips int) {
	if m.ByRuleLang[x.rule] == nil {
		m.ByRuleLang[x.rule] = evalGroups{}
	}
	for _, g := range []*evalCounts{&m.Overall, m.ByRule.bucket(x.rule), m.ByLang.bucket(x.lang), m.ByRuleLang[x.rule].bucket(x.lang)} {
		if positive {
			g.TP++
		} else {
			g.FN++
		}
		if negative {
			g.FP++
		} else {
			g.TN++
		}
		g.Pairs++
		if positive && !negative {
			g.CorrectPairs++
		}
		g.Flips += flips
		g.FlipTrials += trials
		if g.TP+g.FP > 0 {
			prec := float64(g.TP) / float64(g.TP+g.FP)
			g.Precision = &prec
		}
		g.Recall = float64(g.TP) / float64(g.TP+g.FN)
		g.F1 = float64(2*g.TP) / float64(2*g.TP+g.FN+g.FP)
		g.PairAccuracy = float64(g.CorrectPairs) / float64(g.Pairs)
		if g.FlipTrials > 0 {
			rate := float64(g.Flips) / float64(g.FlipTrials)
			g.FlipRate = &rate
		}
	}
}

type evalTiming struct {
	Setup  float64 `json:"setup_ms,omitempty"`
	Total  float64 `json:"total_ms"`
	Median float64 `json:"median_draft_ms"`
	P95    float64 `json:"p95_draft_ms"`
}

func evalLatency(times []time.Duration) *evalTiming {
	var total time.Duration
	for _, d := range times {
		total += d
	}
	sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
	n := len(times)
	median := (times[(n-1)/2] + times[n/2]) / 2
	p95 := times[(95*n+99)/100-1]
	return &evalTiming{Total: float64(total) / 1e6, Median: float64(median) / 1e6, P95: float64(p95) / 1e6}
}

type evalTokens struct {
	Known        bool   `json:"known"`
	InputTokens  *int64 `json:"input_tokens"`
	OutputTokens *int64 `json:"output_tokens"`
	Model        string `json:"model,omitempty"`
}

type evalTargetScore struct {
	ID          string  `json:"id"`
	UnitID      string  `json:"unit_id"`
	Start       int     `json:"start_byte"`
	End         int     `json:"end_byte"`
	Rule        string  `json:"rule"`
	Lang        string  `json:"lang"`
	Repeat      int     `json:"repeat"`
	Expected    bool    `json:"expected"`
	Flagged     bool    `json:"flagged"`
	Probability float64 `json:"probability"`
	Threshold   float64 `json:"threshold"`
}

// One scoped model session per backend. Close before advancing to the next
// model (or returning any metrics), including after errors and cancellation.
func (res *evalResult) measureSession(ctx context.Context, pol Policy, items []evalItem, plans []evalPlan, o evalOptions, run evalRunFn) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if pol.Provider != "local" || pol.Model == "builtin" {
		return res.measure(ctx, pol, items, plans, o, run)
	}
	start := time.Now()
	session, closeSession, err := withLocalSession(ctx, pol)
	if err != nil {
		return err
	}
	setup := time.Since(start)
	defer func() {
		if closeErr := closeSession(); err == nil {
			err = closeErr
		}
	}()
	if err = res.measure(session, pol, items, plans, o, run); err != nil {
		return err
	}
	res.Timing.Setup = float64(setup) / 1e6
	return nil
}

// No inference output is cached between repetitions. Each call has exactly
// the same context, segmentation, actions and batching as a normal audit.
func (res *evalResult) measure(ctx context.Context, pol Policy, items []evalItem, plans []evalPlan, o evalOptions, run evalRunFn) error {
	m := &evalMetrics{ByRule: evalGroups{}, ByLang: evalGroups{}, ByRuleLang: map[string]evalGroups{}}
	tokens := &evalTokens{Known: true}
	var input, output int64
	times := make([]time.Duration, 0, len(items)*o.repeats)
	previous := make([]bool, len(items))
	for rep := 1; rep <= o.repeats; rep++ {
		flips, trials := 0, 0
		for i, x := range items {
			if err := ctx.Err(); err != nil {
				return err
			}
			start := time.Now()
			r, err := run(ctx, x.src, pol)
			if err != nil {
				return fmt.Errorf("pair %s, repeat %d: %w", x.id, rep, err)
			}
			times = append(times, time.Since(start))
			if !r.Complete || r.Status != "pass" && r.Status != "revise" || r.Mode != "local" && r.Mode != "cloud" || (r.Mode == "cloud") != isCloud(pol) ||
				r.Provider != pol.Provider || r.Model != pol.Model || r.ModelDigest != pol.ModelDigest ||
				r.PolicyHash != res.PolicyHash || r.SourceHash != hash([]byte(x.src)) || r.ScoreKind != res.ScoreKind ||
				r.Plans == nil || r.Plans.LocalBatches != plans[i].LocalBatches || int64(r.Plans.BodyBytes) != plans[i].BodyBytes ||
				r.Requests != plans[i].Requests || r.Questions != plans[i].Questions || r.Reused != 0 {
				return errors.New("incomplete audit or evaluation plan changed")
			}
			u := r.Usage
			if len(times) > 1 && u.Model != tokens.Model {
				return fault("model_drift", "provider", "model identifier changed during evaluation")
			}
			tokens.Model = u.Model
			if !u.Known {
				tokens.Known = false
			}
			if u.InputTokens < 0 || u.OutputTokens < 0 || int64(u.InputTokens) > math.MaxInt64-input || int64(u.OutputTokens) > math.MaxInt64-output {
				return fault("usage_overflow", "provider", "invalid usage counters")
			}
			input += int64(u.InputTokens)
			output += int64(u.OutputTokens)
			v, unitID, err := evalTarget(r, x, true)
			if err != nil {
				return err
			}
			flagged := v.Probability >= x.threshold
			if v.Threshold != x.threshold || flagged != v.Flag || v.Reused {
				return errors.New("evaluation result differs from the planned rule")
			}
			if rep > 1 {
				trials++
				if flagged != previous[i] {
					flips++
				}
			}
			previous[i] = flagged
			if o.all {
				res.Targets = append(res.Targets, evalTargetScore{
					ID: x.id, UnitID: unitID, Start: x.start, End: len(x.src),
					Rule: x.rule, Lang: x.lang, Repeat: rep, Expected: x.expected,
					Flagged: flagged, Probability: v.Probability, Threshold: x.threshold,
				})
			}
			// loadEvalItems keeps each positive immediately before its control.
			if !x.expected {
				m.observePair(x, previous[i-1], flagged, trials, flips)
				flips, trials = 0, 0
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if tokens.Known {
		tokens.InputTokens = &input
		tokens.OutputTokens = &output
	}
	passed := m.Overall.F1 >= o.minF1 && m.Overall.PairAccuracy >= o.minPair
	res.Passed = &passed
	res.Timing = evalLatency(times)
	res.Metrics = m
	res.Tokens = tokens
	return nil
}
