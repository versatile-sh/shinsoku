//go:build unix

package local

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/versatile-sh/shinsoku/schema"
)

func (e Executor) run(ctx context.Context, dir string, env []string, command string, log, stdin *os.File) (rusage, int, error) {
	shell := e.Shell
	if shell == "" {
		shell = "/bin/sh"
	}
	cmd := exec.CommandContext(ctx, shell, "-c", command)
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = dir, env, log, log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	dieWithGate(cmd.SysProcAttr)
	if stdin != nil {
		cmd.Stdin = stdin
		if isTerminal(stdin) {
			takeTerminal(cmd.SysProcAttr, stdin)
			defer giveBackTerminal(stdin, syscall.Getpgrp())
		}
	}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = killGrace
	err := cmd.Run()
	if cmd.ProcessState == nil {
		return rusage{}, schema.NoExit, fmt.Errorf("start %s: %w", shell, err)
	}
	if kerr := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); kerr != nil && !errors.Is(kerr, syscall.ESRCH) {
		fmt.Fprintf(log, "shinsoku: kill the process group of %q: %v\n", command, kerr)
	}
	var u rusage
	if ru, ok := cmd.ProcessState.SysUsage().(*syscall.Rusage); ok {
		u = rusage{user: time.Duration(ru.Utime.Nano()), sys: time.Duration(ru.Stime.Nano()), rssKiB: maxRSSKiB(ru)}
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) && ctx.Err() == nil {
		return u, cmd.ProcessState.ExitCode(), err
	}
	return u, cmd.ProcessState.ExitCode(), nil
}
