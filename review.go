package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
)

// Bind a batch approval to the exact selection, bytes, model and questions.
func selectionID(inputs []draftInput, o scanOptions, rules []Rule) string {
	parts := []string{cliVersion, o.provider, o.model, o.format, fmt.Sprint(o.size, o.step, o.minimum, o.context)}
	data, _ := json.Marshal(rules)
	parts = append(parts, hash(data))
	for _, in := range inputs {
		parts = append(parts, in.path, hash(in.data), fmt.Sprint(in.ranges))
	}
	return hash([]byte(strings.Join(parts, "\x00")))
}

type reviewed struct {
	Path      string `json:"path"`
	Selection string `json:"selection_sha256,omitempty"`
	scanReport
	Lines  int `json:"lines"`
	Chars  int `json:"characters"`
	Reused int `json:"reused,omitempty"`
	src    string
}

func reviewCmd(args []string) (int, error) {
	args, err := selectLang(args)
	if err != nil {
		return 2, err
	}
	if slices.Contains(args, "--resume") && len(args) == 1 {
		dir, e := reviewDir()
		if e != nil {
			return 2, e
		}
		b, e := readPath(filepath.Join(dir, "last.json"), 1<<20)
		if e != nil || json.Unmarshal(b, &args) != nil || len(args) == 0 {
			return 2, errors.New("use the original options and paths with --resume")
		}
		args = append(args, "--resume")
	}
	o, v, paths, err := reviewFlags(args)
	if err != nil {
		return 2, err
	}
	if v.plan {
		return suggestScan(o, v)
	}
	if len(paths) == 0 && !v.staged && !v.changed && v.since == "" {
		if term.IsTerminal(os.Stdin.Fd()) {
			return 2, errors.New("supply a draft file or -")
		}
		paths = []string{"-"}
	}
	if v.watch && slices.Contains(paths, "-") {
		return 2, errors.New("--watch requires files")
	}
	if v.preset == "-" && slices.Contains(paths, "-") {
		return 2, errors.New("cannot read both preset and draft from stdin")
	}
	if v.preset != "" && o.model == "builtin" {
		return 2, errors.New("use check --offline -p for built-in presets or choose a decision model")
	}
	var rules []Rule
	if v.preset != "" {
		p, e := loadPreset(v.preset)
		if e != nil {
			return 2, e
		}
		rules = p.Checks
		for _, r := range rules {
			if r.Context == "evidence" {
				return 2, errors.New("use dcl check with evidence for this preset")
			}
		}
	} else {
		rules = []Rule{{Prompt: o.prompt, Threshold: o.threshold}}
	}
	initial, e := collectDrafts(paths, v)
	if e != nil {
		return 2, e
	}
	selection := ""
	if isCloud(Policy{Provider: o.provider}) && (len(initial) != 1 || v.staged || v.changed || v.since != "" || len(paths) != 1 || initial[0].path != paths[0] || v.confirm != "") {
		selection = selectionID(initial, o, rules)
		if !o.dry && v.confirm != selection {
			return 2, errors.New("cloud batch requires --dry-run first, then --allow-cloud --confirm-files SHA256 for the same selection, or use one explicit file")
		}
	}
	s := &reviewState{cache: map[string]float64{}, inRate: v.inRate, outRate: v.outRate}
	if !o.dry && o.model != "builtin" {
		if e := checkpoint(v.resume, s); e != nil {
			return 2, e
		}
		defer s.file.Close()
		dir, _ := reviewDir()
		// Never persist a prompt, a permission to transmit, or stdin.
		if !v.resume {
			save := args
			if slices.Contains(paths, "-") || o.prompt != scanQuestion {
				save = nil
			}
			for _, a := range args {
				if strings.HasPrefix(a, "--prompt") || a == "--allow-cloud" || a == "--local" || v.watch || o.provider != "local" {
					save = nil
				}
			}
			data, _ := json.Marshal(save)
			if err := os.WriteFile(filepath.Join(dir, "last.json"), data, 0600); err != nil {
				return 2, err
			}
		}
	}
	stop := make(chan os.Signal, 1)
	if v.watch {
		signal.Notify(stop, os.Interrupt)
		defer signal.Stop(stop)
	}
	prev := map[string]reviewed{}
	last := -1
	for {
		inputs := initial
		if last >= 0 {
			inputs, e = collectDrafts(paths, v)
			if e != nil {
				return 2, e
			}
		} else {
			initial = nil
		}
		now := map[string]reviewed{}
		var results []reviewed
		exit, count, questions, requests := 0, 0, 0, 0
		s.start = time.Now()
		s.done = 0
		s.total = 0
		s.cost = 0
		s.reused = 0
		s.priced = o.model != "builtin" && v.inRate > 0 && v.outRate > 0
		s.progress = !v.quiet && !o.dry && (v.progress || term.IsTerminal(os.Stderr.Fd()) && (len(inputs) > 1 || o.model != "builtin"))
		changed := len(inputs) != len(prev) || last < 0
		if o.model == "builtin" {
			s.total = len(inputs)
		}
		for _, in := range inputs {
			result, ok := prev[in.path]
			if ok && result.SourceHash == hash(in.data) {
				result.Questions = 0
				result.Requests = 0
				result.BodyBytes = 0
				result.Reused = 0
			} else {
				changed = true
				src := string(in.data)
				result = reviewed{Path: in.path, Selection: selection, Lines: strings.Count(strings.TrimSuffix(src, "\n"), "\n") + 1, Chars: len([]rune(src)), src: src}
				before := s.reused
				for i, rule := range rules {
					opt := o
					opt.path = in.path
					opt.changes = in.ranges
					opt.state = s
					opt.prompt = rule.Prompt
					opt.threshold = rule.Threshold
					opt.refine = min(opt.refine, opt.threshold)
					opt.maxQ -= questions
					opt.maxR -= requests
					report, _, e := runScan(in.data, opt)
					if e != nil {
						return 2, fmt.Errorf("%s: %w", in.path, e)
					}
					if rule.ID != "" {
						for j := range report.Findings {
							f := &report.Findings[j]
							f.Rule = rule.ID
							f.Hint = rule.Label
							if rule.Hint != "" {
								f.Hint = rule.Hint
							}
						}
					}
					questions += report.Questions
					requests += report.Requests
					if report.Plan != nil && o.dry {
						questions += report.Plan.Initial
						if o.provider != "local" {
							requests += report.Plan.Initial
						}
					}
					if i == 0 {
						result.scanReport = report
					} else {
						result.Questions += report.Questions
						result.Requests += report.Requests
						result.BodyBytes += report.BodyBytes
						result.Findings = append(result.Findings, report.Findings...)
						if report.Status != "pass" {
							result.Status = report.Status
						}
						if report.Reason != "" {
							result.Reason = report.Reason
							result.Complete = false
						}
						if result.Plan != nil {
							result.Plan.Initial += report.Plan.Initial
							result.Plan.InitialBytes += report.Plan.InitialBytes
							result.Plan.PromptHash = hash([]byte(result.Plan.PromptHash + report.Plan.PromptHash))
						}
					}
					if result.Reason != "" {
						break
					}
				}
				result.Reused = s.reused - before
				slices.SortStableFunc(result.Findings, func(a, b scanFinding) int { return a.Start - b.Start })
			}
			if o.model == "builtin" {
				s.done++
				if changed {
					s.tick(false)
				}
			}
			now[in.path] = result
			results = append(results, result)
			count += len(result.Findings)
			if result.Status == "incomplete" {
				exit = 2
			} else if len(result.Findings) > 0 {
				exit = max(1, exit)
			}
		}
		if changed {
			s.tick(true)
			if !v.quiet {
				if o.dry && selection != "" && !o.json {
					fmt.Printf("--confirm-files %s\n", selection)
				}
				if v.watch && last >= 0 && !o.json {
					fmt.Printf(tr("指摘数 %d → %d\n", "Findings %d → %d\n"), last, count)
				}
				if e := showReview(results, o, v, s, count); e != nil {
					return 2, e
				}
			}
		}
		if !v.watch {
			return exit, nil
		}
		prev = now
		last = count
		select {
		case <-stop:
			return 0, nil
		case <-time.After(650 * time.Millisecond):
		}
	}
}
