package main

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// segRange and the mask index the original UTF-8 bytes. No normalization,
// placeholder substitution, or re-encoding is needed to recover a source span.
type segRange struct{ lo, hi int }
type segView struct {
	lines, blocks []segRange
	mask          []bool
	held          []string
}

var (
	segList      = regexp.MustCompile(`^(?:[-+*]|[0-9]{1,9}[.)])(?:[ \t]+|$)(?:\[[ Xx]\](?:[ \t]+|$))?`)
	segHeading   = regexp.MustCompile(`^#{1,6}([ \t]|$)`)
	segUnderline = regexp.MustCompile(`^(=+|-+)$`)
	segRule      = regexp.MustCompile(`^(?:\*[ \t]*){3,}$|^(?:_[ \t]*){3,}$|^(?:-[ \t]*){3,}$`)
	segRef       = regexp.MustCompile(`^\[[^]\r\n]+\]:[ \t]*\S`)
	segTableLine = regexp.MustCompile(`^\|?[ \t]*:?-+:?[ \t]*(?:\|[ \t]*:?-+:?[ \t]*)+\|?$`)
	segURL       = regexp.MustCompile(`(?i)^(?:<(?:https?://|mailto:)[^<>\s]+>|https?://[^\s<>"'。！？]+)`)
	segKnown     = regexp.MustCompile(`(?i)(?:^|\s)(?:e\.g|i\.e|cf|mr|ms|mrs|dr|prof|vs|fig|eq|ref|rev|approx)\.$`)
	segNumbered  = regexp.MustCompile(`(?i)(?:^|\s)(?:no|vol|p|pp)\.$`)
	segInitial   = regexp.MustCompile(`(?:^|(?:Mr|Dr|Mrs|Ms|Prof|[A-Z])\.\s)[A-Z]\.$`)
	segDotted    = regexp.MustCompile(`(?:^|\s)(?:(?:[a-zA-Z]\.){2,}|etc\.|Inc\.|Jr\.|Sr\.)$`)
)

func split(s, unit, focus string) ([]Span, error) {
	return splitFormat(s, unit, focus, "auto")
}

func splitFormat(s, unit, focus, format string) ([]Span, error) {
	if format == "" {
		format = "auto"
	}
	if format != "plain" && format != "auto" && format != "markdown" {
		return nil, errors.New("format must be auto, markdown, or plain")
	}
	if !utf8.ValidString(s) {
		return nil, errors.New("draft must be UTF-8")
	}
	if focus != "" {
		a, b, ok := strings.Cut(focus, ":")
		lo, e := strconv.Atoi(a)
		hi, f := strconv.Atoi(b)
		if !ok || e != nil || f != nil || lo < 0 || hi <= lo || hi > len(s) || !utf8.ValidString(s[lo:hi]) || strings.TrimSpace(s[lo:hi]) == "" {
			return nil, errors.New("expected a nonempty UTF-8 byte range START:END (0-based, exclusive end)")
		}
		return []Span{span(s, 1, lo, hi)}, nil
	}
	md := format != "plain" && unit != "document"
	v := segParse(s, md)
	var out []Span
	// Emitted ranges are ordered. Scan each byte once for line/column locations.
	offset, line, column := 0, 1, 1
	advance := func(end int) (int, int) {
		part := s[offset:end]
		if j := strings.LastIndexByte(part, '\n'); j >= 0 {
			line += strings.Count(part, "\n")
			column = 1
			part = part[j+1:]
		}
		column += utf8.RuneCountInString(part)
		offset = end
		return line, column
	}
	emit := func(lo, hi int) {
		if len(out) > unitLimit {
			return
		}
		text := strings.TrimLeftFunc(s[lo:hi], unicode.IsSpace)
		lo = hi - len(text)
		text = strings.TrimRightFunc(text, unicode.IsSpace)
		if text == "" {
			return
		}
		if md {
			// A bare URL or code span has no editable prose. Keep any inline
			// markup between the endpoints of a mixed prose unit verbatim.
			visible := false
			for j, r := range text {
				if !v.mask[lo+j] && !unicode.IsSpace(r) && !unicode.IsPunct(r) {
					visible = true
					break
				}
			}
			if !visible {
				return
			}
		}
		hi = lo + len(text)
		l, c := advance(lo)
		el, ec := advance(hi)
		out = append(out, Span{"S" + strconv.Itoa(len(out)+1), lo, hi, l, c, el, ec, text})
	}
	switch unit {
	case "document":
		emit(0, len(s))
	case "line":
		for _, l := range v.lines {
			emit(l.lo, l.hi)
		}
	case "paragraph":
		for _, b := range v.blocks {
			emit(b.lo, b.hi)
		}
	case "sentence", "clause":
		send := emit
		if unit == "clause" {
			send = func(lo, hi int) { segClauses(s, lo, hi, v.mask, emit) }
		}
		for _, b := range v.blocks {
			segSentences(s, b, v.mask, send)
		}
	default:
		return nil, errors.New("unsupported unit")
	}
	if len(out) == 0 || len(out) > unitLimit {
		return nil, errors.New("expected 1 to 16384 nonempty prose units")
	}
	return out, nil
}

// protectedParts is ordered and retains duplicates, whitespace and original
// delimiters. A guard can compare it to the trusted pre-edit draft.
func protectedParts(src string) []string { return segParse(src, true).held }

func segRun(s string, at int) int {
	stop := at + 1
	for stop < len(s) && s[stop] == s[at] {
		stop++
	}
	return stop
}

func segParse(src string, md bool) segView {
	v := segView{mask: make([]bool, len(src))}
	var lines []segRange
	// Ignore a UTF-8 signature without shifting raw draft offsets.
	start := 0
	if strings.HasPrefix(src, "\uFEFF") {
		start = len("\uFEFF")
	}
	for off := start; off < len(src); {
		end := strings.IndexByte(src[off:], '\n')
		if end < 0 {
			end = len(src)
		} else {
			end += off
		}
		hi := end
		if hi > off && src[hi-1] == '\r' {
			hi--
		}
		lines = append(lines, segRange{off, hi})
		off = end + 1
	}
	raw := func(i int) string { l := lines[i]; return src[l.lo:l.hi] }
	trim := func(i int) string { return strings.TrimSpace(raw(i)) }
	flush := true
	list := false
	// Mark a paragraph as a whole, so inline code can cross a soft wrap.
	closeBlock := func() {
		if md && !flush {
			v.markInline(src, v.blocks[len(v.blocks)-1])
		}
		flush = true
	}
	hold := func(i, j int) {
		closeBlock()
		v.held = append(v.held, src[lines[i].lo:lines[j].hi])
		list = false
	}
	for i := 0; i < len(lines); i++ {
		r := lines[i]
		line := raw(i)
		txt := trim(i)
		if txt == "" {
			closeBlock()
			continue
		}
		r.lo += len(line) - len(strings.TrimLeftFunc(line, unicode.IsSpace))
		bullet := false
		if md {
			if !list && flush && (strings.HasPrefix(line, "    ") || strings.HasPrefix(line, "\t")) {
				start := i
				for i+1 < len(lines) && (strings.HasPrefix(raw(i+1), "    ") || strings.HasPrefix(raw(i+1), "\t")) {
					i++
				}
				hold(start, i)
				continue
			}
			if segRule.MatchString(txt) || segRef.MatchString(txt) {
				hold(i, i)
				continue
			}
			if marker := segList.FindStringIndex(txt); marker != nil {
				bullet = true
				r.lo += marker[1]
				txt = txt[marker[1]:]
				closeBlock()
				list = true
				if txt == "" {
					continue
				}
			}
			if txt[0] == '`' || txt[0] == '~' {
				n := segRun(txt, 0)
				if n >= 3 && (txt[0] == '~' || !strings.ContainsRune(txt[n:], '`')) {
					start := i
					for i+1 < len(lines) {
						i++
						end := trim(i)
						if len(end) >= n && end[0] == txt[0] && segRun(end, 0) == len(end) {
							break
						}
					}
					hold(start, i)
					continue
				}
			}
			if strings.HasPrefix(txt, ">") {
				hold(i, i)
				continue
			}
			if strings.HasPrefix(txt, "<!--") {
				start := i
				for !strings.Contains(raw(i), "-->") && i+1 < len(lines) {
					i++
				}
				hold(start, i)
				continue
			}
			if segHeading.MatchString(txt) {
				hold(i, i)
				continue
			}
			if !bullet && i+1 < len(lines) && segUnderline.MatchString(trim(i+1)) {
				hold(i, i+1)
				i++
				continue
			}
			if strings.Contains(txt, "|") && i+1 < len(lines) && segTableLine.MatchString(trim(i+1)) {
				start := i
				i++
				for i+1 < len(lines) && strings.Contains(raw(i+1), "|") {
					i++
				}
				hold(start, i)
				continue
			}
		}

		v.lines = append(v.lines, r)
		if flush {
			v.blocks = append(v.blocks, r)
			list = bullet
		} else {
			v.blocks[len(v.blocks)-1].hi = r.hi
		}
		flush = false
	}
	closeBlock()
	return v
}

// Precompute bracket matching in one pass, even for unmatched openers.
func segPairs(t string) []int {
	if !strings.Contains(t, "[") {
		return nil
	}
	matches := make([]int, len(t))
	var square, paren []int
	closeOne := func(stack []int, j int) []int {
		n := len(stack)
		if n == 0 {
			return stack
		}
		matches[stack[n-1]] = j + 1
		return stack[:n-1]
	}
	for j := 0; j < len(t); j++ {
		switch t[j] {
		case '\\':
			j++
		case '[':
			square = append(square, j)
		case ']':
			square = closeOne(square, j)
		case '(':
			paren = append(paren, j)
		case ')':
			paren = closeOne(paren, j)
		}
	}
	return matches
}

func (v *segView) markInline(src string, r segRange) {
	t := src[r.lo:r.hi]
	pairs := segPairs(t)
	for i := 0; i < len(t); {
		end := 0
		switch t[i] {
		case '\\':
			i++
			if i < len(t) {
				i++
			}
			continue
		case '`':
			stop := segRun(t, i)
			for next := stop; next < len(t); {
				off := strings.IndexByte(t[next:], '`')
				if off < 0 {
					break
				}
				start := next + off
				next = segRun(t, start)
				if next-start == stop-i {
					end = next
					break
				}
			}
			if end == 0 {
				i = stop
				continue
			}
		case '[', '!':
			j := i
			if t[j] == '!' {
				j++
			}
			if j < len(t) && t[j] == '[' {
				if k := pairs[j]; k > 0 && k < len(t) && (t[k] == '(' || t[k] == '[') {
					end = pairs[k]
				}
			}
		case 'h', 'H', '<':
			if url := segURL.FindString(t[i:]); url != "" {
				if url[0] != '<' {
					url = strings.TrimRight(url, ".,:;!?")
					if strings.Count(url, ")") > strings.Count(url, "(") {
						url = strings.TrimSuffix(url, ")")
					}
				}
				end = i + len(url)
			}
		}
		if end <= i {
			i++
			continue
		}
		v.held = append(v.held, t[i:end])
		for j := i; j < end; j++ {
			v.mask[r.lo+j] = true
		}
		i = end
	}
}

func segSentences(s string, b segRange, mask []bool, emit func(int, int)) {
	start := b.lo
	for i := start; i < b.hi; {
		at := i
		r, w := utf8.DecodeRuneInString(s[i:b.hi])
		i += w
		if mask[at] || !strings.ContainsRune(".!?。！？", r) {
			continue
		}
		end := i
		for end < b.hi && !mask[end] {
			c, n := utf8.DecodeRuneInString(s[end:b.hi])
			if !strings.ContainsRune("”’\"')]}」』】）！？!?。*_~", c) {
				break
			}
			end += n
		}
		if end < b.hi {
			next, _ := utf8.DecodeRuneInString(s[end:b.hi])
			if r < 128 {
				if !unicode.IsSpace(next) && !unicode.In(next, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) {
					i = end
					continue
				}
				if r == '.' {
					left := s[max(start, i-24):i]
					if segKnown.MatchString(left) {
						continue
					}
					tail := strings.TrimLeftFunc(s[end:b.hi], unicode.IsSpace)
					n, w := utf8.DecodeRuneInString(tail)
					second, _ := utf8.DecodeRuneInString(tail[w:])
					if segDotted.MatchString(left) && (unicode.IsLower(n) || unicode.IsDigit(n)) ||
						segNumbered.MatchString(left) && unicode.IsDigit(n) ||
						segInitial.MatchString(strings.TrimSpace(left)) && unicode.IsUpper(n) && (unicode.IsLower(second) || second == '.') {
						continue
					}
				}
			} else if end > i && strings.ContainsRune("とがをはにでのも", next) && strings.ContainsAny(s[i:end], "」』") {
				i = end
				continue
			}
		}
		emit(start, end)
		start = end
		i = end
	}
	emit(start, b.hi)
}

// Clauses are opt-in punctuation boundaries within the original sentence.
// Preserve final punctuation, balanced phrases and whole numeric groups.
func segClauses(s string, lo, hi int, mask []bool, emit func(int, int)) {
	start := lo
	var closers []rune
	const opens = "([（「『【“"
	pairs := []rune(")]）」』】”")
	for j, r := range s[lo:hi] {
		pos := lo + j
		if mask[pos] {
			continue
		}
		if n := len(closers); n > 0 && r == closers[n-1] {
			closers = closers[:n-1]
			continue
		}
		if r == '"' {
			closers = append(closers, r)
			continue
		}
		if i := strings.IndexRune(opens, r); i >= 0 {
			closers = append(closers, pairs[utf8.RuneCountInString(opens[:i])])
			continue
		}
		if len(closers) != 0 || !strings.ContainsRune(",;、，；", r) {
			continue
		}
		end := pos + utf8.RuneLen(r)
		if end >= hi {
			continue
		}
		if r == ',' || r == '，' {
			l, _ := utf8.DecodeLastRuneInString(s[start:pos])
			right, _ := utf8.DecodeRuneInString(s[end:hi])
			if unicode.IsDigit(l) && unicode.IsDigit(right) {
				continue
			}
		}
		emit(start, end)
		start = end
	}
	emit(start, hi)
}
