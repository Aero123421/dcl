package main

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestScanRegions(t *testing.T) {
	src := "\uFEFF# 題\r\n\r\n 前章\r\n本文 `変数`続き[参照](url)終わり\n\n" +
		"> 引用\n```\ncode\n```\n\n- 次章　\n"
	for _, format := range []string{"", "plain", "markdown", "auto"} {
		want := []string{"前章\r\n本文", "続き", "終わり", "次章"}
		if format == "" || format == "plain" {
			want = []string{strings.TrimSpace(strings.TrimPrefix(src, "\uFEFF"))}
		}
		var got []string
		last := 0
		for _, r := range scanRegions(src, format) {
			if r.lo < last || r.hi <= r.lo || r.hi > len(src) {
				t.Fatalf("%s: bad range %+v after %d", format, r, last)
			}
			got = append(got, src[r.lo:r.hi])
			last = r.hi
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s: got %q, want %q", format, got, want)
		}
		for _, blank := range []string{"", "\uFEFF", " \r\n　\t"} {
			if len(scanRegions(blank, format)) != 0 {
				t.Fatalf("%s: whitespace produced a target", format)
			}
		}
	}
	if len(scanRegions("\uFEFF# 題\n\n`code` [link](url)\n\n> 末尾", "markdown")) != 0 {
		t.Fatal("protected-only input produced a target")
	}
}

func TestScanWindowsTail(t *testing.T) {
	for _, tc := range []struct {
		text       string
		size, step int
		want       []string
	}{
		{"", 4, 2, nil},
		{"abc", 0, 2, nil},
		{"abc", 4, 0, nil},
		{"八🍎", 5, 1, []string{"八🍎"}},
		{"あ😄中c", 4, 2, []string{"あ😄中c"}},
		{"abcあ😄中", 4, 2, []string{"abcあ", "cあ😄中"}},
		{"abcあ😄中d", 4, 2, []string{"abcあ", "cあ😄中", "あ😄中d"}},
		{"123456", 2, 8, []string{"12", "34", "56"}},
	} {
		var got []string
		for _, r := range scanWindows(tc.text, tc.size, tc.step) {
			got = append(got, tc.text[r.lo:r.hi])
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%q: got %q, want %q", tc.text, got, tc.want)
		}
	}
}

func TestScanChildrenCoverage(t *testing.T) {
	runes := []rune(strings.Repeat("語A🍎é\r\n", 45))
	for n := range len(runes) {
		src := string(runes[:n])
		for _, minSize := range []int{1, 2, 7, 16, 63, 256} {
			out := scanChildren(src, minSize)
			if n <= minSize {
				if len(out) != 0 {
					t.Fatal("minimum-size window produced children")
				}
				continue
			}
			start, end := -1, 0
			for _, r := range out {
				part := src[r.lo:r.hi]
				if r.lo <= start || r.lo > end || r.hi <= end || !utf8.ValidString(part) ||
					utf8.RuneCountInString(part) != max(minSize, (n+1)/2) {
					t.Fatalf("n=%d min=%d: invalid children %v", n, minSize, out)
				}
				start, end = r.lo, r.hi
			}
			if end != len(src) || len(out) > 3 {
				t.Fatalf("n=%d min=%d: got %v", n, minSize, out)
			}
		}
	}
}
