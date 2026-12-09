// Package local executes steps on this machine: each command through a shell, output to the step log. On Unix a command
// runs in its own process group; on Windows in its own job object. Either way its whole process tree dies with the step.
package local

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/versatile-sh/shinsoku/core/envpat"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

const killGrace = 2 * time.Second

// Executor implements port.Executor; Environ is the environment every step inherits, Shell the shell that runs each command.
type Executor struct {
	Environ []string
	Shell   string
}

// Execute runs the commands of inv.Step in order and stops at the first failure; after each command, and on timeout or
// cancellation, it kills the command's whole process tree, so no background process outlives its step.
func (e Executor) Execute(ctx context.Context, inv port.Invocation) port.Outcome {
	out := port.Outcome{Status: schema.StatusPassed, ExitCode: 0}
	log, err := openLog(inv.Log)
	if err != nil {
		return failure(fmt.Sprintf("open log: %v", err))
	}
	defer log.Close()
	if err := os.MkdirAll(inv.TmpDir, 0o755); err != nil {
		return failure(fmt.Sprintf("create TMPDIR: %v", err))
	}
	if inv.Step.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeoutCause(ctx, inv.Step.Timeout, errTimeout)
		defer cancel()
	}
	env := e.env(inv)
	var stdin *os.File
	if inv.Step.Interactive {
		stdin = inv.Stdin
	}
	for _, command := range inv.Step.Run {
		fmt.Fprintf(log, "$ %s\n", command)
		usage, code, runErr := e.run(ctx, inv.Dir, env, command, log, stdin)
		out.UserCPU += usage.user
		out.SystemCPU += usage.sys
		out.PeakRSSKiB = max(out.PeakRSSKiB, usage.rssKiB)
		out.ExitCode = code
		if ctx.Err() != nil {
			out.Status, out.Reason = interrupted(ctx, inv.Step.Timeout)
			out.ExitCode = schema.NoExit
			fmt.Fprintf(log, "shinsoku: %s\n", out.Reason)
			return out
		}
		if runErr != nil {
			out.Status, out.Reason = schema.StatusFailed, runErr.Error()
			fmt.Fprintf(log, "shinsoku: %s\n", runErr)
			return out
		}
		if code != 0 {
			out.Status, out.Reason = schema.StatusFailed, fmt.Sprintf("%q exited %d", command, code)
			return out
		}
	}
	if err := os.RemoveAll(inv.TmpDir); err != nil {
		fmt.Fprintf(log, "shinsoku: remove TMPDIR: %v\n", err)
	}
	return out
}

func openLog(path string) (*os.File, error) {
	if runtime.GOOS != "windows" {
		return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	if _, err := f.Seek(0, io.SeekEnd); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

var errTimeout = errors.New("timeout")

type rusage struct {
	user, sys time.Duration
	rssKiB    int64
}

func (e Executor) env(inv port.Invocation) []string {
	env := slices.Clone(e.Environ)
	if inv.Step.EnvStrict {
		env = envpat.Strict(env, inv.Step.Declared, inv.Step.PassThrough)
	}
	env = tempEnv(env, inv.TmpDir)
	for k, v := range inv.Step.Env {
		env = setEnv(env, k, v)
	}
	for k, v := range inv.Env {
		env = setEnv(env, k, v)
	}
	return env
}

func setEnv(env []string, key, value string) []string {
	env = slices.DeleteFunc(env, func(kv string) bool {
		k, _, ok := strings.Cut(kv, "=")
		return ok && sameName(k, key)
	})
	return append(env, key+"="+value)
}

func interrupted(ctx context.Context, timeout time.Duration) (schema.Status, string) {
	if errors.Is(context.Cause(ctx), errTimeout) {
		return schema.StatusTimedOut, fmt.Sprintf("timed out after %s; process %s killed", timeout, treeName)
	}
	return schema.StatusCancelled, fmt.Sprintf("cancelled; process %s killed", treeName)
}

func failure(reason string) port.Outcome {
	return port.Outcome{Status: schema.StatusFailed, ExitCode: schema.NoExit, Reason: reason}
}

func shellCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, name, args...)
}

// Output runs name with args in dir under environ and returns its standard output and standard error.
func Output(ctx context.Context, environ []string, dir, name string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir, cmd.Env = dir, environ
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	return out, stderr.Bytes(), err
}

// Detached starts name with args in dir under environ, in a session of its own, with its output on out, and returns a
// channel closed when it exits; cancelling ctx does not stop it.
func Detached(ctx context.Context, environ []string, dir string, out *os.File, name string, args ...string) (<-chan struct{}, error) {
	cmd := exec.CommandContext(context.WithoutCancel(ctx), name, args...)
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr, cmd.SysProcAttr = dir, environ, out, out, detachedAttr()
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	return exited, nil
}
