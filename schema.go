package main

import (
	"errors"
	"strings"
)

type shape = map[string]any

func schemaCmd(args []string) error {
	if len(args) == 1 {
		if doc := schemaFor(args[0]); doc != nil {
			return emit(doc)
		}
	}
	return errors.New("usage: dcl schema preset|evidence|report|scan|policy|error")
}

func schemaFor(name string) shape {
	var doc shape
	switch name {
	case "preset":
		return presetSchema()
	case "evidence":
		fact := schemaObject("id text", shape{
			"id":       shape{"type": "string", "pattern": idRE.String()},
			"text":     shape{"type": "string", "pattern": `\S`, "maxLength": 2048, "x-maxUtf8Bytes": 2048},
			"optional": schemaBool(), "line": schemaCount(),
		})
		doc = schemaObject("version facts", shape{
			"version": shape{"const": 1},
			"facts":   shape{"type": "array", "items": fact, "minItems": 1, "maxItems": 64, "uniqueItems": true, "x-uniqueBy": "id"},
		})
		doc["x-maxUtf8Bytes"] = 12288
		doc["description"] = "Use distinct fact IDs. The CLI also verifies file size and UTF-8 byte lengths."
	case "policy":
		doc = policySchema()
	case "scan":
		doc = scanSchema()
	case "report":
		doc = reportSchema()
	case "error":
		issue := schemaObject("path code message", shape{
			"path": schemaText(), "code": schemaText(), "message": schemaText(), "byte_offset": schemaCount(),
		})
		doc = schemaObject("status code phase message retryable", shape{
			"status": schemaEnum("error", "revise"), "code": schemaText(), "phase": schemaText(),
			"message": schemaText(), "retryable": schemaBool(), "http_status": shape{"type": "integer", "minimum": 100, "maximum": 599},
			"details": shape{"type": "object"}, "help": schemaText(), "issues": schemaList(issue),
		})
	default:
		return nil
	}
	doc["$schema"] = "https://json-schema.org/draft/2020-12/schema"
	doc["title"] = "dcl " + name
	return doc
}

func schemaObject(required string, fields shape) shape {
	return shape{"type": "object", "required": strings.Fields(required), "additionalProperties": false, "properties": fields}
}
func schemaEnum(values ...string) shape { return shape{"type": "string", "enum": values} }
func schemaList(item shape) shape       { return shape{"type": "array", "items": item} }
func schemaText() shape                 { return shape{"type": "string"} }
func schemaBool() shape                 { return shape{"type": "boolean"} }
func schemaCount() shape                { return shape{"type": "integer", "minimum": 0} }
func schemaDigest() shape               { return shape{"type": "string", "pattern": "^[a-f0-9]{64}$"} }
func schemaLimits(max int) shape        { return shape{"type": "integer", "minimum": 1, "maximum": max} }

func policySchema() shape {
	preset := presetSchema()
	delete(preset, "$schema")
	doc := schemaObject("engine provider model max_requests max_questions preset", shape{
		"engine": shape{"const": engineVersion}, "provider": schemaEnum("local", "ollama", "openai", "google", "jev"),
		"model": schemaText(), "max_requests": schemaLimits(requestLimit), "max_questions": schemaLimits(questionLimit),
		"format": schemaEnum("auto", "plain", "markdown"), "model_digest": schemaDigest(),
		"evidence_sha256": schemaDigest(), "protected_sha256": schemaDigest(), "numbers_sha256": schemaDigest(), "preset": preset,
	})
	branch := func(provider string, model shape) shape {
		r := shape{"properties": shape{"provider": shape{"const": provider}, "model": model}}
		if provider != "ollama" && provider != "local" {
			r["not"] = shape{"required": []string{"model_digest"}}
		}
		return r
	}
	doc["oneOf"] = []shape{
		branch("local", schemaText()),
		branch("ollama", schemaEnum("nimble", "clef", "clef-flash", "tev1")),
		branch("openai", shape{"const": defaultModel("openai")}),
		branch("google", shape{"const": defaultModel("google")}),
		branch("jev", shape{"pattern": jevModelID.String()}),
	}
	doc["x-maxUtf8Bytes"] = 1 << 16
	return doc
}

func reportSchema() shape {
	action := schemaEnum(actionNames...)
	prob := shape{"type": "number", "minimum": 0, "maximum": 1}
	percent := shape{"type": "number", "minimum": 0, "maximum": 100}
	threshold := shape{"type": "number", "exclusiveMinimum": 0, "maximum": 1}
	kind := schemaEnum("rule", "support", "coverage")
	planned := schemaObject("rule action kind threshold reused", shape{
		"rule": schemaText(), "action": action, "kind": kind, "threshold": threshold, "reused": schemaBool(),
	})
	scored := schemaObject("rule action kind threshold probability flag status", shape{
		"rule": schemaText(), "action": action, "kind": kind, "threshold": threshold, "reused": schemaBool(),
		"probability": prob, "percent": percent, "flag": schemaBool(), "input_sha256": schemaDigest(),
		"status": schemaEnum("clear", "flagged", "covered", "missing_or_partial", "no_conflict", "contradicted", "no_gap", "insufficient", "uncertain"),
		"hint":   schemaText(),
		"match": schemaObject("id start_byte end_byte line column end_line end_column", shape{
			"id": schemaText(), "start_byte": schemaCount(), "end_byte": schemaCount(), "line": schemaCount(), "column": schemaCount(), "end_line": schemaCount(), "end_column": schemaCount(), "text": schemaText()}),
	})

	units := append([]string{"range"}, validUnits...)
	position := shape{"type": "integer", "minimum": 1}
	span := schemaObject("id unit anchor start_byte end_byte line column end_line end_column", shape{
		"id": schemaText(), "unit": schemaEnum(units...), "anchor": schemaDigest(),
		"start_byte": schemaCount(), "end_byte": schemaCount(), "line": position, "column": position, "end_line": position, "end_column": position,
		"text": schemaText(), "results": schemaList(shape{"type": "object"}),
		"support": schemaEnum("supported", "insufficient", "contradicted", "not_applicable"),
	})
	fact := schemaObject("id unit anchor fact_id draft_span", shape{
		"id": schemaText(), "unit": shape{"const": "fact"}, "anchor": schemaDigest(), "fact_id": schemaText(),
		"draft_span": shape{"type": "null"}, "reference_line": position, "results": schemaList(shape{"type": "object"}),
	})

	usage := schemaObject("input_tokens output_tokens known", shape{
		"input_tokens": schemaCount(), "output_tokens": schemaCount(), "known": schemaBool(), "model": schemaText(),
	})
	plan := schemaObject("body_bytes max_questions max_requests full_questions contexts checks evidence_facts", shape{
		"local_batches": schemaCount(), "body_bytes": schemaCount(), "max_questions": schemaLimits(questionLimit), "max_requests": schemaLimits(requestLimit),
		"full_questions": schemaCount(), "contexts": schemaList(schemaEnum(contextNames...)),
		"checks": shape{"type": "object", "additionalProperties": schemaCount()}, "evidence_facts": schemaCount(), "shares_raw_document": schemaBool(), "destination": schemaText(), "targets": schemaList(schemaEnum(units...)),
	})
	summary := schemaObject("evaluated flagged max_probability mean_probability action", shape{
		"evaluated": schemaCount(), "flagged": schemaCount(), "max_probability": prob, "mean_probability": prob,
		"flagged_percent": percent, "action": action,
	})
	doc := schemaObject("schema_version mode status provider model complete usage duration_ms policy_sha256 source_sha256 preset unit unit_count questions requests units", shape{
		"schema_version": shape{"type": "integer", "const": 2}, "mode": schemaEnum("dry-run", "local", "cloud", "demo"),
		"status": schemaEnum("planned", "pass", "revise", "incomplete"), "provider": schemaEnum("local", "ollama", "openai", "google", "jev", "fixture"),
		"score_kind": schemaEnum("fixture", "heuristic", "p_yes"), "complete": schemaBool(), "gate": schemaBool(), "reason": schemaText(), "model": schemaText(),
		"usage": usage, "duration_ms": schemaCount(), "model_digest": schemaDigest(), "policy_sha256": schemaDigest(),
		"source_sha256": schemaDigest(), "evidence_sha256": schemaDigest(), "preset": schemaText(),
		"unit": schemaEnum(units...), "unit_count": schemaCount(), "questions": schemaCount(), "requests": schemaCount(),
		"plan": plan, "by_rule": shape{"type": "object", "additionalProperties": summary}, "reused": schemaCount(),
		"flagged_units": schemaCount(), "units": schemaList(shape{"oneOf": []shape{span, fact}}),
	})
	// Compact output may omit rows. A dry run never emits probabilities.
	results := func(item shape) shape {
		return schemaList(shape{"properties": shape{"results": schemaList(item)}})
	}
	doc["if"] = shape{"properties": shape{"mode": shape{"const": "dry-run"}}}
	doc["then"] = shape{"properties": shape{"status": shape{"const": "planned"}, "complete": shape{"const": false}, "units": results(planned)},
		"not": shape{"required": []string{"flagged_units"}}}
	doc["else"] = shape{"required": []string{"flagged_units"}, "properties": shape{"status": schemaEnum("pass", "revise", "incomplete"), "units": results(scored)}}
	return doc
}
