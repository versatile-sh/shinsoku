//go:build !linux

package app

import "syscall"

func detached() *syscall.SysProcAttr { return nil }
