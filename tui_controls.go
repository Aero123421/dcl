package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
)

type tuiControl struct {
	paintRow
	kind    string
	rule    int
	options []string
}

func tuiField(group, label, kind, value, prev string, opts []string, hint, detail string) tuiControl {
	if len(opts) > 0 {
		opts = appendUnique(opts, value)
	}
	return tuiControl{paintRow: paintRow{Group: group, Label: label, Hint: hint, Detail: detail, Values: opts, Value: max(0, slices.Index(opts, value)), Changed: prev != value, Previous: prev}, kind: kind, options: opts}
}

func (m *tuiEditor) settings() []tuiControl {
	b, d := m.base, m.draft
	ids := []string{"local", "jev", "openai", "google", "ollama"}
	pm := []string{d.Model}
	detail := tr("送信先  ", "Destination  ") + decisionEndpoint(d.Provider)
	hint := tr("原稿と質問を送信するには --allow-cloud が必要です。", "Use --allow-cloud to send drafts and questions.")
	state := m.keyState(d.Provider)
	switch d.Provider {
	case "local":
		pm = m.models
		hint = tr("端末内で検査します。クラウド送信はありません。", "Runs on this device. No cloud requests.")
		if d.Model == "builtin" {
			hint = tr("この端末で検査します。判定先を変えるには Enter を押してください。", "Runs on this device. Press Enter to choose another provider.")
		}
		detail = tr("モデルの追加  dcl model install laya", "Add a model with dcl model install laya")
		state = tr("不要  ·  他のキーを管理", "Not needed  ·  Manage keys")
	case "ollama":
		pm = tuiOllamaModels
		hint = tr("互換モード。端末上の Ollama に原稿と質問を送ります。", "Compatibility mode. Sends text and questions to local Ollama.")
		state = tr("不要  ·  他のキーを管理", "Not needed  ·  Manage keys")
	case "jev":
		pm = []string{"jev-latest", "jev-1.14.0"}
	}
	provider := tuiField(tr("接続", "Connection"), tr("判定先", "Provider"), "provider", d.Provider, b.Provider, ids, hint, detail)
	provider.Values = slices.Clone(ids)
	for i, id := range ids {
		provider.Values[i] = tuiLabel(id)
	}
	provider.Previous = tuiLabel(b.Provider)
	model := tuiField(tr("接続", "Connection"), tr("モデル", "Model"), "model", d.Model, b.Model, pm, hint, detail)
	if d.ModelDigest != "" {
		model.Detail = tr("固定  sha256:", "Pin  sha256:") + d.ModelDigest[:12] + "..."
	}
	keys := tuiField(tr("接続", "Connection"), tr("API キー", "API key"), "keys", state, state, []string{state}, "", "")
	if !isCloud(d) {
		keys.Hint = tr("この判定先に API キーは不要です。", "No key is required for this provider.")
		keys.Detail = tr("Enter で OpenAI・Google・Jev のキーを管理できます。", "Enter to manage OpenAI, Google and Jev keys.")
	}
	fmtVal := func(v string) string {
		if v == "" {
			return "auto"
		}
		return v
	}
	if isCloud(d) {
		keys.Hint = tr("Enter で状態を確認・更新・削除。a で全サービスを開きます。", "Enter for status, update or removal. Press a for all providers.")
		keys.Detail = vaultName() + "  /  " + authVar(d.Provider) + tr(" が優先", " takes precedence")
		provider.Hint = tr("クラウド判定には API キーと --allow-cloud が必要です。", "Cloud checks require an API key and --allow-cloud.")
	}
	if d.Provider == "local" && d.Model == "builtin" {
		model.Values = slices.Clone(model.options)
		model.Values[model.Value] = tr("builtin  ·  組み込み", "builtin  ·  Built-in")
		model.Hint = tr("定型表現を検査します。独自の質問にはモデルを追加してください。", "Checks common phrases. Install a model to use custom questions.")
		model.Detail = "dcl model install laya"
	}
	rows := []tuiControl{
		provider, model, keys,
		tuiField(tr("入力", "Input"), tr("プリセット", "Preset"), "preset", d.Preset.Name, b.Preset.Name, m.presets, tr("Enter または p でプリセットを選択します。", "Enter or p to choose a preset."), tr("1 キーで各ルールを編集できます。", "Press 1 to edit rules.")),
		tuiField(tr("入力", "Input"), tr("入力形式", "Format"), "format", fmtVal(d.Format), fmtVal(b.Format), []string{"auto", "markdown", "plain"}, tr("auto と markdown は引用やコードを除外。plain は本文として扱います。", "Auto and Markdown skip quotes and code. Plain includes both."), ""),
	}
	format := &rows[4]
	format.Values = []string{tr("自動", "Automatic"), "Markdown", tr("プレーンテキスト", "Plain text")}
	summary := fmt.Sprintf(tr("%d 問  ·  %d リクエスト", "%d questions  ·  %d requests"), d.MaxQuestions, d.MaxRequests)
	more := tuiField(tr("詳細", "Advanced"), tr("実行上限", "Limits"), "expand", summary, summary, []string{summary}, tr("Enter で質問数とリクエスト数の上限を調整できます。", "Press Enter to adjust question and request limits."), tr("実行前に上限を確認します。", "Limits are checked before execution."))
	more.Changed = d.MaxQuestions != b.MaxQuestions || d.MaxRequests != b.MaxRequests
	if m.expanded {
		more.Hint = tr("Enter で詳細を閉じます。", "Enter to collapse limits.")
		more.Values = []string{tr("閉じる", "Collapse")}
	}
	rows = append(rows, more)
	if m.expanded {
		rows = append(rows,
			tuiField(tr("詳細", "Advanced"), tr("リクエスト数", "Requests"), "requests", strconv.Itoa(d.MaxRequests), strconv.Itoa(b.MaxRequests), tuiNumValues(d.MaxRequests, 1, 2, 4, 8, 16, 32, 64, 128, 256, 512, 1024, 2048, requestLimit), tr("1 回の検査のリクエスト上限。超過時は送信前に停止します。", "Maximum requests per check. Stops before sending if exceeded."), ""),
			tuiField(tr("詳細", "Advanced"), tr("質問数", "Questions"), "questions", strconv.Itoa(d.MaxQuestions), strconv.Itoa(b.MaxQuestions), tuiNumValues(d.MaxQuestions, 48, 96, 192, 384, 768, 1024, 2048, 4096, 8192, 16384, 32768, questionLimit), tr("1 回の検査の質問数の上限。40 文を 3 項目で検査すると 120 問です。", "Maximum questions per check. 40 sentences × 3 rules = 120."), ""),
		)
	}
	save := tuiField("", tr("設定を保存", "Save policy"), "save", "s", "s", []string{"s"}, tr("変更を確認して、検査用の設定を新しいファイルに保存します。", "Review your settings and save a new policy file."), tr("API キーは含まれません。", "API keys stay in the OS vault."))
	rows = append(rows, save)
	for i := range rows {
		rows[i].Kind = rows[i].kind
	}
	return rows
}

func (m *tuiEditor) controls() []tuiControl {
	if m.tab == tabSettings {
		return m.settings()
	}
	var out []tuiControl
	if m.tab == tabLog {
		for _, f := range m.log {
			if m.blocked && (!f.flag || f.action != "block") {
				continue
			}
			a := f.action
			if !f.flag {
				a = tr("該当なし", "No matches")
			}
			text := f.location + "   " + f.score + "   " + a
			row := tuiField(m.logTitle, f.id, "log", text, text, []string{text}, f.id+"   "+text, tr("Enter  同じ ID のルールへ移動", "Enter  Jump to matching rule"))
			out = append(out, row)
		}
		if len(out) == 0 {
			message := tr("表示できる結果がありません。", "No results to display.")
			if m.logTitle == "" {
				message = tr("--report FILE で検査結果を開きます。自動保存はありません。", "Open a report with --report FILE. Logs are not saved automatically.")
			}
			out = append(out, tuiField(tr("ログ", "Log"), tr("結果なし", "No results"), "", "", "", nil, message, "dcl tui --report result.json"))
		}
		return out
	}
	for _, i := range m.ruleIDs() {
		r := m.draft.Preset.Checks[i]
		base := r
		if m.base.Preset.Name == m.draft.Preset.Name {
			base = m.base.Preset.Checks[i]
		}
		a := tuiField(r.Label, r.ID, "action", action(r), action(base), actionNames, r.Prompt, tr("observe  記録    warn  警告    block  要修正", "observe  record    warn  alert    block  revise"))
		a.rule = i
		ticks := []float64{.5, .6, .7, .75, .8, .85, .9, .95, 1}
		if !slices.Contains(ticks, base.Threshold) {
			ticks = append(ticks, base.Threshold)
			slices.Sort(ticks)
		}
		if !slices.Contains(ticks, r.Threshold) {
			ticks = append(ticks, r.Threshold)
			slices.Sort(ticks)
		}
		values := make([]string, len(ticks))
		for i, x := range ticks {
			values[i] = tuiPct(x)
		}
		th := tuiField(r.Label, tr("しきい値", "Threshold"), "threshold", tuiPct(r.Threshold), tuiPct(base.Threshold), values, tr("この値以上の結果を指摘します。", "Flag scores at or above this value."), r.ID+"   "+r.Hint)
		th.rule = i
		th.options = make([]string, len(ticks))
		for j, x := range ticks {
			th.options[j] = strconv.FormatFloat(x, 'g', -1, 64)
		}
		out = append(out, a, th)
	}
	if len(out) == 0 {
		out = append(out, tuiField(tr("ルール", "Rules"), tr("該当なし", "No matches"), "", "", "", nil, tr("条件に合うルールはありません。", "No matching rules."), tr("Esc で絞り込みを解除します。", "Esc clears the filter.")))
	}
	return out
}

func (m *tuiEditor) clamp() { m.pos[m.tab] = min(max(0, m.pos[m.tab]), len(m.controls())-1) }
func (m *tuiEditor) change(c tuiControl, idx int) {
	if idx < 0 || idx >= len(c.options) {
		return
	}
	v := c.options[idx]
	p := tuiCopy(m.draft)
	switch c.kind {
	case "provider":
		model := defaultModel(v)
		if v == m.base.Provider {
			model = m.base.Model
		}
		m.chooseProvider(v, model)
		return
	case "model":
		m.chooseProvider(p.Provider, v)
		return
	case "preset":
		m.choosePreset(v)
		return
	case "format":
		p.Format = v
		if m.base.Format == "" && v == "auto" {
			p.Format = ""
		}
	case "requests":
		p.MaxRequests, _ = strconv.Atoi(v)
	case "questions":
		p.MaxQuestions, _ = strconv.Atoi(v)
	case "action":
		if m.base.Preset.Name == p.Preset.Name && action(m.base.Preset.Checks[c.rule]) == v {
			v = m.base.Preset.Checks[c.rule].Action
		}
		p.Preset.Checks[c.rule].Action = v
	case "threshold":
		p.Preset.Checks[c.rule].Threshold, _ = strconv.ParseFloat(v, 64)
	default:
		return
	}
	m.stage(p)
}

func (m *tuiEditor) snapshot() paintView {
	v := paintView{Width: m.width, Height: m.height, Tab: m.tab, Index: m.pos[m.tab], Light: m.light, NoColor: m.plain, Active: m.draft.Preset.Name, Provider: tuiLabel(m.draft.Provider), Editing: true, Status: m.status, Changes: len(m.changes())}
	for _, r := range m.controls() {
		v.Rows = append(v.Rows, r.paintRow)
	}
	move := paintKey{"↑↓", tr("移動", "Move")}
	edit := paintKey{"←→", tr("変更", "Edit")}
	save := paintKey{"s", tr("保存", "Save")}
	undo := paintKey{"u", tr("取消", "Undo")}
	help := paintKey{"?", tr("ヘルプ", "Help")}
	back := paintKey{"esc", tr("戻る", "Back")}
	v.Keys = []paintKey{move, edit, {"enter", tr("開く", "Open")}, save, undo, help}
	if m.tab == tabSettings {
		v.Keys = []paintKey{move, {"enter", tr("選択", "Select")}, {"a", tr("API キー", "API keys")}, save, {"q", tr("終了", "Quit")}, help}
		if m.width < 72 {
			v.Keys = v.Keys[1:5]
		}
		if m.width < 48 {
			v.Keys = v.Keys[:3]
		}
		if v.Status == "" && m.height >= 16 {
			v.Status = tr("←→ 変更   u 取り消し   Tab 画面切替", "←→ Change   u Undo   Tab Switch view")
		}
	}
	if m.tab == tabRules {
		v.Keys = []paintKey{move, edit, {"/", tr("絞り込み", "Filter")}, {"p", tr("プリセット", "Preset")}, save, help}
		if m.filter != "" && v.Status == "" {
			v.Status = "/ " + m.filter
		}
		if m.typing {
			v.Status = "/ " + m.filter + "_"
			v.Keys = []paintKey{{"enter", tr("確定", "Confirm")}, back}
		}
	}
	if m.tab == tabLog {
		label := tr("要修正のみ", "Flagged")
		if m.blocked {
			label = tr("全件", "All")
		}
		v.Keys = []paintKey{move, {"f", label}, {"enter", tr("ルールへ", "Rule")}, help}
	}
	if m.modal != "" {
		a := m.overlay()
		v.Overlay = &a
		v.Keys = []paintKey{move, {"enter", tr("確定", "Confirm")}, back}
		switch m.modal {
		case "review":
			v.Keys = []paintKey{{"enter", tr("保存", "Save")}, {"↑↓", tr("変更点", "Changes")}, {"ctrl+u", tr("消去", "Clear")}, back}
		case "help":
			v.Keys = []paintKey{move, back}
		case "quit":
			v.Keys = []paintKey{move, {"enter", tr("選択", "Select")}, save, back}
		case "delete":
			v.Keys = []paintKey{move, {"enter", tr("選択", "Select")}, back}
		case "providers":
			v.Keys = []paintKey{move, {"enter", tr("登録", "Save")}, {"c", tr("状態を確認", "Status")}, {"d", tr("削除", "Delete")}, back}
			if m.width < 64 {
				v.Keys = []paintKey{{"enter", tr("登録", "Save")}, {"c", tr("確認", "Check")}, {"d", tr("削除", "Delete")}, back}
			}
		case "secret":
			v.Keys = []paintKey{{"enter", tr("キーを保存", "Save key")}, {"ctrl+u", tr("消去", "Clear")}, back}
		case "keyResult":
			v.Keys = []paintKey{{"enter", tr("設定へ", "Settings")}, {"a", tr("キー管理", "API keys")}, {"q", tr("終了", "Quit")}}
			if m.offerProvider() {
				v.Keys = append([]paintKey{{"p", tr("判定先にする", "Select provider")}}, v.Keys...)
			}
			if m.keys.failed {
				v.Keys = append([]paintKey{{"r", tr("再入力", "Retry")}, {"c", tr("確認", "Status")}}, v.Keys...)
			}
		case "busy":
			v.Keys = nil

		}
	}
	return v
}

func editorHelp() []string {
	return []string{
		tr("↑↓  j/k       行を移動", "↑↓  j/k       Move"),
		tr("←→  h/l       値を変更", "←→  h/l       Change value"),
		tr("Tab  1 2 3    画面を切り替え", "Tab  1 2 3    Switch tab"),
		tr("enter         候補一覧から選択", "enter         Choose from list"),
		tr("/             ルールを絞り込み", "/             Filter rules"),
		tr("f             ログの要修正を絞り込み", "f             Toggle flagged results"),
		tr("a             API キーを管理", "a             Manage API keys"),
		tr("p             プリセットを変更", "p             Change preset"),
		tr("u             直前の変更を取り消し", "u             Undo last change"),
		tr("s             保存内容の確認", "s             Review changes"),
		tr("esc           戻る・絞り込み解除", "esc           Back or clear filter"),
		tr("q             終了", "q             Quit"),
		tr("dcl model add --help   モデルの追加", "dcl model add --help   Add a model"),
		tr("dcl tui --report FILE  結果の表示", "dcl tui --report FILE  View results"),
	}

}
func (m *tuiEditor) overlay() paintOverlay {
	a := paintOverlay{Index: m.index}
	switch m.modal {
	case "busy", "auth", "providers", "secret", "delete", "keyResult":
		return m.credentialOverlay()
	case "help":
		a.Title = tr("キー操作", "Shortcuts")
		a.Lines = editorHelp()
	case "preset":
		a.Title = tr("プリセット", "Preset")
		a.Lines = m.presets
	case "choice":
		r := m.controls()[m.pos[m.tab]]
		a.Title = r.Label
		a.Lines = r.Values
		if r.kind == "provider" {
			a.Lines = []string{tr("ローカル    この端末で実行", "Local      Run on this device"), "Jev        jev-latest", "OpenAI     gpt-6-luna", "Google     gemini-decision-1", "Ollama     localhost"}
			a.Note = tr("判定先の選択だけでは原稿を送信しません。", "Selecting a provider sends no text.")
		}
	case "quit":
		a.Title = tr("未保存の変更があります", "Unsaved changes")
		a.Lines = []string{tr("編集を続ける", "Continue editing"), tr("保存して終了", "Save and quit"), tr("破棄して終了", "Discard and quit")}
		a.Note = tr("保存済みの API キーは変わりません。", "Saved API keys stay unchanged.")
	case "review":
		changes := m.changes()
		a.Title = tr("設定を保存", "Save policy") + "  ·  " + tuiLabel(m.draft.Provider) + " / " + m.draft.Model
		field := m.filename + "▏"
		if m.filename == "" {
			field = m.suggested + tr("  (入力で変更)", "  (type to rename)")
		}
		a.Lines = []string{field, tr("保存先  ", "Folder  ") + m.folder}
		if isCloud(m.draft) {
			a.Lines = append(a.Lines, tr("API キー  ", "API key  ")+m.keyState(m.draft.Provider))
		}
		if len(changes) > 0 {
			a.Lines = append(a.Lines, fmt.Sprintf(tr("変更点  %d 件", "Changes  %d"), len(changes)))
			a.Lines = append(a.Lines, changes...)
		}
		a.Note = tr("Enter で設定ファイルだけを保存。原稿の送信はありません。", "Enter saves the policy locally. No draft will be sent.")

	}
	return a
}

func (m *tuiEditor) review() {
	p := m.draft
	if p.Provider == "local" && p.Model == "builtin" && builtinValidate(p, p.EvidenceHash != "") != nil {
		m.status = tr("builtin 非対応。別のモデルか標準プリセットを選択してください。", "Select another model or a built-in preset for these rules.")
		return
	}
	if p.EvidenceHash == "" && slices.ContainsFunc(p.Preset.Checks, func(r Rule) bool { return r.Context == "evidence" }) {
		m.status = tr("このルールには dcl policy --evidence で根拠の指定が必要です。", "This rule requires dcl policy --evidence.")
		return
	}
	if p.Provider == "local" && (p.Model != "builtin" && p.ModelDigest == "" || bindLocal(&p) != nil) {
		m.status = tr("モデルの登録と固定値を dcl model inspect で確認してください。", "Check the model and digest with dcl model inspect.")
		return
	}
	if p.validate() != nil {
		m.status = tr("設定が無効です。モデルとルールを確認してください。", "Invalid settings. Check the model and rules.")
		return
	}
	m.index = 0
	m.modal = "review"
	m.filename = ""
	m.suggested = nextPolicyName(m.dir)
	m.folder, _ = filepath.Abs(m.dir)
}
func (m *tuiEditor) openPreset() {
	m.modal = "preset"
	m.index = max(0, slices.Index(m.presets, m.draft.Preset.Name))
}

func tuiMove(key string, j, n int) int {
	switch key {
	case "up", "k":
		return (j + n - 1) % n
	case "down", "j":
		return (j + 1) % n
	case "pgdown":
		return min(n-1, j+6)
	case "pgup":
		return max(0, j-6)
	case "home":
		return 0
	case "end":
		return n - 1
	}
	return j
}
func (m *tuiEditor) key(k, txt string) tea.Cmd {
	if m.saved != "" || m.modal == "busy" {
		return nil
	}
	m.status = ""
	if m.modal == "secret" {
		if (m.width < 40 || m.height < 10) && k != "esc" && k != "ctrl+c" {
			return nil
		}
		return m.secretKey(k, txt)
	}
	if k == "ctrl+c" {
		if m.modal == "quit" || len(m.changes()) == 0 {
			return tea.Quit
		}
		m.typing = false
		m.index = 0
		m.modal = "quit"
		return nil
	}
	if m.width < 40 || m.height < 10 {
		if k == "q" {
			if len(m.changes()) == 0 || m.modal == "quit" {
				return tea.Quit
			}
			m.index = 0
			m.modal = "quit"
			m.typing = false
			return nil
		}
		if k == "esc" {
			m.modal = ""
			m.typing = false
		}
		return nil
	}
	if m.modal != "" {
		return m.modalKey(k, txt)
	}
	if m.typing {
		switch k {
		case "enter":
			m.typing = false
		case "esc":
			m.filter = ""
			m.typing = false
		default:
			m.filter = tuiInput(m.filter, k, txt, 64)
		}
		m.pos[tabRules] = 0
		return nil
	}
	switch k {
	case "q":
		if len(m.changes()) == 0 {
			return tea.Quit
		}
		m.index = 0
		m.modal = "quit"
	case "a":
		m.openKeys()
	case "1", "2", "3":
		m.tab = int(k[0] - '1')
	case "tab":
		m.tab = (m.tab + 1) % 3
	case "shift+tab":
		m.tab = (m.tab + 2) % 3
	case "esc":
		if m.tab == tabRules {
			m.filter = ""
			m.pos[tabRules] = 0
		}
		if m.tab == tabLog {
			m.blocked = false
			m.pos[tabLog] = 0
		}
	case "s":
		m.review()
	case "p":
		m.openPreset()
	case "u":
		m.undoLast()
	case "?", "f1":
		m.modal = "help"
		m.index = 0
	case "/":
		if m.tab == tabRules {
			m.typing = true
		}
	case "f":
		if m.tab == tabLog {
			m.blocked = !m.blocked
			m.pos[tabLog] = 0
		}
	default:
		rows := m.controls()
		i := min(len(rows)-1, m.pos[m.tab])
		r := rows[i]
		n := len(r.options)
		switch k {
		case "right", "left", "l", "h", "enter":
			switch r.kind {
			case "save":
				if k == "enter" {
					m.review()
				}
			case "expand":
				m.expanded = k == "right" || k == "l" || k == "enter" && !m.expanded
			case "log":
				m.filter = ""
				m.status = tr("現在のプリセットに同じ ID がありません。", "No matching rule in the current preset.")
				for j, check := range m.draft.Preset.Checks {
					if r.Label == check.ID {
						m.tab = tabRules
						m.pos[tabRules] = 2 * j
						m.status = ""
						break
					}
				}
			case "keys":
				if k == "enter" && !isCloud(m.draft) {
					m.openKeys()
					return nil
				}
				if k == "enter" && isCloud(m.draft) {
					m.keys.target = m.draft.Provider
					m.modal = "auth"
					m.index = 0
				}
			default:
				if k == "enter" && r.kind == "model" && n == 1 {
					m.status = tr("この判定先で選べるモデルは1つです。", "Only one model available for this provider.")
				} else if k == "enter" && n > 0 {
					m.modal = "choice"
					m.index = r.Value
				} else if n > 1 {
					delta := 1
					if k == "left" || k == "h" {
						delta = -1
					}
					m.change(r, (r.Value+n+delta)%n)
				}
			}
		default:
			m.pos[m.tab] = tuiMove(k, i, len(rows))
		}
	}
	m.clamp()
	return nil
}

func (m *tuiEditor) modalKey(k, txt string) tea.Cmd {
	if k == "q" && (m.modal == "providers" || m.modal == "keyResult") {
		m.modal = ""
		return m.key("q", "")
	}
	if k == "esc" {
		if m.modal == "delete" && !m.keysFromPicker {
			m.modal = ""
			return nil
		}
		if m.modal == "delete" || m.modal == "keyResult" {
			m.openKeys()
			m.index = max(0, slices.Index(keyProviders, m.keys.target))
		} else {
			m.modal = ""
		}
		return nil
	}
	if m.modal == "review" {
		switch k {
		case "down", "up", "pgup", "pgdown", "home", "end":
			m.index = tuiMove(k, m.index, len(m.overlay().Lines))
			return nil
		case "enter":
		default:
			m.index = 0
			m.filename = tuiInput(m.filename, k, txt, 80)
			return nil
		}
		name := m.filename
		if name == "" {
			name = m.suggested
		}
		if !strings.HasSuffix(name, ".json") {
			name += ".json"
		}
		if err := tuiSave(m.dir, name, m.draft); err != nil {
			m.index = 0
			m.status = err.Error()
			if !english {
				switch {
				case strings.HasPrefix(err.Error(), "file exists"):
					m.status = "同名ファイルがあります。別の名前を入力してください。"
				case !tuiFilename.MatchString(name):
					m.status = "英数字から始め、英数字・ドット・ハイフン・下線を使ってください。"
				default:
					m.status = "保存できません。フォルダの書き込み権限を確認してください。"
				}
			}
			m.suggested = nextPolicyName(m.dir)
			return nil
		}
		m.saved = name
		return tea.Quit
	}
	a := m.overlay()
	if len(a.Lines) > 0 {
		m.index = tuiMove(k, min(m.index, len(a.Lines)-1), len(a.Lines))
	}
	switch m.modal {
	case "quit":
		if k == "enter" && m.index == 0 {
			m.modal = ""
			return nil
		}
		if k == "enter" && m.index == 2 {
			return tea.Quit
		}
		if k == "s" || k == "enter" && m.index == 1 {
			m.review()
		}
	case "preset":
		if k == "enter" {
			m.modal = ""
			m.choosePreset(m.presets[m.index])
		}
	case "choice":
		if k == "enter" {
			m.modal = ""
			m.change(m.controls()[m.pos[m.tab]], m.index)
		}
	case "providers":
		m.keys.target = keyProviders[m.index]
		switch k {
		case "enter":
			m.enterKey(m.keys.target)
		case "c":
			return m.authOp("status")
		case "d":
			m.keysFromPicker = true
			m.index = 0
			m.modal = "delete"
		}
	case "keyResult":
		if k == "c" {
			return m.authOp("status")
		}
		if k == "r" && m.keys.failed {
			m.enterKey(m.keys.target)
		}
		if k == "p" && m.offerProvider() {
			m.modal = ""
			m.tab = tabSettings
			m.pos[tabSettings] = 0
			m.chooseProvider(m.keys.target, defaultModel(m.keys.target))
			m.status = tr("判定先を選びました。s で設定を保存します。", "Provider selected. Press s to save your policy.")
		}
		if k == "enter" {
			m.tab = tabSettings
			m.pos[tabSettings] = 0
			m.modal = ""
		}
		if k == "a" {
			m.openKeys()
		}
	case "auth":
		if k == "enter" {
			if m.index == 2 {
				m.keysFromPicker = false
				m.index = 0
				m.modal = "delete"
				return nil
			}
			if m.index == 1 {
				m.enterKey(m.keys.target)
				return nil
			}
			return m.authOp("status")
		}
	case "delete":
		if k == "enter" && m.index == 0 {
			return m.modalKey("esc", "")
		}
		if k == "enter" && m.index == 1 {
			return m.authOp("logout")
		}
	case "help":
		if k == "?" {
			m.modal = ""
		}
	}
	m.clamp()
	return nil
}

// Suggest a free name without ever replacing an existing policy. tuiSave
// still publishes exclusively if another process wins the race.
func nextPolicyName(dir string) string {
	name := "dcl-policy.json"
	for n := 2; n <= 1000; n++ {
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			return name
		}
		name = fmt.Sprintf("dcl-policy-%d.json", n)
	}
	return name
}
