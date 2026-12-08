//go:build unix && !linux

package local

import (
	"context"
	"os"
	"os/exec"
	"syscall"
)

const guardScript = `trap '' HUP INT QUIT TERM TSTP TTIN TTOU; echo; read -r line; kill -KILL 0`

func dieWithGate(*syscall.SysProcAttr) {}

func startGuard(ctx context.Context) (int, func()) {
	lifeR, lifeW, err := os.Pipe()
	if err != nil {
		return 0, func() {}
	}
	readyR, readyW, err := os.Pipe()
	if err != nil {
		lifeR.Close()
		lifeW.Close()
		return 0, func() {}
	}
	guard := exec.CommandContext(context.WithoutCancel(ctx), "/bin/sh", "-c", guardScript)
	guard.Stdin, guard.Stdout = lifeR, readyW
	guard.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	err = guard.Start()
	lifeR.Close()
	readyW.Close()
	if err != nil {
		lifeW.Close()
		readyR.Close()
		return 0, func() {}
	}
	stop := func() {
		_ = guard.Process.Kill()
		_ = guard.Wait()
		lifeW.Close()
	}
	_, err = readyR.Read(make([]byte, 1))
	readyR.Close()
	if err != nil {
		stop()
		return 0, func() {}
	}
	return guard.Process.Pid, stop
}
