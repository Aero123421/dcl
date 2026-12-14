package main

import (
	"encoding/json"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/charmbracelet/x/term"
)

func countLabel(n int, unit string) string {
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s", n, unit)
}

func showReview(files []reviewed, o scanOptions, v viewFlags, s *reviewState, n int) error {
	if v.html {
		return reviewHTML(files)
	}
	if o.json {
		if v.summary && !o.dry {
			questions, requests := 0, 0
			for _, f := range files {
				questions += f.Questions
				requests += f.Requests
			}
			summary := map[string]any{"files": len(files), "findings": n, "questions": questions, "requests": requests, "reused": s.reused}
			if s.priced && questions > 0 {
				summary["estimated_usd"] = s.cost
			}
			return emit(summary)
		}
		if len(files) == 0 {
			return emit([]reviewed{})
		}
		if len(files) == 1 {
			return json.NewEncoder(os.Stdout).Encode(files[0])
		}
		return json.NewEncoder(os.Stdout).Encode(files)
	}
	for _, f := range files {
		if o.dry {
			fmt.Printf("%s  ", paintClean(f.Path))
			if e := printScan(os.Stdout, nil, o, f.scanReport); e != nil {
				return e
			}
			continue
		}
		if english {
			fmt.Printf("\n%s   %s · %s · %s", paintClean(f.Path), countLabel(f.Lines, "line"), countLabel(f.Chars, "character"), countLabel(len(f.Findings), "finding"))
		} else {
			fmt.Printf("\n%s   %d行 · %d文字 · 要確認 %d件", paintClean(f.Path), f.Lines, f.Chars, len(f.Findings))
		}
		if f.Reused > 0 {
			fmt.Printf(tr(" · 再利用 %d", " · %d reused"), f.Reused)
		}
		fmt.Println()
		if !f.Complete {
			fmt.Println("  incomplete:", f.Reason)
		}
		if !v.summary {
			showContext(f)
		}
	}
	if len(files) != 1 && !o.dry {
		fmt.Printf(tr("\n%dファイル · %d件\n", "\n%d files · %d findings\n"), len(files), n)
	}
	if s.priced && o.model != "builtin" && s.done > 0 {
		fmt.Printf("~$%.6f\n", s.cost)
	}
	return nil
}

func showContext(f reviewed) {
	x := newScanIndex(f.src)
	width := 96
	if w, _, e := term.GetSize(os.Stdout.Fd()); e == nil {
		width = max(18, w-6)
	}
	color := term.IsTerminal(os.Stdout.Fd()) && os.Getenv("NO_COLOR") == ""
	for _, m := range f.Findings {
		fmt.Printf("\n  %s  %s\n", x.label(f.Path, m.scanLocation), paintClean(m.Rule))
		start := m.StartChar - 1
		lo := max(0, start-26)
		hi := min(m.LastChar, start+46)
		a := paintClean(f.src[x.offsets[lo]:m.Start])
		b := paintClean(f.src[m.Start:x.offsets[hi]])
		c := paintClean(f.src[x.offsets[hi]:x.offsets[min(hi+22, len(x.offsets)-1)]])
		if hi < m.LastChar {
			c = "…"
		}
		if pWidth(b) > width-4 {
			b = pClip(b, width-4)
			c = ""
		}
		room := width - pWidth(b)
		for pWidth(a) > room/2 {
			lo++
			a = paintClean(f.src[x.offsets[lo]:m.Start])
		}
		c = pClip(c, room-pWidth(a))
		mark := strings.Repeat("^", max(1, pWidth(b)))
		if color {
			b = "\033[1;33m" + b + "\033[0m"
		}
		fmt.Printf("  │ %s%s%s\n  │ %s%s\n  │ %s\n", a, b, c, strings.Repeat(" ", pWidth(a)), mark, paintClean(m.Hint))
	}
}

func reviewHTML(files []reviewed) error {
	esc := html.EscapeString
	var b strings.Builder
	b.WriteString(`<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>dcl · Review</title><style>body{max-width:50rem;margin:6vh auto;padding:0 6%;font:16px/1.8 system-ui;color:#223343;background:#f6f7fa}article{background:white;padding:2em;margin:1em 0;box-shadow:0 3px 15px #2631500c}pre{font:inherit;white-space:pre-wrap;overflow-wrap:anywhere}mark{background:#ffdfa2;color:#553200}h1{color:#165e6a}h2{overflow-wrap:anywhere}a{color:#12637a}</style><h1>dcl · Review</h1>`)
	for i, f := range files {
		fmt.Fprintf(&b, "<article><h2>%s · %d</h2><p>%s</p><ol>", esc(f.Path), len(f.Findings), f.Status)
		for j, m := range f.Findings {
			fmt.Fprintf(&b, `<li><a href="#m%d-%d">%d:%d · %s</a> %s</li>`, i, j, m.Line, m.Column, esc(m.Rule), esc(m.Hint))
		}
		b.WriteString("</ol><pre>")
		pos := 0
		for j, m := range f.Findings {
			if m.Start > pos {
				b.WriteString(esc(f.src[pos:m.Start]))
			}
			fmt.Fprintf(&b, `<mark id="m%d-%d" title="%s">`, i, j, esc(m.Hint))
			if m.End > pos {
				b.WriteString(esc(f.src[max(pos, m.Start):m.End]))
				pos = m.End
			}
			b.WriteString("</mark>")
		}
		b.WriteString(esc(f.src[pos:]) + "</pre></article>")
	}
	_, e := fmt.Print(b.String())
	return e
}

type draftChange struct {
	Before int `json:"before"`
	After  int `json:"after"`
	New    int `json:"new"`
}

func draftDiff(args []string) (int, error) {
	machine := slices.Contains(args, "--json")
	paths := slices.DeleteFunc(slices.Clone(args), func(s string) bool { return s == "--json" || s == "--drafts" })
	if len(paths) != 2 || (!slices.Contains(args, "--drafts") && (strings.HasPrefix(paths[0], "-") || filepath.Ext(paths[0]) == ".json" || filepath.Ext(paths[1]) == ".json")) {
		return diffCmd(args)
	}
	totals := map[string]draftChange{}
	seen := map[string]int{}
	for i, p := range paths {
		data, e := readPath(p, draftLimit)
		if e != nil {
			return 2, e
		}
		if !slices.Contains(args, "--drafts") && json.Valid(data) && strings.Contains(string(data), `"schema_version"`) {
			return diffCmd(args)
		}
		for _, h := range scanBuiltinHits(string(data)) {
			c := totals[h.rule]
			key := h.rule + ":" + string(data[h.lo:h.hi])
			if i == 0 {
				c.Before++
				seen[key]++
			} else {
				c.After++
				if seen[key] == 0 {
					c.New++
				} else {
					seen[key]--
				}
			}
			totals[h.rule] = c
		}
	}
	if machine {
		return 0, emit(totals)
	}
	fmt.Printf("%-14s %8s %8s %8s\n", "Rule", "Before", "After", "New")
	sum := draftChange{}
	for _, k := range []string{"filler", "praise", "repeat"} {
		c := totals[k]
		sum.Before += c.Before
		sum.After += c.After
		sum.New += c.New
		fmt.Printf("%-14s %8d %8d %8d\n", k, c.Before, c.After, c.New)
	}
	fmt.Printf("%-14s %8d %8d %8d\n", "Total", sum.Before, sum.After, sum.New)
	return 0, nil
}
