package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func keyFixture(t *testing.T) (*tuiEditor, *authMock, map[string]string) {
	m := editorFixture(t)
	c, v, env := fakeCredentials()
	m.keys.creds = c
	return m, v, env
}

func completeOperation(t *testing.T, m *tuiEditor, k string) {
	t.Helper()
	cmd := m.key(k, "")
	if cmd == nil || m.modal != "busy" {
		t.Fatalf("no operation %s", m.modal)
	}
	m.Update(cmd())
}

func TestKeyLifecycleInEditor(t *testing.T) {
	m, store, _ := keyFixture(t)
	before := m.draft.fingerprint()
	editPress(m, "a", "down")
	const example = "test-only-example-marker"
	m.Update(tea.PasteMsg{Content: example + "\r\n"})
	held := m.keys.entry
	if m.modal != "secret" || string(held) != example || store.writes+store.reads != 0 {
		t.Fatal("paste should only populate the field")
	}
	if frame := m.View().Content; strings.Contains(frame, example) || !strings.Contains(frame, "•••") || !strings.Contains(frame, vaultName()) {
		t.Fatal("wrong masked view")
	}
	completeOperation(t, m, "enter")
	if !bytes.Equal(held, make([]byte, len(held))) || m.keys.entry != nil || string(store.keys["google"]) != example || !m.offerProvider() || m.draft.fingerprint() != before {
		t.Fatal("storage or selection failed")
	}
	editPress(m, "p")
	if m.draft.Provider != "google" || !m.cloudsChanged() {
		t.Fatal("provider not staged")
	}
	editPress(m, "a", "enter")
	m.Update(tea.PasteMsg{Content: "updated-" + example})
	completeOperation(t, m, "enter")
	if string(store.keys["google"]) != "updated-"+example {
		t.Fatal("update failed")
	}
	editPress(m, "enter", "s", "enter")
	data, err := os.ReadFile(filepath.Join(m.dir, m.saved))
	if err != nil || bytes.Contains(data, []byte(example)) {
		t.Fatal("policy save failed")
	}
	second := editorFixture(t)
	second.keys.creds = m.keys.creds
	editPress(second, "a", "down")
	completeOperation(t, second, "c")
	if second.modal != "providers" || second.index != 1 || second.keyStates["google"] != "登録済み" {
		t.Fatal("status lost selection")
	}
	editPress(second, "d", "enter")
	if store.removals != 0 {
		t.Fatal("deleted without confirmation")
	}
	editPress(second, "d", "down")
	completeOperation(t, second, "enter")
	if store.removals != 1 || len(store.keys) != 0 {
		t.Fatal("not deleted")
	}
}

func TestCredentialCancelFailureAndOverride(t *testing.T) {
	m, store, env := keyFixture(t)
	editPress(m, "right", "a", "enter", "q", "s", "y")
	held := m.keys.entry
	editPress(m, "ctrl+c")
	if string(held) != "\x00\x00\x00" || m.modal != "providers" || m.draft.Provider != "jev" || store.writes != 0 {
		t.Fatal("cancel failed")
	}
	editPress(m, "enter")
	for _, input := range []string{"a\nb", "   ", strings.Repeat("x", authLimit+1)} {
		m.Update(tea.PasteMsg{Content: input})
		editPress(m, "enter")
		if len(m.keys.entry) != 0 || m.modal != "secret" || store.writes != 0 {
			t.Fatal("invalid paste submitted")
		}
	}
	editPress(m, "ctrl+u")
	store.failure = errors.New("private os diagnostic")
	editPress(m, "x")
	completeOperation(t, m, "enter")
	if m.offerProvider() || !m.keys.failed || strings.Contains(m.View().Content, store.failure.Error()) {
		t.Fatal("unsafe failure")
	}
	store.failure = nil
	env[authVar("jev")] = "fake-env-only"
	editPress(m, "r", "z")
	if frame := m.View().Content; strings.Contains(frame, "fake-env-only") || !strings.Contains(frame, "DCL_JEV_API_KEY") {
		t.Fatal("missing environment precedence")
	}
	completeOperation(t, m, "enter")
	if m.keyState("jev") != "環境変数" || m.keys.failed || string(store.keys["jev"]) != "z" {
		t.Fatal("retry failed")
	}
}

func TestSettingsDisclosureAndSave(t *testing.T) {
	m, _, _ := keyFixture(t)
	editPress(m, "end", "up", "enter", "down", "right")
	if !m.expanded || m.draft.MaxRequests == m.base.MaxRequests {
		t.Fatal("limits not editable")
	}
	editPress(m, "up", "enter", "u", "end")
	if m.expanded || len(m.changes()) > 0 {
		t.Fatal("collapse or undo failed")
	}
	if err := os.WriteFile(filepath.Join(m.dir, "dcl-policy.json"), []byte("prior"), 0600); err != nil {
		t.Fatal(err)
	}
	editPress(m, "enter")
	if m.suggested != "dcl-policy-2.json" {
		t.Fatal("missing alternate name")
	}
	editPress(m, "enter")
	if m.saved != "dcl-policy-2.json" {
		t.Fatal("alternate save failed")
	}
}

func TestNewSettingsSizes(t *testing.T) {
	old := english
	defer func() { english = old }()
	for _, english = range []bool{false, true} {
		m, _, _ := keyFixture(t)
		for _, keys := range [][]string{{}, {"right"}, {"end", "up", "enter"}, {"a"}, {"enter", "x"}, {"esc", "d"}} {
			editPress(m, keys...)
			for _, wh := range [][2]int{{40, 10}, {54, 14}, {80, 24}, {120, 32}} {
				m.width, m.height = wh[0], wh[1]
				for _, m.plain = range []bool{true, false} {
					checkFrame(t, m.snapshot())
				}
			}
		}
	}
}

func TestPointerTargetsMatchRenderedRows(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {120, 34}, {56, 17}} {
		m, store, _ := keyFixture(t)
		m.width, m.height = size[0], size[1]
		m.plain = true
		click := func(label string) {
			t.Helper()
			for y, row := range strings.Split(m.View().Content, "\n") {
				if before, _, ok := strings.Cut(row, label); ok {
					m.Update(tea.MouseClickMsg{Button: tea.MouseLeft, X: pWidth(before), Y: y})
					return
				}
			}
			t.Fatalf("missing %s at %v", label, size)
		}
		click("判定先")
		click("OpenAI")
		if m.draft.Provider != "openai" {
			t.Fatal("provider selection")
		}
		click("API キー")
		click("登録・更新")
		if m.modal != "secret" {
			t.Fatal(m.modal)
		}
		editPress(m, "x")
		click("保存先")
		if store.writes != 0 || m.modal != "secret" {
			t.Fatal("body click submitted a key")
		}
		editPress(m, "esc", "esc")
		click("1 ルール")
		if m.tab != tabRules {
			t.Fatal("tabs")
		}
		click("3 設定")
		m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown})
		if m.pos[tabSettings] != 3 {
			t.Fatal("wheel")
		}
		editPress(m, "s")
		click("dcl-policy.json")
		if m.modal != "review" {
			t.Fatal("clicking a filename must not save")
		}
	}
}
func TestHomeKeysMouseAndShortcut(t *testing.T) {
	for _, ev := range []tea.Msg{tea.KeyPressMsg{Code: 'a', Text: "a"}, tea.MouseClickMsg{X: 5, Y: 7, Button: tea.MouseLeft}} {
		h := &homeUI{width: 80, height: 24}
		_, cmd := h.Update(ev)
		if cmd == nil || h.page != "keys" {
			t.Fatal(h.page)
		}
	}
}
