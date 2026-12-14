package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/x/term"
)

const scanQuestion = "Does the target contain empty praise or a generic restatement that adds no concrete information? Exclude necessary transitions, explicit summaries and factual comparisons."

type scanOptions struct {
	state                        *reviewState
	digest                       string
	changes                      []segRange
	path, format, prompt         string
	provider, model              string
	size, step, minimum, context int
	threshold, refine            float64
	maxQ, maxR                   int
	dry, show, json              bool
}

type scanFinding struct {
	scanLocation
	Rule  string  `json:"rule"`
	Score float64 `json:"score"`
	Hint  string  `json:"hint"`
	Text  string  `json:"text,omitempty"`
}

type scanReport struct {
	Status     string        `json:"status"`
	Complete   bool          `json:"complete"`
	Reason     string        `json:"reason,omitempty"`
	Input      string        `json:"input"`
	SourceHash string        `json:"source_sha256"`
	Format     string        `json:"format"`
	Provider   string        `json:"provider"`
	Model      string        `json:"model"`
	ScoreKind  string        `json:"score_kind"`
	Regions    int           `json:"regions"`
	Threshold  float64       `json:"threshold"`
	Plan       *scanPlan     `json:"plan,omitempty"`
	Questions  int           `json:"questions"`
	Requests   int           `json:"requests"`
	BodyBytes  int           `json:"body_bytes"`
	Findings   []scanFinding `json:"findings"`
}

func parseScan(args []string) (scanOptions, error) {
	var o scanOptions
	f := flag.NewFlagSet("scan", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	offline := f.Bool("offline", false, "")
	local := f.Bool("local", false, "")
	cloud := f.Bool("allow-cloud", false, "")
	f.StringVar(&o.format, "format", "plain", "")
	f.BoolVar(&o.dry, "dry-run", false, "")
	f.BoolVar(&o.show, "text", false, "")
	f.BoolVar(&o.json, "json", false, "")
	f.StringVar(&o.provider, "provider", "local", "")
	f.StringVar(&o.model, "model", "", "")
	f.StringVar(&o.prompt, "prompt", scanQuestion, "")
	promptFile := f.String("prompt-file", "", "")
	f.IntVar(&o.size, "window", 256, "")
	f.IntVar(&o.step, "step", 0, "")
	f.IntVar(&o.minimum, "min-window", 16, "")
	f.IntVar(&o.context, "context", 64, "")
	f.Float64Var(&o.refine, "refine", .6, "")
	f.Float64Var(&o.threshold, "threshold", .8, "")
	f.IntVar(&o.maxQ, "max-questions", 192, "")
	f.IntVar(&o.maxR, "max-requests", 4, "")
	if err := f.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return o, err
		}
		return o, errors.New("invalid flags, see dcl help scan")
	}
	switch {
	case f.NArg() == 0 && !term.IsTerminal(os.Stdin.Fd()):
		o.path = "-"
	case f.NArg() == 1:
		o.path = f.Arg(0)
	default:
		return o, errors.New("expected a file or - after scan options")
	}
	used := map[string]bool{}
	f.Visit(func(v *flag.Flag) { used[v.Name] = true })
	if !used["provider"] && *local {
		o.provider = "ollama"
	}
	if !used["model"] {
		o.model = defaultModel(o.provider)
	}
	if !providerModelOK(o.provider, o.model) {
		return o, errors.New("unknown provider or model, see dcl providers")
	}
	// Reading a file never implies permission to send any part of it.
	if *offline && o.provider != "local" || *local && o.provider != "ollama" || *cloud && (o.provider == "local" || o.provider == "ollama") ||
		!o.dry && o.provider != "local" && !*cloud && !*local {
		return o, fault("provider_permission", "permission", "use --dry-run, --offline for local files, --local for Ollama or --allow-cloud for a cloud provider")
	}
	if o.format == "txt" {
		o.format = "plain"
	}
	if o.format != "plain" && o.format != "markdown" {
		return o, errors.New("scan format must be plain or markdown")
	}
	if !(o.threshold > 0 && o.threshold <= 1) {
		return o, errors.New("expected 0 < threshold <= 1")
	}
	if o.model == "builtin" {
		for _, k := range []string{"prompt", "prompt-file", "window", "step", "min-window", "context", "refine", "max-questions", "max-requests"} {
			if used[k] {
				return o, fmt.Errorf("--%s requires a decision model, see dcl help scan", k)
			}
		}
		return o, nil
	}
	if !used["step"] {
		o.step = max(1, o.size/4)
	}
	if !used["min-window"] {
		o.minimum = min(o.size, o.minimum)
	}
	if !used["refine"] {
		o.refine = min(o.refine, o.threshold)
	}
	if o.size < 2 || o.size > 2048 || o.step < 1 || o.step > o.size || o.minimum < 1 || o.minimum > o.size || o.context < 0 || o.context > 1024 {
		return o, errors.New("expected window 2..2048, step and min-window 1..window, context 0..1024")
	}
	if !(o.refine > 0 && o.refine <= o.threshold) {
		return o, errors.New("expected 0 < refine <= threshold")
	}
	if o.maxQ < 1 || o.maxQ > questionLimit || o.maxR < 1 || o.maxR > requestLimit {
		return o, errors.New("expected max-questions 1..65536 and max-requests 1..4096")
	}
	if used["prompt-file"] {
		if used["prompt"] {
			return o, errors.New("choose --prompt or --prompt-file")
		}
		data, err := readPath(*promptFile, maxPrompt)
		if err != nil {
			return o, err
		}
		o.prompt = strings.TrimSpace(string(data))
	}
	if len(o.prompt) > maxPrompt || strings.TrimSpace(o.prompt) == "" || !utf8.ValidString(o.prompt) {
		return o, errors.New("provide a nonempty UTF-8 question of at most 1600 bytes")
	}
	return o, nil
}

func scanCmd(args []string) (int, error) {
	o, err := parseScan(args)
	if err == flag.ErrHelp {
		return 0, topicHelp([]string{"scan"})
	}
	if err != nil {
		return 2, err
	}
	var raw []byte
	if o.path == "-" {
		raw, err = bounded(os.Stdin, draftLimit)
	} else {
		raw, err = readPath(o.path, draftLimit)
	}
	if err != nil {
		return 2, err
	}
	r, exit, err := runScan(raw, o)
	if err != nil {
		return exit, err
	}
	index := newScanIndex(string(raw))
	if o.json {
		err = json.NewEncoder(os.Stdout).Encode(r)
	} else {
		err = printScan(os.Stdout, index, o, r)
	}
	if err != nil {
		return 2, errors.New("scan output failed")
	}
	return exit, nil
}

var scanHints = map[string]string{
	"praise": "強調の根拠や具体的な変化が伝わるか確認してください",
	"filler": "前置きを省いて意味が通るか確認してください",
	"repeat": "直前と重なる内容を確認してください",
	"slop":   "質問に該当する候補範囲です。前後の文脈も確認してください",
}

func (r *scanReport) add(index *scanIndex, src string, o scanOptions, rule string, score float64, b segRange) {
	f := scanFinding{scanLocation: index.location(b.lo, b.hi), Rule: rule, Score: score, Hint: scanHints[rule]}
	if english {
		f.Hint = map[string]string{"praise": "Check whether the claim is supported by a concrete change.", "filler": "Try removing the introduction.", "repeat": "Check for repeated wording.", "slop": "Review the flagged passage in context."}[rule]
	}
	if o.show {
		f.Text = src[b.lo:b.hi]
	}
	r.Findings = append(r.Findings, f)
}

func printScan(w io.Writer, index *scanIndex, o scanOptions, r scanReport) error {
	var b strings.Builder
	if o.dry {
		if p := r.Plan; p != nil {
			fmt.Fprintf(&b, tr("初回 %d 範囲 / %d バイト（HTTP 本文）　再判定を含む上限 %d 問・%d HTTP リクエスト　送信なし\n", "Initial %d windows / %d HTTP body bytes. Limit %d questions / %d requests including refinement. Nothing sent.\n"), p.Initial, p.InitialBytes, p.MaxQuestions, p.MaxRequests)
		} else {
			fmt.Fprintf(&b, tr("組み込み検査　本文 %d 区間　送信なし\n", "Built-in review · %d regions · Nothing sent.\n"), r.Regions)
		}
	} else {
		for _, f := range r.Findings {
			fmt.Fprintf(&b, "%s  %s  %s\n", index.label(o.path, f.scanLocation), f.Rule, f.Hint)
			if o.show {
				part := f.Text
				if f.LastChar-f.StartChar+1 > 120 {
					part = string([]rune(part)[:120]) + "…"
				}
				fmt.Fprintf(&b, "  %s\n", strconv.Quote(part))
			}
		}
		if r.Reason != "" {
			fmt.Fprintf(&b, "検査未完了（%s）　暫定結果 %d 件\n", r.Reason, len(r.Findings))
		} else {
			fmt.Fprintf(&b, "要確認 %d 件\n", len(r.Findings))
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

func runScan(raw []byte, o scanOptions) (scanReport, int, error) {
	src := string(raw)
	regions := scanRegions(src, o.format)
	if len(regions) == 0 {
		return scanReport{}, 2, fault("no_targets", "segment", "no text to scan")
	}
	index := newScanIndex(src)
	r := scanReport{Status: "planned", Input: "file", SourceHash: hash(raw), Format: o.format, Model: o.model, Provider: o.provider, ScoreKind: "heuristic", Regions: len(regions), Threshold: o.threshold, Findings: []scanFinding{}}
	if o.path == "-" {
		r.Input = "stdin"
	}
	if o.model == "builtin" {
		if !o.dry {
			// Literal matches already have exact bounds. Keep an entire repetition
			// run together even when it spans many model-sized windows.
			for _, region := range regions {
				for _, h := range scanBuiltinHits(src[region.lo:region.hi]) {
					if h.score >= o.threshold && touches(segRange{region.lo + h.lo, region.lo + h.hi}, o.changes) {
						r.add(index, src, o, h.rule, h.score, segRange{region.lo + h.lo, region.lo + h.hi})
					}
				}
			}
		}
	} else {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		if err := scanWithModel(ctx, src, index, regions, o, &r); err != nil {
			return scanReport{}, 2, err
		}
	}
	exit := 0
	if !o.dry {
		if r.Reason != "" {
			r.Status = "incomplete"
			exit = 2
		} else {
			r.Complete = true
			r.Status = "pass"
			if len(r.Findings) > 0 {
				r.Status = "revise"
				exit = 1
			}
		}
	}
	return r, exit, nil
}
