//go:build !windows && !darwin && !linux

package main

import "os"

const authBackend = "unavailable"

var authSignals = []os.Signal{os.Interrupt}

type osVault struct{}

func (osVault) read(string) ([]byte, error)     { return nil, errAuthStore }
func (osVault) write(string, []byte) error      { return errAuthStore }
func (osVault) remove(string) error             { return errAuthStore }
func authNoEcho(*os.File) (func() error, error) { return nil, errAuthTTY }
