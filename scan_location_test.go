package main

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestScanLocation(t *testing.T) {
	const src = "\ufeffa\r\n語🌟e\u0301\n完"
	x := newScanIndex(src)
	for i := range src {
		for j := range x.offsets {
			end := x.offsets[j]
			if end <= i {
				continue
			}
			s := span(src, 1, i, end)
			want := scanLocation{Start: i, End: end, Line: s.Line, Column: s.Column, EndLine: s.EndLine, EndColumn: s.EndColumn, StartChar: utf8.RuneCountInString(src[:i]) + 1, LastChar: utf8.RuneCountInString(src[:end])}
			if got := x.location(i, end); got != want {
				t.Fatalf("%q: got %+v want %+v", src[i:end], got, want)
			}
		}
	}
	loc := x.location(len("\ufeffa\r\n語"), len(src))
	b, err := json.Marshal(loc)
	if err != nil || string(b) != `{"start_byte":9,"end_byte":20,"line":2,"column":2,"end_line":3,"end_column":2,"start_char":6,"last_char":10}` {
		t.Fatal(string(b), err)
	}
	if s := x.label("-", loc); s != "stdin 6–10文字目" {
		t.Fatal(s)
	}
	if s := x.label("原稿.txt", loc); s != "原稿.txt:2:2–3:1" {
		t.Fatal(s)
	}
	single := x.location(9, 13)
	if s := x.label("-", single); s != "stdin 6文字目" {
		t.Fatal(s)
	}
	if s := x.label("原稿.txt", single); s != "原稿.txt:2:2" {
		t.Fatal(s)
	}
	if s := x.label("x\x1b[31m\n\u202e.txt", loc); strings.ContainsAny(s, "\x1b\n\u202e") || !strings.Contains(s, `\x1b`) {
		t.Fatal(s)
	}
}

func TestScanExpand(t *testing.T) {
	const src = "一二🌟abc四五"
	x := newScanIndex(src)
	target := segRange{len("一二🌟"), len("一二🌟abc")}
	region := segRange{len("一"), len("一二🌟abc四")}
	for n, want := range map[int]string{0: "abc", 1: "🌟abc四", 2: "二🌟abc四", 1000: "二🌟abc四"} {
		r := x.expand(target, region, n)
		if got := src[r.lo:r.hi]; got != want {
			t.Fatalf("context %d: got %q want %q", n, got, want)
		}
	}
}
