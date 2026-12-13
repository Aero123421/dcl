//go:build linux || darwin

package main

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"
)

func TestAuthHelpersKeepSecretsOffArgv(t *testing.T) {
	key := []byte("dummy=$'quoted'+/value")
	for _, tool := range []string{linuxVault, macVault} {
		write, e := authRequest(tool, "write", "openai", key)
		if e != nil || write.path != tool {
			t.Fatal("request failed", e)
		}
		argv := strings.Join(write.argv, " ")
		if strings.Contains(argv, string(key)) || strings.Contains(argv, hex.EncodeToString(key)) {
			t.Fatal("credential in argument list")
		}
		if tool == linuxVault {
			if !bytes.Equal(write.input, key) {
				t.Fatal("linux stdin changed")
			}
		} else {
			if !bytes.HasSuffix(write.input, []byte("-X "+hex.EncodeToString(key)+"\n")) || bytes.Count(write.input, []byte("\n")) != 1 || strings.Contains(string(write.input), string(key)) {
				t.Fatal("mac interactive encoding")
			}
			long, e := authRequest(tool, "write", "google", bytes.Repeat([]byte("a"), authLimit))
			if e != nil || len(long.input) >= 4096 {
				t.Fatal("mac line length")
			}
		}
		for _, action := range []string{"read", "remove"} {
			c, e := authRequest(tool, action, "openai", nil)
			if e != nil || len(c.input) > 0 || c.path != tool {
				t.Fatal("bad read/remove request")
			}
		}
		if _, e := authRequest(tool, "write", "openai\nother", key); e == nil {
			t.Fatal("invalid provider")
		}
		if _, e := authRequest(tool, "write", "google", []byte("a\nb")); e == nil {
			t.Fatal("invalid bytes")
		}
	}
}
func TestAuthHelperEnvironment(t *testing.T) {
	t.Setenv("DCL_OPENAI_API_KEY", "fake-test-value")
	t.Setenv("UNRELATED_TEST", "fake-test-value")
	for _, s := range authSubprocessEnv() {
		if strings.HasPrefix(s, "DCL_") || strings.HasPrefix(s, "UNRELATED_TEST=") {
			t.Fatal("propagated unrelated env")
		}
	}
}
func TestAuthOutputLimit(t *testing.T) {
	b := authOutput{}
	if _, e := b.Write(bytes.Repeat([]byte("x"), authLimit+3)); e == nil || len(b.data) != 0 {
		t.Fatal("overflow")
	}
}
