package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

type Fact struct {
	ID       string `json:"id"`
	Text     string `json:"text"`
	Optional bool   `json:"optional,omitempty"`
	Line     int    `json:"line,omitempty"`
}
type Evidence struct {
	Version int    `json:"version"`
	Facts   []Fact `json:"facts"`
	Hash    string `json:"-"`
}

func validDigest(v string) bool {
	if len(v) != 64 || strings.ToLower(v) != v {
		return false
	}
	_, e := hex.DecodeString(v)
	return e == nil
}
func parseEvidence(b []byte, asJSON bool) (Evidence, error) {
	ev := Evidence{Version: 1, Hash: hash(b)}
	invalid := fault("invalid_evidence", "evidence", "expected 1–64 nonempty facts, unique lowercase IDs, up to 2048 bytes per fact")
	trimmed := bytes.TrimSpace(b)
	if asJSON || bytes.HasPrefix(trimmed, []byte("{")) || bytes.HasPrefix(trimmed, []byte("[")) {
		m, ok := checkedFields(b, "version", "facts")
		var facts []json.RawMessage
		if !ok || json.Unmarshal(m["facts"], &facts) != nil {
			return Evidence{}, invalid
		}
		for _, entry := range facts {
			if _, ok := checkedFields(entry, "id", "text", "line", "optional"); !ok {
				return Evidence{}, invalid
			}
		}
		ev.Version = 0
		d := json.NewDecoder(bytes.NewReader(b))
		d.DisallowUnknownFields()
		if !uniqueJSON(b) || d.Decode(&ev) != nil || ev.Version != 1 {
			return Evidence{}, invalid
		}
	} else {
		for i, line := range strings.Split(string(b), "\n") {
			text := strings.TrimSpace(line)
			if text == "" {
				continue
			}
			ev.Facts = append(ev.Facts, Fact{ID: fmt.Sprintf("f%d", i+1), Text: text, Line: i + 1})
		}
	}
	if len(ev.Facts) == 0 {
		return Evidence{}, fault("missing_evidence", "evidence", "the evidence file has no facts")
	}
	if len(ev.Facts) > 64 {
		return Evidence{}, invalid
	}
	seen := map[string]bool{}
	for _, f := range ev.Facts {
		if !idRE.MatchString(f.ID) || seen[f.ID] || len(f.Text) > 2048 || strings.TrimSpace(f.Text) == "" || f.Line < 0 {
			return Evidence{}, invalid
		}
		seen[f.ID] = true
	}
	return ev, nil
}
func loadEvidence(path string) (Evidence, error) {
	if path == "" {
		return Evidence{}, nil
	}
	b, e := readPath(path, 12288)
	if e != nil {
		return Evidence{}, fault("evidence_input", "evidence", "cannot read evidence, expected a UTF-8 file up to 12 KiB")
	}
	return parseEvidence(b, strings.HasSuffix(strings.ToLower(path), ".json"))
}

func protectedDigest(src string) string {
	b, _ := json.Marshal(protectedParts(src))
	return hash(b)
}
func protectPin(path string) (string, error) {
	b, e := readPath(path, draftLimit)
	if e != nil {
		return "", fault("protected_input", "input", "cannot read protected original")
	}
	return protectedDigest(string(b)), nil
}

func inspectEvidence(src string, ev Evidence, pol Policy, focus string) error {
	if pol.EvidenceHash != "" && ev.Hash != pol.EvidenceHash {
		return fault("evidence_mismatch", "evidence", "missing evidence or digest mismatch")
	}
	if ev.Hash != "" && focus != "" {
		return errors.New("use a full check with evidence")
	}
	if slices.ContainsFunc(pol.Preset.Checks, func(r Rule) bool { return r.Context == "evidence" }) && len(ev.Facts) == 0 {
		return fault("missing_evidence", "evidence", "rule requires --evidence")
	}
	if pol.NumbersHash != "" && pol.NumbersHash != numbersDigest(src) {
		return &failure{Code: "numbers_changed", Phase: "preserve", Message: "numeric literals or units differ from the pinned original", Exit: 1}
	}
	if pol.ProtectedHash != "" && pol.ProtectedHash != protectedDigest(src) {
		return &failure{Code: "protected_changed", Phase: "preserve", Message: "protected material differs from the pinned original", Exit: 1}
	}
	return nil
}
func evidenceTemplate() Evidence {
	return Evidence{Version: 1, Facts: []Fact{{ID: "success-rate", Text: "Two of three attempts succeeded. The remaining attempt failed.", Line: 1}, {ID: "limits", Text: "Other configurations were not tested.", Line: 2}}}
}

// Preserve exact spellings in order. This deliberately makes no attempt to
// infer equivalence between written-out numbers, conversions or translations.
var numericToken = regexp.MustCompile(`[+−-]?[0-9]+(?:[.,:/-][0-9]+)*(?:[eE][+-]?[0-9]+)?(?:[ \t]*(?:%|％|‰|°[CF]|[kKMGT]?i?[bB](?:/s)?\b|[kKMGT]?Hz\b|[munµμ]?s\b|min\b|h\b|[kcmµμ]?m\b|[km]?g\b|[mkM]?[WVA]\b|回|件|台|人|個|秒|分|時間|日|年|倍))?`)

func numbersDigest(src string) string {
	return hash([]byte(jsonString(numericToken.FindAllString(src, -1))))
}
