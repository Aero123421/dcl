package main

import "syscall"

const (
	authTermGet = syscall.TIOCGETA
	authTermSet = syscall.TIOCSETA
	authBackend = "keychain"
	authHelper  = macVault
)
