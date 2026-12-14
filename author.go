package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

// The CLI version can change independently of the pinned evaluation engine.
const cliVersion = "1.1.1"
const (
	presetLimit = 48 << 10
	maxLabel    = 72
	maxPrompt   = 1600
	maxChecks   = 16
)

var validUnits = []string{"sentence", "clause", "line", "paragraph", "document"}

//go:embed docs/author-ja.md.tmpl
var guideJA string

//go:embed docs/author-en.md.tmpl
var guideEN string

func examplePreset() Preset {
	return Preset{
		Version: 1, Name: "scope-review", Unit: "sentence",
		Checks: []Rule{{
			ID: "scope", Action: "observe", Label: "Unsupported generalization", Threshold: 0.8,
			Prompt: "Does the target extend an observed result to environments beyond those tested in the document? Exclude explicit limits and statements that other environments remain untested.",
		}},
	}
}

// A JSON Schema consumer can enforce the structural contract. The CLI also
// checks encoded size, byte lengths, duplicate keys and rule ID uniqueness.
func presetSchema() map[string]any {
	type obj = map[string]any
	id := obj{"type": "string", "pattern": idRE.String(), "maxLength": 40}
	field := func(n int) obj {
		return obj{"type": "string", "minLength": 1, "maxLength": n, "pattern": `\S`, "x-maxUtf8Bytes": n, "description": fmt.Sprintf("Nonblank text up to %d UTF-8 bytes.", n)}
	}
	rule := obj{"type": "object", "additionalProperties": false, "required": ruleKeys,
		"properties": obj{
			"id": id, "label": field(maxLabel), "prompt": field(maxPrompt),
			"action":  obj{"type": "string", "enum": actionNames, "default": "block"},
			"context": obj{"type": "string", "enum": contextNames, "default": "document"},
			"unit":    obj{"type": "string", "enum": validUnits}, "hint": field(512),
			"threshold": obj{"type": "number", "exclusiveMinimum": 0, "maximum": 1, "description": "Flag when the estimated probability is at least this number."},
		}}
	return obj{
		"$schema":     "https://json-schema.org/draft/2020-12/schema",
		"title":       "dcl preset v1",
		"description": "Use dcl preset validate - for byte limits, unique rule IDs and duplicate JSON keys. A yes answer means flag the target.",
		"type":        "object", "additionalProperties": false, "x-maxUtf8Bytes": presetLimit,
		"required": presetKeys,
		"properties": obj{
			"version": obj{"type": "integer", "const": 1},
			"name":    id, "unit": obj{"type": "string", "enum": validUnits},
			"checks": obj{"type": "array", "minItems": 1, "maxItems": maxChecks, "items": rule, "uniqueItems": true, "x-uniqueBy": "id"},
		},
	}
}

func guide(lang string) (string, error) {
	src := guideJA
	switch lang {
	case "ja":
	case "en":
		src = guideEN
	default:
		return "", errors.New("use --lang ja or --lang en")
	}
	raw, e := json.MarshalIndent(examplePreset(), "", "  ")
	if e != nil {
		return "", e
	}
	return strings.Replace(src, "{{TEMPLATE}}", string(raw), 1), nil
}

func helpCmd(args []string) error {
	if len(args) == 0 {
		_, e := fmt.Fprintln(os.Stdout, usage)
		return e
	}
	switch args[0] {
	case "preset", "agent":
		args = args[1:]
	default:
		if !strings.HasPrefix(args[0], "-") {
			return topicHelp(args)
		}

	}
	f := flag.NewFlagSet("help preset", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	lang := f.String("lang", "ja", "")
	format := f.String("format", "", "")
	asJSON := f.Bool("json", false, "")
	md := f.Bool("markdown", false, "")
	if err := f.Parse(args); err != nil || f.NArg() != 0 {
		return errors.New("usage: dcl help preset [--lang ja|en] [--format markdown|json]")
	}
	if *format == "md" {
		*format = "markdown"
	}
	if *asJSON && (*md || *format == "markdown") || *md && *format == "json" {
		return errors.New("choose one help format")
	}
	if *format != "" && *format != "markdown" && *format != "json" {
		return errors.New("use --format markdown or --format json")
	}
	content, e := guide(*lang)
	if e != nil {
		return e
	}
	if *format == "json" || *asJSON {
		return emit(map[string]any{
			"cli_version": cliVersion, "language": *lang, "guide_markdown": content,
			"template": examplePreset(), "schema": presetSchema(),
			"commands": map[string][]string{
				"validate_stdin": {"dcl", "preset", "validate", "-"},
				"ensure_stdin":   {"dcl", "preset", "ensure", "-"},
				"plan_stdin":     {"dcl", "check", "--dry-run", "--provider", "jev", "-p", "-", "draft.txt"},
			},
		})
	}
	_, e = io.WriteString(os.Stdout, content)
	return e
}

func templateCmd(args []string) error {
	p := examplePreset()
	f := flag.NewFlagSet("preset template", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.StringVar(&p.Name, "name", p.Name, "")
	f.StringVar(&p.Unit, "unit", p.Unit, "")
	if err := f.Parse(args); err != nil || f.NArg() != 0 {
		return errors.New("usage: dcl preset template [--name NAME] [--unit UNIT]")
	}
	if _, reserved := builtins[p.Name]; reserved {
		return errors.New("choose a new preset name")
	}
	if e := validatePreset(p); e != nil {
		return e
	}
	return emit(p)
}
