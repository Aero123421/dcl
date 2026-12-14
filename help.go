package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

const usage = `dcl  /  ` + cliVersion + `   decision checks for writing agents

  dcl [--lang ja|en]              home screen
  dcl FILE... | - [--watch] [--summary | --json | --html | --quiet]
  dcl --staged | --changed | --since REV
  dcl init | completion install | completion uninstall
  dcl diff OLD NEW
  dcl help review                 everyday workflow and model options

  dcl tui [--keys] [--lang ja|en] [--policy FILE] [--report FILE] [--light | --simple]
  dcl scan [--text] [--json] FILE|-   locate passages, including unpunctuated prose
  dcl check --offline --text examples/before.txt
  dcl model list | install laya | add NAME ... | inspect NAME [--verify]
  dcl session --offline --stdio [--model NAME] [-p PRESET]
  dcl help preset [--lang ja|en] [--json]    build a preset from research
  dcl help scan|check|gate|evidence|eval [--json]
  dcl capabilities --json
  dcl schema preset|evidence|report|scan|policy|error
  dcl preset template [--name NAME] [--unit UNIT]
  dcl preset validate|ensure|add FILE.json|-
  dcl preset list | show NAME | export NAME | remove NAME --yes
  dcl demo [--after | --focus] [--all] [--text]
  dcl check (--dry-run | --offline | --local | --provider NAME --allow-cloud) [options] FILE
  dcl policy [options]            write a resolved policy to stdout
  dcl policy hash FILE            print the normalized policy SHA-256
  dcl gate --policy FILE --expect-policy HEX (--offline | --local | --allow-cloud) FILE
  dcl eval | benchmark            exercise labelled pairs, offline by default
  ` + diffSyntax + `
  ` + usageSyntax + `
  dcl providers | doctor [--local] | auth status | version
  ` + authHelp + `

Direct review accepts flags anywhere. For scan, check and gate put flags before FILE.
0 pass or plan, 1 revise or failed eval target, 2 incomplete or error.
Only a successful live gate is a final audit. Run dcl help check for options.`

const helpCheck = `# dcl check
    dcl check --dry-run [--all] [options] FILE|-
    dcl check --offline [--model NAME] [options] FILE|-
    dcl check --provider ollama --local [options] FILE|-
    dcl check --provider NAME --allow-cloud [options] FILE|-
    dcl check --policy FILE (--offline | --local | --allow-cloud | --dry-run) [options] FILE|-

--offline uses local files only. Without --model, the built-in engine scores
the two bundled presets by fixed rules (score_kind=heuristic). For custom
questions, install a real model with dcl model install laya, then use
--offline --model laya. Decision model scores are P(yes). No automatic fallback.
Use --all for every result and percentage. Use --text only with permission
to expose original excerpts. Place every option before the draft path.

    -p NAME|FILE.json|-       default security-report
    --unit UNIT               override all units (sentence, clause, line, paragraph, document)
    --format auto|markdown|plain|txt   default auto, independent of extension
    --provider NAME           local (default), openai, google, jev, ollama
    --model NAME              provider-specific, see dcl providers
    --profile NAME            shorthand for --provider local --model NAME
    --model-digest SHA256     verify the local or Ollama model identity
    --max-questions N         1..65536, default 65536 for builtin, 192 otherwise
    --max-requests N          1..4096 HTTP inference requests, default 4
    --protect-numbers-from FILE   preserve ordered numeric literals and common units
    --protect-from FILE       compare protected Markdown against the original
    --policy FILE             replaces the options above
    --expect-policy SHA256    verify a previously trusted normalized fingerprint
    --evidence FILE           extra fact and coverage checks, see dcl help evidence
    --allow-cloud-evidence    required in addition to --allow-cloud for evidence
    --bytes START:END         partial probe, UTF-8 bytes, end exclusive
    --reuse FILE              prior --all report from trusted working storage
    --all --text --json       independent output flags, JSON always on

A document-context range probe shares the raw prefix and suffix as context.
A document unit may include quotes and code. Inspect the plan before sharing.
Dry runs never score text or contact a model. Observe and warn never block.
Status incomplete means stop. Do not edit prompts or thresholds during revision.`
const helpGate = `# dcl policy / gate
    dcl policy --model laya -p security-report --evidence facts.json > approved.json
    dcl policy hash approved.json
    dcl gate --policy approved.json --expect-policy "$PIN" --offline --evidence facts.json draft.md

Choose a trusted policy and retain its fingerprint separately before drafting.
For a cloud policy replace --offline with --allow-cloud and, if applicable,
--allow-cloud-evidence. Gate accepts --all and --text. No overrides, cached
answers, partial probes or dry runs. Confirm exit 0, gate=true, complete=true,
status=pass and the source digest before using the result. No submission occurs.

Policy options match check through --protect-from and also accept --evidence.
Policies are UTF-8 JSON. Do not include credentials. Direct local models are
pinned automatically. Only Ollama gates read /api/tags before and after evaluation.`

func capabilities(args []string) error {
	if len(args) > 1 || len(args) == 1 && args[0] != "--json" {
		return errors.New("usage: dcl capabilities [--json]")
	}
	return emit(map[string]any{
		"cli_version": cliVersion, "engine": engineVersion, "preset_version": 1, "report_version": 2,
		"providers": append([]string{"local"}, tuiProviderIDs...), "offline_models": localModelNames(), "session_protocol": "jsonl", "score_kinds": []string{"heuristic", "p_yes", "fixture"}, "decision_types": []string{"yes_no"}, "actions": actionNames, "contexts": contextNames, "units": validUnits,
		"schemas": []string{"preset", "policy", "report", "scan", "evidence", "error"}, "schema_command": "dcl schema NAME", "authoring": "dcl help preset --json",
		"limits":    map[string]int{"draft_bytes": draftLimit, "units_per_type": unitLimit, "builtin_default_questions": questionLimit, "preset_bytes": presetLimit, "checks": maxChecks, "evidence_bytes": 12288, "facts": 64, "max_questions": questionLimit, "max_requests": requestLimit, "default_questions": 192, "default_requests": 4},
		"exit":      map[string]string{"0": "pass, planned or command completed", "1": "revise or eval target missed", "2": "incomplete or error"},
		"workflow":  []string{"preset validate", "eval", "preset ensure", "policy", "policy hash", "check", "diff", "gate", "usage"},
		"inference": "--offline for local files; --local also allows explicit Ollama; --allow-cloud for cloud, evidence additionally requires --allow-cloud-evidence for cloud",
	})
}

func topicHelp(args []string) error {
	if len(args) < 1 || len(args) > 2 || len(args) == 2 && args[1] != "--json" && args[1] != "--markdown" {
		return errors.New("usage: dcl help TOPIC [--json]")
	}
	var body string
	switch args[0] {
	case "review", "init", "completion":
		body = reviewHelp
	case "scan":
		body = helpScan
	case "session":
		body = sessionGuide
	case "model":
		body = "dcl model list | install laya | inspect NAME [--verify] | add NAME --runtime mlx|liblayax --path DIR [--library FILE] [--python PATH] | remove NAME --yes\nSee dcl model help. Only install downloads files."
	case "tui", "setup":
		body = tuiUsage + "\n1 rules, 2 log, 3 settings. Up/down to move. Left/right to adjust. a API keys, s review, u undo, q quit, ? help. s then Enter saves a local file without sending any text."
	case "check":
		body = helpCheck
	case "policy", "gate":
		body = helpGate
	case "evidence":
		data, e := json.MarshalIndent(evidenceTemplate(), "", "  ")
		b := string(data)
		if e != nil {
			return e
		}
		body = "# dcl evidence\n\nSupply --evidence FILE to check or policy. One required fact per nonempty plain text line, or JSON. For context-only facts add optional=true. The line field identifies the source line. The full file is pinned by SHA-256. Max 12 KiB, 64 facts, 2048 UTF-8 bytes per fact. Never send private notes without permission.\n\n```json\n" + b + "\n```\n"
	case "eval", "benchmark":
		body = evalHelp()
	case "diff":
		body = "dcl diff OLD NEW [--json] [--drafts]\n" + diffSyntax
	case "usage":
		body = usageSyntax
	case "auth":
		body = authHelp
	case "demo", "doctor", "providers", "schema", "version":
		body = usage
	default:
		return errors.New("unknown topic, see dcl help")
	}
	if len(args) == 2 && args[1] == "--json" {
		return emit(map[string]any{"command": args[0], "cli_version": cliVersion, "guide_markdown": body})
	}
	_, e := fmt.Fprintln(os.Stdout, body)
	return e
}

const reviewHelp = `# dcl review

    dcl [--lang en|ja]                  interactive home, l toggles language
    dcl FILE "review criterion"         shorthand for a model question
    dcl FILE... [options]               flags can appear before or after paths
    dcl -                               review UTF-8 text from stdin
    dcl docs/ --watch                   rerun on save, Ctrl+C stops
    dcl --staged | --changed | --since REV
    dcl diff OLD NEW [--json]           compare built-in findings
    dcl init                            create .dcl.json without overwriting
    dcl completion [install|uninstall] [bash|zsh|fish|powershell]

    --json                 machine output, add --text to include matched text
    --html                 standalone report including the full text on stdout
    --summary              omit individual findings
    --quiet, -q            exit status only, errors still go to stderr
    --progress             counts, elapsed time and ETA on stderr
    --input-per-million N --output-per-million N   USD rates for known usage
    --no-config            skip project settings
    --prompt QUESTION      yes means flag, requires a decision model
    --prompt-file PATH     read the question from a UTF-8 file
    --preset NAME, -p NAME use each preset question with a decision model
    --suggest              propose settings for a criterion without reading drafts
    --resume               reuse matching model answers in this working directory
    --dry-run              preview files and budgets without inference
    --confirm-files SHA256 approve a batch in scripts after --dry-run. Interactive
                           batches with --allow-cloud offer a one-time prompt.

    dcl --suggest --prompt "empty praise"
    dcl --suggest --prompt "empty praise" --model laya
    dcl draft.txt --model laya --prompt "Does the target contain empty praise?"

Default suggestions use templates. Specifying a model runs three yes/no
questions about your criterion. Review settings before applying them.
See dcl help scan for model, context, budget and refinement options.
Use -- before filenames starting with a dash, or ./ for a command name.
The terminal shows excerpts. Only gate can perform a pinned final audit.`
