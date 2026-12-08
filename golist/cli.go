package golist

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/exec/local"
)

const stderrLines = 10

// CLI runs a command with Environ and returns its standard output.
// A failure carries the last lines of standard error.
type CLI struct {
	Environ []string
}

// Run implements Runner.
func (c CLI) Run(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	out, stderr, err := local.Output(ctx, c.Environ, dir, name, args...)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, lastLines(string(stderr), stderrLines))
	}
	return out, nil
}

// WithEnv returns a CLI whose environment also holds env, which wins over Environ.
func (c CLI) WithEnv(env map[string]string) Runner {
	out := slices.Clone(c.Environ)
	for _, k := range slices.Sorted(maps.Keys(env)) {
		out = slices.DeleteFunc(out, func(kv string) bool { return strings.HasPrefix(kv, k+"=") })
		out = append(out, k+"="+env[k])
	}
	return CLI{Environ: out}
}

func lastLines(text string, n int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
