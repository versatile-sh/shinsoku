package playwright

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
)

type execRunner struct{}

// Exec runs npx on this machine and returns its standard output.
// Output is returned even when npx exits non-zero; any other program name is rejected.
func Exec() Runner { return execRunner{} }

func (execRunner) Run(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	if name != "npx" {
		return nil, fmt.Errorf("%w: %s", ErrInvalidInput, name)
	}
	cmd := exec.CommandContext(ctx, "npx")
	cmd.Args = append([]string{"npx"}, args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		text := tail(stderr.String(), 10)
		if text == "" {
			return out, fmt.Errorf("%s: %w", name, err)
		}
		return out, fmt.Errorf("%s: %w: %s", name, err, text)
	}
	return out, nil
}

func tail(text string, n int) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}
