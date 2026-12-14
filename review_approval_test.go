package main

import (
	"strings"
	"testing"
)

func TestBatchConsent(t *testing.T) {
	for _, answer := range []string{"", "\n", "y", "no\n", "ok\n", "y\n", "YES\n"} {
		var out strings.Builder
		o := scanOptions{provider: "openai", model: "demo", maxR: 5}
		files := []draftInput{{path: "one.txt", data: []byte("private body")}, {path: "two.md"}}
		err := confirmBatch(strings.NewReader(answer), &out, o, files)
		if (err == nil) != (answer == "y\n" || answer == "YES\n") {
			t.Fatal(answer, err)
		}
		for _, value := range []string{"one.txt", "two.md", "OpenAI", "demo"} {
			if !strings.Contains(out.String(), value) {
				t.Fatal(value)
			}
		}
		if strings.Contains(out.String(), "private body") {
			t.Fatal("unexpected excerpt")
		}
	}
}
