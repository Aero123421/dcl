package main

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// scanRegions keeps raw source offsets. In plain mode even paragraph breaks
// are just text. Markdown protection, when requested, creates hard boundaries
// so neither a target nor its surrounding context crosses a protected span.
func scanRegions(src, format string) []segRange {
	text := strings.TrimPrefix(src, "\uFEFF")
	base := len(src) - len(text)
	var regions []segRange
	emit := func(lo, hi int) {
		part := strings.TrimLeftFunc(text[lo:hi], unicode.IsSpace)
		lo = hi - len(part)
		part = strings.TrimRightFunc(part, unicode.IsSpace)
		if len(part) != 0 {
			regions = append(regions, segRange{base + lo, base + lo + len(part)})
		}
	}
	if format != "markdown" && format != "auto" {
		emit(0, len(text))
		return regions
	}
	view := segParse(text, true)
	for _, b := range view.blocks {
		start := b.lo
		for i := b.lo; i < b.hi; i++ {
			if view.mask[i] {
				if start < i {
					emit(start, i)
				}
				start = i + 1
			}
		}
		emit(start, b.hi)
	}
	return regions
}

// scanWindows takes counts in Unicode code points and returns byte ranges
// relative to text. Advance both ends monotonically even for dense overlaps.
func scanWindows(text string, size, step int) []segRange {
	if text == "" || size <= 0 || step <= 0 {
		return nil
	}
	n := utf8.RuneCountInString(text)
	if n <= size {
		return []segRange{{0, len(text)}}
	}
	step = min(step, size)
	advance := func(at, count int) int {
		if n == len(text) {
			return at + count
		}
		for range count {
			_, width := utf8.DecodeRuneInString(text[at:])
			at += width
		}
		return at
	}
	remaining := n - size
	out := make([]segRange, 0, 2+(remaining-1)/step)
	lo, hi := 0, advance(0, size)
	out = append(out, segRange{lo, hi})
	for remaining > 0 {
		// Anchor the last full-size window to the end instead of emitting
		// a short fragment or repeating an already aligned final window.
		move := min(step, remaining)
		lo, hi = advance(lo, move), advance(hi, move)
		out = append(out, segRange{lo, hi})
		remaining -= move
	}
	return out
}

// scanChildren refines a positive window with at most three smaller targets.
// Round halves up to preserve coverage for odd sizes and guarantee progress.
func scanChildren(text string, minSize int) []segRange {
	n := utf8.RuneCountInString(text)
	if minSize < 1 || n <= minSize {
		return nil
	}
	size := max(minSize, (n+1)/2)
	return scanWindows(text, size, (size+1)/2)
}
