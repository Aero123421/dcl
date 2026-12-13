package main

import (
	"fmt"
	"os"
	"syscall"
	"testing"
	"unsafe"
)

// Use a disposable PTY pair. Never change the terminal running the tests.
func TestAuthHiddenTerminal(t *testing.T) {
	master, e := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if e != nil {
		t.Skip("PTY unavailable")
	}
	defer master.Close()
	ioctl := func(f *os.File, cmd uintptr, arg unsafe.Pointer) {
		t.Helper()
		if _, _, no := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), cmd, uintptr(arg)); no != 0 {
			t.Fatal(no)
		}
	}
	var n, unlock uint32
	ioctl(master, syscall.TIOCSPTLCK, unsafe.Pointer(&unlock))
	ioctl(master, syscall.TIOCGPTN, unsafe.Pointer(&n))
	slave, e := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if e != nil {
		t.Skip("no PTY slave available")
	}
	defer slave.Close()
	var before, during, after syscall.Termios
	ioctl(slave, syscall.TCGETS, unsafe.Pointer(&before))
	restore, e := authNoEcho(slave)
	if e != nil {
		t.Fatal(e)
	}
	ioctl(slave, syscall.TCGETS, unsafe.Pointer(&during))
	if during.Lflag&(syscall.ECHO|syscall.ECHONL) != 0 {
		t.Fatal("terminal echo still enabled")
	}
	if err := restore(); err != nil {
		t.Fatal(err)
	}
	ioctl(slave, syscall.TCGETS, unsafe.Pointer(&after))
	if before != after {
		t.Fatal("terminal mode not restored")
	}
}
