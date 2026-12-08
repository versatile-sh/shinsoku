package app

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/versatile-sh/shinsoku/port"
)

const stateDir = ".shinsoku"

type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func liveOut(asJSON bool, stdout, stderr io.Writer) io.Writer {
	if asJSON {
		return stderr
	}
	return stdout
}

func plural(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

func usesIsolation(g port.Gate) bool {
	return slices.ContainsFunc(g.Steps, func(s port.Step) bool { return s.Isolate != "" })
}

func checkIsolation(ctx context.Context, env Env, g port.Gate, allowDirty bool) error {
	if !usesIsolation(g) {
		return nil
	}
	var ids []string
	for _, s := range g.Steps {
		if s.Isolate != "" {
			ids = append(ids, s.ID)
		}
	}
	git, ok := env.Registry.Repo.Head(ctx, env.Dir)
	if !ok || git.Head == "" {
		return fmt.Errorf("isolate: worktree on %s needs a git repository with a commit, and %s is not one (fix: git init and commit, or remove isolate)", strings.Join(ids, ", "), env.Dir)
	}
	if git.Dirty && !allowDirty {
		return fmt.Errorf("isolate: worktree on %s checks out HEAD, but the tree has uncommitted changes those steps would not see (fix: commit or stash them, or pass --allow-dirty to run HEAD anyway)", strings.Join(ids, ", "))
	}
	return nil
}

func short(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func shownPath(env Env, path string) string {
	if rel, err := filepath.Rel(env.Dir, path); err == nil {
		return rel
	}
	return path
}
