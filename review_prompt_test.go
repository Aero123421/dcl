package main

import (
	"os"
	"testing"
)

func TestReviewPositionalCriterion(t *testing.T) {
	t.Chdir(t.TempDir())
	const criterion = "AI SLOPなてん"
	if err := os.WriteFile("README.ja.md", []byte("draft"), 0600); err != nil {
		t.Fatal(err)
	}
	parse := func(args ...string) (scanOptions, []string) {
		t.Helper()
		o, _, paths, err := reviewFlags(append([]string{"--no-config", "--model", "laya", "--dry-run"}, args...))
		if err != nil {
			t.Fatal(err)
		}
		return o, paths
	}
	o, paths := parse("README.ja.md", criterion)
	if len(paths) != 1 || o.prompt != "対象部分に「AI SLOPなてん」に該当する具体的な箇所がありますか？" {
		t.Fatal(paths, o.prompt)
	}
	o, paths = parse("-", "Is this repetitive?")
	if len(paths) != 1 || o.prompt != "Is this repetitive?" {
		t.Fatal(paths, o.prompt)
	}
	for _, args := range [][]string{{"--", "README.ja.md", criterion}, {"README.ja.md", "missing draft.md"}, {"README.ja.md", "draft"}, {"README.ja.md", "docs/次の原稿"}, {"README.ja.md", criterion, "--prompt", "Check?"}} {
		if _, p := parse(args...); len(p) != 2 {
			t.Fatal(args)
		}
	}
	if err := os.WriteFile(criterion, []byte("text"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, p := parse("README.ja.md", criterion); len(p) != 2 {
		t.Fatal(p)
	}
}
