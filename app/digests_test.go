package app_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/schema"
)

func TestAnInputEditedWithItsSizeAndModifiedTimeKeptIsNeverServedFromTheKeptDigests(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("digests are kept only where a file change time is read; Windows rehashes every input")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"shinsoku.yml": "version: 1\ngates:\n  check:\n    cache: {agreements: 1}\n    steps:\n      - id: s\n        run: grep -q aaaa a.txt\n        inputs: [a.txt]\n",
		".gitignore":   ".shinsoku/\n",
		"a.txt":        "aaaa\n",
	})
	git(t, dir, "init", "-q", "-b", "main")
	commitChange(t, dir, "init")
	time.Sleep(2100 * time.Millisecond)
	env := newEnv(t, dir)
	if got := cacheDecisions(runReport(t, cli(t, env, "run", "--json")))["s"]; got != "absent/passed" {
		t.Fatalf("first run: %s", got)
	}
	writeFiles(t, dir, map[string]string{"NOTES.md": "notes\n"})
	commitChange(t, dir, "notes")
	for _, want := range []string{"shadow/passed", "served/cached"} {
		r := cli(t, env, "run", "--json")
		if got := cacheDecisions(runReport(t, r))["s"]; got != want {
			t.Fatalf("got %s, want %s\n%s", got, want, r.stderr)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, ".shinsoku", "cache", "digests")); err != nil {
		t.Fatalf("the digests of an aged input were not kept: %v", err)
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
	if got := cacheDecisions(runReport(t, r))["s"]; got == schema.CacheServed+"/"+string(schema.StatusCached) {
		t.Fatalf("an edit that kept the size and the modified time was served from the kept digests\n%s", r.stderr)
	}
}
