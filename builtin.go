package main

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// This backend recognizes only the shipped rules. Never run unrelated text
// through a similarly named rule, even if its ID and threshold match.
func builtinValidate(p Policy, evidence bool) error {
	if evidence || p.EvidenceHash != "" {
		return fault("builtin_evidence", "policy", "builtin does not evaluate evidence, select a decision model")
	}
	if err := validatePreset(p.Preset); err != nil {
		return err
	}
	unsupported := fault("builtin_preset", "policy", "builtin supports only security-report and plain-language with their original rules, select a decision model for custom prompts")
	b, ok := builtins[p.Preset.Name]
	if !ok {
		return unsupported
	}
	base, err := parsePreset(b)
	if err != nil || len(p.Preset.Checks) != len(base.Checks) {
		return unsupported
	}
	for i, r := range p.Preset.Checks {
		want := base.Checks[i]
		r.Action, r.Threshold = want.Action, want.Threshold
		if r != want {
			return unsupported
		}
	}
	return nil
}

type builtinHit struct {
	rule   string
	score  float64 // fixed rule strength, not a model's probability
	lo, hi int     // raw UTF-8 byte offsets
}

func builtinJudge(src string, p Policy, rep *Report) error {
	if err := builtinValidate(p, rep != nil && rep.EvidenceHash != ""); err != nil {
		return err
	}
	invalid := fault("builtin_plan", "plan", "invalid targets for built-in checks")
	if rep == nil || len(rep.Rows) == 0 || !utf8.ValidString(src) {
		return invalid
	}
	format := p.Format
	if p.Preset.Unit == "document" {
		format = "plain"
	}
	// Evaluate complete sentences even for a --bytes probe. A quoted or
	// negated claim must not turn positive when only a phrase is selected.
	sentences, err := splitFormat(src, "sentence", "", format)
	if err != nil {
		return fault("builtin_context", "segment", "builtin requires 1 to 16384 prose sentences")
	}
	mask := segParse(src, format != "plain").mask
	var scan builtinScan
	for _, sent := range sentences {
		visible := []byte(sent.Text)
		for i := range visible {
			if mask[sent.Start+i] {
				visible[i] = ' '
			}
		}
		for _, loc := range builtinQuoted.FindAllIndex(visible, -1) {
			for j := loc[0]; j < loc[1]; j++ {
				visible[j] = ' '
			}
		}
		scan.visit(sent, string(visible), p.Preset.Name)
	}
	// A built-in preset has a single unit type, ordered by source offset.
	slices.SortStableFunc(scan.hits, func(a, b builtinHit) int { return a.lo - b.lo })
	for i := range rep.Rows {
		r := &rep.Rows[i]
		if r.Start < 0 || r.Start >= r.End || r.End > len(src) || src[r.Start:r.End] != r.Text || len(r.Results) != len(p.Preset.Checks) {
			return invalid
		}
		for len(scan.hits) > 0 && scan.hits[0].lo < r.Start {
			scan.hits = scan.hits[1:]
		}
		for j := range r.Results {
			v := &r.Results[j]
			if v.Rule != p.Preset.Checks[j].ID {
				return invalid
			}
			// A prior report stores scores only. Rebuild spans from this draft
			// and refuse a stale or inconsistent cached score.
			prior := v.Probability
			v.Probability = 0
			v.Match = nil
			for _, hit := range scan.hits {
				if hit.lo >= r.End {
					break
				}
				if hit.rule != v.Rule || hit.lo < r.Start || hit.hi > r.End || hit.score <= v.Probability {
					continue
				}
				// Position relative to this row instead of rescanning the draft.
				match := span(r.Text, i+1, hit.lo-r.Start, hit.hi-r.Start)
				if match.Line == 1 {
					match.Column += r.Column - 1
				}
				if match.EndLine == 1 {
					match.EndColumn += r.Column - 1
				}
				match.Line += r.Line - 1
				match.EndLine += r.Line - 1
				match.Start, match.End, match.ID = hit.lo, hit.hi, r.ID
				v.Match = &match
				v.Probability = hit.score
			}
			if v.Reused && v.Probability != prior {
				return fault("reuse_mismatch", "input", "cached built-in score does not match the draft, remove --reuse")
			}
		}
	}
	return nil
}

var (
	builtinQuoted    = regexp.MustCompile(`"[^"]*"|“[^”]*”|「[^」]*」|『[^』]*』|‘[^’]*’|(?:^|\s)'[^']+'`)
	builtinBroad     = regexp.MustCompile(`(?i)\b(?:(?:both|all|each|every|any)\s+(?:(?:of|the|supported|available|known|possible|single|other|two|three|four|five|six|seven|eight|nine|ten|\d+)\s+){0,4}(?:versions?|releases?|configurations?|configs?|platforms?|systems?|devices?|users?|accounts?|environments?|setups?|machines?|regions?|deployments?|sites?|hosts?|clients?|installations?|operating systems?)|everyone|everywhere|universally)\b|(?:すべての|全ての|あらゆる|どの|全)(?:対応)?(?:環境|拠点|構成|バージョン|利用者|ユーザー?|端末|機種|地域|顧客|製品)|(?:構成|端末|環境|拠点|バージョン)(?:すべて|全て)|必ず`)
	builtinResult    = regexp.MustCompile(`(?i)\b(?:work(?:s|ed)?|pass(?:es|ed)?|fail(?:s|ed)?|affect(?:s|ed)?|appl(?:y|ies|ied)|support(?:s|ed)?|succeed(?:s|ed)?|occur(?:s|red)?|reproduc\w+|available|impact(?:s|ed)?|fixed|broken|crash(?:es|ed)?|vulnerable|can|will)\b|動作|利用可能|発生|成功|失敗|影響|再現|結果|使え|対応|修正|解決|必ず`)
	builtinQualified = regexp.MustCompile(`(?i)^(?:test|check)\b|[?？]|\b(?:not|no|none|never|unknown|unverified|untested|whether|unsure|unclear|may|might|could|should|would|if|assum\w*|perhaps|possibly|probably|expect\w*|maybe|unlikely|verify|please|cannot|can['’]t)\b|n['’]t\b|未検証|未確認|不明|不確か|ない|ません|とは限ら|可能性|かもしれ|場合|ならば|推測|仮定|でしょう|してください`)
	builtinLimited   = regexp.MustCompile(`(?i)\b(?:untested|unverified|not (?:been )?(?:tested|verified|checked)|[a-z]+n['’]t (?:tested|checked|verified))\b|未(?:確認|検証|試験|テスト)|(?:試し|確認し|検証し)ていない`)
	builtinTest      = regexp.MustCompile(`(?i)\b(?:tested|testing|checked|verified|tried|ran|observed|reproduced|evaluated)\b|確認|試し|検証|実験|試験|テスト|調査`)
	builtinNarrow    = regexp.MustCompile(`(?i)\b(?:only|just|solely|limited to|first of|one of|(?:a single|single|one|1) (?:test )?(?:environment|platform|version|configuration|setup|device|account|site|machine|system|user|region|host|deployment|release|client|installation))\b|だけ|のみ|しか|(?:一|1|１)(?:つ|件|台|種類|環境|拠点|構成)`)
	builtinFiller    = regexp.MustCompile(`(?i)^(?:(?:it(?: is|['’]s) (?:worth (?:noting|mentioning|pointing out)|(?:important|interesting|essential|necessary) to (?:note|mention|point out|highlight|emphasize))|it should be (?:noted|mentioned|emphasized)|(?:I|we) (?:would like|want) to (?:take this opportunity to )?(?:mention|note|point out|highlight|emphasize)|needless to say|as a matter of fact|for (?:the )?avoidance of doubt)(?:\s+that)?\b[,：:]?|(?:ここで)?(?:改めて)?(?:申し上げたいのは|強調しておきたいのは|特筆すべき点として|注目すべき点として|言うまでもなく|申し添えておきますが)|(?:まず)?(?:ご説明|ご報告|お伝え)させていただきたいのですが)[、，,]?`)
)

type builtinScan struct {
	hits                  []builtinHit
	limited               bool
	previous              string
	exact, similar, terms map[string]bool
}

func (b *builtinScan) visit(sent Span, visible, preset string) {
	text := strings.TrimLeft(visible, " \r\n\t*_")
	start := sent.End - len(text)
	add := func(rule string, score float64, loc []int) {
		// Do not join words across a masked quotation, code span or link.
		rel := start - sent.Start
		if text[loc[0]:loc[1]] != sent.Text[rel+loc[0]:rel+loc[1]] {
			return
		}
		b.hits = append(b.hits, builtinHit{rule, score, start + loc[0], start + loc[1]})
	}
	if b.exact == nil {
		b.exact = map[string]bool{}
		b.similar = map[string]bool{}
		b.terms = map[string]bool{}
	}
	if preset == "plain-language" {
		b.plain(text, add)
		b.previous = text
		return
	}
	if prefix := builtinFiller.FindStringIndex(text); prefix != nil && strings.TrimSpace(text[prefix[1]:]) != "" {
		add("filler", .95, prefix)
	}
	tested := builtinTest.MatchString(text)
	broad := builtinBroad.FindStringIndex(text)
	if builtinLimited.MatchString(text) || tested && builtinNarrow.MatchString(text) {
		b.limited = true
	} else if tested && broad != nil && !builtinQualified.MatchString(text) {
		b.limited = false
	}
	if broad != nil && builtinResult.MatchString(text) && !builtinQualified.MatchString(text) {
		score := .55
		if b.limited {
			score = .95
		}
		add("scope", score, broad)
	}
	// Never drop different inline literals or quoted qualifications when
	// comparing observations. They may be the only meaningful difference.
	if visible != sent.Text || len(text) == 0 || strings.ContainsAny(text, "?？") {
		return
	}
	exact := strings.Join(strings.Fields(strings.TrimRight(text, ".!。！")), " ")
	if utf8.RuneCountInString(exact) < 4 {
		return
	}
	normalized := builtinObservation(text)
	if b.exact[exact] {
		add("repeat", 1, []int{0, len(text)})
	} else if normalized != "" && b.similar[normalized] {
		add("repeat", .86, []int{0, len(text)})
	}
	b.exact[exact] = true
	if normalized != "" {
		b.similar[normalized] = true
	}
}

// Normalize a narrow class of observations, preserving the order of content
// words and numeric differences. Qualifiers can still be ambiguous.
var (
	builtinRunCount = regexp.MustCompile(`\bin (?:all )?([0-9]+) (?:runs?|tests?|tries|attempts?)\b`)
	builtinCount    = regexp.MustCompile(`\b([0-9]+) out of ([0-9]+)\b|([0-9]+)回(?:のうち|中)([0-9]+)回`)
	builtinEvent    = regexp.MustCompile(`\b(?:passed|failed|succeeded|stopped)\b|成功|失敗|停止|止まった`)
	builtinWords    = regexp.MustCompile(`\b(?:one|two|three|four|five|six|seven|eight|nine|ten|once|twice|initial|lasted|succeeded|failed|passed|stopped|checks|minutes|seconds|hours)\b`)
	builtinAliases  = map[string]string{
		"one": "1", "two": "2", "three": "3", "four": "4", "five": "5", "six": "6", "seven": "7", "eight": "8", "nine": "9", "ten": "10",
		"once": "1", "twice": "2", "initial": "first", "lasted": "took", "succeeded": "passed", "passed": "passed", "stopped": "stopped", "failed": "failed", "checks": "check", "minutes": "minute", "seconds": "second", "hours": "hour",
	}
	builtinJapanese = strings.NewReplacer("一", "1", "二", "2", "三", "3", "四", "4", "五", "5", "六", "6", "七", "7", "八", "8", "九", "9",
		"初回", "最初", "止まった", "停止", "成功した", "成功", "失敗した", "失敗", "停止した", "停止", "だった", "",
		"試験は", "", "テストは", "", "とも", "", "回が", "回", "で処理が", "で", "処理時間は", "処理", "処理には", "処理", "かかった", "")
	builtinDuration = regexp.MustCompile(`\b(?:took|lasted)\b|(?:平均|最短|最長|処理時間)`)
)

func builtinObservation(text string) string {
	t := strings.ToLower(strings.Join(strings.Fields(strings.TrimRight(text, ".!。！")), " "))
	event := builtinEvent.MatchString(t)
	if !event && !builtinDuration.MatchString(t) {
		return ""
	}
	t = builtinWords.ReplaceAllStringFunc(t, func(a string) string { return builtinAliases[a] })
	t = builtinRunCount.ReplaceAllString(t, "$1")
	t = strings.ReplaceAll(builtinJapanese.Replace(t), "平均処理", "処理平均")
	t = builtinCount.ReplaceAllStringFunc(t, func(raw string) string {
		m := builtinCount.FindStringSubmatch(raw)
		if m[1] != "" && m[1] == m[2] {
			return m[1]
		}
		if m[3] != "" && m[3] == m[4] {
			return m[3] + "回"
		}
		return raw
	})
	var words, observations []string
	for _, a := range strings.Fields(t) {
		switch a {
		case "the", "a", "an":
			continue
		case "all", "there", "were", "was", "test", "tests", "job", "jobs", "run", "runs", "times", "time":
			if event {
				continue
			}
		case "passed", "failed", "stopped":
			observations = append(observations, a)
			continue
		}
		words = append(words, a)
	}
	if len(words) == 0 {
		return ""
	}
	return strings.Join(append(words, observations...), " ")
}

var (
	builtinPronoun    = regexp.MustCompile(`(?i)^(?:\b(?:it|they|this|that|these|those|he|she)\b|それ|これ|あれ|彼女|彼)`)
	builtinArticle    = regexp.MustCompile(`(?i)\b(?:the|a|an|this|that|my|our|their|your)\s+[a-z]+`)
	builtinPair       = regexp.MustCompile(`\b[A-Z][a-z]*\s+(?:and|or|met|told|called)\s+[A-Z][a-z]*\b|[一-龯ァ-ンぁ-ん]{2,}(?:と|または|および|、)[一-龯ァ-ンぁ-ん]{2,}(?:を|が|は|に|の)`)
	builtinTerm       = regexp.MustCompile(`(?i)\b(?:dithering|quantization|interpolation|serialization|idempotenc[ey]|memoization|concurrency|latency|deduplication|throughput|backpressure|middleware|tokenization|embedding|normalization|vectorization|telemetry|sharding|heuristic|polymorphism|asynchronous|recursion|mutex|semaphore)\b|\b(?:API|CPU|GPU|TCP|DNS|TLS|HTTP|JSON|SQL|SDK|CLI|SLA|OCR|NAT|RAM|URL)\b|量子化|正規化|非同期|冪等性|べき等性|帯域幅|機械学習|レイテンシ|スループット|トークン化|シリアライズ|補間処理|排他制御|再帰処理|デッドロック`)
	builtinDefinition = regexp.MustCompile(`(?i)^(?:\s*(?:\(|（|:|：|つまり|とは|と(?:呼び|呼ぶ|いいます|いう処理|定義)|は、|\b(?:means|refers to|stands for|is (?:an?|the) |to (?:simulate|convert|represent|reduce|improve|avoid|calculate|make|measure)|which (?:is|means|allows))\b))`)
)

func (b *builtinScan) plain(text string, add func(string, float64, []int)) {
	if pronoun := builtinPronoun.FindStringIndex(text); pronoun != nil && (len(builtinArticle.FindAllStringIndex(b.previous, 2)) == 2 || builtinPair.MatchString(b.previous)) {
		add("ambiguous", .80, pronoun)
	}
	for _, loc := range builtinTerm.FindAllStringIndex(text, -1) {
		word := text[loc[0]:loc[1]]
		// The English dictionary is case-insensitive. Acronyms must be
		// uppercase; ordinary words like "ram" are not abbreviations.
		if len(word) <= 4 && word != strings.ToUpper(word) {
			continue
		}
		key := strings.ToLower(word)
		if b.terms[key] {
			continue
		}
		b.terms[key] = true
		if builtinDefinition.MatchString(text[loc[1]:]) || strings.HasSuffix(text[:loc[0]], "(") || strings.HasSuffix(text[:loc[0]], "（") {
			continue
		}
		add("undefined", .90, loc)
	}
}
