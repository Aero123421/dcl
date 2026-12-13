package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"syscall"
	"time"
)

//go:embed examples/eval-pairs.json
var builtInEvalPairs []byte

func evalHelp() string {
	return `# dcl eval / benchmark

Test a writing preset on labelled pairs. Only use authorized test data.

    dcl eval -p security-report --dry-run
    dcl eval --offline --repeat 2 --all
    dcl eval --offline --profile desk
    dcl eval --local --provider ollama
    dcl benchmark --offline --providers local:builtin,local:desk
    dcl eval --provider openai --allow-cloud --cases pairs.json
    dcl benchmark --local --providers ollama:nimble,ollama:clef
    dcl benchmark --providers ollama,google,openai,jev --dry-run
    dcl benchmark --providers ollama,google --allow-cloud --min-pair 0.9

Use -p or --preset with a name or a JSON file. The built-in set covers
security-report. For a custom preset use --cases FILE or --cases - for stdin.
A case file is a JSON array. Each pair targets one rule. Write one unit per
array item. Each final item is the labelled target. Earlier items give context.

    [{"id":"scope-en","lang":"en","rule":"scope",
      "flag":["I tested Linux.","It works everywhere."],
      "allow":["I tested Linux.","Other platforms remain untested."]}]

Only the target and rule are scored. The normal audit runs on the entire
draft. Unlabelled checks count toward cost and do not count toward accuracy.
The two targets in a pair must both be correct to count as a correct pair.

- The default is a plan for local:builtin. Use --offline to execute without
  HTTP. --offline --dry-run plans only. --local also permits explicit Ollama.
- builtin applies deterministic rules for shipped presets. Its scores are
  heuristics. For custom prompts, register a decision model or select another
  provider explicitly. Use --provider ollama --dry-run to plan without a server.
- Use --allow-cloud and name a cloud provider to permit sending test drafts.
  Never combine --allow-cloud with --offline, --dry-run or --local.
- For eval, --profile NAME selects a registered local model. Alternatively
  use --provider NAME and --model NAME to select one backend. For benchmark
  use --providers NAME[:MODEL],NAME[:MODEL]. No automatic fallback.
- --max-questions 1024 and --max-requests 256 are aggregate ceilings across
  backends and repetitions. Every draft is planned before inference starts.
- --repeat 1..10 measures prediction changes between consecutive runs.
- --min-f1 and --min-pair gate each backend's aggregate scores (0..1).
- --json is the default. --all includes per-target details without text.
- Exit 0 completed or planned, 1 quality gate missed, 2 error or incomplete.
  A planned result provides no quality assessment. See EVAL.md for details.`
}

type evalOptions struct {
	preset, cases, selection, model string
	local, offline, cloud, dry, all bool
	repeats, maxQ, maxR             int
	minF1, minPair                  float64
}

func parseEvalFlags(command string, args []string) (evalOptions, error) {
	var o evalOptions
	var profile string
	f := flag.NewFlagSet(command, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.StringVar(&o.preset, "p", "security-report", "")
	f.StringVar(&o.preset, "preset", "security-report", "")
	f.StringVar(&o.cases, "cases", "", "")
	if command == "eval" {
		f.StringVar(&o.selection, "provider", "", "")
		f.StringVar(&o.model, "model", "", "")
		f.StringVar(&profile, "profile", "", "")
	} else if command == "benchmark" {
		f.StringVar(&o.selection, "providers", "", "")
	} else {
		return o, errors.New("unknown evaluation command")
	}
	f.BoolVar(&o.local, "local", false, "")
	f.BoolVar(&o.offline, "offline", false, "")
	f.BoolVar(&o.cloud, "allow-cloud", false, "")
	f.BoolVar(&o.dry, "dry-run", false, "")
	f.BoolVar(&o.all, "all", false, "")
	machine := f.Bool("json", true, "")
	f.IntVar(&o.repeats, "repeat", 1, "")
	f.IntVar(&o.maxQ, "max-questions", 1024, "")
	f.IntVar(&o.maxR, "max-requests", 256, "")
	f.Float64Var(&o.minF1, "min-f1", 0, "")
	f.Float64Var(&o.minPair, "min-pair", 0, "")
	if e := f.Parse(args); e != nil {
		if e == flag.ErrHelp {
			return o, e
		}
		return o, errors.New("invalid evaluation flags, see dcl help eval")
	}
	used := map[string]bool{}
	f.Visit(func(x *flag.Flag) { used[x.Name] = true })
	if used["p"] && used["preset"] {
		return o, errors.New("use one preset option")
	}
	for _, name := range []string{"p", "preset", "cases", "provider", "providers", "model", "profile"} {
		if used[name] && strings.TrimSpace(f.Lookup(name).Value.String()) == "" {
			return o, errors.New("empty evaluation option")
		}
	}
	if used["profile"] {
		if used["provider"] || used["model"] {
			return o, errors.New("--profile is incompatible with --provider and --model")
		}
		o.selection, o.model = "local", profile
	}
	if f.NArg() > 1 || f.NArg() == 1 && o.cases != "" || !*machine {
		return o, errors.New("expected JSON output and at most one case file")
	}
	if f.NArg() == 1 {
		o.cases = f.Arg(0)
		if strings.TrimSpace(o.cases) == "" {
			return o, errors.New("empty case file argument")
		}
	}
	if o.cases == "-" && o.preset == "-" {
		return o, errors.New("stdin cannot supply both preset and cases")
	}
	if o.repeats < 1 || o.repeats > 10 || o.maxQ < 1 || o.maxQ > 65536 || o.maxR < 1 || o.maxR > 4096 {
		return o, errors.New("expected repeat 1..10, max-questions 1..65536, max-requests 1..4096")
	}
	for _, v := range []float64{o.minF1, o.minPair} {
		if math.IsNaN(v) || v < 0 || v > 1 {
			return o, errors.New("quality thresholds must be numbers from 0 to 1")
		}
	}
	if o.cloud && (o.local || o.offline || o.dry) || o.local && (o.dry || o.offline) {
		return o, errors.New("incompatible evaluation modes, use --dry-run for plans, --offline, --local or --allow-cloud for execution")
	}
	if o.selection == "" {
		if o.cloud {
			return o, errors.New("--allow-cloud requires explicit cloud provider selection")
		}
		o.selection = "local"
		// Only explicitly selected legacy model names may contact Ollama.
		if o.local && acceptModel(o.model) {
			o.selection = "ollama"
		}
		if !o.local && !o.offline {
			o.dry = true
		}
	} else if !o.dry && !o.local && !o.offline && !o.cloud {
		return o, errors.New("with an explicit provider select --dry-run, --offline, --local or --allow-cloud")
	}
	if command == "eval" && strings.ContainsAny(o.selection, ",:") {
		return o, errors.New("eval accepts one provider name, use --model to select its model")
	}
	return o, nil
}

func (o evalOptions) policies(p Preset) ([]Policy, error) {
	names := strings.Split(o.selection, ",")
	if len(names) > 8 {
		return nil, errors.New("at most eight benchmark backends")
	}
	var policies []Policy
	hasCloud := false
	seen := map[string]bool{}
	for _, name := range names {
		prov, model, both := strings.Cut(strings.TrimSpace(name), ":")
		switch prov {
		case "local", "ollama", "openai", "google", "jev":
		default:
			return nil, errors.New("choose local, ollama, openai, google or jev")
		}
		if o.offline && prov != "local" {
			return nil, fault("provider_permission", "permission", "--offline accepts only local models")
		}
		if prov != "ollama" && prov != "local" {
			hasCloud = true
			if !o.dry && !o.cloud {
				return nil, fault("provider_permission", "permission", "cloud evaluation requires --allow-cloud and explicit provider selection")
			}
		}
		if !both {
			model = o.model
			if model == "" {
				model = defaultModel(prov)
			}
		}
		if model == "" || seen[prov+":"+model] {
			return nil, errors.New("missing or duplicate benchmark model")
		}
		seen[prov+":"+model] = true
		pol := defaultPolicy(p)
		pol.Provider = prov
		pol.Model = model
		pol.ModelDigest = ""
		if prov == "local" {
			if err := bindLocal(&pol); err != nil {
				return nil, err
			}
		}
		pol.MaxRequests = min(o.maxR, 32)
		pol.MaxQuestions = min(o.maxQ, 1024)
		if err := pol.validate(); err != nil {
			return nil, err
		}
		policies = append(policies, pol)
	}
	if o.cloud && !hasCloud {
		return nil, errors.New("--allow-cloud requires a cloud provider, use --offline for local models or --local for Ollama")
	}
	return policies, nil
}

type evalPair struct {
	ID    string   `json:"id"`
	Rule  string   `json:"rule"`
	Lang  string   `json:"lang"`
	Flag  []string `json:"flag"`
	Allow []string `json:"allow"`
}

type evalItem struct {
	id, lang, rule, src string
	start               int
	expected            bool
	threshold           float64
}

var evalLang = regexp.MustCompile(`^[A-Za-z]{2,8}(-[A-Za-z0-9]{1,8}){0,3}$`)

func loadEvalItems(p Preset, cases string) ([]evalItem, string, error) {
	const limit = 1024 * 1024
	b := builtInEvalPairs
	var err error
	switch cases {
	case "":
	case "-":
		b, err = bounded(os.Stdin, limit)
	default:
		b, err = readPath(cases, limit)
	}
	if err != nil {
		return nil, "", err
	}
	var pairs []json.RawMessage
	if !uniqueJSON(b) || json.Unmarshal(b, &pairs) != nil || len(pairs) < 1 || len(pairs) > 256 {
		return nil, "", errors.New("expected a JSON array of 1..256 labelled pairs, see dcl help eval")
	}
	seen := map[string]bool{}
	checks := map[string]Rule{}
	for _, r := range p.Checks {
		checks[r.ID] = r
	}
	var items []evalItem
	for i, raw := range pairs {
		var pair evalPair
		if fields, ok := checkedFields(raw, "id", "rule", "lang", "flag", "allow"); !ok || len(fields) != 5 || json.Unmarshal(raw, &pair) != nil {
			return nil, "", fmt.Errorf("invalid labelled pair at index %d, expected id, rule, lang, flag and allow", i)
		}
		if !idRE.MatchString(pair.ID) || seen[pair.ID] || !evalLang.MatchString(pair.Lang) {
			return nil, "", fmt.Errorf("invalid or duplicate ID or invalid language at pair %d", i)
		}
		seen[pair.ID] = true
		check, ok := checks[pair.Rule]
		if !ok {
			return nil, "", fmt.Errorf("pair %d references a rule outside this preset, provide matching --cases", i)
		}
		unit := check.Unit
		if unit == "" {
			unit = p.Unit
		}
		for j, parts := range [][]string{pair.Flag, pair.Allow} {
			if len(parts) < 1 || len(parts) > 512 {
				return nil, "", fmt.Errorf("pair %d needs nonempty flag and allow arrays", i)
			}
			for _, u := range parts {
				if strings.TrimSpace(u) == "" || strings.ContainsRune(u, 0) {
					return nil, "", fmt.Errorf("empty or invalid text in pair %d", i)
				}
			}
			sep := "\n"
			if unit == "paragraph" {
				sep = "\n\n"
			}
			src := strings.Join(parts, sep)
			if len(src) > 32768 {
				return nil, "", fmt.Errorf("pair %d exceeds 32 KiB per draft", i)
			}
			target := parts[len(parts)-1]
			spans, err := split(src, unit, "")
			if err != nil || len(spans) != len(parts) {
				return nil, "", fmt.Errorf("pair %s needs one %s per item", pair.ID, unit)
			}
			for n, span := range spans {
				if span.Text != parts[n] {
					return nil, "", fmt.Errorf("check whitespace and unit boundaries in pair %s", pair.ID)
				}
			}
			items = append(items, evalItem{pair.ID, pair.Lang, pair.Rule, src, len(src) - len(target), j == 0, check.Threshold})
		}
		if items[len(items)-1].src == items[len(items)-2].src {
			return nil, "", fmt.Errorf("pair %d has identical drafts with opposite labels", i)
		}
	}
	return items, hash(b), nil
}

func evalTarget(r Report, x evalItem, needScore bool) (Result, string, error) {
	for _, row := range r.Rows {
		if row.Start != x.start || row.End != len(x.src) {
			continue
		}
		for _, v := range row.Results {
			if v.Rule == x.rule {
				if needScore && (v.Status == "" || math.IsNaN(v.Probability) || v.Probability < 0 || v.Probability > 1) {
					return Result{}, "", errors.New("invalid evaluation probability")
				}
				return v, row.ID, nil
			}
		}
	}
	return Result{}, "", fmt.Errorf("pair %s has no exact labelled target for rule %s, check unit boundaries", x.id, x.rule)
}

type evalPlan struct {
	Questions    int   `json:"questions"`
	Requests     int   `json:"requests"`
	BodyBytes    int64 `json:"body_bytes"`
	LocalBatches int   `json:"local_batches,omitempty"`
}
type evalResult struct {
	Provider    string `json:"provider"`
	Model       string `json:"model"`
	PolicyHash  string `json:"policy_sha256"`
	ModelDigest string `json:"model_digest,omitempty"`
	ScoreKind   string `json:"score_kind"`
	evalPlan
	Metrics *evalMetrics      `json:"metrics,omitempty"`
	Timing  *evalTiming       `json:"timing,omitempty"`
	Tokens  *evalTokens       `json:"usage,omitempty"`
	Targets []evalTargetScore `json:"targets,omitempty"`
	Passed  *bool             `json:"meets_thresholds,omitempty"`
}

type evalReport struct {
	Schema       int     `json:"schema_version"`
	Command      string  `json:"command"`
	Status       string  `json:"status"`
	Preset       string  `json:"preset"`
	CaseHash     string  `json:"cases_sha256"`
	Pairs        int     `json:"pairs"`
	Labelled     int     `json:"labelled_targets_per_repeat"`
	Repeats      int     `json:"repeats"`
	MaxQuestions int     `json:"max_questions"`
	MaxRequests  int     `json:"max_requests"`
	MinF1        float64 `json:"min_f1"`
	MinPair      float64 `json:"min_pair"`
	evalPlan
	Results []evalResult `json:"results"`
}

type evalPlanFn func(string, Policy) (Report, error)
type evalRunFn func(context.Context, string, Policy) (Report, error)

// Preflight every provider and both sides of every pair before the first paid call.
// Inference failures abort the comparison rather than diluting its denominator.
func conductEval(ctx context.Context, command string, o evalOptions, p Preset, plan evalPlanFn, run evalRunFn) (evalReport, error) {
	var output evalReport
	policies, e := o.policies(p)
	if e != nil {
		return output, e
	}
	items, digest, e := loadEvalItems(p, o.cases)
	if e != nil {
		return output, e
	}
	output = evalReport{Schema: 1, Command: command, Status: "planned", Preset: p.Name, CaseHash: digest,
		Pairs: len(items) / 2, Labelled: len(items), Repeats: o.repeats,
		MaxQuestions: o.maxQ, MaxRequests: o.maxR, MinF1: o.minF1, MinPair: o.minPair}
	plans := make([][]evalPlan, len(policies))
	for i, pol := range policies {
		res := evalResult{Provider: pol.Provider, Model: pol.Model, PolicyHash: pol.fingerprint(), ModelDigest: pol.ModelDigest}
		for _, x := range items {
			if err := ctx.Err(); err != nil {
				return evalReport{}, err
			}
			r, err := plan(x.src, pol)
			if err != nil {
				return output, fmt.Errorf("planning %s/%s: %w", pol.Provider, x.id, err)
			}
			if res.ScoreKind == "" {
				res.ScoreKind = r.ScoreKind
			}
			if r.Plans == nil || r.Questions < 1 || r.Requests < 0 || r.Plans.BodyBytes < 0 || r.Plans.LocalBatches < 0 ||
				pol.Provider == "local" && (r.Requests != 0 || r.Plans.BodyBytes != 0) || r.ScoreKind == "" || r.ScoreKind != res.ScoreKind {
				return evalReport{}, fault("invalid_plan", "plan", "invalid evaluation plan")
			}
			if _, _, err = evalTarget(r, x, false); err != nil {
				return output, err
			}
			planned := evalPlan{Questions: r.Questions, Requests: r.Requests, BodyBytes: int64(r.Plans.BodyBytes), LocalBatches: r.Plans.LocalBatches}
			plans[i] = append(plans[i], planned)
			res.Questions += o.repeats * r.Questions
			res.Requests += o.repeats * r.Requests
			res.BodyBytes += int64(o.repeats) * planned.BodyBytes
			res.LocalBatches += o.repeats * planned.LocalBatches
		}
		output.Questions += res.Questions
		output.Requests += res.Requests
		output.BodyBytes += res.BodyBytes
		output.LocalBatches += res.LocalBatches
		output.Results = append(output.Results, res)
	}
	if output.Questions > o.maxQ || output.Requests > o.maxR {
		return output, budgetError(output.Questions, output.Requests, o.maxQ, o.maxR)
	}
	if o.dry {
		return output, nil
	}
	// Let Ctrl-C interrupt stdin normally. Once running, cancel the active
	// request or worker and give its session a chance to shut down.
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	output.Status = "completed"
	for i, pol := range policies {
		res := &output.Results[i]
		err := res.measureSession(ctx, pol, items, plans[i], o, run)
		if err != nil {
			return evalReport{}, fmt.Errorf("evaluation %s: %w", pol.Provider, err)
		}
		if err := ctx.Err(); err != nil {
			return evalReport{}, err
		}
		if !*res.Passed {
			output.Status = "below_threshold"
		}
	}
	return output, nil
}

func evalCmd(command string, args []string) (int, error) {
	o, e := parseEvalFlags(command, args)
	if e == flag.ErrHelp {
		_, e = fmt.Fprintln(os.Stdout, evalHelp())
		return 0, e
	}
	if e != nil {
		return 2, e
	}
	p, e := loadPreset(o.preset)
	if e != nil {
		return 2, e
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()
	out, e := conductEval(ctx, command, o, p, planDraft, runDraft)
	if e != nil {
		return 2, e
	}
	if e = json.NewEncoder(os.Stdout).Encode(out); e != nil {
		return 2, errors.New("cannot write evaluation result")
	}
	if out.Status == "below_threshold" {
		return 1, nil
	}
	return 0, nil
}
