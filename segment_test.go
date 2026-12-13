package main

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSegmentStudyCorpus(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		n          int
	}{
		{"joined", "I tested the patch on one setup. All three runs passed.", 2},
		{"wrapped", "I tested the patch on one\nsetup. All three runs passed.", 2},
		{"single-letter", "I tested configuration A. I did not test B.", 2},
		{"list", "1. Save changes.\n2. Close the dialog.", 2},
		{"markdown", "# Result\n\n> User report.\n\nThe test passed.\n\n```text\nOK\n```\n", 1},
		{"version", "Version 4.1 failed. Version 4.2 passed.", 2},
		{"quotation-ja", "テストは通った。「他の環境では未確認です」と担当者は述べた。", 2},
		{"ja", "3回中2回成功した。残りの1回は失敗した。", 2},
		{"crlf", "The run failed.\r\nThe retry passed.\r\n", 2},
		{"decimals", "The average was 1.5 seconds. The maximum was 3 seconds.", 2},
		{"abbr", "We asked Dr. Smith. The release is ready.", 2},
		{"japanese-wrapped", "この結果は今回の設定でのみ\n確認した。", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spans, e := split(tc.text, "sentence", "")
			if e != nil || len(spans) != tc.n {
				t.Fatalf("wanted %d, got %+v, err %v", tc.n, spans, e)
			}
			assertSegPositions(t, tc.text, spans)
		})
	}
}

func assertSegPositions(t *testing.T, src string, spans []Span) {
	t.Helper()
	end := 0
	for _, s := range spans {
		if s.Start < end || s.Start >= s.End || s.End > len(src) || src[s.Start:s.End] != s.Text || !utf8.ValidString(s.Text) {
			t.Fatalf("invalid source range %+v", s)
		}
		line := strings.Count(src[:s.Start], "\n") + 1
		col := utf8.RuneCountInString(src[strings.LastIndexByte(src[:s.Start], '\n')+1:s.Start]) + 1
		if s.Line != line || s.Column != col {
			t.Fatalf("wrong position %+v", s)
		}
		end = s.End
	}
}

func TestSegmentMarkup(t *testing.T) {
	for _, tc := range []struct {
		src  string
		want []string
	}{
		{"# Heading\r\n> Quoted\r\n\r\n- [x] あいう。\r\n- first line\r\n  wrapped.\r\n\r\n~~~go\r\nx := 1\r\n~~~\r\nDone.", []string{"あいう。", "first line\r\n  wrapped.", "Done."}},
		{"1. 1 test passed.\n2) 2 files changed.", []string{"1 test passed.", "2 files changed."}},
		{"Run ``A. B.`` then read [Some. Details.](https://example.org/a_(b)). Done!", []string{"Run ``A. B.`` then read [Some. Details.](https://example.org/a_(b)).", "Done!"}},
		{"**Fixed.** See https://a.example/x. Done.", []string{"**Fixed.**", "See https://a.example/x.", "Done."}},
		{"Keep `A.\nB.` intact. Pass.", []string{"Keep `A.\nB.` intact.", "Pass."}},
		{"Summary\n---\n\nA | B\n---|---\n10|20\n\nBody.", []string{"Body."}},
		{"See Dr. J. Smith, e.g. test no. 5 on v3.1. No. It failed.", []string{"See Dr. J. Smith, e.g. test no. 5 on v3.1.", "No.", "It failed."}},
		{"「成功した。」と報告した。失敗？いいえ。", []string{"「成功した。」と報告した。", "失敗？", "いいえ。"}},
		{"- `id`\n- [title](https://foo)\n- Actual sentence.", []string{"Actual sentence."}},
		{"Status.\n\n    Some code.\n    Second line.\n\nMore.", []string{"Status.", "More."}},
	} {
		got, e := splitFormat(tc.src, "sentence", "", "markdown")
		if e != nil {
			t.Fatal(e)
		}
		assertSegPositions(t, tc.src, got)
		var text []string
		for _, s := range got {
			text = append(text, s.Text)
		}
		if !slices.Equal(tc.want, text) {
			t.Fatalf("wanted %q, got %q", tc.want, text)
		}
	}
}

func TestSegmentProtected(t *testing.T) {
	src := "> Keep.\nRead `name` and `name` then [link](https://e.example/).\n\n````txt\r\nline\r\n```\r\n````\n\nhttps://a.example/path."
	want := []string{"> Keep.", "`name`", "`name`", "[link](https://e.example/)", "````txt\r\nline\r\n```\r\n````", "https://a.example/path"}
	if got := protectedParts(src); !slices.Equal(got, want) {
		t.Fatalf("protected=%q", got)
	}
	for _, v := range want {
		changed := strings.Replace(src, v, "x", 1)
		if slices.Equal(protectedParts(changed), want) {
			t.Fatalf("unchanged after modifying %q", v)
		}
	}
	if _, e := splitFormat("> Quote\n```\ncode\n```\n", "sentence", "", "markdown"); e == nil {
		t.Fatal("no prose must not pass silently")
	}
}

func TestSegmentFormats(t *testing.T) {
	src := "# Heading\n> Quote\nReal text.\nSoft\nwrap."
	for _, tc := range []struct {
		format, unit string
		n            int
	}{
		{"plain", "line", 5}, {"markdown", "line", 3}, {"auto", "sentence", 2}, {"markdown", "document", 1}, {"auto", "paragraph", 1},
	} {
		got, e := splitFormat(src, tc.unit, "", tc.format)
		if e != nil || len(got) != tc.n {
			t.Fatal(tc, got, e)
		}
		assertSegPositions(t, src, got)
	}
	if _, e := splitFormat(src, "line", "", "pdf"); e == nil {
		t.Fatal("unsupported format accepted")
	}
	if _, e := splitFormat("😀", "range", "1:3", "markdown"); e == nil {
		t.Fatal("invalid byte boundary")
	}
}

func FuzzSegment(f *testing.F) {
	for _, v := range []string{"   1. 1", "こんにちは。\r\n> Quote\nHi.", "``x``", "###", "\n", "X. Y.", "[[", "- [ ] A"} {
		f.Add(v)
	}
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 32768 || !utf8.ValidString(src) {
			t.Skip()
		}
		for _, unit := range []string{"sentence", "paragraph", "line"} {
			if got, e := splitFormat(src, unit, "", "markdown"); e == nil {
				assertSegPositions(t, src, got)
			}
		}
	})
}
