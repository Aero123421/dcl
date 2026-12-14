package main

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// Key management is independent of the policy being edited. Only public
// labels and the length of a pending entry are used by the renderer.
var keyProviders = []string{"openai", "google", "jev"}

type keyManager struct {
	creds   credentials
	target  string
	entry   []byte
	message string
	failed  bool
	invalid bool
}

func (k *keyManager) wipe() {
	clear(k.entry)
	k.entry = nil
	k.invalid = false
}

func vaultName() string {
	switch authBackend {
	case "keychain":
		return "macOS Keychain"
	case "credential-manager":
		return tr("Windows 資格情報マネージャー", "Windows Credential Manager")
	case "secret-service":
		return "Secret Service"
	}
	return tr("保管庫なし", "No OS vault")
}

func vaultHelp() string {
	switch authBackend {
	case "keychain":
		return tr("キーチェーンのロックを解除し、アクセスを許可してから状態を確認してください。", "Unlock Keychain, allow access and check status again.")
	case "credential-manager":
		return tr("Windows の資格情報マネージャーを確認してください。", "Check Windows Credential Manager.")
	case "secret-service":
		return tr("secret-tool の導入と Secret Service のロック解除を確認してください。", "Install secret-tool and unlock your Secret Service keyring.")
	}
	return tr("専用の環境変数を利用してください。", "Use the provider environment variable.")
}

func (m *tuiEditor) openKeys() {
	m.keys.wipe()
	m.keys.message = ""
	m.modal = "providers"
	m.index = max(0, slices.Index(keyProviders, m.draft.Provider))
}

func (m *tuiEditor) keyState(id string) string {
	if val, set := m.keys.creds.lookupEnv(authVar(id)); set {
		if validAuth(val) {
			return tr("環境変数", "Environment")
		}
		return tr("環境変数が無効", "Invalid environment key")
	}
	if state := m.keyStates[id]; state != "" {
		return state
	}
	return tr("未確認", "Unchecked")
}

func (m *tuiEditor) offerProvider() bool {
	_, overridden := m.keys.creds.lookupEnv(authVar(m.keys.target))
	return m.lastOp == "login" && !m.keys.failed && !overridden && m.keys.target != m.draft.Provider
}

func (m *tuiEditor) enterKey(id string) {
	m.keys.wipe()
	m.keys.target = id
	m.modal = "secret"
	m.index = 0
}

func (m *tuiEditor) appendSecret(text string, pasted bool) {
	if pasted {
		m.keys.wipe()
		text = strings.TrimSpace(text)
	} else if m.keys.invalid {
		m.status = tr("Ctrl+U で消去するか、キーを貼り直してください。", "Clear with Ctrl+U or paste your key again.")
		return
	}
	if !validAuth(text) || len(m.keys.entry)+len(text) > authLimit {
		m.keys.wipe()
		m.keys.invalid = true
		m.status = tr("入力が無効です。Ctrl+U で消去、または貼り直してください。", "Invalid key. Clear with Ctrl+U or paste again.")
		return
	}
	if m.keys.entry == nil {
		m.keys.entry = make([]byte, 0, authLimit)
	}
	m.keys.entry = append(m.keys.entry, text...)
	m.status = ""
}

func (m *tuiEditor) secretKey(k, txt string) tea.Cmd {
	switch k {
	case "esc", "ctrl+c":
		m.keys.wipe()
		m.openKeys()
		m.index = max(0, slices.Index(keyProviders, m.keys.target))
	case "ctrl+u":
		m.keys.wipe()
	case "backspace":
		if i := len(m.keys.entry) - 1; i >= 0 {
			m.keys.entry[i] = 0
			m.keys.entry = m.keys.entry[:i]
		}
	case "enter":
		if m.keys.invalid {
			m.status = tr("Ctrl+U で消去するか、キーを貼り直してください。", "Clear with Ctrl+U or paste your key again.")
			return nil
		}
		if len(m.keys.entry) == 0 {
			m.status = tr("先にキーを貼り付けてください。", "Paste a key first.")
			return nil
		}
		return m.authOp("login")
	default:
		if txt != "" {
			m.appendSecret(txt, false)
		}
	}
	return nil
}

func (m *tuiEditor) credentialOverlay() paintOverlay {
	a := paintOverlay{Index: m.index}
	id := m.keys.target
	label := tuiLabel(id)
	storage := tr("保存先  ", "Storage  ") + vaultName()
	switch m.modal {
	case "providers":
		a.Title = tr("API キーを管理", "Manage API keys")
		for _, p := range keyProviders {
			a.Lines = append(a.Lines, pPad(tuiLabel(p), 11)+m.keyState(p))
		}
		a.Note = tr("↑↓ で選び、Enter で登録・更新。判定先は変わりません。", "Select with ↑↓ and press Enter. Your provider stays unchanged.")
	case "auth":
		a.Title = label + tr(" の API キー", " API key") + "  /  " + m.keyState(id)
		a.Lines = []string{tr("状態を確認", "Check status"), tr("登録・更新", "Save or update"), tr("保存済みキーを削除", "Delete saved key")}
		a.Note = tr("ここで貼り付けても入力画面が開きます。", "Paste here to open the key field.")
	case "secret":
		a.Title = label + tr(" の API キーを登録・更新", " · Save or update API key")
		field := tr("キーを貼り付ける", "Paste your API key")
		if n := len(m.keys.entry); n > 0 {
			field = strings.Repeat("•", min(12, n)) + fmt.Sprintf(tr("  %d 文字", "  %d characters"), n)
		}
		a.Lines = []string{field + "▏", storage, tr("同じサービスの保存済みキーは置き換わります。", "Saving replaces this provider’s stored key.")}
		a.Note = tr("Enter で今すぐ保存。設定ファイルには含めません。", "Enter saves to the OS vault. Keys stay out of policy files.")
		if m.keys.invalid {
			a.Note = tr("空白なしの半角英数字・記号で1〜1024文字です。", "Use 1–1024 printable ASCII characters without spaces.")
		} else if _, set := m.keys.creds.lookupEnv(authVar(id)); set {
			a.Note = authVar(id) + tr(" が保存値より優先されます。", " overrides the saved key.")
		}
	case "delete":
		a.Title = label + tr(" の保存済みキーを削除", " · Delete saved key")
		a.Lines = []string{tr("キャンセル", "Cancel"), tr("この端末から削除", "Remove from this device")}
		a.Note = vaultName() + tr(" の保存値だけを削除します。発行元のキーと環境変数は残ります。", " only. The provider key and environment stay unchanged.")
	case "busy":
		a.Title = label + "  /  " + vaultName()
		a.Index = -1
		a.Lines = []string{tr("保管庫に接続中… OS の確認画面が出たら応答してください。", "Waiting for the OS vault… Check for an access prompt.")}
		if authBackend == "keychain" {
			a.Note = tr("macOS の security が dcl 用のキーにアクセスします。保存後は読み戻して確認します。", "macOS security accesses the dcl key. After saving, dcl reads it back to verify the write.")
		}
	case "keyResult":
		a.Title = label + "  /  " + m.keyState(id)
		a.Lines = []string{m.keys.message}
		a.Index = -1
		a.Note = tr("設定とキーは別々に保存されます。", "API keys and policies are saved separately.")
		if m.lastOp == "login" && !m.keys.failed {
			a.Lines = append(a.Lines, "", tr("送信せずに検査計画を確認", "Preview without sending text"), "dcl draft.txt --provider "+id+" --dry-run")
		}
		if m.offerProvider() {
			a.Note = tr("p で判定先を ", "Press p to select ") + label + tr(" に変更。本文は送信しません。", ". No text will be sent.")
		}
		if m.keys.failed {
			a.Note = tr("r で再入力できます。保存状態は c で確認してください。", "Press r to enter a key again or check status in API keys.")
		}
	}
	return a
}

type tuiAuthResult struct {
	provider, state, status string
	failed                  bool
}

func (m *tuiEditor) authOp(action string) tea.Cmd {
	id, c := m.keys.target, m.keys.creds
	if authVar(id) == "" {
		return nil
	}
	m.keysFromPicker = m.modal == "providers"
	m.lastOp = action
	m.modal = "busy"
	// Transfer sole ownership to the command. Never return key material or
	// raw OS diagnostics through a Bubble Tea message.
	buf := m.keys.entry
	m.keys.entry = nil
	return func() tea.Msg {
		defer clear(buf)
		r := tuiAuthResult{provider: id}
		if action == "status" {
			state := c.status(id)["state"].(string)
			r.state = map[string]string{
				"missing":              tr("未登録", "Missing"),
				"stored":               tr("登録済み", "Saved"),
				"environment":          tr("環境変数", "Environment"),
				"invalid_environment":  tr("環境変数が無効", "Invalid environment key"),
				"invalid_stored_value": tr("保存値が無効", "Invalid saved key"),
				"unavailable":          tr("保管庫が利用できません", "Vault unavailable"),
			}[state]
			r.status = tuiLabel(id) + "   " + r.state
			if state == "unavailable" {
				r.status = vaultHelp()
			}
			if strings.Contains(state, "environment") {
				r.status += "  /  " + authVar(id)
			}
			return r
		}
		c.prompt = func(bool) ([]byte, error) { return buf, nil }
		_, err := c.command([]string{action, id})
		if err != nil {
			r.state = tr("未確認", "Unchecked")
			r.status = tr("変更を確認できません。", "Change unconfirmed. ") + vaultHelp()
			r.failed = true
			return r
		}
		r.state = tr("登録済み", "Saved")
		r.status = vaultName() + tr(" に保存しました。", " · Key saved.")
		if action == "logout" {
			r.state = tr("未登録", "Missing")
			r.status = tr("この端末の保存済みキーを削除しました。", "Local key removed.")
		}
		if _, set := c.lookupEnv(authVar(id)); set {
			r.status += " " + authVar(id) + tr(" が優先されます。", " takes precedence.")
		}
		return r
	}
}
