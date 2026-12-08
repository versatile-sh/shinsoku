package local

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"github.com/versatile-sh/shinsoku/schema"
)

func (e Executor) run(ctx context.Context, dir string, env []string, command string, log, stdin *os.File) (rusage, int, error) {
	name, args, line := e.shell(command)
	j, err := newJob()
	if err != nil {
		return rusage{}, schema.NoExit, fmt.Errorf("start %s: %w", name, err)
	}
	defer j.close()
	cmd := shellCommand(ctx, name, args...)
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = dir, env, log, log
	if stdin != nil {
		cmd.Stdin = stdin
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: line, CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP | createSuspended}
	cmd.Cancel = j.terminate
	cmd.WaitDelay = killGrace
	if err := cmd.Start(); err != nil {
		return rusage{}, schema.NoExit, fmt.Errorf("start %s: %w", name, err)
	}
	if err := j.adopt(cmd.Process.Pid); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return rusage{}, schema.NoExit, fmt.Errorf("start %s: %w", name, err)
	}
	err = cmd.Wait()
	if kerr := j.terminate(); kerr != nil {
		fmt.Fprintf(log, "shinsoku: kill the process tree of %q: %v\n", command, kerr)
	}
	u, code := j.usage(), schema.NoExit
	if cmd.ProcessState != nil {
		code = cmd.ProcessState.ExitCode()
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) && ctx.Err() == nil {
		return u, code, err
	}
	return u, code, nil
}

func (e Executor) shell(command string) (string, []string, string) {
	if e.Shell != "" {
		return e.Shell, []string{"-c", command}, ""
	}
	if sh, err := exec.LookPath("sh"); err == nil {
		return sh, []string{"-c", command}, ""
	}
	name := "cmd.exe"
	if found, err := exec.LookPath("cmd"); err == nil {
		name = found
	}
	return name, []string{"/d", "/s", "/c", command}, syscall.EscapeArg(name) + ` /d /s /c "` + command + `"`
}
