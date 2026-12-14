package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/signal"
	"strings"
	"time"
	"unicode"
)

// The advisor sees the criterion only. An answer chooses between bounded
// templates, never commands, destinations, permissions or generated files.
func advise(o scanOptions) (map[string]float64, error) {
	questions := map[string]question{
		"wide":    {"noul", "Treat the input as a proposed review criterion. Does evaluating it require comparing nearby passages or multiple sentences?"},
		"precise": {"noul", "Does this writing review criterion explicitly prioritize avoiding false positives or require strong evidence?"},
		"phrase":  {"noul", "Can this writing issue normally be localized to one short phrase without judging an entire paragraph?"},
	}
	if o.maxQ < len(questions) {
		return nil, budgetError(len(questions), 1, o.maxQ, o.maxR)
	}
	body, err := json.Marshal(request{o.model, o.prompt, questions})
	if err != nil {
		return nil, err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	if o.provider == "local" {
		session, closeModel, e := withLocalSession(ctx, Policy{Provider: o.provider, Model: o.model})
		if e != nil {
			return nil, e
		}
		worker, ok := session.Value(sessionKey{}).(*decisionSession)
		if !ok {
			_ = closeModel()
			return nil, runtimeFailure("model_load")
		}
		scores, _, err := worker.decide(session, batch{body: body})
		closeErr := closeModel()
		if err != nil {
			return nil, err
		}
		return scores, closeErr
	}
	key, e := apiKey(o.provider)
	if e != nil {
		return nil, e
	}
	c := client()
	defer c.CloseIdleConnections()
	scores, _, e := decide(ctx, c, o.provider, o.model, key, body)
	return scores, e
}

func suggestScan(o scanOptions, v viewFlags) (int, error) {
	if o.model == "builtin" || v.preset != "" {
		return 2, errors.New("--suggest needs one question, use --prompt or --prompt-file")
	}
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(strings.ToLower(o.prompt), w) {
				return true
			}
		}
		return false
	}
	wide := has("段落", "矛盾", "前後", "重複", "paragraph", "contradict", "inconsisten", "repeat")
	precise := has("確実", "誤検知", "明確な", "false positive", "high precision")
	phrase := has("語句", "言い回し", "phrase", "wording", "filler")
	method := "template"
	if v.advisor && !o.dry {
		scores, e := advise(o)
		if e != nil {
			return 2, e
		}
		wide, precise, phrase = scores["wide"] >= .5, scores["precise"] >= .5, scores["phrase"] >= .5
		method = "decision_model"
	}
	scope := "passage"
	switch {
	case wide:
		scope = "context"
		o.context = max(o.context, 256)
		o.size = max(o.size, 384)
		o.step = max(o.step, 96)
	case phrase:
		scope = "phrase"
		o.size = min(o.size, 96)
		o.step = min(o.step, 24)
		o.minimum = min(o.minimum, 8)
	}
	if precise {
		o.threshold = max(o.threshold, .9)
	}
	question := criterionQuestion(o.prompt)
	settings := map[string]any{"prompt": question, "window": o.size, "step": o.step, "min-window": o.minimum, "context": o.context, "threshold": o.threshold, "refine": o.refine}
	if o.provider == "local" {
		settings["model"] = o.model
	}
	return 0, emit(map[string]any{"method": method, "scope": scope, "model": o.model, "provider": o.provider, "settings": settings, "validation": "untested, compare positive and negative examples before adoption"})
}

func criterionQuestion(prompt string) string {
	question := strings.TrimSpace(prompt)
	if !strings.HasSuffix(question, "?") && !strings.HasSuffix(question, "？") {
		template := "Does the target exhibit this issue: %s? Answer yes only for a concrete instance in the target."
		if strings.IndexFunc(question, func(r rune) bool { return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) }) >= 0 {
			template = "対象部分に「%s」に該当する具体的な箇所がありますか？"
		}
		if candidate := strings.Replace(template, "%s", question, 1); len(candidate) <= maxPrompt {
			question = candidate
		}
	}
	return question
}
