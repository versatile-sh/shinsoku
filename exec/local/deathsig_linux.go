package local

import "syscall"

func dieWithGate(attr *syscall.SysProcAttr) {
	attr.Pdeathsig = syscall.SIGKILL
}

func guardGroup(int) func() { return func() {} }
