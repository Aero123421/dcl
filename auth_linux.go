package main

import "syscall"

const (
	authTermGet = syscall.TCGETS
	authTermSet = syscall.TCSETS
	authBackend = "secret-service"
	authHelper  = linuxVault
)
