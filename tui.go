package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"sort"
	"strconv"
	"strings"
)

type tuiSession struct {
	in    *bufio.Scanner
	out   io.Writer
	color bool
	auth  func([]string) error
	dir   string
}

func (u *tuiSession) section(name string) {
	if u.color {
		fmt.Fprintf(u.out, "\n  \x1b[1;36mdcl\x1b[0m  /  \x1b[1m%s\x1b[0m\n", name)
	} else {
		fmt.Fprintf(u.out, "\n  dcl  /  %s\n", name)
	}
}
func (u *tuiSession) print(s string, args ...any) { fmt.Fprintf(u.out, "  "+s+"\n", args...) }
func (u *tuiSession) ask(prompt string) (string, error) {
	fmt.Fprintf(u.out, "  %s > ", prompt)
	if !u.in.Scan() {
		if u.in.Err() != nil {
			return "", errors.New("terminal input failed")
		}
		return "", io.EOF
	}
	return strings.TrimSpace(u.in.Text()), nil
}

func tuiPresets() ([]string, error) {
	names := make([]string, 0, len(builtins))
	for k := range builtins {
		names = append(names, k)
	}
	sort.Strings(names)
	dir, e := configDir()
	if e != nil {
		return names, e
	}
	files, e := os.ReadDir(dir)
	if errors.Is(e, os.ErrNotExist) {
		return names, nil
	}
	if e != nil {
		return names, errors.New("preset store unavailable")
	}
	for _, f := range files {
		name, ok := strings.CutSuffix(f.Name(), ".json")
		if ok && f.Type().IsRegular() && idRE.MatchString(name) && builtins[name] == nil {
			names = append(names, name)
		}
	}
	return names, nil
}

func (u *tuiSession) choose(title string, list []string, current string) (string, error) {
	const page = 8
	for start := 0; ; {
		u.section(title)
		for i := start; i < min(len(list), start+page); i++ {
			mark := " "
			if current == list[i] {
				mark = "*"
			}
			u.print("%s %2d  %s", mark, i+1, list[i])
		}
		if len(list) > page {
			u.print(tr("n 次へ    p 前へ    %d / %d", "n Next    p Previous    %d / %d"), start/page+1, (len(list)+page-1)/page)
		}
		raw, e := u.ask(tr("番号  /  Enterで戻る", "Number  /  Enter to return"))
		if e != nil || raw == "" {
			return "", e
		}
		if raw == "n" && start+page < len(list) {
			start += page
			continue
		}
		if raw == "p" && start >= page {
			start -= page
			continue
		}
		n, e := strconv.Atoi(raw)
		if e == nil && n > 0 && n <= len(list) {
			return list[n-1], nil
		}
		u.print(tr("一覧の番号を入力してください。", "Choose a number from the list."))
	}
}

func (u *tuiSession) provider(p *Policy) error {
	ids := append(append([]string(nil), tuiProviderIDs...), "local")
	id, e := u.choose("Provider", ids, p.Provider)
	if e != nil || id == "" {
		return e
	}
	model := defaultModel(id)
	if id == p.Provider {
		model = p.Model
	}
	u.print("Endpoint   %s", decisionEndpoint(id))
	if id == "ollama" {
		u.print("Local   %s", strings.Join(tuiOllamaModels, " / "))
	} else if id == "local" {
		u.print("Local   %s", strings.Join(localModelNames(), " / "))
	} else {
		u.print(tr("Cloud   実行時は --allow-cloud が必要です。", "Cloud   Requires --allow-cloud when running."))
	}
	for {
		input, e := u.ask("Model [" + model + tr("]    q 戻る", "]    q Back"))
		if e != nil || input == "q" {
			return e
		}
		if input == "" {
			input = model
		}
		if !providerModelOK(id, input) {
			u.print(tr("未対応のモデルです。Enterで表示中の候補を使います。", "Unsupported model. Press Enter to use the suggested model."))
			continue
		}
		if p.ModelDigest != "" && (id != p.Provider || input != p.Model) {
			u.print(tr("モデルが固定されています。新規ポリシーで選び直してください。", "Pinned model. Start a new policy to change it."))
			return nil
		}
		if id == "local" && p.ModelDigest == "" {
			digest, err := localModelDigest(input)
			if err != nil {
				u.print(tr("モデルが見つかりません。dcl model list で確認してください。", "Model not found. See dcl model list."))
				continue
			}
			p.ModelDigest = digest
		}
		p.Provider, p.Model = id, input
		return nil
	}
}

func (u *tuiSession) cap(title string, current, limit int) (int, error) {
	for {
		raw, e := u.ask(fmt.Sprintf(tr("%s  1-%d [%d]    q 戻る", "%s  1-%d [%d]    q Back"), title, limit, current))
		if e != nil || raw == "q" {
			return 0, e
		}
		if raw == "" {
			return current, nil
		}
		v, e := strconv.Atoi(raw)
		if e == nil && v > 0 && v <= limit {
			return v, nil
		}
		u.print(tr("範囲内の整数を入力してください。", "Enter an integer in range."))
	}
}
func (u *tuiSession) credentials(current string) error {
	id, e := u.choose("Credentials", tuiProviderIDs[1:], current)
	if e != nil || id == "" {
		return e
	}
	u.print("Endpoint   %s", decisionEndpoint(id))
	u.print(tr("1 状態を確認    2 登録・更新    3 登録を削除", "1 Status    2 Save or update    3 Delete"))
	u.print(tr("登録・更新と削除はすぐに反映されます。", "Saving and deleting take effect immediately."))
	answer, e := u.ask(tr("操作  /  Enterで戻る", "Action  /  Enter to return"))
	if e != nil || answer == "" {
		return e
	}
	var action string
	switch answer {
	case "1":
		action = "status"
	case "2":
		action = "login"
	case "3":
		answer, e = u.ask(id + tr(" の保存済みキーを削除しますか  [yes/N]", ": delete the saved key? [yes/N]"))
		if e != nil || answer != "yes" {
			return e
		}
		action = "logout"
	default:
		u.print(tr("操作をキャンセルしました。", "Cancelled."))
		return nil
	}
	if e := u.auth([]string{action, id}); e != nil {
		if errors.Is(e, errAuthCancelled) {
			return io.EOF
		}
		u.print(tr("認証操作を完了できませんでした。dcl auth %s %s で確認できます。", "Credential operation failed. See dcl auth %s %s."), action, id)
	}
	return nil
}

var tuiFilename = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,75}\.json$`)

func tuiSave(dir, name string, p Policy) error {
	if !tuiFilename.MatchString(name) || !filepath.IsLocal(name) {
		return errors.New("choose a local .json filename with letters, digits, dot, hyphen or underscore")
	}
	if e := p.validate(); e != nil {
		return errors.New("invalid policy")
	}
	var raw bytes.Buffer
	enc := json.NewEncoder(&raw)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if enc.Encode(p) != nil || raw.Len() > 1<<16 {
		return errors.New("policy exceeds file size limit")
	}
	path := filepath.Join(dir, name)
	f, e := os.CreateTemp(dir, ".dcl-policy-*.tmp")
	if e != nil {
		return errors.New("cannot create policy file here")
	}
	defer os.Remove(f.Name())
	if _, e = f.Write(raw.Bytes()); e == nil {
		e = f.Sync()
	}
	closeErr := f.Close()
	if e != nil || closeErr != nil {
		return errors.New("cannot finish writing policy")
	}
	// Publish only a complete, flushed file, never replacing a prior path.
	if e = os.Link(f.Name(), path); e != nil {
		if errors.Is(e, os.ErrExist) {
			return errors.New("file exists, choose another name")
		}
		return errors.New("cannot publish policy here, check permissions and hard link support")
	}
	return nil
}
func (u *tuiSession) save(p Policy) (string, error) {
	u.section("Save policy")
	u.print(tr("現在のフォルダに新しいファイルを作成します。", "Create a new file in this folder."))
	u.print(tr("プリセットの質問文を含みます。認証情報は含みません。", "Includes prompt text. Credentials are excluded."))
	for {
		name, e := u.ask(tr("File [dcl-policy.json]    q 戻る", "File [dcl-policy.json]    q Back"))
		if e != nil {
			return "", e
		}
		if name == "q" {
			return "", nil
		}
		if name == "" {
			name = "dcl-policy.json"
		}
		if e = tuiSave(u.dir, name, p); e != nil {
			u.print("%s", e.Error())
			continue
		}
		u.print(tr("保存しました。送信前に実行計画を確認できます。", "Saved. Review the plan before sharing."))
		ev := ""
		if p.EvidenceHash != "" {
			ev = " --evidence facts.json"
		}
		u.print("dcl check --dry-run --policy %s%s draft.txt", name, ev)
		opt := "--local"
		if p.Provider == "local" {
			opt = "--offline"
		}
		if isCloud(p) {
			opt = "--allow-cloud"
			if ev != "" {
				opt += " --allow-cloud-evidence"
			}
		}
		u.print("dcl check --policy %s %s%s draft.txt", name, opt, ev)
		return name, nil
	}
}

// Number + Enter works in native consoles and remote terminals without
// switching to raw mode. Only the auth command may read a key.
func (u *tuiSession) menu(p *Policy) (string, error) {
	for {
		u.section("Settings    " + cliVersion)
		u.print("1   Preset       %-20s %d checks", p.Preset.Name, len(p.Preset.Checks))
		u.print("2   Provider     %s / %s", p.Provider, p.Model)
		u.print("3   Format       %s", p.Format)
		u.print("4   Budget       %d requests / %d questions", p.MaxRequests, p.MaxQuestions)
		if p.ModelDigest != "" || p.EvidenceHash != "" || p.NumbersHash != "" || p.ProtectedHash != "" {
			u.print(tr("    固定中      モデル %t  根拠 %t  数値 %t  引用等 %t", "    Pinned   Model %t  Evidence %t  Numbers %t  Markup %t"), p.ModelDigest != "", p.EvidenceHash != "", p.NumbersHash != "", p.ProtectedHash != "")
		}
		u.print(tr("5   Credentials  状態・登録・削除", "5   Credentials  Status, save, delete"))
		if isCloud(*p) {
			u.print(tr("Cloud    実行時に --allow-cloud が必要です。", "Cloud    Requires --allow-cloud when running."))
		}
		u.print(tr("s   保存して終了    q   保存せず終了", "s   Save and exit    q   Discard and exit"))
		cmd, e := u.ask(tr("選択", "Choose"))
		if e != nil {
			return "", e
		}
		switch strings.ToLower(cmd) {
		case "1":
			names, err := tuiPresets()
			if err != nil {
				u.print(tr("登録済みの一覧を読み込めないため、組み込み候補を表示します。", "Cannot load registered presets. Showing built-ins."))
			}
			name, err := u.choose("Preset", names, p.Preset.Name)
			if err != nil {
				return "", err
			}
			if name != "" {
				preset, err := loadPreset(name)
				if err != nil {
					u.print(tr("定義が無効です。dcl preset validate %s", "Invalid preset. Run dcl preset validate %s"), name)
					continue
				}
				p.Preset = preset
				u.print("%s  /  %s", preset.Name, preset.Unit)
				for _, r := range preset.Checks {
					unit := r.Unit
					if unit == "" {
						unit = preset.Unit
					}
					u.print("    %-20s %g%%   %-8s %s", r.ID, r.Threshold*100, action(r), unit)
				}
			}
		case "2":
			if e = u.provider(p); e != nil {
				return "", e
			}
		case "3":
			value, err := u.choose("Format", []string{"auto", "markdown", "plain"}, p.Format)
			if err != nil {
				return "", err
			}
			if value != "" {
				p.Format = value
			}
		case "4":
			u.section("Budget per run")
			a, err := u.cap("Requests", p.MaxRequests, requestLimit)
			if err != nil {
				return "", err
			}
			if a == 0 {
				continue
			}
			b, err := u.cap("Questions", p.MaxQuestions, questionLimit)
			if err != nil {
				return "", err
			}
			if b > 0 {
				p.MaxRequests, p.MaxQuestions = a, b
			}
		case "5":
			if e = u.credentials(p.Provider); e != nil {
				return "", e
			}
		case "s":
			name, err := u.save(*p)
			if err != nil || name != "" {
				return name, err
			}
		case "q":
			return "", nil
		default:
			u.print(tr("1〜5、s、q のいずれかを選んでください。", "Choose 1–5, s or q."))
		}
	}
}
