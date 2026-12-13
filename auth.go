package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
)

// One explicitly named credential per provider. Never read an arbitrary key,
// service, executable, or environment variable named by a preset.
const authService = "org.dcl.decisions.v1"
const authLimit = 1024
const authHelp = "dcl auth login PROVIDER [--stdin] | status [PROVIDER] | logout PROVIDER (openai, google, jev)"

var (
	errAuthCancelled = errors.New("credential entry cancelled")
	errAuthUsage     = errors.New(authHelp)
	errAuthFormat    = errors.New("expected a nonempty API key of up to 1024 visible ASCII bytes, without whitespace")
	errAuthMissing   = errors.New("no stored credential, use dcl auth login")
	errAuthStore     = errors.New("credential store unavailable or locked, see AUTH.md for platform setup")
	errAuthTTY       = errors.New("login requires an interactive terminal or an explicit --stdin pipe")
)

type credentialBackend interface {
	read(provider string) ([]byte, error)
	write(provider string, secret []byte) error
	remove(provider string) error
}

type credentials struct {
	vault     credentialBackend
	lookupEnv func(string) (string, bool)
	prompt    func(bool) ([]byte, error)
}

func nativeCredentials() credentials {
	return credentials{osVault{}, os.LookupEnv, authRead}
}

func authVar(p string) string {
	switch p {
	case "openai":
		return "DCL_OPENAI_API_KEY"
	case "google":
		return "DCL_GOOGLE_API_KEY"
	case "jev":
		return "DCL_JEV_API_KEY"
	}
	return ""
}

func validAuth[T ~[]byte | ~string](v T) bool {
	if len(v) < 1 || len(v) > authLimit {
		return false
	}
	for i := 0; i < len(v); i++ {
		if v[i] < 33 || v[i] > 126 {
			return false
		}
	}
	return true
}

func (c credentials) key(p string) (string, error) {
	if p == "ollama" {
		return "", nil
	}
	name := authVar(p)
	if name == "" {
		return "", errAuthUsage
	}
	if s, set := c.lookupEnv(name); set {
		if !validAuth(s) {
			return "", errAuthFormat
		}
		return s, nil
	}
	b, err := c.vault.read(p)
	defer clear(b)
	if errors.Is(err, errAuthMissing) {
		return "", fmt.Errorf("no %s credential, use dcl auth login %s or supply %s", p, p, name)
	}
	if err != nil {
		return "", errAuthStore
	}
	if !validAuth(b) {
		return "", errAuthFormat
	}
	return string(b), nil
}

// Only call this after validating the request and explicit provider opt-in.
func apiKey(provider string) (string, error) {
	return nativeCredentials().key(provider)
}

func (c credentials) status(p string) map[string]any {
	state, backend, ok := "unavailable", authBackend, false
	switch {
	case p == "ollama":
		state, backend = "not_required", "none"
	case authVar(p) == "":
		state, backend, p = "unsupported", "none", "unknown"
	default:
		if v, set := c.lookupEnv(authVar(p)); set {
			backend = "environment"
			if validAuth(v) {
				state, ok = "environment", true
			} else {
				state = "invalid_environment"
			}
		} else {
			v, err := c.vault.read(p)
			defer clear(v)
			switch {
			case errors.Is(err, errAuthMissing):
				state = "missing"
			case err != nil:
				state = "unavailable"
			case !validAuth(v):
				state = "invalid_stored_value"
			default:
				state, ok = "stored", true
			}
		}
	}
	return map[string]any{"provider": p, "backend": backend, "state": state, "configured": ok}
}

func authStatus(provider string) map[string]any { return nativeCredentials().status(provider) }

func (c credentials) command(args []string) (any, error) {
	if len(args) > 0 && args[len(args)-1] == "--json" {
		args = args[:len(args)-1]
	}
	if len(args) == 0 || len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		return map[string]any{"usage": authHelp, "keys": "Hidden terminal input or --stdin pipe. DCL_OPENAI_API_KEY, DCL_GOOGLE_API_KEY or DCL_JEV_API_KEY have priority over stored credentials."}, nil
	}
	if len(args) == 1 && args[0] == "status" {
		var states []map[string]any
		for _, p := range []string{"ollama", "openai", "google", "jev"} {
			states = append(states, c.status(p))
		}
		return states, nil
	}
	if len(args) < 2 {
		return nil, errAuthUsage
	}
	sub, p := args[0], args[1]
	if sub == "status" && len(args) == 2 && p == "ollama" {
		return c.status(p), nil
	}
	if authVar(p) == "" {
		return nil, errAuthUsage
	}
	_, override := c.lookupEnv(authVar(p))
	result := map[string]any{"provider": p, "backend": authBackend, "environment_override": override}
	switch {
	case sub == "status" && len(args) == 2:
		return c.status(p), nil
	case sub == "login" && (len(args) == 2 || (len(args) == 3 && args[2] == "--stdin")):
		b, err := c.prompt(len(args) == 3)
		defer clear(b)
		if err != nil {
			return nil, err
		}
		if !validAuth(b) {
			return nil, errAuthFormat
		}
		if c.vault.write(p, b) != nil {
			return nil, errAuthStore
		}
		result["action"] = "saved"
	case sub == "logout" && len(args) == 2:
		err := c.vault.remove(p)
		if err != nil && !errors.Is(err, errAuthMissing) {
			return nil, errAuthStore
		}
		result["action"] = "removed"
		if errors.Is(err, errAuthMissing) {
			result["action"] = "absent"
		}
	default:
		return nil, errAuthUsage
	}
	return result, nil
}

func authCmd(args []string) error {
	res, err := nativeCredentials().command(args)
	if err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(res)
}

func stripAuthNL(v []byte) []byte {
	if n := len(v); n > 0 && v[n-1] == '\n' {
		v = v[:n-1]
		if n > 1 && v[n-2] == '\r' {
			v = v[:n-2]
		}
	}
	return v
}

// Reject multiple lines, including a second value even if a valid first
// line was supplied. Pipeline callers must close the stream.
func authPipe(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, authLimit+3))
	if err != nil || len(b) > authLimit+2 || !validAuth(stripAuthNL(b)) {
		clear(b)
		return nil, errAuthFormat
	}
	return stripAuthNL(b), nil
}

func authRead(pipe bool) (key []byte, err error) {
	f := os.Stdin
	if pipe {
		info, e := f.Stat()
		if e != nil || info.Mode()&os.ModeCharDevice != 0 {
			return nil, errAuthTTY
		}
		return authPipe(f)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), authSignals...)
	defer cancel()
	restore, e := authNoEcho(f)
	if e != nil {
		return nil, errAuthTTY
	}
	defer func() {
		if restore() != nil {
			clear(key)
			key = nil
			err = errors.New("could not restore terminal settings")
		}
		fmt.Fprintln(os.Stderr)
	}()
	fmt.Fprint(os.Stderr, "API key (hidden): ")
	type readResult struct {
		b   []byte
		err error
	}
	done := make(chan readResult, 1)
	go func() {
		b, e := bufio.NewReaderSize(f, authLimit+3).ReadSlice('\n')
		done <- readResult{b, e}
	}()
	select {
	case <-ctx.Done():
		return nil, errAuthCancelled
	case res := <-done:
		if res.err != nil || !validAuth(stripAuthNL(res.b)) {
			clear(res.b)
			return nil, errAuthFormat
		}
		return stripAuthNL(res.b), nil
	}
}
