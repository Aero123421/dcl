//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"
	"unsafe"
)

type osVault struct{}

var authSignals = []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGQUIT, syscall.SIGHUP, syscall.SIGTSTP}

// Change only this terminal and restore the exact original termios state.
func authNoEcho(f *os.File) (func() error, error) {
	fd := f.Fd()
	ioctl := func(cmd uintptr, m *syscall.Termios) error {
		_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, fd, cmd, uintptr(unsafe.Pointer(m)))
		if errno != 0 {
			return errno
		}
		return nil
	}
	var old syscall.Termios
	if err := ioctl(authTermGet, &old); err != nil {
		return nil, err
	}
	m := old
	m.Lflag &^= syscall.ECHO | syscall.ECHONL
	m.Lflag |= syscall.ICANON | syscall.ISIG
	if err := ioctl(authTermSet, &m); err != nil {
		return nil, err
	}
	return func() error { return ioctl(authTermSet, &old) }, nil
}

type vaultCommand struct {
	path  string
	argv  []string
	input []byte
}

const (
	macVault   = "/usr/bin/security"
	linuxVault = "/usr/bin/secret-tool"
)

func authRequest(backend, action, p string, b []byte) (vaultCommand, error) {
	if authVar(p) == "" {
		return vaultCommand{}, errAuthUsage
	}
	if action == "write" && !validAuth(b) {
		return vaultCommand{}, errAuthFormat
	}
	switch backend {
	case linuxVault:
		attrs := []string{"application", authService, "provider", p}
		switch action {
		case "read":
			return vaultCommand{backend, append([]string{"lookup"}, attrs...), nil}, nil
		case "remove":
			return vaultCommand{backend, append([]string{"clear"}, attrs...), nil}, nil
		case "write":
			return vaultCommand{backend, append([]string{"store", "--label=dcl (" + p + ")"}, attrs...), bytes.Clone(b)}, nil
		}
	case macVault:
		attrs := []string{"-s", authService, "-a", p}
		switch action {
		case "read":
			return vaultCommand{backend, append([]string{"find-generic-password", "-w"}, attrs...), nil}, nil
		case "remove":
			return vaultCommand{backend, append([]string{"delete-generic-password"}, attrs...), nil}, nil
		case "write":
			// -X accepts hex password data. The security interactive parser accepts
			// one line of up to 4096 bytes. Only fixed identifiers and hex cross it.
			// Empty -T removes the default grant to /usr/bin/security.
			prefix := []byte("add-generic-password -U -s " + authService + " -a " + p + " -T \"\" -X ")
			line := make([]byte, len(prefix)+hex.EncodedLen(len(b))+1)
			copy(line, prefix)
			hex.Encode(line[len(prefix):], b)
			line[len(line)-1] = '\n'
			return vaultCommand{backend, []string{"-q", "-i"}, line}, nil
		}
	}
	return vaultCommand{}, errAuthUsage
}

// Do not propagate API keys or user-configured helper search paths.
func authSubprocessEnv() []string {
	env := []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	for _, name := range []string{"HOME", "USER", "LOGNAME", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "TMPDIR"} {
		if v, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+v)
		}
	}
	return env
}

type authOutput struct {
	data []byte
}

func (buf *authOutput) Write(b []byte) (int, error) {
	if len(buf.data)+len(b) > authLimit+2 {
		return 0, errAuthFormat
	}
	buf.data = append(buf.data, b...)
	return len(b), nil
}

type authHasOutput bool

func (buf *authHasOutput) Write(b []byte) (int, error) {
	if len(b) > 0 {
		*buf = true
	}
	return len(b), nil
}

func vaultExec(action, p string, b []byte) ([]byte, error) {
	req, e := authRequest(authHelper, action, p, b)
	if e != nil {
		return nil, e
	}
	defer clear(req.input)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, req.path, req.argv...)
	cmd.WaitDelay = 2 * time.Second
	cmd.Env = authSubprocessEnv()
	if len(req.input) != 0 {
		cmd.Stdin = bytes.NewReader(req.input)
	}
	var out authOutput
	var diag authHasOutput
	cmd.Stderr = &diag
	if action == "read" {
		cmd.Stdout = &out
	} else {
		cmd.Stdout = io.Discard
	}
	if e := cmd.Run(); e != nil {
		clear(out.data)
		var exit *exec.ExitError
		if action != "write" && errors.As(e, &exit) {
			code := exit.ExitCode()
			if (authHelper == macVault && code == 44) || (authHelper == linuxVault && code == 1 && !diag) {
				return nil, errAuthMissing
			}
		}
		return nil, errAuthStore
	}
	if action == "read" {
		// security prints one line, secret-tool returns the raw value to a pipe.
		if authHelper == macVault {
			out.data = stripAuthNL(out.data)
		}
		if !validAuth(out.data) {
			clear(out.data)
			return nil, errAuthFormat
		}
	}
	return out.data, nil
}

func (osVault) read(p string) ([]byte, error) { return vaultExec("read", p, nil) }
func (osVault) write(p string, b []byte) error {
	if _, e := vaultExec("write", p, b); e != nil {
		return e
	}
	if authHelper == macVault {
		// Interactive security can exit even after a command error. Verify via
		// the OS store, without copying plaintext into arguments or diagnostics.
		got, e := vaultExec("read", p, nil)
		defer clear(got)
		if e != nil || subtle.ConstantTimeCompare(got, b) != 1 {
			return errAuthStore
		}
	}
	return nil
}
func (osVault) remove(p string) error {
	_, e := vaultExec("remove", p, nil)
	return e
}
