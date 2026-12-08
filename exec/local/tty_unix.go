//go:build unix

package local

import (
	"os"
	"os/signal"
	"syscall"
	"unsafe"
)

func isTerminal(f *os.File) bool {
	var t syscall.Termios
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), getAttr, uintptr(unsafe.Pointer(&t)))
	return e == 0
}

func takeTerminal(attr *syscall.SysProcAttr, tty *os.File) {
	attr.Foreground, attr.Ctty = true, int(tty.Fd())
}

func giveBackTerminal(tty *os.File, pgid int) {
	signal.Ignore(syscall.SIGTTOU)
	defer signal.Reset(syscall.SIGTTOU)
	_, _, _ = syscall.Syscall(syscall.SYS_IOCTL, tty.Fd(), syscall.TIOCSPGRP, uintptr(unsafe.Pointer(&pgid)))
}
