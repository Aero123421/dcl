package main

const helpScan = `# dcl scan
    dcl scan [--text] [--json] FILE|-
    dcl scan --offline --model laya [--prompt-file question.txt] FILE|-
    dcl scan --provider ollama --local [options] FILE|-
    dcl scan --provider jev --dry-run [options] FILE|-

Find review candidates even without punctuation. No extension detection.
Piped input is read automatically if FILE is omitted.
  --format plain|markdown    plain by default, including code & headings
  --threshold P              include scores >= P (default 0.8)
  --text                     include matching text (human output up to 120 characters)
  --json                     machine-readable output, see dcl schema scan
  --dry-run                  plan only, no scoring, no transmission
File labels show inclusive line:column ranges. Stdin shows inclusive character
numbers. Both count Unicode code points from 1. JSON byte offsets are 0-based,
end exclusive. Keep source_sha256 with the original input.

By default scan uses built-in phrase and repetition rules, offline.
Model only:
  --prompt QUESTION | --prompt-file FILE    one yes/no question (YES flags)
  --window N       2..2048 code points, default 256
  --step N         1..window, default one quarter of window
  --min-window N   1..window, default 16 or window if shorter
  --context N      up to 1024 on each side, default 64
  --refine P       split scores >= P, default min(0.6, threshold)
  --max-questions N   1..65536, default 192
  --max-requests N    1..4096, default 4 for HTTP providers
One question per window. Initial coverage must fit the budget. Refinement costs
depend on answers. A dry run shows initial coverage and total caps. With
--allow-cloud the selected cloud provider may receive the entire draft across
requests, including context and the question. No implicit external calls.
0 clear or planned, 1 candidates for review, 2 incomplete or error.
A candidate is not a conclusion about authorship. Scan is never a final gate.`

func scanSchema() shape {
	prob := shape{"type": "number", "minimum": 0, "maximum": 1}
	pos := shape{"type": "integer", "minimum": 1}
	finding := schemaObject("start_byte end_byte line column end_line end_column start_char last_char rule score hint", shape{
		"start_byte": schemaCount(), "end_byte": pos, "line": pos, "column": pos, "end_line": pos, "end_column": pos,
		"start_char": pos, "last_char": pos, "rule": schemaEnum("praise", "repeat", "filler", "slop"), "score": prob, "hint": schemaText(), "text": schemaText(),
	})
	plan := schemaObject("window step min_window context refine prompt_sha256 initial_windows initial_body_bytes max_questions max_requests", shape{
		"window": pos, "step": pos, "min_window": pos, "context": schemaCount(), "refine": prob, "prompt_sha256": schemaDigest(),
		"initial_windows": pos, "initial_body_bytes": schemaCount(), "max_questions": schemaLimits(questionLimit), "max_requests": schemaCount(),
	})
	return schemaObject("status complete input source_sha256 format provider model score_kind regions threshold questions requests body_bytes findings", shape{
		"status": schemaEnum("pass", "revise", "planned", "incomplete"), "complete": schemaBool(), "reason": schemaText(),
		"input": schemaEnum("stdin", "file"), "source_sha256": schemaDigest(), "format": schemaEnum("plain", "markdown"),
		"provider": schemaText(), "model": schemaText(), "score_kind": schemaEnum("heuristic", "p_yes"), "regions": pos, "threshold": prob,
		"plan": plan, "questions": schemaCount(), "requests": schemaCount(), "body_bytes": schemaCount(), "findings": schemaList(finding),
	})
}
