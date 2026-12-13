package main

import (
	"bytes"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	authBackend      = "credential-manager"
	credGeneric      = 1
	credLocalMachine = 2
)

var (
	authSignals    = []os.Signal{os.Interrupt, syscall.SIGTERM}
	authAdvapi     = syscall.NewLazyDLL("advapi32.dll")
	authWrite      = authAdvapi.NewProc("CredWriteW")
	authReadWin    = authAdvapi.NewProc("CredReadW")
	authRemove     = authAdvapi.NewProc("CredDeleteW")
	authFree       = authAdvapi.NewProc("CredFree")
	authSetConsole = syscall.NewLazyDLL("kernel32.dll").NewProc("SetConsoleMode")
)

type osVault struct{}

// CREDENTIALW. Generic credential blobs contain the exact ASCII bytes of
// the application-defined value. CRED_PERSIST_LOCAL_MACHINE scopes the
// item to this account and machine across logon sessions.
type authCredential struct {
	Flags, Type             uint32
	TargetName, Comment     *uint16
	LastWritten             syscall.Filetime
	CredentialBlobSize      uint32
	CredentialBlob          *byte
	Persist, AttributeCount uint32
	Attributes              uintptr
	TargetAlias, UserName   *uint16
}

func authWinTarget(p string) (*uint16, error) {
	if authVar(p) == "" {
		return nil, errAuthUsage
	}
	return syscall.UTF16PtrFromString(authService + "/" + p)
}
func (osVault) read(p string) ([]byte, error) {
	target, e := authWinTarget(p)
	if e != nil {
		return nil, e
	}
	var cred *authCredential
	ok, _, err := authReadWin.Call(uintptr(unsafe.Pointer(target)), credGeneric, 0, uintptr(unsafe.Pointer(&cred)))
	runtime.KeepAlive(target)
	if ok == 0 {
		if err == syscall.ERROR_NOT_FOUND {
			return nil, errAuthMissing
		}
		return nil, errAuthStore
	}
	if cred == nil {
		return nil, errAuthStore
	}
	defer authFree.Call(uintptr(unsafe.Pointer(cred)))
	if cred.Type != credGeneric || cred.CredentialBlobSize > authLimit || cred.CredentialBlobSize == 0 || cred.CredentialBlob == nil {
		return nil, errAuthFormat
	}
	data := unsafe.Slice(cred.CredentialBlob, int(cred.CredentialBlobSize))
	defer clear(data)
	return bytes.Clone(data), nil
}
func (osVault) write(p string, b []byte) error {
	target, e := authWinTarget(p)
	if e != nil {
		return e
	}
	if !validAuth(b) {
		return errAuthFormat
	}
	user, _ := syscall.UTF16PtrFromString(p)
	cred := authCredential{Type: credGeneric, TargetName: target, UserName: user,
		CredentialBlob: &b[0], CredentialBlobSize: uint32(len(b)), Persist: credLocalMachine}
	ok, _, _ := authWrite.Call(uintptr(unsafe.Pointer(&cred)), 0)
	runtime.KeepAlive(&cred)
	if ok == 0 {
		return errAuthStore
	}
	return nil
}
func (osVault) remove(p string) error {
	target, e := authWinTarget(p)
	if e != nil {
		return e
	}
	ok, _, err := authRemove.Call(uintptr(unsafe.Pointer(target)), credGeneric, 0)
	runtime.KeepAlive(target)
	if ok == 0 {
		if err == syscall.ERROR_NOT_FOUND {
			return errAuthMissing
		}
		return errAuthStore
	}
	return nil
}

func authNoEcho(f *os.File) (func() error, error) {
	const echo = 0x4
	const line = 0x2
	handle := syscall.Handle(f.Fd())
	var old uint32
	if e := syscall.GetConsoleMode(handle, &old); e != nil {
		return nil, e
	}
	set := func(v uint32) error {
		ok, _, err := authSetConsole.Call(uintptr(handle), uintptr(v))
		if ok == 0 {
			return err
		}
		return nil
	}
	if e := set((old &^ echo) | line); e != nil {
		return nil, e
	}
	return func() error { return set(old) }, nil
}
