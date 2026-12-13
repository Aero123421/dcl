package main

import (
	"errors"
	"fmt"
)

type failure struct {
	Code, Phase, Message string
	Exit                 int
	Details              map[string]any
}

func (f *failure) Error() string { return f.Message }
func fault(code, phase, text string) error {
	return &failure{Code: code, Phase: phase, Message: text, Exit: 2}
}
func budgetError(n, batches, maxQuestions, maxRequests int) error {
	return &failure{Code: "budget_exceeded", Phase: "plan", Exit: 2, Message: fmt.Sprintf("over budget: %d questions, %d batches required, no requests sent", n, batches), Details: map[string]any{"required_questions": n, "required_requests": batches, "max_questions": maxQuestions, "max_requests": maxRequests, "sent": 0}}
}
func diagnostic(err error) map[string]any {
	v := map[string]any{"status": "error", "code": "invalid_request", "phase": "input", "message": err.Error(), "retryable": false}
	var f *failure
	var pe *ProviderError
	switch {
	case errors.As(err, &f):
		v["code"] = f.Code
		v["phase"] = f.Phase
		if f.Details != nil {
			v["details"] = f.Details
		}
		if f.Exit == 1 {
			v["status"] = "revise"
		}
	case errors.As(err, &pe):
		v["code"] = pe.Code
		v["phase"] = "provider"
		v["retryable"] = pe.Retryable
		if pe.StatusCode > 0 {
			v["http_status"] = pe.StatusCode
		}
	}
	return v
}
