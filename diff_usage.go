package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"sort"
)

// Usage is calculated only from reports the caller supplies. Keep dry-run
// plans and demos separate from work that was sent to a decision provider.
type usageGroup struct {
	Provider    string `json:"provider"`
	Model       string `json:"model"`
	Runs        int    `json:"runs"`
	Incomplete  int    `json:"incomplete"`
	Questions   int64  `json:"questions"`
	Reused      int64  `json:"reused_questions"`
	Requests    int64  `json:"requests"`
	DurationMS  int64  `json:"duration_ms"`
	KnownInput  int64  `json:"known_input_tokens"`
	KnownOutput int64  `json:"known_output_tokens"`
	Unknown     int    `json:"unknown_usage_runs"`
}
type usageSummary struct {
	Kind             string        `json:"kind"`
	Reports          int           `json:"reports"`
	Demos            int           `json:"demo_reports"`
	Plans            int           `json:"planned_reports"`
	PlannedQuestions int64         `json:"planned_questions"`
	PlannedRequests  int64         `json:"planned_requests"`
	Runs             int           `json:"actual_runs"`
	Reused           int64         `json:"reused_questions"`
	Unknown          int           `json:"unknown_usage_runs"`
	KnownInput       int64         `json:"known_input_tokens"`
	KnownOutput      int64         `json:"known_output_tokens"`
	InputRate        *float64      `json:"input_usd_per_million,omitempty"`
	OutputRate       *float64      `json:"output_usd_per_million,omitempty"`
	EstimatedUSD     *float64      `json:"estimated_usd"`
	Groups           []*usageGroup `json:"groups"`
}
type usageRate struct{ input, output float64 }

func addUsage(dst *int64, n int64) bool {
	if n < 0 || *dst > math.MaxInt64-n {
		return false
	}
	*dst += n
	return true
}

func summarizeUsage(paths []string, rate *usageRate) (usageSummary, error) {
	s := usageSummary{Kind: "usage", Reports: len(paths), Groups: []*usageGroup{}}
	if rate != nil {
		for _, n := range []float64{rate.input, rate.output} {
			if n < 0 || math.IsNaN(n) || math.IsInf(n, 0) {
				return s, errors.New("supply nonnegative finite token rates")
			}
		}
		s.InputRate = &rate.input
		s.OutputRate = &rate.output
	}
	groups := map[[2]string]*usageGroup{}
	overflow := errors.New("usage totals exceed the supported range")
	err := visitAudits(paths, func(r savedAudit) error {
		switch r.Mode {
		case "demo":
			s.Demos++
			return nil
		case "dry-run":
			s.Plans++
			if !addUsage(&s.PlannedQuestions, *r.Questions) || !addUsage(&s.PlannedRequests, *r.Requests) {
				return overflow
			}
			return nil
		}
		model := r.Model
		if r.Usage.Model != "" {
			model = r.Usage.Model
		}
		key := [2]string{r.Provider, model}
		g := groups[key]
		if g == nil {
			g = &usageGroup{Provider: r.Provider, Model: model}
			groups[key] = g
			s.Groups = append(s.Groups, g)
		}
		s.Runs++
		g.Runs++
		if !r.Complete {
			g.Incomplete++
		}
		if !addUsage(&g.Questions, *r.Questions) || !addUsage(&g.Requests, *r.Requests) || !addUsage(&g.DurationMS, r.DurationMS) ||
			!addUsage(&g.Reused, r.Reused) || !addUsage(&s.Reused, r.Reused) {
			return overflow
		}
		if !r.Usage.Known {
			// A fully reused check did not invoke the decision model.
			if *r.Requests == 0 && *r.Questions == 0 && r.Reused > 0 {
				return nil
			}
			s.Unknown++
			g.Unknown++
			return nil
		}
		if !addUsage(&g.KnownInput, *r.Usage.Input) || !addUsage(&g.KnownOutput, *r.Usage.Output) ||
			!addUsage(&s.KnownInput, *r.Usage.Input) || !addUsage(&s.KnownOutput, *r.Usage.Output) {
			return overflow
		}
		return nil
	})
	if err != nil {
		return s, err
	}
	sort.Slice(s.Groups, func(i, j int) bool {
		a, b := s.Groups[i], s.Groups[j]
		if a.Provider != b.Provider {
			return a.Provider < b.Provider
		}
		return a.Model < b.Model
	})
	if rate != nil {
		charged := 0
		for _, g := range s.Groups {
			if g.Requests > 0 || g.KnownInput > 0 || g.KnownOutput > 0 {
				charged++
			}
		}
		if charged > 1 {
			return s, errors.New("provide one provider/model group at a time when estimating cost")
		}
		if s.Runs > 0 && s.Unknown == 0 {
			estimate := (float64(s.KnownInput)*rate.input + float64(s.KnownOutput)*rate.output) / 1e6
			if math.IsInf(estimate, 0) || math.IsNaN(estimate) {
				return s, overflow
			}
			s.EstimatedUSD = &estimate
		}
	}
	return s, nil
}

func usageCmd(args []string) (int, error) {
	f := flag.NewFlagSet("usage", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	in := f.Float64("input-per-million", 0, "")
	out := f.Float64("output-per-million", 0, "")
	machine := f.Bool("json", true, "")
	e := f.Parse(args)
	if e == flag.ErrHelp {
		fmt.Println(usageSyntax)
		return 0, nil
	}
	if e != nil || !*machine || f.NArg() < 1 {
		return 2, errors.New(usageSyntax)
	}
	n := 0
	f.Visit(func(v *flag.Flag) {
		if v.Name != "json" {
			n++
		}
	})
	var rate *usageRate
	switch n {
	case 1:
		return 2, errors.New("provide both input and output USD rates per million tokens")
	case 2:
		rate = &usageRate{*in, *out}
	}
	summary, e := summarizeUsage(f.Args(), rate)
	if e != nil {
		return 2, e
	}
	return 0, emit(summary)
}
