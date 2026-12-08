package local

import (
	"context"
	"syscall"
)

func dieWithGate(attr *syscall.SysProcAttr) {
	attr.Pdeathsig = syscall.SIGKILL
}

func startGuard(context.Context) (int, func()) { return 0, func() {} }
