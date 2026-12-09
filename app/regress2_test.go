package app_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/app"
)

func TestARunNeverRewritesTheProjectIndex(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"data": "one\n", "shinsoku.yml": "version: 1\ngates:\n  check:\n    steps:\n      - id: a\n        run: \"true\"\n"})
	commitAll(t, dir, ".shinsoku/\n")
	cli(t, newEnv(t, dir), "run")
	if err := os.Chtimes(filepath.Join(dir, "data"), timeAgo(), timeAgo()); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil {
		t.Fatal(err)
	}
	cli(t, newEnv(t, dir), "run")
	after, err := os.ReadFile(filepath.Join(dir, ".git", "index"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("the run rewrote .git/index (%v)", err)
	}
}

func TestAnIsolatedStepOfASubdirectoryProjectRunsInTheSameSubdirectory(t *testing.T) {
	repo := t.TempDir()
	writeTree(t, repo, map[string]string{"rootfile": "x\n", "sub/shinsoku.yml": "version: 1\ngates:\n  check:\n    steps:\n      - id: iso\n        run: test -f shinsoku.yml && test -f ../rootfile\n        isolate: worktree\n"})
	commitAll(t, repo, ".shinsoku/\n")
	r := cli(t, newEnv(t, filepath.Join(repo, "sub")), "run")
	if r.code != app.ExitOK {
		t.Fatalf("run: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
}

func timeAgo() time.Time { return time.Now().Add(-time.Hour) }
