package app_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/gitrepo"
	"github.com/versatile-sh/shinsoku/schema"
)

func TestAnInputEditedWithItsSizeAndModifiedTimeKeptIsNeverServedThroughTheInProcessRead(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Fatalf("this test runs the go tool, which is not on PATH: %v", err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"shinsoku.yml": "version: 1\ngates:\n  check:\n    cache: {agreements: 1}\n    steps:\n      - id: s\n        run: grep -q aaaa a.txt\n        go: {packages: [\"./...\"]}\n",
		"go.mod":       "module example.com/m\n\ngo 1.21\n",
		"p/p.go":       "package p\n",
		".gitignore":   ".shinsoku/\n",
		"a.txt":        "aaaa\n",
	})
	time.Sleep(2100 * time.Millisecond)
	git(t, dir, "init", "-q", "-b", "main")
	commitChange(t, dir, "init")
	env := newEnv(t, dir, "GOTOOLCHAIN=local", "GOFLAGS=", "GOWORK=off")
	env.Environ = slices.DeleteFunc(env.Environ, func(kv string) bool {
		return strings.HasPrefix(kv, "GIT_") && !strings.HasPrefix(kv, "GIT_CONFIG_")
	})
	env.Registry.Repo = gitrepo.Repo{Now: env.Now, Environ: env.Environ}
	if got := cacheDecisions(runReport(t, cli(t, env, "run", "--json")))["s"]; got != "absent/passed" {
		t.Fatalf("first run: %s", got)
	}
	writeFiles(t, dir, map[string]string{"NOTES.md": "notes\n"})
	commitChange(t, dir, "notes")
	bin := t.TempDir()
	writeFiles(t, bin, map[string]string{"git": "#!/bin/sh\nexit 1\n"})
	if err := os.Chmod(filepath.Join(bin, "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, want := range []string{"shadow/passed", "served/cached"} {
		r := cli(t, env, "run", "--json")
		if got := cacheDecisions(runReport(t, r))["s"]; got != want {
			t.Fatalf("got %s, want %s: with git failing, only the in-process read can prove the tree\n%s", got, want, r.stderr)
		}
	}
	file := filepath.Join(dir, "a.txt")
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	writeFiles(t, dir, map[string]string{"a.txt": "bbbb\n"})
	if err := os.Chtimes(file, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	r := cli(t, env, "run", "--json")
	rep := runReport(t, r)
	if got := cacheDecisions(rep)["s"]; got != schema.CacheShadow+"/"+string(schema.StatusFailed) {
		t.Fatalf("an edit that kept the size and the modified time must change the tree, so the step runs and fails, got %s\n%s", got, r.stderr)
	}
}
