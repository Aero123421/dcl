package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

// Paths use JSON Pointer, so an agent can repair a specific check. Never
// include input values or entire source lines in diagnostics.
type issue struct {
	Path    string `json:"path"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Offset  int64  `json:"byte_offset,omitempty"`
}
type issues []issue

func (i issues) Error() string { return "invalid preset" }

func (i *issues) add(path, code, message string) {
	if len(*i) < 64 {
		*i = append(*i, issue{Path: path, Code: code, Message: message})
	}
}

func errorJSON(err error) map[string]any {
	v := diagnostic(err)
	var list issues
	if errors.As(err, &list) {
		v["code"] = "invalid_preset"
		v["issues"] = list
		v["help"] = "dcl help preset"
	} else if errors.Is(err, errNameTaken) {
		v["code"] = "name_conflict"
		v["help"] = "dcl preset show NAME"
	}
	return v
}

func validatePreset(p Preset) error {
	var errs issues
	if p.Version != 1 {
		errs.add("/version", "version", "Use the integer 1.")
	}
	if !idRE.MatchString(p.Name) {
		errs.add("/name", "name", "Use a lowercase preset name matching "+idRE.String())
	}
	if !slices.Contains(validUnits, p.Unit) {
		errs.add("/unit", "enum", "Choose one of "+strings.Join(validUnits, ", ")+".")
	}
	if len(p.Checks) < 1 || len(p.Checks) > maxChecks {
		errs.add("/checks", "count", fmt.Sprintf("Provide 1 to %d checks.", maxChecks))
	}
	seen := map[string]int{}
	for j, r := range p.Checks {
		at := fmt.Sprintf("/checks/%d/", j)
		if r.Action != "" && !slices.Contains(actionNames, r.Action) {
			errs.add(at+"action", "enum", "Use observe, warn or block.")
		}
		if r.Unit != "" && !slices.Contains(validUnits, r.Unit) {
			errs.add(at+"unit", "enum", "Use sentence, clause, line, paragraph or document.")
		}
		if r.Context != "" && !slices.Contains(contextNames, r.Context) {
			errs.add(at+"context", "enum", "Use self, previous, paragraph, document or evidence.")
		}
		if r.Hint != "" && (strings.TrimSpace(r.Hint) == "" || len(r.Hint) > 512) {
			errs.add(at+"hint", "hint", "Use a short plain-language revision hint up to 512 bytes.")
		}
		if !idRE.MatchString(r.ID) {
			errs.add(at+"id", "id", "Use an ID matching "+idRE.String())
		} else if prev, ok := seen[r.ID]; ok {
			errs.add(at+"id", "duplicate_id", fmt.Sprintf("Choose a different ID from /checks/%d/id.", prev))
		} else {
			seen[r.ID] = j
		}
		if strings.TrimSpace(r.Label) == "" || len(r.Label) > maxLabel {
			errs.add(at+"label", "label", fmt.Sprintf("Provide a nonblank label of at most %d UTF-8 bytes.", maxLabel))
		}
		if !(r.Threshold > 0 && r.Threshold <= 1) {
			errs.add(at+"threshold", "range", "Use a number greater than 0 and at most 1. For 80% use 0.8.")
		}
		if strings.TrimSpace(r.Prompt) == "" || len(r.Prompt) > maxPrompt {
			errs.add(at+"prompt", "prompt", fmt.Sprintf("Provide a nonblank question of at most %d UTF-8 bytes.", maxPrompt))
		}
	}
	if len(errs) != 0 {
		return errs
	}
	return nil
}

var presetKeys = []string{"version", "name", "unit", "checks"}
var ruleKeys = []string{"id", "label", "threshold", "prompt"}
var optKeys = []string{"action", "unit", "context", "hint"}
var actionNames = []string{"observe", "warn", "block"}
var contextNames = []string{"self", "previous", "paragraph", "document", "evidence"}

type fields map[string]json.RawMessage

// encoding/json normally accepts case-insensitive aliases. Match the strict
// schema exactly and report several independent errors in a single response.
func (errs *issues) object(raw []byte, path string, allowed []string) fields {
	var f fields
	if json.Unmarshal(raw, &f) != nil || f == nil {
		errs.add(path, "type", "Expected a JSON object.")
		return nil
	}
	required := allowed
	if path != "" {
		allowed = slices.Concat(allowed, optKeys)
	}
	var unknown []string
	for k := range f {
		if !slices.Contains(allowed, k) {
			unknown = append(unknown, k)
		}
	}
	sort.Strings(unknown)
	for _, k := range unknown {
		sub := path
		if idRE.MatchString(k) {
			sub += "/" + k
		}
		errs.add(sub, "unknown_field", "Remove unknown fields. Allowed keys are "+strings.Join(allowed, ", ")+".")
	}
	for _, key := range required {
		part, ok := f[key]
		if !ok {
			errs.add(path+"/"+key, "required", "This field is required.")
		} else if bytes.Equal(part, []byte("null")) {
			errs.add(path+"/"+key, "type", "A required field cannot be null.")
		}
	}
	return f
}

func (errs *issues) decode(raw json.RawMessage, path, expected string, out any) {
	if raw != nil && json.Unmarshal(raw, out) != nil {
		errs.add(path, "type", "Expected "+expected+".")
	}
}

func parsePreset(b []byte) (Preset, error) {
	var p Preset
	if len(b) > presetLimit || !utf8.Valid(b) {
		return p, issues{{Code: "encoding", Message: "Use at most 48 KiB of UTF-8 JSON."}}
	}
	if !json.Valid(b) {
		var unused json.RawMessage
		var offset int64
		if e, ok := json.Unmarshal(b, &unused).(*json.SyntaxError); ok {
			offset = e.Offset
		}
		return p, issues{{Code: "syntax", Message: "Supply one JSON object without Markdown fences, comments, or trailing commas.", Offset: offset}}
	}
	if !uniqueJSON(b) {
		return p, issues{{Code: "duplicate_key_or_depth", Message: "Remove duplicate keys and nested objects outside the preset format."}}
	}
	var errs issues
	obj := errs.object(b, "", presetKeys)
	if obj == nil {
		return p, errs
	}
	errs.decode(obj["version"], "/version", "the integer 1", &p.Version)
	errs.decode(obj["name"], "/name", "a string", &p.Name)
	errs.decode(obj["unit"], "/unit", "a string", &p.Unit)
	var rules []json.RawMessage
	errs.decode(obj["checks"], "/checks", "an array of checks", &rules)
	if len(rules) > maxChecks {
		return p, issues{{Path: "/checks", Code: "count", Message: fmt.Sprintf("Provide at most %d checks.", maxChecks)}}
	}
	for index, raw := range rules {
		path := fmt.Sprintf("/checks/%d", index)
		f := errs.object(raw, path, ruleKeys)
		var r Rule
		for j, field := range []*string{&r.Action, &r.Unit, &r.Context, &r.Hint} {
			key := optKeys[j]
			if val, ok := f[key]; ok {
				if json.Unmarshal(val, field) != nil || strings.TrimSpace(*field) == "" {
					errs.add(path+"/"+key, "type", "Provide a nonblank string or omit this field.")
				}
			}
		}
		errs.decode(f["id"], path+"/id", "a string", &r.ID)
		errs.decode(f["label"], path+"/label", "a string", &r.Label)
		errs.decode(f["threshold"], path+"/threshold", "a number in (0, 1], such as 0.8", &r.Threshold)
		errs.decode(f["prompt"], path+"/prompt", "a question string", &r.Prompt)
		p.Checks = append(p.Checks, r)
	}
	// Don't repeat secondary errors for fields that failed decoding.
	if e, ok := validatePreset(p).(issues); ok {
		for _, item := range e {
			if !slices.ContainsFunc(errs, func(existing issue) bool {
				return item.Path == existing.Path || (existing.Code == "type" && strings.HasPrefix(item.Path, existing.Path+"/"))
			}) {
				errs.add(item.Path, item.Code, item.Message)
			}
		}
	}
	if len(errs) > 0 {
		return Preset{}, errs
	}
	if _, e := encodePreset(p); e != nil {
		return Preset{}, e
	}
	return p, nil
}

// JSON struct decoding in Go accepts case-folded field names and null. Pins
// and required facts use the published spelling and never accept null.
func checkedFields(b []byte, allowed ...string) (fields, bool) {
	var m fields
	if json.Unmarshal(b, &m) != nil || m == nil {
		return nil, false
	}
	for k, v := range m {
		if !slices.Contains(allowed, k) || bytes.Equal(v, []byte("null")) {
			return nil, false
		}
	}
	return m, true
}
