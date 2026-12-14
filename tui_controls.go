package main

import (
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"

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
	state := m.keyStates[d.Provider]
	if state == "" {
		state = tr("未確認", "Unchecked")
	}
	switch d.Provider {
	case "local":
		pm = m.models
		hint = tr("端末内で検査します。クラウド送信はありません。", "Runs on this device. No cloud requests.")
		if d.Model == "builtin" {
			hint = tr("端末内で定型ルールを検査します。スコアは規則の強さです。", "On-device rules. Scores measure match strength.")
		}
		detail = tr("モデルの追加  dcl model install laya", "Add a model with dcl model install laya")
		state = tr("不要", "None")
	case "ollama":
		pm = tuiOllamaModels
		hint = tr("互換モード。端末上の Ollama に原稿と質問を送ります。", "Compatibility mode. Sends text and questions to local Ollama.")
		state = tr("不要", "None")
	case "jev":
		pm = []string{"jev-latest", "jev-1.14.0"}
	}
	provider := tuiField(tr("判定", "Decision"), tr("判定先", "Provider"), "provider", d.Provider, b.Provider, ids, hint, detail)
	provider.Values = slices.Clone(ids)
	for i, id := range ids {
		provider.Values[i] = tuiLabel(id)
	}
	provider.Previous = tuiLabel(b.Provider)
	model := tuiField(tr("判定", "Decision"), tr("モデル", "Model"), "model", d.Model, b.Model, pm, hint, detail)
	if d.ModelDigest != "" {
		model.Detail = tr("固定  sha256:", "Pin  sha256:") + d.ModelDigest[:12] + "..."
	}
	keys := tuiField(tr("判定", "Decision"), tr("API キー", "API key"), "keys", state, state, []string{state}, tr("Enter で状態確認・登録・削除。登録・削除は即時反映です。", "Enter for status, save or delete. Changes are immediate."), tr("キーをポリシーに保存しません。", "Keys are excluded from the policy."))
	if !isCloud(d) {
		keys.Hint = tr("この判定先に API キーは不要です。", "No key is required for this provider.")
		keys.Detail = tr("クラウドのキーを設定するには判定先を変更します。", "Choose a cloud provider to set up a key.")
	}
	fmtVal := func(v string) string {
		if v == "" {
			return "auto"
		}
		return v
	}
	return []tuiControl{
		provider, model, keys,
		tuiField(tr("入力", "Input"), tr("プリセット", "Preset"), "preset", d.Preset.Name, b.Preset.Name, m.presets, tr("Enter または p でプリセットを選択します。", "Enter or p to choose a preset."), tr("1 キーで各ルールを編集できます。", "Press 1 to edit rules.")),
		tuiField(tr("入力", "Input"), tr("入力形式", "Format"), "format", fmtVal(d.Format), fmtVal(b.Format), []string{"auto", "markdown", "plain"}, tr("auto と markdown は引用やコードを除外。plain は本文として扱います。", "Auto and Markdown skip quotes and code. Plain includes both."), ""),
		tuiField(tr("実行上限", "Limits"), tr("リクエスト数", "Requests"), "requests", strconv.Itoa(d.MaxRequests), strconv.Itoa(b.MaxRequests), tuiNumValues(d.MaxRequests, 1, 2, 4, 8, 16, 32, 64, 128, 256, 512, 1024, 2048, requestLimit), tr("1 回の検査のリクエスト上限。超過時は送信前に停止します。", "Maximum requests per check. Stops before sending if exceeded."), ""),
		tuiField(tr("実行上限", "Limits"), tr("質問数", "Questions"), "questions", strconv.Itoa(d.MaxQuestions), strconv.Itoa(b.MaxQuestions), tuiNumValues(d.MaxQuestions, 48, 96, 192, 384, 768, 1024, 2048, 4096, 8192, 16384, 32768, questionLimit), tr("1 回の検査の質問数の上限。40 文を 3 項目で検査すると 120 問です。", "Maximum questions per check. 40 sentences × 3 rules = 120."), ""),
	}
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
	v := paintView{Width: m.width, Height: m.height, Tab: m.tab, Index: m.pos[m.tab], Light: m.light, NoColor: m.plain, Active: m.base.Preset.Name, Provider: tuiLabel(m.base.Provider), Status: m.status, Changes: len(m.changes())}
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
			if m.cloudsChanged() {
				v.Keys = []paintKey{move, {"y", tr("保存へ", "Save as")}, back}
			} else {
				v.Keys = []paintKey{move, {"enter", tr("保存へ", "Save as")}, back}
			}
		case "help":
			v.Keys = []paintKey{move, back}
		case "quit":
			v.Keys = []paintKey{{"y", tr("破棄して終了", "Discard and quit")}, save, back}
		case "delete":
			v.Keys = []paintKey{{"y", tr("削除", "Delete")}, back}
		case "input":
			v.Keys = []paintKey{{"enter", tr("保存", "Save")}, {"ctrl+u", tr("消去", "Clear")}, back}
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
	case "busy":
		a.Title = tr("認証手続き中", "Credentials")
		a.Index = -1
		a.Lines = []string{tr("端末の指示に従ってください。", "Follow the terminal instructions.")}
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
	case "quit":
		a.Title = tr("未保存の変更があります", "Unsaved changes")
		a.Lines = []string{tr("変更を破棄して終了しますか？", "Discard changes and quit?")}
		a.Index = -1
	case "delete":
		a.Title = tr("保存済みキーの削除", "Delete saved key")
		a.Lines = []string{tuiLabel(m.draft.Provider) + tr(" のキーを今すぐ削除しますか？", ": delete key now?")}
		a.Index = -1
	case "auth":
		a.Title = tuiLabel(m.draft.Provider) + tr(" の API キー", " API key")
		a.Lines = []string{tr("状態を確認", "Check status"), tr("登録・更新", "Save or update"), tr("保存済みキーを削除", "Delete saved key")}
		a.Note = tr("登録・削除は即時反映されます。", "Changes take effect immediately.")
	case "review":
		a.Lines = m.changes()
		a.Title = fmt.Sprintf(tr("変更の確認 (%d 件)", "Review changes (%d)"), len(a.Lines))
		if len(a.Lines) == 0 {
			a.Lines = []string{tr("現在の設定を新しいファイルに保存します。", "Save current settings to a new file.")}
		}
		a.Note = tr("本文は送信しません。", "No text will be sent.")
		if m.cloudsChanged() {
			a.Note = tr("クラウドへの変更は y で確認。本文は送信しません。", "Press y to confirm cloud settings. No text will be sent.")
		}
	case "input":
		a.Title = tr("新規ファイルに保存", "Save as")
		a.Lines = []string{m.filename + "_"}
		a.Note = tr("空欄は dcl-policy.json。既存のファイルは上書きしません。", "Default dcl-policy.json. Existing files are preserved.")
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
	if k == "ctrl+c" {
		if m.modal == "quit" || len(m.changes()) == 0 {
			return tea.Quit
		}
		m.typing = false
		m.modal = "quit"
		return nil
	}
	if m.width < 40 || m.height < 10 {
		if k == "q" {
			if len(m.changes()) == 0 || m.modal == "quit" {
				return tea.Quit
			}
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
		m.modal = "quit"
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
				if k == "enter" && isCloud(m.draft) {
					m.modal = "auth"
					m.index = 0
				}
			default:
				if k == "enter" && n > 0 {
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
	if k == "esc" {
		m.modal = ""
		return nil
	}
	if m.modal == "input" {
		if k != "enter" {
			m.filename = tuiInput(m.filename, k, txt, 80)
			return nil
		}
		name := m.filename
		if name == "" {
			name = "dcl-policy.json"
		}
		if err := tuiSave(m.dir, name, m.draft); err != nil {
			m.status = err.Error()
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
	case "review":
		if k == "y" && m.cloudsChanged() || k == "enter" && !m.cloudsChanged() {
			m.modal = "input"
			m.index = 0
			m.filename = ""
		} else if k == "enter" {
			m.status = tr("クラウドへの変更は y で確認してください。", "Press y to confirm cloud settings.")
		}
	case "quit":
		if k == "y" {
			return tea.Quit
		}
		if k == "s" {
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
	case "auth":
		if k == "enter" {
			if m.index == 2 {
				m.modal = "delete"
				return nil
			}
			return m.authOp([]string{"status", "login"}[m.index])
		}
	case "delete":
		if k == "y" {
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

// Release raw input before the no-echo prompt. Never put credentials, command
// output, or platform errors in the editor model or its JSON output.
type tuiAuthOp struct{ provider, action, state string }
type tuiAuthResult struct {
	provider, state, status string
	cancelled               bool
}

func (*tuiAuthOp) SetStdin(io.Reader)  {}
func (*tuiAuthOp) SetStdout(io.Writer) {}
func (*tuiAuthOp) SetStderr(io.Writer) {}
func (a *tuiAuthOp) Run() error {
	c := nativeCredentials()
	if a.action == "status" {
		status := c.status(a.provider)
		a.state = map[string]string{"missing": tr("未登録", "Missing"), "stored": tr("登録済み", "Saved"), "environment": tr("環境変数", "Environment"), "invalid_environment": tr("環境変数が無効", "Invalid environment key"), "invalid_stored_value": tr("保存値が無効", "Invalid saved key"), "unavailable": tr("保管庫を確認できません", "Vault unavailable")}[status["state"].(string)]
		return nil
	}
	_, e := c.command([]string{a.action, a.provider})
	if e != nil {
		return e
	}
	a.state = tr("登録済み", "Saved")
	if a.action == "logout" {
		a.state = tr("未登録", "Missing")
	}
	if _, set := c.lookupEnv(authVar(a.provider)); set {
		a.state = tr("環境変数が優先", "Environment overrides stored key")
	}
	return nil
}
func (m *tuiEditor) authOp(action string) tea.Cmd {
	op := &tuiAuthOp{provider: m.draft.Provider, action: action}
	m.modal = "busy"
	return tea.Exec(op, func(e error) tea.Msg {
		if e != nil {
			return tuiAuthResult{op.provider, tr("未確認", "Unchecked"), tr("認証操作に失敗しました。AUTH.md を確認してください。", "Credential operation failed. See AUTH.md."), errors.Is(e, errAuthCancelled)}
		}
		return tuiAuthResult{op.provider, op.state, tuiLabel(op.provider) + "   " + op.state, false}
	})
}
