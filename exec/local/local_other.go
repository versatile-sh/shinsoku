//go:build !unix

// Package local executes steps on this machine; it needs a Unix system, so here every step fails.
package local

import (
	"bytes"
	"context"
	"os/exec"

	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

// Executor implements port.Executor; on this system it runs nothing.
type Executor struct {
	Environ []string
	Shell   string
}

// Execute fails every step: running its commands needs a Unix shell and process groups.
func (Executor) Execute(context.Context, port.Invocation) port.Outcome {
	return port.Outcome{Status: schema.StatusFailed, ExitCode: schema.NoExit, Reason: "local execution needs a Unix system"}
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
