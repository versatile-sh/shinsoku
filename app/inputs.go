package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"os/exec"
	"slices"
	"strings"

	"github.com/versatile-sh/gate-engine/port"
)

func inputsHash(ctx context.Context, env Env, g port.Gate) string {
	sum := sha256.New()
	for _, cmd := range []*exec.Cmd{
		exec.CommandContext(ctx, "go", "version"),
		exec.CommandContext(ctx, "go", "env", "GOOS", "GOARCH", "GOFLAGS", "CGO_ENABLED", "GOEXPERIMENT", "GOTOOLCHAIN"),
	} {
		cmd.Dir, cmd.Env = env.Dir, env.Environ
		out, err := cmd.Output()
		if err != nil {
			out = []byte("unavailable\n")
		}
		fmt.Fprintf(sum, "%s\n%s", strings.Join(cmd.Args, " "), out)
	}
	for _, s := range g.Steps {
		for _, k := range slices.Sorted(maps.Keys(s.Env)) {
			fmt.Fprintf(sum, "env %q %q %q\n", s.ID, k, s.Env[k])
		}
	}
	return "sha256-" + hex.EncodeToString(sum.Sum(nil))
}
