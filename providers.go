package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// DecisionUsage is measured by the provider, not estimated by dcl. A missing
// counter is different from a measured zero. Model is the provider's reply
// (empty when the wire protocol does not return a model identifier).
type DecisionUsage struct {
	InputTokens  int    `json:"input_tokens"`
	OutputTokens int    `json:"output_tokens"`
	Known        bool   `json:"known"`
	Model        string `json:"model,omitempty"`
}

// ProviderError intentionally has no request/response body or wrapped transport
// error, including on unexpected HTTP failures. Retryable is advisory only.
type ProviderError struct {
	Code       string
	StatusCode int
	Retryable  bool
}

func (e *ProviderError) Error() string {
	if e.StatusCode > 0 {
		return fmt.Sprintf("decision provider returned HTTP %d", e.StatusCode)
	}
	switch e.Code {
	case "provider_request":
		return "invalid decision request"
	case "provider_auth":
		return "missing or invalid provider credentials"
	case "provider_model":
		return "unsupported or mismatched decision model"
	case "provider_network":
		return "decision provider unavailable"
	case "provider_cancelled":
		return "decision request cancelled"
	case "provider_timeout":
		return "decision provider timed out"
	case "provider_refused":
		return "decision provider declined a question"
	default:
		return "invalid or incomplete decision response"
	}
}

func defaultModel(provider string) string {
	switch provider {
	case "local":
		return "builtin"
	case "ollama":
		return "nimble"
	case "openai":
		return "gpt-6-luna"
	case "google":
		return "gemini-decision-1"
	case "jev":
		return "jev-latest"
	}
	return ""
}

var jevModelID = regexp.MustCompile(`^jev-[a-z0-9][a-z0-9._-]{0,58}$`)
var openaiSnapshot = regexp.MustCompile(`^gpt-6-luna-[0-9]{4}-[0-9]{2}-[0-9]{2}$`)

func providerModelOK(provider, model string) bool {
	switch provider {
	case "local":
		return model == "builtin" || validLocalModelName(model)
	case "ollama":
		return acceptModel(model)
	case "openai", "google":
		return model == defaultModel(provider)
	case "jev":
		return jevModelID.MatchString(model)
	}
	return false
}

// Only fixed URLs are accepted, even if a preset originated outside the CLI.
func decisionEndpoint(provider string) string {
	switch provider {
	case "local":
		return "local"
	case "ollama":
		return endpoint
	case "openai":
		return "https://api.openai.com/v1/decisions"
	case "google":
		return "https://generativelanguage.googleapis.com/v1beta/decisions"
	case "jev":
		return "https://api.typesafe.ai/v1/systemone"
	}
	return ""
}

type openAIQuestion struct {
	Name         string `json:"name"`
	Type         string `json:"type"`
	Instructions string `json:"instructions"`
}

func encodeDecision(provider, model string, body []byte) (request, []byte, error) {
	bad := &ProviderError{Code: "provider_request"}
	if !providerModelOK(provider, model) {
		return request{}, nil, &ProviderError{Code: "provider_model"}
	}
	var r request
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if !utf8.Valid(body) || !uniqueJSON(body) || dec.Decode(&r) != nil || r.Model != model || strings.TrimSpace(r.State) == "" || len(r.Questions) == 0 {
		return request{}, nil, bad
	}
	for id, q := range r.Questions {
		if id == "" || q.Type != "noul" || strings.TrimSpace(q.Instructions) == "" {
			return request{}, nil, bad
		}
	}
	// Re-encode the typed request rather than blindly forwarding the buffer.
	var value any = r
	switch provider {
	case "google":
		value = struct {
			Model     string              `json:"model"`
			Input     string              `json:"input"`
			Questions map[string]question `json:"questions"`
		}{model, r.State, r.Questions}
	case "openai":
		qs := make([]openAIQuestion, 0, len(r.Questions))
		for id, q := range r.Questions {
			qs = append(qs, openAIQuestion{id, "predicate", q.Instructions})
		}
		sort.Slice(qs, func(i, j int) bool { return qs[i].Name < qs[j].Name })
		value = struct {
			Model     string           `json:"model"`
			Input     string           `json:"input"`
			Questions []openAIQuestion `json:"questions"`
		}{model, r.State, qs}
	}
	b, err := json.Marshal(value)
	if err != nil {
		return request{}, nil, bad
	}
	return r, b, nil
}

func decide(ctx context.Context, c *http.Client, provider, model, key string, body []byte) (map[string]float64, DecisionUsage, error) {
	var zero DecisionUsage
	r, data, e := encodeDecision(provider, model, body)
	if e != nil {
		return nil, zero, e
	}
	if c == nil || provider == "local" {
		return nil, zero, &ProviderError{Code: "provider_request"}
	}
	req, e := http.NewRequestWithContext(ctx, http.MethodPost, decisionEndpoint(provider), bytes.NewReader(data))
	if e != nil {
		return nil, zero, &ProviderError{Code: "provider_request"}
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if provider != "ollama" {
		if !validAuth(key) {
			return nil, zero, &ProviderError{Code: "provider_auth"}
		}
		if provider == "google" {
			req.Header.Set("X-Goog-Api-Key", key)
		} else {
			req.Header.Set("Authorization", "Bearer "+key)
		}
	}
	// Never attach cookies or send request data to a redirect target. Reuse
	// connections via the proxy-free transport supplied by client().
	strict := *c
	strict.Jar = nil
	strict.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	if strict.Timeout <= 0 {
		strict.Timeout = 60 * time.Second
	}
	if strict.Transport == nil {
		strict.Transport = client().Transport
	}
	if tr, ok := strict.Transport.(*http.Transport); ok && tr.Proxy != nil {
		clone := tr.Clone()
		clone.Proxy = nil
		strict.Transport = clone
		defer clone.CloseIdleConnections()
	}
	res, e := strict.Do(req)
	if e != nil {
		return nil, zero, decisionIOError(e, "provider_network")
	}
	defer res.Body.Close()
	if n := res.StatusCode; n != http.StatusOK {
		code := "provider_http"
		if n == 401 || n == 403 {
			code = "provider_auth"
		}
		return nil, zero, &ProviderError{Code: code, StatusCode: n, Retryable: n == 408 || n == 429 || n >= 500}
	}
	const replyLimit = 1 << 20
	response, e := io.ReadAll(io.LimitReader(res.Body, replyLimit+1))
	if e != nil {
		return nil, zero, decisionIOError(e, "provider_response")
	}
	if len(response) > replyLimit {
		return nil, zero, &ProviderError{Code: "provider_response"}
	}
	return parseDecision(provider, r, response)
}

func decisionIOError(err error, fallback string) *ProviderError {
	switch {
	case errors.Is(err, context.Canceled):
		return &ProviderError{Code: "provider_cancelled"}
	case errors.Is(err, context.DeadlineExceeded):
		return &ProviderError{Code: "provider_timeout", Retryable: true}
	default:
		return &ProviderError{Code: fallback, Retryable: fallback == "provider_network"}
	}
}

type decisionReply struct {
	Model   string          `json:"model"`
	Answers json.RawMessage `json:"answers"`
	Usage   struct {
		Input       *int `json:"input_tokens"`
		Output      *int `json:"output_tokens"`
		TotalInput  *int `json:"total_input_tokens"`
		TotalOutput *int `json:"total_output_tokens"`
	} `json:"usage"`
	Feedback struct {
		BlockReason string `json:"block_reason"`
	} `json:"prompt_feedback"`
}

func matchesDecisionModel(provider, model, actual string) bool {
	if actual == model {
		return true
	}
	switch provider {
	case "local":
		return actual == ""
	case "google":
		return actual == "" || actual == "models/"+model
	case "openai":
		return openaiSnapshot.MatchString(actual)
	case "jev":
		return model == "jev-latest" && jevModelID.MatchString(actual)
	}
	return false
}

// parseDecision rejects partial answers instead of converting unknowns to 0.
// Responses from Google and Jev may include confidence. For a "no" answer it
// can be high, so only the probability of "yes" is used.
func parseDecision(provider string, r request, b []byte) (map[string]float64, DecisionUsage, error) {
	var result decisionReply
	var zero DecisionUsage
	bad := &ProviderError{Code: "provider_response"}
	if !utf8.Valid(b) || !uniqueJSON(b) || json.Unmarshal(b, &result) != nil {
		return nil, zero, bad
	}
	if result.Feedback.BlockReason != "" {
		return nil, zero, &ProviderError{Code: "provider_refused"}
	}
	if !matchesDecisionModel(provider, r.Model, result.Model) {
		return nil, zero, &ProviderError{Code: "provider_model"}
	}
	input, output := result.Usage.Input, result.Usage.Output
	if provider == "google" {
		input, output = result.Usage.TotalInput, result.Usage.TotalOutput
	}
	usage := DecisionUsage{Model: result.Model}
	if input != nil && *input < 0 || output != nil && *output < 0 {
		return nil, zero, bad
	}
	if input != nil && output != nil {
		usage.Known = true
		usage.InputTokens = *input
		usage.OutputTokens = *output
	}
	out := make(map[string]float64, len(r.Questions))
	put := func(id string, p *float64) bool {
		_, asked := r.Questions[id]
		_, seen := out[id]
		if !asked || seen || p == nil || math.IsNaN(*p) || *p < 0 || *p > 1 {
			return false
		}
		out[id] = *p
		return true
	}
	if provider == "openai" {
		var answers []struct {
			Name        string   `json:"name"`
			Type        string   `json:"type"`
			Probability *float64 `json:"probability"`
		}
		if json.Unmarshal(result.Answers, &answers) != nil {
			return nil, zero, bad
		}
		for _, a := range answers {
			if a.Type == "refusal" {
				return nil, zero, &ProviderError{Code: "provider_refused"}
			}
			if a.Type != "predicate" || !put(a.Name, a.Probability) {
				return nil, zero, bad
			}
		}
	} else {
		var answers map[string]struct {
			Type string   `json:"type"`
			Noul *float64 `json:"noul"`
		}
		if json.Unmarshal(result.Answers, &answers) != nil {
			return nil, zero, bad
		}
		for id, a := range answers {
			if a.Type != "noul" || !put(id, a.Noul) {
				return nil, zero, bad
			}
		}
	}
	if len(out) != len(r.Questions) {
		return nil, zero, bad
	}
	return out, usage, nil
}
