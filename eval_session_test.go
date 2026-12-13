//go:build linux || darwin

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Exercise a registered model through real pipes with a deterministic
// stand-in for Python. No dependencies, listening sockets or model downloads.
func TestEvalSessionLifetime(t *testing.T) {
	for _, tc := range []struct{ name, exit string }{
		{"normal", "0"}, {"shutdown_failure", "3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := modelFixture(t)
			worker := `#!/bin/sh
printf 'open\n' >> "$HOME/lifetime"
while IFS= read -r line; do
  printf 'run\n' >> "$HOME/lifetime"
  printf '%s\n' '{"answers":{"q0_0":{"type":"noul","noul":0.1}}}'
done
printf 'close\n' >> "$HOME/lifetime"
exit ` + tc.exit + "\n"
			if err := os.WriteFile(m.Python, []byte(worker), 0700); err != nil {
				t.Fatal(err)
			}
			added, err := addModel(m.Name, modelFixtureArgs(m))
			if err != nil {
				t.Fatal(err)
			}
			cases := evalCaseFile(t, `[{"id":"sample","lang":"en","rule":"scope","flag":["All versions fail."],"allow":["I tested one version."]}]`)
			p := sample(t)
			p.Checks = p.Checks[:1]
			o := evalArgs(t, "eval", "--profile", m.Name, "--offline", "--cases", cases, "--repeat", "2")
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			o.dry = true
			plan, err := conductEval(ctx, "eval", o, p, planDraft, nil)
			if err != nil || plan.Requests != 0 || plan.LocalBatches != 4 || plan.Results[0].ModelDigest != added.Digest {
				t.Fatalf("incorrect offline plan %v / %v", plan, err)
			}
			log := filepath.Join(os.Getenv("HOME"), "lifetime")
			if _, err := os.Stat(log); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("dry run started the model")
			}
			o.dry = false
			out, err := conductEval(ctx, "eval", o, p, planDraft, runDraft)
			b, e := os.ReadFile(log)
			if e != nil || string(b) != "open\nrun\nrun\nrun\nrun\nclose\n" {
				t.Fatalf("unexpected session lifetime %s / %v / %v", b, e, err)
			}
			if tc.exit == "0" {
				if err != nil || out.Status != "completed" || out.Results[0].ScoreKind != "p_yes" || out.Results[0].Metrics.Overall.Pairs != 2 {
					t.Fatalf("expected complete evaluation %v / %v", out, err)
				}
			} else {
				var f *failure
				if !errors.As(err, &f) || f.Code != "runtime_exit" || len(out.Results) != 0 {
					t.Fatalf("accepted failed shutdown %v / %v", out, err)
				}
			}
		})
	}
}
