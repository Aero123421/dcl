package main

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

func paintSample() paintView {
	return paintView{
		Width: 80, Height: 24, Tab: 2, Active: "security-report", Provider: "local", Changes: 1,
		Keys: []paintKey{{"↑↓", "移動"}, {"←→", "変更"}, {"enter", "開く"}, {"s", "保存"}, {"u", "取り消し"}, {"?", "ヘルプ"}},
		Rows: []paintRow{
			{Group: "判定", Label: "判定先", Hint: "実行時に原稿と質問を Jev に送信します。", Detail: "送信先  api.typesafe.ai", Values: []string{"ローカル", "Jev", "OpenAI", "Google", "Ollama"}, Value: 1, Changed: true, Previous: "ローカル"},
			{Group: "判定", Label: "モデル", Values: []string{"jev-latest", "jev-1.14.0"}},
			{Group: "判定", Label: "API キー", Values: []string{"登録済み"}},
			{Group: "入力", Label: "プリセット", Values: []string{"security-report", "plain-language"}},
			{Group: "入力", Label: "入力形式", Values: []string{"auto", "markdown", "plain"}},
			{Group: "実行上限", Label: "リクエスト数", Values: []string{"2", "4", "8", "16", "32"}, Value: 1},
			{Group: "実行上限", Label: "質問数", Values: []string{"48", "96", "192", "384", "768"}, Value: 2},
		},
	}
}

func checkFrame(t *testing.T, v paintView) string {
	t.Helper()
	raw := paintTUI(v)
	plain := ansi.Strip(raw)
	if v.NoColor && strings.ContainsRune(raw, '\x1b') {
		t.Fatalf("NO_COLOR contains escapes: %q", raw)
	}
	if !utf8.ValidString(plain) {
		t.Fatal("invalid UTF-8")
	}
	lines := strings.Split(plain, "\n")
	if len(lines) != v.Height {
		t.Fatalf("want %d lines got %d: %s", v.Height, len(lines), plain)
	}
	for i, l := range lines {
		if ansi.StringWidth(l) > v.Width {
			t.Fatalf("line %d exceeds %d cells: %q", i, v.Width, l)
		}
	}
	return plain
}
func TestPaintTUISettings(t *testing.T) {
	for _, mono := range []bool{true, false} {
		v := paintSample()
		v.NoColor = mono
		for _, width := range []int{80, 120} {
			v.Width = width
			frame := checkFrame(t, v)
			for _, x := range []string{"未保存 1 件", "dcl", "適用中", "Jev", "* 変更", "送信先  api.typesafe.ai", "プリセット", "ヘルプ", "3 設定"} {
				if !strings.Contains(frame, x) {
					t.Fatalf("missing %q in %s", x, frame)
				}
			}
			if mono && !strings.Contains(frame, "[Jev]") {
				t.Fatal("selected value lacks text indicator")
			}
			if width > 80 && !strings.Contains(frame, "変更前") {
				t.Fatal("missing wide detail")
			}
		}
	}
	v := paintSample()
	dark := paintTUI(v)
	v.Light = true
	if light := paintTUI(v); light == dark || ansi.Strip(dark) != ansi.Strip(light) {
		t.Fatal("theme changed content or has no effect")
	}
}
func TestPaintTUIRejectsControlSequences(t *testing.T) {
	const malicious = "a\x1b[31m\n\r\t\x07\x9d\u2028\u202e\u200f\u2069\x1b]8;;leak\a\xff"
	for _, mono := range []bool{true, false} {
		v := paintSample()
		v.NoColor = mono
		v.Provider = malicious
		v.Active = malicious
		v.Status = malicious
		v.Keys = []paintKey{{malicious, malicious}}
		v.Rows = []paintRow{{Group: malicious, Label: malicious, Hint: malicious, Detail: malicious, Values: []string{malicious}, Changed: true, Previous: malicious}}
		for _, o := range []*paintOverlay{nil, {Title: malicious, Note: malicious, Lines: []string{malicious}}} {
			v.Overlay = o
			checkFrame(t, v)
			if strings.ContainsAny(paintTUI(v), "\r\a\t\u2028\u202e\u200f\u2069\u009d") || strings.Contains(paintTUI(v), "\x1b]") || strings.Contains(paintTUI(v), "\x1b[31m") {
				t.Fatal("unsafe terminal output")
			}
		}
	}
}
func TestPaintTUIViewport(t *testing.T) {
	v := paintSample()
	for i := 0; i < 130; i++ {
		v.Rows = append(v.Rows, paintRow{Group: "長い名前・日本語 🎶", Label: fmt.Sprintf("rule-%03d", i), Values: []string{strings.Repeat("👨‍💻", 64), "active", strings.Repeat("e\u0301", 200)}, Value: 1, Hint: strings.Repeat("説明", 100), Changed: true})
	}
	v.Index = len(v.Rows) - 1
	for _, size := range [][2]int{{40, 10}, {41, 12}, {56, 15}, {79, 24}, {80, 24}, {109, 18}, {110, 19}, {120, 40}} {
		v.Width, v.Height = size[0], size[1]
		v.Overlay = nil
		frame := checkFrame(t, v)
		if !strings.Contains(frame, "rule-129") || !strings.Contains(frame, "active") {
			t.Errorf("focus disappeared in %v, got %q", size, frame)
		}
		lines := make([]string, 60)
		lines[54] = strings.Repeat("filename", 9) + ".json"
		v.Overlay = &paintOverlay{Title: "保存", Note: "y で決定", Lines: lines, Index: 54}
		frame = checkFrame(t, v)
		if !strings.Contains(frame, ".json") || !strings.Contains(frame, "y で決定") {
			t.Errorf("missing end of long filename or note in %v: %s", size, frame)
		}
	}
}
func TestPaintTUIDegenerate(t *testing.T) {
	for _, size := range [][2]int{{0, 0}, {-5, 215}, {20, 3}, {40, 10}, {80, 24}, {120, 40}, {100000, 100000}} {
		v := paintView{Width: size[0], Height: size[1], Index: 999999, Tab: -1}
		for _, o := range []*paintOverlay{nil, {}, {Lines: []string{"", "ok"}, Index: 99999, Note: strings.Repeat("a", 100)}} {
			v.Overlay = o
			if n := len(paintTUI(v)); n > 1<<20 {
				t.Fatalf("oversize frame %d", n)
			}
		}
	}
}

func TestPaintTUILogAndChanges(t *testing.T) {
	v := paintSample()
	v.Tab = 1
	v.Rows = []paintRow{{Group: "check", Label: "scope", Values: []string{"L12:3   95.0%   block"}}}
	for _, w := range []int{40, 80, 120} {
		v.Width = w
		frame := checkFrame(t, v)
		if !strings.Contains(frame, "L12:3") || !strings.Contains(frame, "95.0%") || !strings.Contains(frame, "block") {
			t.Errorf("missing audit data at %d: %s", w, frame)
		}
	}
	v.Overlay = &paintOverlay{Title: "変更の確認", Lines: []string{"判定先   ローカル → Jev", "モデル   builtin → jev-latest"}, Index: 0, Note: "クラウドへの変更は y で確認。本文は送信しません。"}
	v.Status = "未確定"
	for _, size := range [][2]int{{40, 10}, {42, 11}, {80, 24}, {120, 30}} {
		v.Width, v.Height = size[0], size[1]
		frame := checkFrame(t, v)
		for _, s := range []string{"ローカル", "Jev", "y で確認", "未確定"} {
			if !strings.Contains(frame, s) {
				t.Errorf("missing warning %s at %v: %s", s, size, frame)
			}
		}
	}
}

func TestPaintEnglishWordWrap(t *testing.T) {
	s := "Does the target claim a result for a broader set of configurations than the report supports?"
	for _, w := range []int{24, 33, 40, 48} {
		lines := pWrap(s, w)
		if strings.Join(lines, " ") != s {
			t.Errorf("split word at %d: %q", w, lines)
		}
	}
}
