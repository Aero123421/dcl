package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Bytes and line/column endpoints follow Span's half-open convention.
// Character numbers are one-based and inclusive, as in the human labels.
type scanLocation struct {
	Start     int `json:"start_byte"`
	End       int `json:"end_byte"`
	Line      int `json:"line"`
	Column    int `json:"column"`
	EndLine   int `json:"end_line"`
	EndColumn int `json:"end_column"`
	StartChar int `json:"start_char"`
	LastChar  int `json:"last_char"`
}

// Scan windows can arrive out of order during refinement. Index the original
// UTF-8 input once, retaining the BOM and counting both bytes of CRLF.
type scanIndex struct {
	offsets []int // byte offset of each code point, followed by EOF
	lines   []int // code point index of each line start
}

func newScanIndex(src string) *scanIndex {
	x := &scanIndex{
		offsets: make([]int, 0, utf8.RuneCountInString(src)+1),
		lines:   []int{0},
	}
	for i, r := range src {
		x.offsets = append(x.offsets, i)
		if r == '\n' {
			x.lines = append(x.lines, len(x.offsets))
		}
	}
	x.offsets = append(x.offsets, len(src))
	return x
}

func (x *scanIndex) point(char int) (line, column int) {
	line = sort.SearchInts(x.lines, char+1)
	return line, char - x.lines[line-1] + 1
}

// Callers pass nonempty ranges on UTF-8 boundaries in the original input.
func (x *scanIndex) location(lo, hi int) scanLocation {
	first, end := sort.SearchInts(x.offsets, lo), sort.SearchInts(x.offsets, hi)
	l, c := x.point(first)
	el, ec := x.point(end)
	return scanLocation{
		Start: lo, End: hi, Line: l, Column: c, EndLine: el, EndColumn: ec,
		StartChar: first + 1, LastChar: end,
	}
}

func (x *scanIndex) expand(target, region segRange, n int) segRange {
	n = min(max(0, n), len(x.offsets)-1)
	first := max(0, sort.SearchInts(x.offsets, target.lo)-n)
	end := min(len(x.offsets)-1, sort.SearchInts(x.offsets, target.hi)+n)
	return segRange{max(region.lo, x.offsets[first]), min(region.hi, x.offsets[end])}
}

func (x *scanIndex) label(path string, loc scanLocation) string {
	if path == "-" {
		if loc.StartChar == loc.LastChar {
			return fmt.Sprintf(tr("stdin %d文字目", "stdin character %d"), loc.StartChar)
		}
		return fmt.Sprintf(tr("stdin %d–%d文字目", "stdin characters %d–%d"), loc.StartChar, loc.LastChar)
	}
	if !utf8.ValidString(path) || strings.IndexFunc(path, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		path = strconv.Quote(path)
	}
	start := fmt.Sprintf("%s:%d:%d", path, loc.Line, loc.Column)
	if loc.StartChar == loc.LastChar {
		return start
	}
	// Show the final included character, even for a match ending at EOF.
	l, c := x.point(loc.LastChar - 1)
	return fmt.Sprintf("%s–%d:%d", start, l, c)
}
