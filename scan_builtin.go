package main

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// These patterns recognize conventional wording. Scores describe rule
// strength only. They do not measure quality, authorship or factual support.
const scanPraiseJA = `(?:言うまでもなく[、，,]?\s*)?(?:これ|それ|このこと|この結果|この成果)は[、，,]?\s*(?:(?:非常に|極めて|きわめて|大変|とても|まさに|実に)(?:重要な|意義深い|大きな|素晴らしい|画期的な|革新的な)|画期的な|革新的な|歴史的な)(?:一歩|成果|進歩|進展|変化|転換点|マイルストーン)(?:である|でした|です|だった|だ)`
const scanPraiseEN = `\b(?:needless to say,?\s+)?(?:this|that|it) (?:is|was|marks|represents) an? (?:(?:very|truly|extremely|incredibly|remarkably) (?:significant|important|impressive|critical|big|amazing|remarkable|groundbreaking)|groundbreaking|game[- ]changing|revolutionary|unprecedented|monumental) (?:step(?: forward)?|milestone|achievement|breakthrough|success|result)\b`

// Reuse the checker's filler vocabulary without its sentence-start anchor.
// A full generic claim takes precedence over an introductory phrase.
var scanWording = regexp.MustCompile(`(?i)(` + scanPraiseJA + `|` + scanPraiseEN + `)|` + strings.Replace(builtinFiller.String(), "^", "", 1))
var scanQualified = regexp.MustCompile(`^(?:[?？]|か[?？]|ろうか|のか|とは限ら|とは思わ|とは言え|とは言い切れ|とまでは)`)

func scanBuiltinHits(text string) []builtinHit {
	var hits []builtinHit
	words := func(lo, hi int) {
		for _, m := range scanWording.FindAllStringSubmatchIndex(text[lo:hi], -1) {
			a, b := lo+m[0], lo+m[1]
			if text[a] < utf8.RuneSelf && a > 0 {
				prev, _ := utf8.DecodeLastRuneInString(text[:a])
				if unicode.In(prev, unicode.Latin) || unicode.IsDigit(prev) || prev == '_' {
					continue
				}
			}
			if m[2] >= 0 {
				if !scanQualified.MatchString(text[b:]) {
					hits = append(hits, builtinHit{"praise", .90, a, b})
				}
			} else {
				hits = append(hits, builtinHit{"filler", .95, a, b})
			}
		}
	}
	// Neither match inside quoted examples nor join the surrounding fragments.
	section := func(lo, hi int) {
		if lo == hi {
			return
		}
		at := lo
		scanRepeated(text[lo:hi], func(start, end int) {
			// Scan the first copy. Avoid returning the same wording a thousand times.
			words(at, lo+start)
			hits = append(hits, builtinHit{"repeat", 1, lo + start, lo + end})
			at = lo + end
		})
		words(at, hi)
	}
	at := 0
	for _, q := range builtinQuoted.FindAllStringIndex(text, -1) {
		section(at, q[0])
		at = q[1]
	}
	section(at, len(text))
	return hits
}

// A six-rune prefix indexes the most recent candidate in a bounded lookback.
// Verify the complete phrase byte-for-byte before reporting duplicates. The
// first copy and any trailing whitespace stay outside the reported range.
func scanRepeated(text string, emit func(start, end int)) {
	const prefix, maxPeriod = 6, 256
	if len(text) < 2*prefix {
		return
	}
	offset := make([]int, 0, utf8.RuneCountInString(text)+1)
	for i := range text {
		offset = append(offset, i)
	}
	offset = append(offset, len(text))
	key := func(i int) string { return text[offset[i]:offset[i+prefix]] }
	last := map[string]int{}
	for i := 0; i+prefix < len(offset); i++ {
		if old := i - maxPeriod - 1; old >= 0 && last[key(old)] == old {
			delete(last, key(old))
		}
		k := key(i)
		j, ok := last[k]
		last[k] = i
		if !ok || i-j < prefix {
			continue
		}
		period := text[offset[j]:offset[i]]
		first, _ := utf8.DecodeRuneInString(period)
		if unicode.IsSpace(first) {
			continue
		}
		body := strings.TrimRightFunc(period, unicode.IsSpace)
		if j > 0 && len(body) != len(period) && unicode.Is(unicode.Latin, first) {
			prev, _ := utf8.DecodeLastRuneInString(text[:offset[j]])
			if unicode.Is(unicode.Latin, prev) {
				continue
			}
		}
		matches := func(rest string) bool {
			if !strings.HasPrefix(rest, body) {
				return false
			}
			// A space-separated Latin word may only be a prefix of the next
			// word ("version versioning"). Do not stop inside that word.
			if len(period) != len(body) && len(rest) > len(body) {
				last, _ := utf8.DecodeLastRuneInString(body)
				next, _ := utf8.DecodeRuneInString(rest[len(body):])
				if unicode.Is(unicode.Latin, last) && unicode.Is(unicode.Latin, next) {
					return false
				}
			}
			return true
		}
		if !matches(text[offset[i]:]) {
			continue
		}
		letters := 0
		for _, r := range body {
			if unicode.IsLetter(r) {
				letters++
			}
		}
		if letters < prefix {
			continue
		}
		end := offset[i] + len(body)
		for next := offset[i]; strings.HasPrefix(text[next:], period); {
			next += len(period)
			if !matches(text[next:]) {
				break
			}
			end = next + len(body)
		}
		emit(offset[i], end)
		for offset[i+1] < end {
			i++
		}
		clear(last)
	}
}
