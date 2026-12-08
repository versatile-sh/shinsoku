//go:build linux

package main

import "syscall"

const prSetTHPDisable = 41

func smallPages() {
	_, _, _ = syscall.RawSyscall(syscall.SYS_PRCTL, prSetTHPDisable, 1, 0)
}
