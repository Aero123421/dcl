package main

import (
	"fmt"
	"strings"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// paintView is a snapshot. Drawing it must not modify the editor's state or
// perform I/O. Strings may have come from a user-defined preset or a report.
type paintView struct {
	Editing                   bool
	Width, Height, Tab, Index int
	Light, NoColor            bool
	Active, Provider, Status  string
	Changes                   int
	Rows                      []paintRow
	Keys                      []paintKey
	Overlay                   *paintOverlay
}

type paintRow struct {
	Kind                       string
	Group, Label, Hint, Detail string
	Values                     []string
	Value                      int
	Changed                    bool
	Previous                   string
}
type paintKey struct{ Key, Label string }
type paintOverlay struct {
	Title string
	Lines []string
	Index int
	Note  string
}

// All terminal strings are single-line data. Escape sequences, embedded rows,
// bidi overrides and other invisible format controls must not reach the TTY.
// Keep the joiner used inside emoji; Unicode widths are measured in cells.
func paintClean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t', r == '\n', r == '\r', r == '\u2028', r == '\u2029':
			return ' '
		case unicode.IsControl(r), r != '\u200d' && unicode.Is(unicode.Cf, r):
			return '?'
		default:
			return r
		}
	}, s)
}
func pWidth(s string) int { return ansi.StringWidth(s) }
func pClip(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if pWidth(s) <= n {
		return s
	}
	if n < 4 {
		return ansi.Truncate(s, n, "")
	}
	return ansi.Truncate(s, n, "...")
}
func pPad(s string, n int) string {
	s = pClip(s, n)
	return s + strings.Repeat(" ", max(0, n-pWidth(s)))
}
func pWrap(s string, w int) []string {
	if s == "" {
		return nil
	}
	s = paintClean(s)
	return strings.Split(ansi.Wrap(s, max(1, w), ""), "\n")
}
func pIndex(i, n int) int { return max(0, min(i, n-1)) }

type screenPaint struct {
	hit                                                                                   *screenHit
	bottom                                                                                int
	mono                                                                                  bool
	main, muted, edge, title, accent, change, warning, brand, key, info, ok, warn, danger lipgloss.Style
	panel, selected, status                                                               lipgloss.Style
	rule, marker                                                                          string
}

func newScreenPaint(v paintView) screenPaint {
	if v.NoColor {
		return screenPaint{mono: true, rule: "-", marker: ">"}
	}
	makeStyle := func(dark, light string, bg bool) lipgloss.Style {
		color := lipgloss.Color(dark)
		if v.Light {
			color = lipgloss.Color(light)
		}
		if bg {
			return lipgloss.NewStyle().Background(color)
		}
		return lipgloss.NewStyle().Foreground(color)
	}
	fg := func(d, l string) lipgloss.Style { return makeStyle(d, l, false) }
	bg := func(d, l string) lipgloss.Style { return makeStyle(d, l, true) }
	tag := func(f, b lipgloss.Style) lipgloss.Style { return f.Inherit(b).Bold(true) }
	main := fg("#e6edf7", "#0f172a")
	accent := fg("#7aa2f7", "#1d4ed8")
	warn := fg("#fbbf24", "#b45309")
	return screenPaint{
		main: main, muted: fg("#9aa5be", "#475569"), title: main.Bold(true), accent: accent.Bold(true),
		edge: fg("#2d344a", "#cbd5e1"), change: warn.Bold(true), warning: fg("#fb7185", "#b91c1c").Bold(true),
		panel: bg("#181b24", "#f3f5fa"), status: bg("#1e2230", "#e9edf6"), selected: bg("#232a3e", "#dce7fb"),
		brand:  tag(fg("#11131a", "#ffffff"), bg("#7aa2f7", "#1d4ed8")),
		key:    tag(main, bg("#252b3d", "#e2e8f0")),
		info:   tag(fg("#93c5fd", "#1d4ed8"), bg("#1c2b4a", "#dbeafe")),
		ok:     tag(fg("#5eead4", "#15803d"), bg("#143028", "#dcfce7")),
		warn:   tag(warn, bg("#332714", "#fef3c7")),
		danger: tag(fg("#fb7185", "#b91c1c"), bg("#381822", "#fee2e2")),
		rule:   "─", marker: "▎",
	}
}
func (p screenPaint) pill(st lipgloss.Style, s string) string {
	if p.mono {
		return "[" + s + "]"
	}
	return st.Render(" " + s + " ")
}

// A nested foreground style's SGR reset also clears the row background.
// Restore it after styled fragments so the entire selected row stays marked.
func (p screenPaint) fill(base lipgloss.Style, s string) string {
	if p.mono || s == "" {
		return s
	}
	bg := ansi.NewStyle().BackgroundColor(base.GetBackground()).String()
	s = strings.TrimSuffix(s, ansi.ResetStyle)
	return bg + strings.ReplaceAll(s, ansi.ResetStyle, ansi.ResetStyle+bg) + ansi.ResetStyle
}

func (p screenPaint) divider(w int) string { return p.edge.Render(strings.Repeat(p.rule, max(w, 0))) }
func (p screenPaint) tone(s string) lipgloss.Style {
	switch s {
	case "block":
		return p.danger
	case "warn":
		return p.warn
	case "observe", tr("登録済み", "Saved"):
		return p.ok
	}
	return p.info
}
func (p screenPaint) header(v paintView, wide bool) []string {
	w := v.Width
	var tabs []string
	for i, t := range []string{tr("1 ルール", "1 Rules"), tr("2 ログ", "2 Log"), tr("3 設定", "3 Settings")} {
		if i == v.Tab {
			tabs = append(tabs, p.pill(p.info, t))
		} else {
			tabs = append(tabs, p.muted.Render(" "+t+" "))
		}
	}
	tabbar := strings.Join(tabs, " ")
	left := " " + p.pill(p.brand, "dcl")
	if p.hit != nil {
		x, y := 1, 1
		if wide {
			x, y = pWidth(left)+2, 0
		}
		for i, tab := range tabs {
			p.hit.zone(x, y, pWidth(tab), "tab", i)
			x += pWidth(tab) + 1
		}
	}
	if wide {
		left += "  " + tabbar
	}
	right := ""
	if v.Changes > 0 {
		right = "  " + p.pill(p.warn, fmt.Sprintf(tr("未保存 %d 件", "Unsaved %d"), v.Changes))
	}
	id := paintClean(v.Provider)
	tone := p.info
	if id == "local" || id == tr("ローカル", "Local") || strings.EqualFold(id, "ollama") {
		tone = p.ok
	}
	if id == "local" {
		id = tr("ローカル", "Local")
	}
	avail := w - pWidth(left) - pWidth(right) - 3
	if avail < pWidth(id)+9 && id == tr("ローカル", "Local") {
		id = "local"
	}
	badge := p.pill(tone, pClip(id, avail-2))
	if pWidth(badge)+7 <= avail {
		caption := tr("適用中 ", "Active ")
		if v.Editing {
			caption = tr("選択中 ", "Selected ")
		}
		badge = p.muted.Render(caption) + badge
	}
	right = badge + right
	if n := w - pWidth(left) - pWidth(right) - 6; n >= 5 && v.Active != "" {
		right = p.title.Render(pClip(paintClean(v.Active), n)) + "  " + right
	}
	row := p.fill(p.status, pPad(left, w-1-pWidth(right))+right+" ")
	if wide {
		return []string{row, ""}
	}
	return []string{row, " " + tabbar, " " + p.divider(w-2)}
}
func (p screenPaint) footer(keys []paintKey, w int) string {
	// Drop extra spacing first, then shrink to keycaps on narrow screens.
	for _, mode := range []int{2, 1, 0} {
		var labels []string
		for _, k := range keys {
			text := p.pill(p.key, paintClean(k.Key))
			if mode > 0 {
				text += " " + p.muted.Render(paintClean(k.Label))
			}
			labels = append(labels, text)
		}
		line := " " + strings.Join(labels, strings.Repeat(" ", mode))
		if pWidth(line) <= w || mode == 0 {
			if p.hit != nil {
				x := 1
				for i, t := range labels {
					p.hit.zone(x, p.bottom, pWidth(t), keys[i].Key, 0)
					x += pWidth(t) + mode
				}
			}
			return pClip(line, w)
		}
	}
	return ""
}

// A list can have more values than available columns. Always keep the
// current one visible, then fill with its immediate neighbours.
func (p screenPaint) choices(r paintRow, w int, log bool) string {
	if len(r.Values) == 0 || w <= 0 {
		return ""
	}
	i := pIndex(r.Value, len(r.Values))
	value := paintClean(r.Values[i])
	if len(r.Values) == 1 {
		if log {
			// A log value consists of the location, score, and action.
			// Preserve the score and action even when the location is long.
			parts := strings.Split(value, "   ")
			if len(parts) == 3 && (parts[2] == "block" || parts[2] == "warn" || parts[2] == "observe" || parts[2] == tr("該当なし", "No matches")) {
				action := p.pill(p.tone(parts[2]), parts[2])
				if parts[2] == tr("該当なし", "No matches") {
					action = p.muted.Render(" " + parts[2] + " ")
				}
				tail := p.title.Render(parts[1]) + "  " + action
				if space := w - pWidth(tail) - 2; space >= 3 {
					return " " + pPad(parts[0], min(13, space)) + " " + tail
				}
			}
		}
		if value == tr("登録済み", "Saved") {
			return p.pill(p.ok, value)
		}
		return " " + p.main.Render(pClip(value, w-1))
	}
	best := p.pill(p.tone(value), pClip(value, w-2))
	remain := w - pWidth(best)
	l, h := i-1, i+1
	for l >= 0 || h < len(r.Values) {
		if l >= 0 {
			a := paintClean(r.Values[l])
			if n := pWidth(a) + 3; n <= remain {
				best = p.muted.Render(" "+a+"  ") + best
				l--
				remain -= n
			} else {
				l = -1
			}
		}
		if h < len(r.Values) {
			a := paintClean(r.Values[h])
			if n := pWidth(a) + 3; n <= remain {
				best += p.muted.Render("  " + a + " ")
				h++
				remain -= n
			} else {
				h = len(r.Values)
			}
		}
	}
	return best
}
func (p screenPaint) row(r paintRow, w int, focus, log bool) string {
	if r.Kind != "" {
		return p.settingRow(r, w, focus)
	}
	label := paintClean(r.Label)
	marker := "  "
	title := p.main
	if focus {
		marker = p.accent.Render(p.marker) + " "
		title = p.title
	}
	tag := ""
	if r.Changed {
		tag = p.change.Render(tr(" * 変更", " * Edited"))
	}
	prefix := min(18, max(9, w/4))
	if len(r.Values) == 0 {
		prefix = w - 2 - pWidth(tag)
	}
	key := title.Render(pPad(label, prefix))
	values := p.choices(r, w-prefix-2-pWidth(tag), log)
	l := marker + key + values + tag
	if focus {
		return p.fill(p.selected, pPad(l, w))
	}
	return l
}

// The viewport is derived entirely from the selected index. Off-screen rows
// never go through ANSI styling. Prefer showing the current group's heading.
func (p screenPaint) list(v paintView, w, h int) []string {
	type line struct {
		heading string
		row     int
	}
	groups := 0
	for i, r := range v.Rows {
		if r.Group != "" && (i == 0 || r.Group != v.Rows[i-1].Group) {
			groups++
		}
	}
	spaced := len(v.Rows)+groups*2-1 <= h
	lines := make([]line, 0, len(v.Rows)+groups*2)
	var at int
	for i, r := range v.Rows {
		if r.Group != "" && (i == 0 || r.Group != v.Rows[i-1].Group) {
			if spaced && i > 0 {
				lines = append(lines, line{row: -1})
			}
			lines = append(lines, line{row: -1, heading: r.Group})
		}
		if r.Kind == "save" && spaced {
			lines = append(lines, line{row: -1})
		}
		if v.Index == i {
			at = len(lines)
		}
		lines = append(lines, line{row: i})
	}
	view := make([]string, h)
	if len(lines) == 0 {
		view[0] = p.muted.Render(tr("  該当する項目はありません", "  No matching items"))
		return view
	}
	start := max(0, min(at-h/2, len(lines)-h))
	for i, ln := range lines[start:min(len(lines), start+h)] {
		switch {
		case ln.row >= 0:
			if p.hit != nil {
				p.hit.zone(1, p.hit.bodyTop+i, w, "row", ln.row)
			}
			view[i] = p.row(v.Rows[ln.row], w, ln.row == v.Index, v.Tab == 1)
		case ln.heading != "":
			title := "  " + pClip(paintClean(ln.heading), w-4) + " "
			if v.Editing && v.Tab == tabSettings {
				view[i] = p.accent.Render(title) + p.divider(w-pWidth(title))
				continue
			}
			view[i] = p.muted.Bold(!p.mono).Render(title) + p.divider(w-pWidth(title))
		}
	}
	return view
}

func (p screenPaint) box(content []string, w, h int, base lipgloss.Style) []string {
	top, bottom, side := "╭", "╰", "│"
	tr, br := "╮", "╯"
	if p.mono {
		top, bottom, tr, br, side = "+", "+", "+", "+", "|"
	}
	rule := strings.Repeat(p.rule, w-2)
	edge := p.edge.Render(side)
	out := make([]string, h)
	out[0] = p.edge.Render(top + rule + tr)
	for i := 0; i < h-2; i++ {
		var s string
		if i < len(content) {
			s = content[i]
		}
		out[i+1] = edge + p.fill(base, " "+pPad(s, w-4)+" ") + edge
	}
	out[h-1] = p.edge.Render(bottom + rule + br)
	return out
}

func (p screenPaint) detail(r paintRow, w, h int, side bool) []string {
	var out []string
	if side {
		w -= 4
		out = append(out, "", p.title.Render(pClip(paintClean(r.Label), w-2)), "")
	}
	textWidth := w - 2
	hint := pWrap(r.Hint, textWidth)
	detail := pWrap(r.Detail, textWidth)
	maxHint := max(0, h-min(1, len(detail)))
	gap := 1
	if side {
		if len(detail) > 0 && h >= len(hint)+len(detail)+8 {
			gap = 3
		}
		maxHint = max(1, h-5-len(detail)-gap)
	}
	for i := 0; i < maxHint; i++ {
		if i >= len(hint) {
			break
		}
		t := hint[i]
		if i == maxHint-1 && len(hint) > maxHint {
			t = pClip(t+"...", textWidth)
		}
		out = append(out, p.main.Render(t))
	}
	if len(detail) > 0 {
		if side {
			if gap == 3 {
				out = append(out, "", p.divider(textWidth), "")
			} else {
				out = append(out, p.divider(textWidth))
			}
		} else if len(detail) == 1 && len(out) < h-1 && len(out) > 0 {
			out = append(out, "")
		}
		for _, t := range detail {
			out = append(out, p.accent.Bold(false).Render(t))
		}
	}
	if side {
		if r.Changed && r.Previous != "" && len(r.Values) > 0 {
			out = append(out, "", p.divider(textWidth), "")
			out = append(out, p.muted.Render(tr("変更前  ", "Before  "))+p.main.Render(paintClean(r.Previous)),
				p.muted.Render(tr("変更後  ", "After   "))+p.change.Render(paintClean(r.Values[pIndex(r.Value, len(r.Values))])))
		}
		for j := range out {
			out[j] = " " + out[j]
		}
		return p.box(out, w+4, h, p.panel)
	}
	for len(out) < h {
		out = append(out, "")
	}
	for i := range out[:h] {
		out[i] = p.fill(p.panel, p.accent.Render(p.marker)+" "+pPad(out[i], textWidth))
	}
	return out[:h]
}

func (p screenPaint) body(v paintView, w, h int, wide bool) []string {
	if len(v.Rows) == 0 {
		return p.list(v, w, h)
	}
	r := v.Rows[v.Index]
	if wide {
		sideW := min(46, w/3)
		listW := w - sideW - 2
		lines := p.list(v, listW, h)
		panel := p.detail(r, sideW, h, true)
		for i := range lines {
			lines[i] = pPad(lines[i], listW+2) + panel[i]
		}
		return lines
	}
	infoH := min(3, max(1, h/4))
	return append(p.list(v, w, h-infoH), p.detail(r, w, infoH, false)...)
}

func (p screenPaint) overlay(o paintOverlay, w, h int) []string {
	width := min(88, w-2)
	inner := width - 6
	// Wrap first and scroll by physical line. A long edited filename or diff
	// must not lose its final characters when it is the focused entry.
	type line struct {
		text   string
		active bool
		item   int
	}
	var lines []line
	first, last := 0, 0
	for i, text := range o.Lines {
		wrap := pWrap(text, inner)
		if len(wrap) == 0 {
			wrap = []string{""}
		}
		active := i == o.Index
		if active {
			first, last = len(lines), len(lines)+len(wrap)-1
		}
		for _, t := range wrap {
			lines = append(lines, line{t, active, i})
		}
	}
	// Keep short confirmation keys together with the Japanese action, even
	// when there is only room for a single instruction in this overlay.
	var note []string
	if o.Note != "" {
		note = strings.Split(ansi.Hardwrap(paintClean(o.Note), inner, true), "\n")
	}
	// Leave at least one line for the selected item. Short screens get
	// the first warning and an explicit continuation mark.
	if maxRows := max(1, h-4); len(note) > maxRows {
		note = note[:maxRows]
		note[maxRows-1] = pClip(note[maxRows-1]+"...", inner)
	}
	pad := 0
	if h >= 12 && len(note)+7 <= h {
		pad = 1
	}
	room := max(1, h-3-len(note)-pad*3)
	start := max(0, min(first-room/2, len(lines)-room))
	start = max(start, last-room+1)
	end := min(len(lines), start+room)
	var count string
	if len(lines) > room {
		count = fmt.Sprintf("  %d-%d / %d", start+1, end, len(lines))
	}
	title := p.title.Render(pClip(paintClean(o.Title), inner-pWidth(count))) + p.muted.Render(count)
	var content []string
	if pad > 0 {
		content = append(content, "")
	}
	content = append(content, " "+title)
	if pad > 0 {
		content = append(content, "")
	}
	for _, l := range lines[start:end] {
		s := p.main.Render(l.text)
		if strings.HasPrefix(strings.TrimSpace(l.text), "!") || strings.HasPrefix(l.text, tr("判定先   ", "Provider   ")) {
			s = p.warning.Render(l.text)
		}
		if l.active {
			s = p.fill(p.selected, p.accent.Render(p.marker)+" "+pPad(s, inner))
		} else {
			s = "  " + s
		}
		content = append(content, s)
	}
	if pad > 0 {
		content = append(content, "")
	}
	for _, t := range note {
		content = append(content, p.change.Render(" "+t))
	}
	card := p.box(content, width, min(h, len(content)+2), p.status)
	if p.hit != nil {
		top := p.hit.bodyTop + (h-len(card))/2 + 2 + 2*pad
		for i, l := range lines[start:end] {
			p.hit.zone(2+(w-width)/2, top+i, width-2, "item", l.item)
		}
	}
	rows := make([]string, h)
	for i, t := range card {
		rows[(h-len(card))/2+i] = strings.Repeat(" ", (w-width)/2) + t
	}
	return rows
}

func paintTUI(v paintView) string { return renderTUI(v, nil) }
func renderTUI(v paintView, hit *screenHit) string {
	// Do not allocate an unbounded grid if the TTY reports absurd dimensions.
	w, h := min(v.Width, 512), min(v.Height, 200)
	if w <= 0 || h <= 0 {
		return ""
	}
	if w < 40 || h < 10 {
		return pClip(tr("dcl  画面を広げてください (40x10)", "dcl  Enlarge the terminal (40x10)"), w)
	}
	v.Width = w
	v.Index = pIndex(v.Index, len(v.Rows))
	p := newScreenPaint(v)
	p.hit, p.bottom = hit, h-1
	wide := w >= 110 && h >= 19
	lines := p.header(v, wide)
	if hit != nil {
		hit.bodyTop = len(lines)
	}
	bodyH := h - len(lines) - 2
	var body []string
	if v.Overlay != nil {
		body = p.overlay(*v.Overlay, w-2, bodyH)
	} else {
		body = p.body(v, w-2, bodyH, wide)
	}
	for _, l := range body {
		lines = append(lines, " "+l)
	}
	status := paintClean(v.Status)
	count := len(v.Rows)
	for i, r := range v.Rows {
		if r.Group != "" && (i == 0 || r.Group != v.Rows[i-1].Group) {
			count++
		}
	}
	if status == "" && v.Overlay == nil && (wide && count > bodyH || !wide && count > bodyH-min(3, max(1, bodyH/4))) {
		status = fmt.Sprintf("%d / %d", v.Index+1, len(v.Rows))
	}
	lines = append(lines, "  "+p.change.Render(pClip(status, w-3)), p.footer(v.Keys, w))
	for i, l := range lines {
		lines[i] = pClip(l, w)
	}
	return strings.Join(lines, "\n")
}

func (p screenPaint) settingRow(r paintRow, w int, focus bool) string {
	marker := "   "
	if focus {
		marker = " " + p.accent.Render(p.marker) + " "
	}
	label := p.main
	if focus {
		label = p.title
	}
	prefix := min(22, max(13, w/3))
	value := paintClean(r.Values[pIndex(r.Value, len(r.Values))])
	hint := "  › "
	if r.Kind == "model" && len(r.Values) == 1 {
		hint = "    "
	}
	if r.Kind == "save" {
		text := p.pill(p.info, paintClean(r.Label)) + "  " + p.muted.Render(tr("s  変更を確認", "s  Review changes"))
		if focus {
			return p.fill(p.selected, pPad(marker+text, w))
		}
		return marker + text
	}
	if r.Changed {
		hint = p.change.Render(" *  ")
	}
	space := max(1, w-prefix-3-pWidth(hint))
	v := pClip(value, space)
	if focus {
		v = p.accent.Render(v)
	} else {
		v = p.main.Render(v)
	}
	row := marker + label.Render(pPad(paintClean(r.Label), prefix)) + pPad(v, space) + p.muted.Render(hint)
	if focus {
		return p.fill(p.selected, row)
	}
	return row
}
