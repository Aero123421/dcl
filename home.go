package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

type homeUI struct {
	page, input, dir, notice, choice string
	index, width, height             int
	entries                          []string
}

func (h *homeUI) Init() tea.Cmd { return nil }

func (h *homeUI) items() []string {
	if h.page == "files" || h.page == "models" {
		return h.entries
	}
	return []string{tr("ファイルを検査", "Review a file"), tr("テキストを貼り付け", "Paste text"), tr("モデルを管理", "Manage models"), tr("判定基準を作成", "Create a rule"), tr("API キーを管理", "Manage API keys"), tr("設定・ルール", "Settings & rules"), tr("サンプルを試す", "Try a sample")}
}

func fileMatches(name, query string) bool {
	rest := strings.ToLower(name)
	for _, r := range strings.ToLower(query) {
		_, next, ok := strings.Cut(rest, string(r))
		if !ok {
			return false
		}
		rest = next
	}
	return true
}

func (h *homeUI) browse() {
	h.notice = ""
	h.index = 0
	h.entries = nil
	files, e := os.ReadDir(h.dir)
	if e != nil {
		h.notice = e.Error()
		return
	}
	for _, f := range files {
		name := f.Name()
		if !fileMatches(name, h.input) {
			continue
		}
		if f.IsDir() {
			name += string(filepath.Separator)
		} else if !f.Type().IsRegular() {
			continue
		}
		h.entries = append(h.entries, name)
	}
	slices.Sort(h.entries)
	if len(h.entries) == 0 {
		h.notice = tr("該当するファイルがありません", "No matching files")
	}
}

func (h *homeUI) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch ev := msg.(type) {
	case tea.MouseWheelMsg:
		if h.page == "" || h.page == "models" || h.page == "files" {
			if n := len(h.items()); n > 0 {
				if ev.Button == tea.MouseWheelDown {
					h.index = min(n-1, h.index+1)
				}
				if ev.Button == tea.MouseWheelUp {
					h.index = max(0, h.index-1)
				}
			}
		}
	case tea.MouseClickMsg:
		if ev.Button == tea.MouseLeft && (h.page == "" || h.page == "models" || h.page == "files") {
			top, start, end := h.visibleItems()
			i := ev.Y - top + start
			if i >= start && i < end && ev.X >= 2 && ev.X < h.width-3 {
				h.index = i
				return h.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
			}
		}
	case tea.WindowSizeMsg:
		h.width, h.height = ev.Width, ev.Height
	case tea.PasteMsg:
		if h.page == "paste" || h.page == "rule" || h.page == "files" {
			if len(h.input)+len(ev.Content) > draftLimit {
				h.notice = tr("入力上限は 1 MiB です", "Input exceeds 1 MiB")
				return h, nil
			}
			h.input += ev.Content
			if h.page == "files" {
				h.browse()
			}
		}
	case tea.KeyPressMsg:
		k := ev.String()
		if k == "ctrl+c" || h.page == "" && (k == "q" || k == "esc") {
			h.page = ""
			return h, tea.Quit
		}
		if k == "esc" {
			h.page = ""
			h.input = ""
			h.notice = ""
			h.index = 0
			return h, nil
		}
		if h.page == "" && k == "a" {
			h.page = "keys"
			return h, tea.Quit
		}
		if h.page == "" && k == "l" {
			english = !english
			return h, nil
		}
		if h.page == "confirm" {
			if k == "y" {
				h.page = "models"
				h.input = "install laya"
				return h, tea.Quit
			}
			return h, nil
		}
		if k == "enter" || k == "ctrl+s" {
			switch h.page {
			case "":
				h.page = []string{"files", "paste", "models", "rule", "keys", "settings", "sample"}[h.index]
				h.index = 0
				if h.page == "files" {
					h.browse()
				}
				if h.page == "models" {
					h.entries = []string{tr("モデル一覧", "List models"), tr("Laya をインストール（約700 MB）", "Install Laya (~700 MB)")}
					for _, m := range localModelNames() {
						if m != "builtin" {
							h.entries = append(h.entries, tr("詳細  ", "Inspect  ")+m)
						}
					}
				}
				if h.page == "keys" || h.page == "settings" || h.page == "sample" {
					return h, tea.Quit
				}
			case "files":
				if len(h.entries) == 0 {
					return h, nil
				}
				n := h.entries[h.index]
				p := filepath.Join(h.dir, n)
				if strings.HasSuffix(n, string(filepath.Separator)) {
					h.dir = p
					h.input = ""
					h.browse()
				} else {
					h.choice = p
					return h, tea.Quit
				}
			case "models":
				switch h.index {
				case 0:
					h.input = "list"
				case 1:
					h.page = "confirm"
					return h, nil
				default:
					h.input = "inspect " + strings.Fields(h.entries[h.index])[1]
				}
				return h, tea.Quit
			case "paste", "rule":
				if h.input != "" {
					return h, tea.Quit
				}
			}
			return h, nil
		}
		if h.page == "files" && (k == "left" || k == "backspace" && h.input == "") {
			h.dir = filepath.Dir(h.dir)
			h.input = ""
			h.browse()
			return h, nil
		}
		if h.page == "" || h.page == "models" || h.page == "files" && (k == "up" || k == "down" || k == "pgdown" || k == "pgup") {
			if n := len(h.items()); n > 0 {
				h.index = max(0, tuiMove(k, h.index, n))
			}
			return h, nil
		}
		h.input = tuiInput(h.input, k, ev.Text, draftLimit)
		if h.page == "files" {
			h.browse()
		}
	}
	return h, nil
}

func (h *homeUI) visibleItems() (top, start, end int) {
	top = 3
	if h.page == "files" {
		top += 3
	}
	n := max(1, h.height-top-4)
	start = max(0, h.index-n+1)
	return top, start, min(start+n, len(h.items()))
}
func (h *homeUI) View() tea.View {
	w := max(20, h.width-5)
	lines := []string{"", "  dcl   /   " + cliVersion + "      " + tr("日本語", "English"), ""}
	switch h.page {
	case "", "files", "models":
		if h.page == "files" {
			lines = append(lines, "  "+paintClean(h.dir), "  / "+paintClean(h.input)+"▏", "")
		}
		a := h.items()
		_, start, end := h.visibleItems()
		for i := start; i < end; i++ {
			prefix := "     "
			if i == h.index {
				prefix = "  ›  "
			}
			lines = append(lines, prefix+paintClean(a[i]))
		}
		if h.page == "files" {
			lines = append(lines, tr("  入力で検索  ← 親フォルダ", "  Type to filter   ← Parent folder"))
		} else if h.page == "" {
			lines = append(lines, "", tr("  l  日本語 / English     a  API キー", "  l  日本語 / English     a  API keys"))
		}
	case "paste":
		lines = append(lines, tr("  テキストを貼り付けて Enter で検査", "  Paste your text and press Enter to review"))
	case "confirm":
		lines = append(lines, tr("  モデルと実行ライブラリをダウンロードします（約700 MB）", "  Download model and native library (~700 MB)?"))
	case "rule":
		lines = append(lines, tr("  YES が指摘になる質問を入力 → dcl-question.txt に保存", "  Enter a yes/no question to save in dcl-question.txt"))
	}
	if h.page == "paste" || h.page == "rule" {
		text := []rune(h.input)
		preview := pWrap(string(text[max(0, len(text)-w*6):])+"▏", w-2)
		lines = append(lines, fmt.Sprintf(tr("  %d文字", "  %d characters"), len(text)), "")
		for _, row := range preview[max(0, len(preview)-max(1, h.height-9)):] {
			lines = append(lines, "  "+row)
		}
	}
	footer := tr("  ↑↓ 移動   Enter 選択   Esc 戻る   q 終了", "  ↑↓ Move   Enter Select   Esc Back   q Quit")
	if h.page != "" {
		footer = tr("  Enter 決定   Ctrl+U クリア   Esc 戻る", "  Enter Select   Ctrl+U Clear   Esc Back")
	}
	if h.page == "confirm" {
		footer = tr("  y ダウンロード   Esc 戻る", "  y Download   Esc Back")
	}
	if h.page == "models" {
		footer = tr("  ↑↓ 移動   Enter 選択   Esc 戻る", "  ↑↓ Move   Enter Select   Esc Back")
	}
	lines = append(lines, "  "+paintClean(h.notice), footer)
	for i, s := range lines {
		lines[i] = pClip(s, w)
	}
	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	if mouseEnabled() && (h.page == "" || h.page == "models" || h.page == "files") {
		v.MouseMode = tea.MouseModeCellMotion
	}
	return v
}

func homeCmd() (int, error) {
	cwd, _ := os.Getwd()
	h := &homeUI{dir: cwd, width: 80, height: 24}
	_, err := tea.NewProgram(h, tea.WithOutput(os.Stderr)).Run()
	if err != nil {
		return 2, err
	}
	switch h.page {
	case "files":
		if h.choice != "" {
			return reviewCmd([]string{"--lang", tr("ja", "en"), "--", h.choice})
		}
	case "paste", "sample":
		if h.page == "sample" {
			h.input = tr("初日の記録\n待ち時間は十秒から八秒に減った言うまでもなくこれは極めて重要な一歩だ翌日も八秒だった", "It is worth noting that the wait fell from ten to eight seconds.")
		}
		o, _ := parseScan([]string{"-"})
		r, n, e := runScan([]byte(h.input), o)
		if e == nil {
			showContext(reviewed{Path: "-", scanReport: r, src: h.input})
			fmt.Println(tr("指摘数", "Findings"), len(r.Findings))
		}
		return n, e
	case "keys":
		return 0, tuiCmd([]string{"--keys", "--lang", tr("ja", "en")})
	case "settings":
		return 0, tuiCmd([]string{"--lang", tr("ja", "en")})
	case "models":
		fields := strings.Fields(h.input)
		if len(fields) > 0 && (fields[0] == "install" || fields[0] == "inspect" || fields[0] == "list") {
			return 0, modelCmd(fields)
		}
		return 2, errModelSyntax
	case "rule":
		if len(h.input) > maxPrompt || strings.TrimSpace(h.input) == "" {
			return 2, errors.New("expected 1..1600 bytes")
		}
		f, e := os.OpenFile("dcl-question.txt", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return 2, e
		}
		defer f.Close()
		if _, e = f.WriteString(h.input); e != nil {
			return 2, e
		}
		fmt.Println("dcl draft.txt --prompt-file dcl-question.txt")
		return 0, nil
	}
	return 0, nil
}
