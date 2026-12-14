package main

import (
	"bytes"
	"encoding/json"
	"errors"
)

const (
	draftLimit    = 1 << 20
	unitLimit     = 16384
	questionLimit = 65536
	requestLimit  = 4096
	reportLimit   = 64 << 20
)

const engineVersion = "dcl/1.0"

type Policy struct {
	NumbersHash   string `json:"numbers_sha256,omitempty"`
	Format        string `json:"format,omitempty"`
	EvidenceHash  string `json:"evidence_sha256,omitempty"`
	ProtectedHash string `json:"protected_sha256,omitempty"`
	ModelDigest   string `json:"model_digest,omitempty"`
	Engine        string `json:"engine"`
	Provider      string `json:"provider"`
	Model         string `json:"model"`
	MaxRequests   int    `json:"max_requests"`
	MaxQuestions  int    `json:"max_questions"`
	Preset        Preset `json:"preset"`
}

func (p Policy) fingerprint() string {
	b, _ := json.Marshal(p)
	return hash(b)
}

func (p Policy) validate() error {
	if p.Format != "" && p.Format != "auto" && p.Format != "plain" && p.Format != "markdown" {
		return errors.New("format must be auto, plain or markdown")
	}
	for _, h := range []string{p.EvidenceHash, p.ProtectedHash, p.NumbersHash, p.ModelDigest} {
		if h != "" && !validDigest(h) {
			return errors.New("invalid SHA-256 pin")
		}
	}
	if p.ModelDigest != "" && isCloud(p) {
		return errors.New("model digest is only supported for local models")
	}
	if p.Engine != engineVersion || !providerModelOK(p.Provider, p.Model) {
		return errors.New("unsupported engine, provider or model")
	}
	if p.MaxRequests < 1 || p.MaxRequests > requestLimit || p.MaxQuestions < 1 || p.MaxQuestions > questionLimit {
		return errors.New("request cap must be 1-4096 and question cap 1-65536")
	}
	return validatePreset(p.Preset)
}

func (p Policy) guard(n, batches int) error {
	if n > p.MaxQuestions || batches > p.MaxRequests {
		return budgetError(n, batches, p.MaxQuestions, p.MaxRequests)
	}
	return nil
}

func getPolicy(path string) (Policy, error) {
	b, e := readPath(path, 1<<16)
	if e != nil {
		return Policy{}, e
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var p Policy
	if !uniqueJSON(b) || dec.Decode(&p) != nil {
		return Policy{}, errors.New("invalid policy file")
	}
	raw, ok := checkedFields(b, "format", "engine", "provider", "model", "preset", "max_requests", "max_questions", "evidence_sha256", "protected_sha256", "numbers_sha256", "model_digest")
	if !ok {
		return Policy{}, errors.New("invalid policy fields")
	}
	for _, k := range []string{"format", "evidence_sha256", "protected_sha256", "numbers_sha256", "model_digest"} {
		if v, found := raw[k]; found && string(v) == `""` {
			return Policy{}, errors.New("empty policy field")
		}
	}
	exact, e := parsePreset(raw["preset"])
	if e != nil {
		return Policy{}, e
	}
	p.Preset = exact
	return p, p.validate()
}

func acceptModel(m string) bool {
	return m == "nimble" || m == "clef" || m == "clef-flash" || m == "tev1"
}

func defaultPolicy(p Preset) Policy {
	return Policy{Engine: engineVersion, Provider: "local", Model: "builtin", MaxRequests: 4, MaxQuestions: 192, Preset: p, Format: "auto"}
}
