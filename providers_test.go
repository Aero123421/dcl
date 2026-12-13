package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
)

type fakeDecisionTransport func(*http.Request) (*http.Response, error)

func (f fakeDecisionTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func decisionTestBody(t *testing.T, model string) []byte {
	t.Helper()
	b, e := json.Marshal(request{Model: model, State: "private test draft.", Questions: map[string]question{
		"S1_a": {Type: "noul", Instructions: "Question A?"}, "S1_b": {Type: "noul", Instructions: "Question B?"},
	}})
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func providerFixture(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}

func TestDecisionAdapters(t *testing.T) {
	const apiKeyFixture = "sample-key-not-live"
	for _, tc := range []struct {
		provider, model, target, reply, returnedModel string
		output                                        int
	}{
		{"openai", "gpt-6-luna", "https://api.openai.com/v1/decisions",
			`{"model":"gpt-6-luna","answers":[{"name":"S1_b","type":"predicate","probability":0.9},{"name":"S1_a","type":"predicate","probability":0.02}],"usage":{"input_tokens":42,"input_tokens_details":{"cached_tokens":2},"output_tokens":0}}`, "gpt-6-luna", 0},
		{"google", "gemini-decision-1", "https://generativelanguage.googleapis.com/v1beta/decisions",
			`{"answers":{"S1_b":{"type":"noul","noul":0.9,"confidence":0.9},"S1_a":{"type":"noul","noul":0.02,"confidence":0.98}},"usage":{"total_input_tokens":42,"total_output_tokens":0,"total_tokens":42}}`, "", 0},
		{"jev", "jev-latest", "https://api.typesafe.ai/v1/systemone",
			`{"model":"jev-latest","answers":{"S1_a":{"type":"noul","noul":0.02},"S1_b":{"type":"noul","noul":0.9}},"usage":{"input_tokens":42,"output_tokens":12}}`, "jev-latest", 12},
		{"ollama", "nimble", "http://127.0.0.1:11434/v1/systemone",
			`{"model":"nimble","answers":{"S1_b":{"type":"noul","noul":0.9},"S1_a":{"type":"noul","noul":0.02}},"usage":{"input_tokens":42,"output_tokens":0}}`, "nimble", 0},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			if defaultModel(tc.provider) != tc.model || !providerModelOK(tc.provider, tc.model) {
				t.Fatal("unexpected default")
			}
			calls := 0
			c := &http.Client{Transport: fakeDecisionTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				if req.URL.String() != tc.target || req.Method != "POST" || req.Header.Get("Content-Type") != "application/json" {
					t.Fatal("unexpected destination or method")
				}
				var auth, google string
				if tc.provider == "google" {
					google = apiKeyFixture
				} else if tc.provider != "ollama" {
					auth = "Bearer " + apiKeyFixture
				}
				if auth != req.Header.Get("Authorization") || google != req.Header.Get("X-Goog-Api-Key") || req.Header.Get("Cookie") != "" {
					t.Fatal("provider key routing error")
				}
				b, e := io.ReadAll(req.Body)
				if e != nil {
					t.Fatal(e)
				}
				if strings.Contains(string(b), apiKeyFixture) {
					t.Fatal("key in request body")
				}
				var wire map[string]json.RawMessage
				if json.Unmarshal(b, &wire) != nil || len(wire) != 3 || string(wire["model"]) != fmt.Sprintf("%q", tc.model) {
					t.Fatal("wire fields")
				}
				stateKey := "state"
				if tc.provider == "google" || tc.provider == "openai" {
					stateKey = "input"
				}
				if string(wire[stateKey]) != `"private test draft."` {
					t.Fatal("incorrect document")
				}
				if tc.provider == "openai" {
					var arr []openAIQuestion
					if json.Unmarshal(wire["questions"], &arr) != nil || len(arr) != 2 || arr[0].Type != "predicate" || arr[0].Name != "S1_a" || arr[1].Name != "S1_b" || arr[1].Instructions != "Question B?" {
						t.Fatal("incorrect OpenAI questions")
					}
				} else {
					var byID map[string]question
					if json.Unmarshal(wire["questions"], &byID) != nil || len(byID) != 2 || byID["S1_a"].Instructions != "Question A?" || byID["S1_b"].Type != "noul" {
						t.Fatal("incorrect noul questions")
					}
				}
				return providerFixture(200, tc.reply), nil
			})}
			got, u, e := decide(context.Background(), c, tc.provider, tc.model, apiKeyFixture, decisionTestBody(t, tc.model))
			if e != nil || len(got) != 2 || got["S1_b"] != 0.9 || got["S1_a"] != 0.02 || calls != 1 {
				t.Fatal("invalid result", got, e)
			}
			if !u.Known || u.InputTokens != 42 || u.OutputTokens != tc.output || u.Model != tc.returnedModel {
				t.Fatalf("usage mismatch %+v", u)
			}
		})
	}
}

func TestDecisionInvalidAnswers(t *testing.T) {
	for _, entry := range []struct{ provider, reply string }{
		{"openai", `{"model":"gpt-6-luna","answers":[{"name":"S1_a","type":"predicate","probability":0.9},{"name":"S1_a","type":"predicate","probability":0.1}]}`},
		{"openai", `{"model":"gpt-6-luna","answers":[{"name":"S1_a","type":"predicate","probability":0.9},{"name":"wrong","type":"predicate","probability":0.1}]}`},
		{"openai", `{"model":"gpt-6-luna","answers":[{"name":"S1_a","type":"predicate","probability":0.9},{"name":"S1_b","type":"refusal"}]}`},
		{"openai", `{"model":"gpt-6-luna","answers":[{"name":"S1_a","type":"predicate","probability":0.9},{"name":"S1_b","type":"predicate","probability":null}]}`},
		{"openai", `{"model":"other","answers":[{"name":"S1_a","type":"predicate","probability":0.9},{"name":"S1_b","type":"predicate","probability":0.1}]}`},
		{"google", `{"answers":{"S1_a":{"type":"noul","confidence":0.8},"S1_b":{"type":"noul","noul":0.01}}}`},
		{"google", `{"answers":{"S1_a":{"type":"noul","noul":0.8},"S1_b":{"type":"noul","noul":0.01}},"prompt_feedback":{"block_reason":"blocked"}}`},
		{"google", `{"answers":{"S1_a":{"type":"noul","noul":0.8},"S1_b":{"type":"noul","noul":0.01}},"usage":{"total_input_tokens":-3}}`},
		{"google", `{"answers":{"S1_a":{"type":"noul","noul":0.8},"S1_a":{"type":"noul","noul":0.8},"S1_b":{"type":"noul","noul":0.01}}}`},
		{"jev", `{"model":"jev-latest","answers":{"S1_a":{"type":"noul","noul":1.1},"S1_b":{"type":"noul","noul":0.01}}}`},
		{"jev", `{"model":"jev-latest","answers":{"S1_b":{"type":"noul","noul":0.01}}}`},
		{"ollama", `{"model":"nimble","answers":{"S1_a":{"type":"noul","noul":0.5},"S1_b":{"type":"noul","noul":0.01},"S1_c":{"type":"noul","noul":0.01}}}`},
		{"ollama", `{"model":"nimble","answers":{"S1_a":{"type":"noul","noul":0.5},"s1_b":{"type":"noul","noul":0.01}}}`},
		{"google", "private test draft."},
		{"google", "{}{}"},
		{"google", strings.Repeat("x", (1<<20)+1)},
	} {
		model := defaultModel(entry.provider)
		c := &http.Client{Transport: fakeDecisionTransport(func(*http.Request) (*http.Response, error) { return providerFixture(200, entry.reply), nil })}
		a, _, e := decide(context.Background(), c, entry.provider, model, "test-key", decisionTestBody(t, model))
		var pe *ProviderError
		if !errors.As(e, &pe) || a != nil || strings.Contains(e.Error(), "test-key") || strings.Contains(e.Error(), "private test draft") {
			t.Fatal("invalid response accepted", entry.provider)
		}
	}
}
func TestDecisionMissingUsage(t *testing.T) {
	body := decisionTestBody(t, "gemini-decision-1")
	c := &http.Client{Transport: fakeDecisionTransport(func(*http.Request) (*http.Response, error) {
		return providerFixture(200, `{"answers":{"S1_a":{"type":"noul","noul":0.02},"S1_b":{"type":"noul","noul":0.99}}}`), nil
	})}
	a, u, e := decide(context.Background(), c, "google", "gemini-decision-1", "fixture", body)
	if e != nil || len(a) != 2 || u.Known {
		t.Fatal("invalid missing-usage semantics")
	}
}

func TestDecisionNoRedirectOrRawError(t *testing.T) {
	for _, code := range []int{0, 301, 302, 307, 401, 429, 500} {
		calls := 0
		c := &http.Client{Transport: fakeDecisionTransport(func(*http.Request) (*http.Response, error) {
			calls++
			if calls > 1 {
				t.Fatal("outbound redirect followed")
			}
			if code == 0 {
				return nil, errors.New("test-key private test draft")
			}
			r := providerFixture(code, "test-key private test draft")
			r.Header.Set("Location", "https://invalid.invalid/disallowed")
			return r, nil
		})}
		_, _, e := decide(context.Background(), c, "openai", "gpt-6-luna", "test-key", decisionTestBody(t, "gpt-6-luna"))
		var pe *ProviderError
		if calls != 1 || !errors.As(e, &pe) || pe.StatusCode != code || strings.Contains(e.Error(), "test-key") || strings.Contains(e.Error(), "private") || pe.Retryable != (code == 0 || code == 429 || code >= 500) {
			t.Fatal("unsafe HTTP result", code, e)
		}
	}
}

func TestDecisionNoUnexpectedRequests(t *testing.T) {
	c := &http.Client{Transport: fakeDecisionTransport(func(*http.Request) (*http.Response, error) { t.Fatal("unexpected request"); return nil, nil })}
	for _, tc := range []struct{ provider, model, key string }{
		{"openai", "gpt-6-luna", ""}, {"google", "gemini-decision-1", "bad key"}, {"jev", "jev-latest", "a\nb"},
		{"openai", "unsupported", "fixture"}, {"jev", "../../no", "fixture"}, {"ollama", "clef:cloud", ""},
		{"https://example.invalid", "nimble", "fixture"},
	} {
		if _, _, e := decide(context.Background(), c, tc.provider, tc.model, tc.key, decisionTestBody(t, tc.model)); e == nil {
			t.Fatal("invalid settings accepted")
		}
	}
	for _, raw := range []string{`{}`, `{"model":"nimble","state":"x","questions":{}}`, `{"model":"nimble","state":"x","questions":{"y":{"type":"choice","instructions":"test"}}}`, `{"model":"nimble","state":"x","questions":{"y":{"type":"noul","instructions":"test"}},"endpoint":"no"}`} {
		if _, _, e := decide(context.Background(), c, "ollama", "nimble", "", []byte(raw)); e == nil {
			t.Fatal("invalid body accepted")
		}
	}
}

type failedDecisionBody struct{ err error }

func (f failedDecisionBody) Read([]byte) (int, error) { return 0, f.err }

func TestDecisionInterrupted(t *testing.T) {
	for _, tc := range []struct {
		reason error
		code   string
		retry  bool
	}{
		{context.Canceled, "provider_cancelled", false},
		{context.DeadlineExceeded, "provider_timeout", true},
	} {
		for _, atBody := range []bool{true, false} {
			c := &http.Client{Transport: fakeDecisionTransport(func(*http.Request) (*http.Response, error) {
				err := fmt.Errorf("private draft: %w", tc.reason)
				if !atBody {
					return nil, err
				}
				res := providerFixture(200, "")
				res.Body = io.NopCloser(failedDecisionBody{err})
				return res, nil
			})}
			res, _, e := decide(context.Background(), c, "ollama", "nimble", "", decisionTestBody(t, "nimble"))
			var pe *ProviderError
			if res != nil || !errors.As(e, &pe) || pe.Code != tc.code || pe.Retryable != tc.retry || strings.Contains(e.Error(), "private") {
				t.Fatal("incorrect decision error", e)
			}
		}
	}
}

func TestDecisionModelNames(t *testing.T) {
	for _, tc := range []struct {
		provider, model, server string
		ok                      bool
	}{
		{"openai", "gpt-6-luna", "gpt-6-luna-2026-01-01", true},
		{"openai", "gpt-6-luna", "gpt-6-luna-unknown", false},
		{"google", "gemini-decision-1", "models/gemini-decision-1", true},
		{"google", "gemini-decision-1", "models/gemini-decision-2", false},
		{"jev", "jev-latest", "jev-preview", true},
		{"jev", "jev-preview", "jev-latest", false},
		{"jev", "jev-latest", "jev-untrusted\n", false},
		{"ollama", "nimble", "", false},
	} {
		if matchesDecisionModel(tc.provider, tc.model, tc.server) != tc.ok {
			t.Fatal("incorrect model alias handling", tc.provider, tc.server)
		}
	}
}
