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
	detail := "送信先  " + decisionEndpoint(d.Provider)
	hint := "原稿と質問を送信するには --allow-cloud が必要です。"
	state := m.keyStates[d.Provider]
	if state == "" {
		state = "未確認"
	}
	switch d.Provider {
	case "local":
		pm = m.models
		hint = "端末内で検査します。クラウド送信はありません。"
		if d.Model == "builtin" {
			hint = "端末内で定型ルールを検査します。スコアは規則の強さです。"
		}
		detail = "モデルの追加  dcl model install laya"
		state = "不要"
	case "ollama":
		pm = tuiOllamaModels
		hint = "互換モード。端末上の Ollama に原稿と質問を送ります。"
		state = "不要"
	case "jev":
		pm = []string{"jev-latest", "jev-1.14.0"}
	}
	provider := tuiField("判定", "判定先", "provider", d.Provider, b.Provider, ids, hint, detail)
	provider.Values = slices.Clone(ids)
	for i, id := range ids {
		provider.Values[i] = tuiLabel(id)
	}
	provider.Previous = tuiLabel(b.Provider)
	model := tuiField("判定", "モデル", "model", d.Model, b.Model, pm, hint, detail)
	if d.ModelDigest != "" {
		model.Detail = "固定  sha256:" + d.ModelDigest[:12] + "..."
	}
	keys := tuiField("判定", "API キー", "keys", state, state, []string{state}, "Enter で状態確認・登録・削除。登録・削除は即時反映です。", "キーをポリシーに保存しません。")
	if !isCloud(d) {
		keys.Hint = "この判定先に API キーは不要です。"
		keys.Detail = "クラウドのキーを設定するには判定先を変更します。"
	}
	fmtVal := func(v string) string {
		if v == "" {
			return "auto"
		}
		return v
	}
	return []tuiControl{
		provider, model, keys,
		tuiField("入力", "プリセット", "preset", d.Preset.Name, b.Preset.Name, m.presets, "Enter または p でプリセットを選択します。", "1 キーで各ルールを編集できます。"),
		tuiField("入力", "入力形式", "format", fmtVal(d.Format), fmtVal(b.Format), []string{"auto", "markdown", "plain"}, "auto と markdown は引用やコードを除外。plain は本文として扱います。", ""),
		tuiField("実行上限", "リクエスト数", "requests", strconv.Itoa(d.MaxRequests), strconv.Itoa(b.MaxRequests), tuiNumValues(d.MaxRequests, 1, 2, 4, 8, 16, 32, 64, 128, 256, 512, 1024, 2048, requestLimit), "1 回の検査のリクエスト上限。超過時は送信前に停止します。", ""),
		tuiField("実行上限", "質問数", "questions", strconv.Itoa(d.MaxQuestions), strconv.Itoa(b.MaxQuestions), tuiNumValues(d.MaxQuestions, 48, 96, 192, 384, 768, 1024, 2048, 4096, 8192, 16384, 32768, questionLimit), "1 回の検査の質問数の上限。40 文を 3 項目で検査すると 120 問です。", ""),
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
				a = "該当なし"
			}
			text := f.location + "   " + f.score + "   " + a
			row := tuiField(m.logTitle, f.id, "log", text, text, []string{text}, f.id+"   "+text, "Enter  同じ ID のルールへ移動")
			out = append(out, row)
		}
		if len(out) == 0 {
			message := "表示できる結果がありません。"
			if m.logTitle == "" {
				message = "--report FILE で検査結果を開きます。自動保存はありません。"
			}
			out = append(out, tuiField("ログ", "結果なし", "", "", "", nil, message, "dcl tui --report result.json"))
		}
		return out
	}
	for _, i := range m.ruleIDs() {
		r := m.draft.Preset.Checks[i]
		base := r
		if m.base.Preset.Name == m.draft.Preset.Name {
			base = m.base.Preset.Checks[i]
		}
		a := tuiField(r.Label, r.ID, "action", action(r), action(base), actionNames, r.Prompt, "observe  記録    warn  警告    block  要修正")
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
		th := tuiField(r.Label, "しきい値", "threshold", tuiPct(r.Threshold), tuiPct(base.Threshold), values, "この値以上の結果を指摘します。", r.ID+"   "+r.Hint)
		th.rule = i
		th.options = make([]string, len(ticks))
		for j, x := range ticks {
			th.options[j] = strconv.FormatFloat(x, 'g', -1, 64)
		}
		out = append(out, a, th)
	}
	if len(out) == 0 {
		out = append(out, tuiField("ルール", "該当なし", "", "", "", nil, "条件に合うルールはありません。", "Esc で絞り込みを解除します。"))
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
	move := paintKey{"↑↓", "移動"}
	edit := paintKey{"←→", "変更"}
	save := paintKey{"s", "保存"}
	undo := paintKey{"u", "取消"}
	help := paintKey{"?", "ヘルプ"}
	back := paintKey{"esc", "戻る"}
	v.Keys = []paintKey{move, edit, {"enter", "開く"}, save, undo, help}
	if m.tab == tabRules {
		v.Keys = []paintKey{move, edit, {"/", "絞り込み"}, {"p", "プリセット"}, save, help}
		if m.filter != "" && v.Status == "" {
			v.Status = "/ " + m.filter
		}
		if m.typing {
			v.Status = "/ " + m.filter + "_"
			v.Keys = []paintKey{{"enter", "確定"}, back}
		}
	}
	if m.tab == tabLog {
		label := "要修正のみ"
		if m.blocked {
			label = "全件"
		}
		v.Keys = []paintKey{move, {"f", label}, {"enter", "ルールへ"}, help}
	}
	if m.modal != "" {
		a := m.overlay()
		v.Overlay = &a
		v.Keys = []paintKey{move, {"enter", "確定"}, back}
		switch m.modal {
		case "review":
			if m.cloudsChanged() {
				v.Keys = []paintKey{move, {"y", "保存へ"}, back}
			} else {
				v.Keys = []paintKey{move, {"enter", "保存へ"}, back}
			}
		case "help":
			v.Keys = []paintKey{move, back}
		case "quit":
			v.Keys = []paintKey{{"y", "破棄して終了"}, save, back}
		case "delete":
			v.Keys = []paintKey{{"y", "削除"}, back}
		case "input":
			v.Keys = []paintKey{{"enter", "保存"}, {"ctrl+u", "消去"}, back}
		}
	}
	return v
}

var editorHelp = []string{
	"↑↓  j/k       行を移動",
	"←→  h/l       値を変更",
	"Tab  1 2 3    画面を切り替え",
	"enter         候補一覧から選択",
	"/             ルールを絞り込み",
	"f             ログの要修正を絞り込み",
	"p             プリセットを変更",
	"u             直前の変更を取り消し",
	"s             保存内容の確認",
	"esc           戻る・絞り込み解除",
	"q             終了",
	"dcl model add --help   モデルの追加",
	"dcl tui --report FILE  結果の表示",
}

func (m *tuiEditor) overlay() paintOverlay {
	a := paintOverlay{Index: m.index}
	switch m.modal {
	case "busy":
		a.Title = "認証手続き中"
		a.Index = -1
		a.Lines = []string{"端末の指示に従ってください。"}
	case "help":
		a.Title = "キー操作"
		a.Lines = editorHelp
	case "preset":
		a.Title = "プリセット"
		a.Lines = m.presets
	case "choice":
		r := m.controls()[m.pos[m.tab]]
		a.Title = r.Label
		a.Lines = r.Values
	case "quit":
		a.Title = "未保存の変更があります"
		a.Lines = []string{"変更を破棄して終了しますか？"}
		a.Index = -1
	case "delete":
		a.Title = "保存済みキーの削除"
		a.Lines = []string{tuiLabel(m.draft.Provider) + " のキーを今すぐ削除しますか？"}
		a.Index = -1
	case "auth":
		a.Title = tuiLabel(m.draft.Provider) + " の API キー"
		a.Lines = []string{"状態を確認", "登録・更新", "保存済みキーを削除"}
		a.Note = "登録・削除は即時反映されます。"
	case "review":
		a.Lines = m.changes()
		a.Title = fmt.Sprintf("変更の確認 (%d 件)", len(a.Lines))
		if len(a.Lines) == 0 {
			a.Lines = []string{"現在の設定を新しいファイルに保存します。"}
		}
		a.Note = "本文は送信しません。"
		if m.cloudsChanged() {
			a.Note = "クラウドへの変更は y で確認。本文は送信しません。"
		}
	case "input":
		a.Title = "新規ファイルに保存"
		a.Lines = []string{m.filename + "_"}
		a.Note = "空欄は dcl-policy.json。既存のファイルは上書きしません。"
	}
	return a
}

func (m *tuiEditor) review() {
	p := m.draft
	if p.Provider == "local" && p.Model == "builtin" && builtinValidate(p, p.EvidenceHash != "") != nil {
		m.status = "builtin 非対応。別のモデルか標準プリセットを選択してください。"
		return
	}
	if p.EvidenceHash == "" && slices.ContainsFunc(p.Preset.Checks, func(r Rule) bool { return r.Context == "evidence" }) {
		m.status = "このルールには dcl policy --evidence で根拠の指定が必要です。"
		return
	}
	if p.Provider == "local" && (p.Model != "builtin" && p.ModelDigest == "" || bindLocal(&p) != nil) {
		m.status = "モデルの登録と固定値を dcl model inspect で確認してください。"
		return
	}
	if p.validate() != nil {
		m.status = "設定が無効です。モデルとルールを確認してください。"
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
				m.status = "現在のプリセットに同じ ID がありません。"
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
			m.status = "クラウドへの変更は y で確認してください。"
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
		a.state = map[string]string{"missing": "未登録", "stored": "登録済み", "environment": "環境変数", "invalid_environment": "環境変数が無効", "invalid_stored_value": "保存値が無効", "unavailable": "保管庫を確認できません"}[status["state"].(string)]
		return nil
	}
	_, e := c.command([]string{a.action, a.provider})
	if e != nil {
		return e
	}
	a.state = "登録済み"
	if a.action == "logout" {
		a.state = "未登録"
	}
	if _, set := c.lookupEnv(authVar(a.provider)); set {
		a.state = "環境変数が優先"
	}
	return nil
}
func (m *tuiEditor) authOp(action string) tea.Cmd {
	op := &tuiAuthOp{provider: m.draft.Provider, action: action}
	m.modal = "busy"
	return tea.Exec(op, func(e error) tea.Msg {
		if e != nil {
			return tuiAuthResult{op.provider, "未確認", "認証操作に失敗しました。AUTH.md を確認してください。", errors.Is(e, errAuthCancelled)}
		}
		return tuiAuthResult{op.provider, op.state, tuiLabel(op.provider) + "   " + op.state, false}
	})
}
