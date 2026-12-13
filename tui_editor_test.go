package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func editorFixture(t *testing.T) *tuiEditor {
	t.Helper()
	_, p, _ := tuiTestSession(t, "")
	if err := bindLocal(p); err != nil {
		t.Fatal(err)
	}
	return newTUI(*p, t.TempDir())
}
func editPress(m *tuiEditor, keys ...string) {
	for _, k := range keys {
		txt := ""
		if len(k) == 1 {
			txt = k
		}
		m.key(k, txt)
	}
}
func TestTUIFullSaveAndUndo(t *testing.T) {
	m := editorFixture(t)
	p := m.base.fingerprint()
	editPress(m, "1", "left", "down", "right")
	if m.draft.Preset.Checks[0].Threshold != .85 || action(m.draft.Preset.Checks[0]) != "warn" || len(m.changes()) != 2 || m.base.fingerprint() != p {
		t.Fatalf("changes %v", m.changes())
	}
	editPress(m, "u", "u", "3", "right", "s", "enter")
	if m.modal != "review" || m.draft.Provider != "jev" || !m.cloudsChanged() {
		t.Fatal(m.modal)
	}
	editPress(m, "esc", "u")
	if m.draft.fingerprint() != p {
		t.Fatal("undo lost pin")
	}
	editPress(m, "right", "s", "y")
	if m.modal != "input" {
		t.Fatal(m.modal)
	}
	editPress(m, "enter")
	if m.saved != "dcl-policy.json" {
		t.Fatal(m.status)
	}
	policy, e := getPolicy(filepath.Join(m.dir, m.saved))
	if e != nil || policy.fingerprint() != m.draft.fingerprint() || policy.ModelDigest != "" || policy.Provider != "jev" {
		t.Fatal(e)
	}
	editPress(m, "esc", "left", "enter")
	if m.draft.fingerprint() != policy.fingerprint() {
		t.Fatal("buffered keys reached saved model")
	}
}
func TestTUICancelAndSmallWindow(t *testing.T) {
	m := editorFixture(t)
	editPress(m, "right", "s")
	m.Update(tea.WindowSizeMsg{Width: 39, Height: 9})
	editPress(m, "y", "enter", "s")
	if m.saved != "" || m.modal != "review" {
		t.Fatal("confirmed without visible prompt")
	}
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.Update(tea.PasteMsg{Content: "y\rdcl.json\r"})
	if m.modal != "review" {
		t.Fatal("paste triggered confirmation")
	}
	editPress(m, "esc", "q")
	if m.modal != "quit" {
		t.Fatal(m.modal)
	}
	editPress(m, "esc", "u")
	if m.key("q", "q") == nil {
		t.Fatal("no quit")
	}
}
func TestTUIInvalidFilenameAndRecovery(t *testing.T) {
	m := editorFixture(t)
	editPress(m, "s", "enter")
	m.filename = "../x.json"
	editPress(m, "enter")
	if m.saved != "" || m.modal != "input" || m.status == "" {
		t.Fatal("allowed invalid name")
	}
	orig := filepath.Join(m.dir, "dcl-policy.json")
	if e := os.WriteFile(orig, []byte("ok"), 0600); e != nil {
		t.Fatal(e)
	}
	editPress(m, "ctrl+u", "enter")
	if m.saved != "" || m.status == "" {
		t.Fatal("overwrote")
	}
	editPress(m, "c", ".", "j", "s", "o", "n", "enter")
	if m.saved != "c.json" {
		t.Fatal(m.status)
	}
	if s, e := os.ReadFile(orig); e != nil || string(s) != "ok" {
		t.Fatal("damaged old file")
	}
}
func TestTUIConcurrentPublication(t *testing.T) {
	m := editorFixture(t)
	var wg sync.WaitGroup
	var success atomic.Int32
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if tuiSave(m.dir, "one.json", m.draft) == nil {
				success.Add(1)
			}
		}()
	}
	wg.Wait()
	items, e := os.ReadDir(m.dir)
	if e != nil || success.Load() != 1 || len(items) != 1 {
		t.Fatal("not exactly one complete file")
	}
	if _, e := getPolicy(filepath.Join(m.dir, "one.json")); e != nil {
		t.Fatal(e)
	}
}
func TestTUIBuiltinRejectCustom(t *testing.T) {
	m := editorFixture(t)
	m.draft.Preset.Checks[0].Prompt = "Different question"
	editPress(m, "s")
	if m.modal != "" || !strings.Contains(m.status, "builtin") {
		t.Fatal("failed to warn about incompatible model")
	}
}
func TestTUIAuthRequiresExplicitOperation(t *testing.T) {
	m := editorFixture(t)
	editPress(m, "right", "j", "j", "enter", "down", "down", "enter")
	if m.modal != "delete" {
		t.Fatal("missing delete confirmation")
	}
	editPress(m, "enter")
	if m.modal != "delete" {
		t.Fatal("unconfirmed delete")
	}
	editPress(m, "esc", "enter")
	cmd := m.key("enter", "")
	if cmd == nil || m.modal != "busy" {
		t.Fatal("explicit status action unavailable")
	}
	// Simulate the status reply. No real keychain interaction.
	m.Update(tuiAuthResult{"jev", "未登録", "Jev 未登録", false})
	if m.modal != "" || m.keyStates["jev"] != "未登録" {
		t.Fatal("status not reflected")
	}
}
func TestTUIReportSafetyAndRoute(t *testing.T) {
	m := editorFixture(t)
	_, spans, scores := fixture(false, false)
	rep := report(before, m.draft.Preset, spans, scores, "demo", "fixture-v1", 0, true)
	rep.Schema = 2
	rep.PolicyHash = m.draft.fingerprint()
	f := filepath.Join(m.dir, "report.json")
	write := func() {
		data, e := json.Marshal(rep)
		if e != nil || os.WriteFile(f, data, 0600) != nil {
			t.Fatal(e)
		}
	}
	rep.Rows[0].Text = "SECRET REPORT TEXT"
	write()
	if e := m.readLog(f); e != nil {
		t.Fatal(e)
	}
	editPress(m, "2")
	if len(m.log) != 15 || strings.Contains(m.View().Content, "SECRET") {
		t.Fatal("exposed text or lost entries")
	}
	editPress(m, "f")
	if len(m.controls()) != 3 {
		t.Fatal("filter")
	}
	editPress(m, "down", "enter")
	if m.tab != 0 || m.pos[0] != 2 {
		t.Fatal("incorrect jump")
	}
	editPress(m, "/", "r", "e", "p", "enter")
	if len(m.controls()) != 2 || m.controls()[0].Label != "repeat" {
		t.Fatal("filter rule")
	}
	rep.Rows[0].Results[0].Rule = "\033[2J"
	write()
	if e := m.readLog(f); e == nil {
		t.Fatal("accepted malformed report")
	}
}
func TestTUIRegisteredPresetSelection(t *testing.T) {
	m := editorFixture(t)
	editPress(m, "p", "up", "enter")
	if m.draft.Preset.Name != "plain-language" {
		t.Fatal("preset not selected")
	}
	editPress(m, "1", "end", "right", "3", "u", "u", "1")
	if len(m.changes()) != 0 {
		t.Fatal(m.changes())
	}
	m.View()
}

func TestTUIReportPinpointsBuiltinHit(t *testing.T) {
	m := editorFixture(t)
	r := builtinTrial(t, "security-report", "I tested one setup. This works in every environment.", "", "")
	redact(&r, false, false)
	path := filepath.Join(m.dir, "matches.json")
	write := func() {
		b, e := json.Marshal(r)
		if e != nil || os.WriteFile(path, b, 0600) != nil {
			t.Fatal("report")
		}
	}
	write()
	if e := m.readLog(path); e != nil || len(m.log) != 1 || m.log[0].location != "L1:35" {
		t.Fatalf("log %+v / %v", m.log, e)
	}
	r.Rows[0].Results[0].Match.End = 900
	write()
	if e := m.readLog(path); e == nil {
		t.Fatal("accepted match outside the original sentence")
	}
}
