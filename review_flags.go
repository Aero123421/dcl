package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const topCommands = "scan check tui init completion diff preset model policy gate eval benchmark usage auth doctor providers version help capabilities schema demo session setup"
const modelOptions = "--provider --model --prompt --prompt-file --window --step --context --min-window --threshold --refine --format --max-questions --max-requests"

type viewFlags struct {
	watch, resume, summary, quiet, html, changed, staged, progress, plan, advisor bool
	since, preset, confirm                                                        string
	inRate, outRate                                                               float64
}

func projectFile() string {
	d, _ := os.Getwd()
	for d != "" {
		f := filepath.Join(d, ".dcl.json")
		if _, e := os.Lstat(f); !os.IsNotExist(e) {
			return f
		}
		if _, e := os.Stat(filepath.Join(d, ".git")); e == nil || filepath.Dir(d) == d {
			break
		}
		d = filepath.Dir(d)
	}
	return ""
}

func initCmd(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("usage: dcl init")
	}
	f, e := os.OpenFile(".dcl.json", os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	_, e = f.WriteString("{\n  \"format\": \"plain\",\n  \"threshold\": 0.8\n}\n")
	if err := f.Close(); err != nil {
		return err
	}
	if e == nil {
		fmt.Println("Created .dcl.json")
	}
	return e
}

func reviewFlags(args []string) (scanOptions, viewFlags, []string, error) {
	var o scanOptions
	var v viewFlags
	var paths, flags []string
	fail := func(s string) (scanOptions, viewFlags, []string, error) { return o, v, nil, fmt.Errorf("%s", s) }
	opts := map[string]string{}
	if f := projectFile(); f != "" && !slices.Contains(args, "--no-config") {
		data, e := readPath(f, presetLimit)
		var cfg map[string]any
		if e != nil || !uniqueJSON(data) || json.Unmarshal(data, &cfg) != nil || cfg == nil {
			return fail("invalid .dcl.json")
		}
		if cfg["preset"] != nil && cfg["prompt"] != nil {
			return fail("choose prompt or preset in .dcl.json")
		}
		for k, x := range cfg {
			if !slices.Contains(strings.Fields("--format --threshold --window --step --min-window --context --refine --prompt --model --preset"), "--"+k) {
				return fail("unsupported project setting: " + k)
			}
			switch x.(type) {
			case string, float64:
			default:
				return fail("invalid project setting: " + k)
			}
			if k == "preset" && !idRE.MatchString(fmt.Sprint(x)) {
				return fail("project preset must be a registered name")
			}
			opts["--"+k] = fmt.Sprint(x)
		}
	}
	literalPaths := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			literalPaths = true
			paths = append(paths, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			paths = append(paths, a)
			continue
		}
		k, x, has := strings.Cut(a, "=")
		if slices.Contains(strings.Fields(modelOptions+" --since --confirm-files --preset -p --input-per-million --output-per-million"), k) {
			if !has {
				i++
				if i >= len(args) {
					return fail("missing value for " + k)
				}
				x = args[i]
			}
			if x == "" {
				return fail("empty " + k)
			}
			if k == "-p" {
				k = "--preset"
			}
			switch k {
			case "--confirm-files":
				v.confirm = x
			case "--since":
				v.since = x
			case "--input-per-million", "--output-per-million":
				rate, err := strconv.ParseFloat(x, 64)
				if err != nil || rate < 0 || rate > 1e9 || math.IsNaN(rate) {
					return fail("invalid token rate")
				}
				if k == "--input-per-million" {
					v.inRate = rate
				} else {
					v.outRate = rate
				}
			default:
				if k == "--prompt" || k == "--prompt-file" || k == "--preset" {
					delete(opts, "--prompt")
					delete(opts, "--preset")
					delete(opts, "--prompt-file")
				}
				if k == "--model" || k == "--provider" {
					v.advisor = true
				}
				opts[k] = x
			}
			continue
		}
		switch a {
		case "--staged":
			v.staged = true
		case "--changed":
			v.changed = true
		case "--summary":
			v.summary = true
		case "--watch":
			v.watch = true
		case "--quiet", "-q":
			v.quiet = true
		case "--html":
			v.html = true
		case "--progress":
			v.progress = true
		case "--resume":
			v.resume = true
		case "--suggest":
			v.plan = true
		case "--no-config":
		case "--text", "--dry-run", "--allow-cloud", "--local", "--offline", "--json":
			flags = append(flags, a)
		default:
			return fail("unknown option " + a + ", see dcl help")
		}
	}
	// The shell discards quoting. Only infer a criterion when the second
	// argument is prose and cannot be an existing path.
	if !literalPaths && len(paths) == 2 && opts["--prompt"] == "" && opts["--prompt-file"] == "" && opts["--preset"] == "" && positionalCriterion(paths[0], paths[1]) {
		opts["--prompt"] = criterionQuestion(paths[1])
		paths = paths[:1]
	}
	if name := opts["--preset"]; name != "" {
		v.preset = name
		delete(opts, "--preset")
	}
	if opts["--prompt"] != "" || opts["--prompt-file"] != "" || v.preset != "" {
		if opts["--model"] == "" && opts["--provider"] == "" && !slices.Contains(flags, "--local") {
			names := localModelNames()
			if len(names) == 2 {
				opts["--model"] = names[1]
			} else if v.plan || slices.Contains(flags, "--dry-run") {
				opts["--model"] = "laya"
			} else {
				return fail(tr("独自の判定にはモデルが必要です。dcl model install laya で導入するか、質問を省いて組み込み検査を実行してください。", "choose --model NAME for custom questions (dcl model install laya), or preview with --suggest"))
			}
		}
	}
	if slices.Contains(flags, "--local") {
		v.advisor = true
	}
	if v.plan && !v.advisor {
		flags = append(flags, "--dry-run")
	}
	for k, x := range opts {
		flags = append(flags, k+"="+x)
	}
	o, e := parseScan(append(flags, "-"))
	if e != nil {
		return fail(e.Error())
	}
	if v.html && (o.json || v.quiet || v.watch || v.summary || o.dry) || v.quiet && o.json {
		return fail("choose a single output mode")
	}
	if v.watch && (v.staged || v.changed || v.since != "" || slices.Contains(paths, "-") || o.dry || isCloud(Policy{Provider: o.provider})) {
		return fail("watch requires local files and local execution")
	}
	return o, v, paths, nil
}

func positionalCriterion(source, candidate string) bool {
	if source != "-" {
		st, err := os.Stat(source)
		if err != nil || !st.Mode().IsRegular() {
			return false
		}
	}
	// Windows rejects question marks in filenames before checking existence.
	if _, err := os.Lstat(candidate); !os.IsNotExist(err) && !(runtime.GOOS == "windows" && strings.Contains(candidate, "?")) {
		return false
	}
	if strings.ContainsAny(candidate, "/\\") || filepath.Ext(candidate) != "" || strings.TrimSpace(candidate) == "" {
		return false
	}
	return strings.ContainsAny(candidate, " 　?？") || strings.IndexFunc(candidate, func(r rune) bool { return unicode.In(r, unicode.Hiragana) }) >= 0
}
