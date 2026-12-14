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
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/charmbracelet/x/term"
)

func emit(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(v)
}

func run(args []string) (int, error) {
	if len(args) == 0 || len(args) == 2 && args[0] == "--lang" || len(args) == 1 && strings.HasPrefix(args[0], "--lang=") {
		if _, e := selectLang(args); e != nil {
			return 2, e
		}
		// Never go interactive in an agent's pipe or when CI is requested.
		if term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd()) && term.IsTerminal(os.Stderr.Fd()) && os.Getenv("CI") == "" && os.Getenv("TERM") != "dumb" {
			return homeCmd()
		}
		return 0, helpCmd(nil)
	}
	if args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		return 0, helpCmd(args[1:])
	}
	if args[0] == "version" || args[0] == "--version" {
		return 0, emit(map[string]any{"cli": cliVersion, "engine": engineVersion, "preset_version": 1, "report_version": 2})
	}
	switch args[0] {
	case "__complete":
		for _, s := range completions(args[1:]) {
			fmt.Println(s)
		}
		return 0, nil
	case "completion":
		return 0, completionCmd(args[1:])
	case "init":
		return 0, initCmd(args[1:])
	case "scan":
		return scanCmd(args[1:])
	case "capabilities":
		return 0, capabilities(args[1:])
	case "schema":
		return 0, schemaCmd(args[1:])
	case "auth":
		return 0, authCmd(args[1:])
	case "providers":
		return 0, providersCmd(args[1:])
	case "doctor":
		return 0, doctorCmd(args[1:])
	case "model":
		return 0, modelCmd(args[1:])
	case "session":
		return 0, sessionCmd(args[1:])
	case "tui":
		return 0, tuiCmd(args[1:])
	case "eval", "benchmark":
		return evalCmd(args[0], args[1:])
	case "usage":
		return usageCmd(args[1:])
	case "diff":
		return draftDiff(args[1:])
	case "preset":
		return 0, presetCmd(args[1:])
	case "setup":
		if len(args) != 1 {
			return 2, errors.New("setup takes no arguments")
		}
		return 0, tuiCmd(nil)
	case "policy":
		if len(args) == 3 && args[1] == "hash" {
			pol, e := getPolicy(args[2])
			if e != nil {
				return 2, e
			}
			_, e = fmt.Fprintln(os.Stdout, pol.fingerprint())
			return 0, e
		}
		fallthrough
	case "check", "demo", "gate":
		return auditCommand(args[0], args[1:])
	default:
		return reviewCmd(args)
	}
}

func auditCommand(command string, args []string) (int, error) {
	demo, dump, gate := command == "demo", command == "policy", command == "gate"
	f := flag.NewFlagSet(command, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	machine := f.Bool("json", true, "")
	var show, all, revised, focus, dry, local, cloud, allowEvidence, offline bool
	var profile string
	var unit, target, path, expected, evidence, protect, numbers, reuse string
	pol := defaultPolicy(Preset{})
	preset := "security-report"
	if !dump {
		f.BoolVar(&show, "text", false, "")
		f.BoolVar(&all, "all", false, "")
	}
	if demo {
		f.BoolVar(&revised, "after", false, "")
		f.BoolVar(&focus, "focus", false, "")
	} else {
		if !gate {
			f.StringVar(&preset, "p", preset, "")
			f.StringVar(&unit, "unit", "", "")
			f.StringVar(&pol.Format, "format", pol.Format, "")
			f.StringVar(&pol.Provider, "provider", pol.Provider, "")
			f.StringVar(&pol.Model, "model", "", "")
			f.StringVar(&profile, "profile", "", "")
			f.StringVar(&pol.ModelDigest, "model-digest", "", "")
			f.IntVar(&pol.MaxRequests, "max-requests", pol.MaxRequests, "")
			f.IntVar(&pol.MaxQuestions, "max-questions", pol.MaxQuestions, "")
			f.StringVar(&numbers, "protect-numbers-from", "", "")
			f.StringVar(&protect, "protect-from", "", "")
		}
		f.StringVar(&evidence, "evidence", "", "")
		if !dump {
			f.StringVar(&path, "policy", "", "")
			f.StringVar(&expected, "expect-policy", "", "")
			f.BoolVar(&local, "local", false, "")
			f.BoolVar(&offline, "offline", false, "")
			f.BoolVar(&cloud, "allow-cloud", false, "")
			f.BoolVar(&allowEvidence, "allow-cloud-evidence", false, "")
			if !gate {
				f.StringVar(&target, "bytes", "", "")
				f.StringVar(&reuse, "reuse", "", "")
				f.BoolVar(&dry, "dry-run", false, "")
			}
		}
	}
	if err := f.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0, topicHelp([]string{command})
		}
		return 2, errors.New("invalid flags, see dcl help " + command)
	}
	used := map[string]bool{}
	empty := false
	f.Visit(func(x *flag.Flag) {
		used[x.Name] = true
		if x.Value.String() == "" {
			empty = true
		}
	})
	if used["profile"] {
		if used["provider"] || used["model"] || path != "" {
			return 2, fault("policy_override", "policy", "--profile selects one local model; do not combine it with --policy, --provider or --model")
		}
		pol.Provider, pol.Model = "local", profile
		used["model"] = true
	}
	if offline {
		if local || cloud || allowEvidence {
			return 2, fault("execution_mode", "permission", "--offline cannot be combined with network permissions or --local")
		}
		local = !dry
	}
	if !*machine || empty {
		return 2, errors.New("expected nonempty options and JSON output")
	}
	if (demo || dump) && f.NArg() != 0 {
		return 2, errors.New("command takes no draft")
	}
	if demo {
		if revised && focus {
			return 2, errors.New("incompatible demo flags")
		}
		p, e := loadPreset(preset)
		if e != nil {
			return 2, e
		}
		if focus {
			p.Unit = "range"
		}
		pol.Provider = "fixture"
		pol.Model = "fixture-v1"
		pol.Preset = p
		src, u, grid := fixture(revised, focus)
		rep := report(src, p, u, grid, "demo", pol.Model, 0, true)
		rep.Schema = 2
		rep.Provider = pol.Provider
		rep.ScoreKind = "fixture"
		rep.PolicyHash = pol.fingerprint()
		for i := range rep.Rows {
			for j := range rep.Rows[i].Results {
				rep.Rows[i].Results[j].Kind = "rule"
			}
		}
		summarize(&rep)
		rep.Complete = false
		rep.Reason = "fixture"
		return writeReport(rep, all, show)
	}
	if !dump {
		if f.NArg() != 1 {
			return 2, errors.New("expected one draft path or - after all flags")
		}
		if gate && (path == "" || !validDigest(expected)) {
			return 2, fault("pin_required", "policy", "gate requires --policy and a trusted --expect-policy SHA-256")
		}
		if dry && (local || cloud || allowEvidence) || !dry && local == cloud {
			return 2, fault("execution_mode", "permission", "choose --dry-run, --offline, --local, or --allow-cloud")
		}
		if allowEvidence && (!cloud || evidence == "") {
			return 2, fault("evidence_permission", "permission", "--allow-cloud-evidence needs --allow-cloud and --evidence")
		}
		if target != "" && (path != "" || expected != "" || unit != "" || evidence != "" || reuse != "" || numbers != "" || protect != "") {
			return 2, errors.New("a focused probe cannot be combined with pins, unit overrides, evidence or reuse")
		}
		if preset == "-" && f.Arg(0) == "-" {
			return 2, errors.New("stdin can supply either the preset or the draft")
		}
	}
	var e error
	if path != "" {
		for _, key := range []string{"p", "unit", "format", "provider", "model", "model-digest", "max-requests", "max-questions", "protect-numbers-from", "protect-from"} {
			if used[key] {
				return 2, fault("policy_override", "policy", "cannot override a loaded policy")
			}
		}
		pol, e = getPolicy(path)
		if e != nil {
			return 2, e
		}
		if evidence != "" && pol.EvidenceHash == "" {
			return 2, fault("unbound_evidence", "policy", "regenerate policy with --evidence before supplying evidence")
		}
	} else {
		if !used["provider"] && !used["profile"] && local && !offline && acceptModel(pol.Model) {
			pol.Provider = "ollama"
		}
		if !used["model"] {
			pol.Model = defaultModel(pol.Provider)
		}
		if pol.Format == "txt" {
			pol.Format = "plain"
		}
		if pol.Provider == "local" && pol.Model == "builtin" && !used["max-questions"] {
			pol.MaxQuestions = questionLimit
		}
		if used["model-digest"] {
			pol.ModelDigest = strings.TrimPrefix(strings.ToLower(pol.ModelDigest), "sha256:")
			if !validDigest(pol.ModelDigest) {
				return 2, errors.New("expected SHA-256 model digest")
			}
		}
		pol.Preset, e = loadPreset(preset)
		if e != nil {
			return 2, e
		}
		if unit != "" {
			pol.Preset.Unit = unit
			for i := range pol.Preset.Checks {
				pol.Preset.Checks[i].Unit = ""
			}
		}
		if numbers != "" {
			b, err := readPath(numbers, draftLimit)
			if err != nil {
				return 2, fault("numbers_input", "input", "cannot read original numeric reference")
			}
			pol.NumbersHash = numbersDigest(string(b))
		}
		if protect != "" {
			pol.ProtectedHash, e = protectPin(protect)
			if e != nil {
				return 2, e
			}
		}
		if e = pol.validate(); e != nil {
			return 2, e
		}
	}

	if offline && pol.Provider != "local" {
		return 2, fault("provider_permission", "permission", "--offline requires a directly loaded local model")
	}
	if !dump && !dry {
		if local == isCloud(pol) {
			return 2, fault("provider_permission", "permission", "use --offline for local models, --local for Ollama and --allow-cloud for cloud providers")
		}
		if cloud && evidence != "" && !allowEvidence {
			return 2, fault("evidence_permission", "permission", "sharing evidence requires --allow-cloud-evidence in addition to --allow-cloud")
		}
	}
	if pol.Provider == "local" {
		if path != "" && pol.ModelDigest == "" && pol.Model != "builtin" {
			return 2, fault("pin_required", "policy", "local model must be pinned by the policy; regenerate with dcl policy")
		}
		if path == "" {
			if e = bindLocal(&pol); e != nil {
				return 2, e
			}
		}
	}
	ev, e := loadEvidence(evidence)
	if e != nil {
		return 2, e
	}
	if path == "" {
		pol.EvidenceHash = ev.Hash
	}
	if pol.EvidenceHash != "" && ev.Hash == "" || ev.Hash == "" && slices.ContainsFunc(pol.Preset.Checks, func(x Rule) bool { return x.Context == "evidence" }) {
		return 2, fault("missing_evidence", "evidence", "supply the required --evidence FILE")
	}
	if pol.Provider == "local" && pol.Model == "builtin" {
		if e = builtinValidate(pol, ev.Hash != ""); e != nil {
			return 2, e
		}
	}
	if dump {
		return 0, emit(pol)
	}
	if expected != "" && expected != pol.fingerprint() {
		return 2, fault("policy_mismatch", "policy", "policy fingerprint mismatch")
	}
	if gate && ev.Hash == "" && !slices.ContainsFunc(pol.Preset.Checks, func(r Rule) bool { return action(r) == "block" }) {
		return 2, fault("no_blocking_rules", "policy", "a final gate needs a blocking rule or evidence")
	}
	prior, e := reuseScores(reuse, pol, ev)
	if e != nil {
		return 2, e
	}
	var raw []byte
	if f.Arg(0) == "-" {
		raw, e = bounded(os.Stdin, draftLimit)
	} else {
		raw, e = readPath(f.Arg(0), draftLimit)
	}
	if e != nil {
		return 2, e
	}
	out, e := prepare(string(raw), pol, runOptions{ev: ev, focus: target, reuse: prior, gate: gate})
	if e != nil {
		return 2, e
	}
	rep := out.report
	if !dry {
		ctx, interrupt := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer interrupt()
		ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		rep, e = live(ctx, pol, out)
		if e != nil {
			return 2, e
		}
	}
	return writeReport(rep, all, show)
}

func writeReport(rep Report, all, show bool) (int, error) {
	redact(&rep, all, show)
	if e := json.NewEncoder(os.Stdout).Encode(rep); e != nil {
		return 2, errors.New("output failed")
	}
	switch rep.Status {
	case "revise":
		return 1, nil
	case "incomplete":
		return 2, nil
	}
	return 0, nil
}

func main() {
	if len(os.Args) == 4 && os.Args[1] == "__local_worker" {
		os.Exit(nativeWorker(os.Args[2], os.Args[3]))
	}
	code, err := run(os.Args[1:])
	if err != nil {
		_ = json.NewEncoder(os.Stderr).Encode(errorJSON(err))
		code = 2
		var f *failure
		if errors.As(err, &f) && f.Exit == 1 {
			code = 1
		}
	}
	os.Exit(code)
}
