package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"
)

const tuiUsage = "dcl tui [--keys] [--lang ja|en] [--policy FILE] [--report REPORT.json] [--light] [--simple]"
const (
	tabRules = iota
	tabLog
	tabSettings
)

// The TUI edits a private copy. Report files only supply log rows, not settings.
type tuiEditor struct {
	base, draft                                 Policy
	undo                                        []Policy
	dir, saved, status, modal, filter, filename string
	width, height, tab, index                   int
	pos                                         [3]int
	typing, blocked, light, plain               bool
	presets, models                             []string
	log                                         []tuiLog
	logTitle                                    string
	keyStates                                   map[string]string
	keys                                        keyManager
	expanded                                    bool
	folder, suggested, lastOp                   string
	keysFromPicker                              bool
}

type tuiLog struct {
	id, location, score, action string
	flag                        bool
}

func tuiCopy(p Policy) Policy {
	p.Preset.Checks = slices.Clone(p.Preset.Checks)
	return p
}

func newTUI(p Policy, dir string) *tuiEditor {
	m := &tuiEditor{keys: keyManager{creds: nativeCredentials()}, base: tuiCopy(p), draft: tuiCopy(p), tab: tabSettings, dir: dir, width: 80, height: 24, keyStates: map[string]string{}}
	var e error
	m.presets, e = tuiPresets()
	if e != nil {
		m.status = tr("登録済みプリセットを一覧できません。", "Cannot list registered presets.")
	}
	m.presets = appendUnique(m.presets, p.Preset.Name)
	m.models = appendUnique(localModelNames(), "builtin")
	if p.Provider == "local" {
		m.models = appendUnique(m.models, p.Model)
	}
	return m
}

func (m *tuiEditor) readLog(path string) error {
	if path == "-" {
		return errors.New("tui --report needs a saved report file")
	}
	return visitAudits([]string{path}, func(r savedAudit) error {
		if r.Mode == "dry-run" {
			return errors.New("a dry run has no findings, use a check or demo report")
		}
		if _, e := indexAudit(r); e != nil {
			return errors.New("invalid report entries, supply a whole-document audit")
		}
		m.logTitle = r.Mode + " / " + r.Status
		if r.Mode != "demo" {
			m.logTitle = tuiLabel(r.Provider) + " / " + r.Model + " / " + r.Status
		}
		for _, row := range r.Rows {
			where := fmt.Sprintf("L%d:%d", row.Line, row.Column)
			if row.FactID != "" || row.Unit == "fact" {
				where = tr("根拠 ", "Fact ") + row.ID
			}
			for _, res := range row.Results {
				if res.Probability == nil || res.Flag == nil {
					return errors.New("incomplete finding in report")
				}
				if len(m.log) >= questionLimit {
					return errors.New("too many report entries, maximum 65536")
				}
				a := res.Action
				if a == "" {
					a = "block"
				}
				location := where
				if hit := res.Match; hit != nil {
					location = fmt.Sprintf("L%d:%d", hit.Line, hit.Column)
				}
				m.log = append(m.log, tuiLog{res.Rule, location, fmt.Sprintf("%.1f%%", 100*(*res.Probability)), a, *res.Flag})
			}
		}
		return nil
	})
}

func tuiCmd(args []string) error {
	var langErr error
	args, langErr = selectLang(args)
	if langErr != nil {
		return langErr
	}
	f := flag.NewFlagSet("tui", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	source := f.String("policy", "", "")
	report := f.String("report", "", "")
	light := f.Bool("light", false, "")
	keys := f.Bool("keys", false, "")
	simple := f.Bool("simple", false, "")
	if e := f.Parse(args); errors.Is(e, flag.ErrHelp) {
		_, err := fmt.Fprintln(os.Stdout, tuiUsage)
		return err
	} else if e != nil || f.NArg() != 0 {
		return errors.New(tuiUsage)
	}
	if strings.TrimSpace(*source) == "" && *source != "" || strings.TrimSpace(*report) == "" && *report != "" {
		return errors.New(tuiUsage)
	}
	missing := false
	f.Visit(func(v *flag.Flag) {
		if v.Value.String() == "" {
			missing = true
		}
	})
	if missing {
		return errors.New(tuiUsage)
	}
	if !term.IsTerminal(os.Stdin.Fd()) || !term.IsTerminal(os.Stderr.Fd()) {
		return errors.New("tui needs a terminal on stdin and stderr, use dcl policy for automation")
	}
	if *keys && (*simple || *report != "") {
		return errors.New("--keys opens the full-screen settings editor")
	}
	if *simple && *report != "" {
		return errors.New("--report requires the full-screen TUI")
	}
	p, e := loadPreset("security-report")
	if e != nil {
		return e
	}
	pol := defaultPolicy(p)
	if *source != "" {
		pol, e = getPolicy(*source)
		if e != nil {
			return e
		}
	} else if *simple {
		pol.Provider = "ollama"
		pol.Model = defaultModel("ollama")
		pol.ModelDigest = ""
	} else if e = bindLocal(&pol); e != nil {
		return e
	}
	_, noColor := os.LookupEnv("NO_COLOR")
	noColor = noColor || os.Getenv("TERM") == "dumb"
	if *simple {
		u := &tuiSession{in: bufio.NewScanner(os.Stdin), out: os.Stderr, color: !noColor && (runtime.GOOS != "windows" || os.Getenv("WT_SESSION") != ""), auth: authCmd, dir: "."}
		name, err := u.menu(&pol)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil || name == "" {
			return err
		}
		return emit(map[string]any{"file": name, "policy_sha256": pol.fingerprint()})
	}
	m := newTUI(pol, ".")
	defer m.keys.wipe()
	if *keys {
		m.openKeys()
	}
	m.light = *light
	m.plain = noColor
	if *report != "" {
		if e = m.readLog(*report); e != nil {
			return e
		}
		m.tab = tabLog
	}
	_, err := tea.NewProgram(m, tea.WithOutput(os.Stderr), tea.WithInput(os.Stdin)).Run()
	if err != nil {
		return errors.New("interactive terminal unavailable, try dcl tui --simple")
	}
	if m.saved == "" {
		return nil
	}
	ev := ""
	if m.draft.EvidenceHash != "" {
		ev = " --evidence facts.json"
	}
	mode := "--offline"
	if isCloud(m.draft) {
		mode = "--allow-cloud"
	} else if m.draft.Provider == "ollama" {
		mode = "--local"
	}
	fmt.Fprintf(os.Stderr, tr("保存しました  %s  ·  %s\n検査計画の確認（送信なし）\n", "Saved  %s  ·  %s\nPreview without sending text\n"), m.saved, tuiLabel(m.draft.Provider))
	fmt.Fprintf(os.Stderr, "  dcl check --dry-run --policy %s%s draft.txt\n", m.saved, ev)
	if isCloud(m.draft) {
		fmt.Fprintln(os.Stderr, tr("原稿を送信して検査", "Send the draft for review"))
	} else {
		fmt.Fprintln(os.Stderr, tr("この端末で検査", "Review locally"))
	}
	fmt.Fprintf(os.Stderr, "  dcl check %s --policy %s%s draft.txt\n", mode, m.saved, ev)
	return emit(map[string]any{"file": m.saved, "policy_sha256": m.draft.fingerprint()})
}

func (m *tuiEditor) Init() tea.Cmd { return nil }
func (m *tuiEditor) View() tea.View {
	v := tea.NewView(paintTUI(m.snapshot()))
	v.AltScreen = true
	if mouseEnabled() {
		v.MouseMode = tea.MouseModeCellMotion
	}
	return v
}

func appendUnique(a []string, v string) []string {
	if !slices.Contains(a, v) {
		return append(a, v)
	}
	return a
}
func tuiNumValues(cur int, values ...int) []string {
	if !slices.Contains(values, cur) {
		values = append(values, cur)
		slices.Sort(values)
	}
	out := make([]string, len(values))
	for j, n := range values {
		out[j] = strconv.Itoa(n)
	}
	return out
}
func tuiPct(x float64) string { return strconv.FormatFloat(x*100, 'f', -1, 64) + "%" }
func tuiLabel(id string) string {
	switch id {
	case "local":
		return tr("ローカル", "Local")
	case "jev":
		return "Jev"
	case "openai":
		return "OpenAI"
	case "google":
		return "Google"
	case "ollama":
		return "Ollama"
	}
	return id
}
func (m *tuiEditor) stage(p Policy) {
	if m.draft.fingerprint() == p.fingerprint() {
		return
	}
	if len(m.undo) >= 64 {
		m.undo = m.undo[1:]
	}
	m.undo = append(m.undo, m.draft)
	m.draft = p
}
func (m *tuiEditor) undoLast() {
	if len(m.undo) == 0 {
		m.status = tr("取り消せる変更はありません。", "Nothing to undo.")
		return
	}
	i := len(m.undo) - 1
	m.draft = m.undo[i]
	m.undo = m.undo[:i]
	m.clamp()
	m.status = tr("変更を取り消しました。", "Change undone.")
}
func (m *tuiEditor) choosePreset(name string) {
	if name == m.draft.Preset.Name {
		return
	}
	p := tuiCopy(m.draft)
	if name == m.base.Preset.Name {
		p.Preset = tuiCopy(m.base).Preset
	} else {
		preset, e := loadPreset(name)
		if e != nil {
			m.status = tr("プリセットを開けません。dcl preset validate で確認してください。", "Cannot open preset. See dcl preset validate.")
			return
		}
		p.Preset = preset
	}
	m.stage(p)
	m.pos[tabRules] = 0
	m.filter = ""
}
func (m *tuiEditor) chooseProvider(prov, model string) {
	p := tuiCopy(m.draft)
	p.Provider, p.Model, p.ModelDigest = prov, model, ""
	if m.base.Provider == prov && m.base.Model == model {
		p.ModelDigest = m.base.ModelDigest
	} else if prov == "local" {
		digest, e := localModelDigest(model)
		if e != nil {
			m.status = tr("モデル情報を取得できません。dcl model list で確認してください。", "Cannot load model details. See dcl model list.")
			return
		}
		p.ModelDigest = digest
	}
	m.stage(p)
}
func (m *tuiEditor) ruleIDs() []int {
	var ids []int
	for i, r := range m.draft.Preset.Checks {
		if m.filter == "" || strings.Contains(strings.ToLower(r.ID+" "+r.Label), strings.ToLower(m.filter)) {
			ids = append(ids, i)
		}
	}
	return ids
}
func (m *tuiEditor) cloudsChanged() bool {
	return isCloud(m.draft) && (m.draft.Provider != m.base.Provider || m.draft.Model != m.base.Model)
}
func (m *tuiEditor) changes() []string {
	p, q := m.base, m.draft
	var lines []string
	add := func(title, old, val string) {
		if old != val {
			lines = append(lines, title+"   "+old+" → "+val)
		}
	}
	add(tr("判定先", "Provider"), tuiLabel(p.Provider), tuiLabel(q.Provider))
	add(tr("モデル", "Model"), p.Model, q.Model)
	if p.ModelDigest != "" && q.ModelDigest != p.ModelDigest {
		lines = append(lines, tr("旧モデルの固定を引き継ぎません。", "Previous model pin removed."))
	}
	add(tr("プリセット", "Preset"), p.Preset.Name, q.Preset.Name)
	add(tr("入力形式", "Format"), p.Format, q.Format)
	add(tr("実行上限", "Limits"), strconv.Itoa(p.MaxRequests), strconv.Itoa(q.MaxRequests))
	add(tr("質問数", "Questions"), strconv.Itoa(p.MaxQuestions), strconv.Itoa(q.MaxQuestions))
	for i, r := range q.Preset.Checks {
		if p.Preset.Name != q.Preset.Name {
			lines = append(lines, r.ID+"   "+action(r)+"   "+tuiPct(r.Threshold))
			continue
		}
		prev := p.Preset.Checks[i]
		add(r.ID, action(prev), action(r))
		add(r.ID+tr(" しきい値", " threshold"), tuiPct(prev.Threshold), tuiPct(r.Threshold))
	}
	return lines
}

func (m *tuiEditor) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch ev := msg.(type) {
	case tea.MouseClickMsg:
		if ev.Button == tea.MouseLeft {
			return m, m.click(ev.X, ev.Y)
		}
	case tea.MouseWheelMsg:
		if m.modal != "secret" && !m.typing {
			if ev.Button == tea.MouseWheelDown {
				return m, m.key("down", "")
			}
			if ev.Button == tea.MouseWheelUp {
				return m, m.key("up", "")
			}
		}
	case tea.WindowSizeMsg:
		m.width, m.height = ev.Width, ev.Height
	case tea.PasteMsg:
		if m.width >= 40 && m.height >= 10 {
			if m.modal == "providers" {
				m.enterKey(keyProviders[m.index])
			}
			if m.modal == "auth" {
				m.enterKey(m.keys.target)
			}
			if m.modal == "secret" {
				m.appendSecret(ev.Content, true)
			}
		}
	case tuiAuthResult:
		m.modal = ""

		if m.lastOp == "login" || m.lastOp == "logout" {
			m.modal = "keyResult"
			m.keys.message = ev.status
			m.keys.failed = m.lastOp == "login" && ev.failed
		} else {
			m.status = ev.status
			if m.keysFromPicker {
				m.openKeys()
				m.index = max(0, slices.Index(keyProviders, ev.provider))
			}
		}
		m.keyStates[ev.provider] = ev.state
	case tea.KeyPressMsg:
		if m.modal != "secret" && ev.Key().IsRepeat && !slices.Contains([]string{"down", "up", "j", "k", "pgdown", "pgup", "backspace"}, ev.String()) {
			break
		}
		return m, m.key(ev.String(), ev.Text)
	}
	return m, nil
}

func tuiInput(s, k, txt string, maxLen int) string {
	if k == "ctrl+u" {
		return ""
	}
	if k == "backspace" && len(s) > 0 {
		v := []rune(s)
		return string(v[:len(v)-1])
	}
	if len(txt)+len(s) <= maxLen && strings.IndexFunc(txt, func(c rune) bool { return !unicode.IsPrint(c) }) == -1 {
		return s + txt
	}
	return s
}
