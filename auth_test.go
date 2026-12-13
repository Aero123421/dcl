package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type authMock struct {
	keys                    map[string][]byte
	reads, writes, removals int
	failure                 error
}

func (m *authMock) read(p string) ([]byte, error) {
	m.reads++
	if m.failure != nil {
		return nil, m.failure
	}
	if b, ok := m.keys[p]; ok {
		return bytes.Clone(b), nil
	}
	return nil, errAuthMissing
}
func (m *authMock) write(p string, b []byte) error {
	m.writes++
	if m.failure != nil {
		return m.failure
	}
	m.keys[p] = bytes.Clone(b)
	return nil
}
func (m *authMock) remove(p string) error {
	m.removals++
	if m.failure != nil {
		return m.failure
	}
	if _, ok := m.keys[p]; !ok {
		return errAuthMissing
	}
	delete(m.keys, p)
	return nil
}

func fakeCredentials() (credentials, *authMock, map[string]string) {
	env := map[string]string{}
	m := &authMock{keys: map[string][]byte{}}
	c := credentials{m, func(k string) (string, bool) { v, ok := env[k]; return v, ok }, func(pipe bool) ([]byte, error) {
		if pipe {
			return []byte("dummy-ci-value"), nil
		}
		return []byte("dummy-prompt-value"), nil
	}}
	return c, m, env
}

func TestAuthLifecycle(t *testing.T) {
	c, m, env := fakeCredentials()
	if v, e := c.key("ollama"); e != nil || v != "" || m.reads != 0 {
		t.Fatal("local provider needs no credentials")
	}
	for _, p := range []string{"openai", "google", "jev"} {
		if c.status(p)["state"] != "missing" {
			t.Fatal(p)
		}
		if _, e := c.key(p); e == nil {
			t.Fatal("missing key accepted")
		}
		for _, args := range [][]string{{"login", p}, {"status", p}, {"login", p, "--stdin"}, {"status"}} {
			v, e := c.command(args)
			if e != nil {
				t.Fatal(e)
			}
			b, _ := json.Marshal(v)
			if bytes.Contains(b, []byte("dummy")) {
				t.Fatal("key in command output")
			}
		}
		if v, e := c.key(p); e != nil || v != "dummy-ci-value" {
			t.Fatal("login failed", p)
		}
		env[authVar(p)] = "dummy-env-value"
		prior := m.reads
		if v, e := c.key(p); e != nil || v != "dummy-env-value" || c.status(p)["state"] != "environment" || m.reads != prior {
			t.Fatal("env should take precedence")
		}
		env[authVar(p)] = ""
		if _, e := c.key(p); e == nil || m.reads != prior {
			t.Fatal("invalid override silently replaced")
		}
		if c.status(p)["state"] != "invalid_environment" {
			t.Fatal("missing invalid state")
		}
		delete(env, authVar(p))
		for _, action := range []string{"removed", "absent"} {
			v, e := c.command([]string{"logout", p})
			if e != nil || v.(map[string]any)["action"] != action {
				t.Fatal(e)
			}
		}
		if c.status(p)["state"] != "missing" {
			t.Fatal("key still present")
		}
	}
}

func TestAuthPipe(t *testing.T) {
	for _, ok := range []string{"dummy", "dummy\n", "dummy\r\n", strings.Repeat("a", authLimit) + "\r\n"} {
		b, e := authPipe(strings.NewReader(ok))
		if e != nil || string(b) != strings.TrimRight(ok, "\r\n") {
			t.Fatal("valid key rejected")
		}
	}
	for _, bad := range []string{"", " ", "dummy token", "dummy\r", "a\nb", "a\n\n", "\n", "😀", "a\x00", "one\r\ntwo", "\x7f", strings.Repeat("a", authLimit+1) + "\n"} {
		b, e := authPipe(strings.NewReader(bad))
		if e == nil || len(b) != 0 {
			t.Fatal("invalid input accepted")
		}
	}
}
func TestAuthFailClosed(t *testing.T) {
	c, m, _ := fakeCredentials()
	for _, args := range [][]string{{"login", "openai", "sensitive-test-arg"}, {"login", "ollama"}, {"status", "unknown"}, {"logout", "openai", "--stdin"}, {"login", "GOOGLE"}, {"login", "evil\nname"}, {"status", "../../local"}} {
		v, e := c.command(args)
		if e == nil || v != nil || strings.Contains(e.Error(), "sensitive-test-arg") {
			t.Fatal("accepted or echoed a non-contract argument")
		}
	}
	if m.reads+m.writes+m.removals != 0 {
		t.Fatal("accessed backend for invalid args")
	}
	m.failure = errors.New("backend secret error")
	for _, sub := range []string{"login", "logout", "status"} {
		v, e := c.command([]string{sub, "openai"})
		if sub != "status" && !errors.Is(e, errAuthStore) {
			t.Fatal("mutation did not fail closed")
		}
		b, _ := json.Marshal(v)
		if bytes.Contains(b, []byte("backend secret")) || e != nil && strings.Contains(e.Error(), "backend secret") {
			t.Fatal("failed to suppress backend output")
		}
	}
	if _, e := c.key("google"); !errors.Is(e, errAuthStore) {
		t.Fatal("lookup did not fail closed")
	}
}
func TestAuthClearAfterSaving(t *testing.T) {
	c, m, _ := fakeCredentials()
	sample := []byte("sample-value-for-test")
	c.prompt = func(bool) ([]byte, error) { return sample, nil }
	if _, e := c.command([]string{"login", "jev"}); e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(sample, make([]byte, len(sample))) || !validAuth(m.keys["jev"]) {
		t.Fatal("buffer cleanup")
	}
}
