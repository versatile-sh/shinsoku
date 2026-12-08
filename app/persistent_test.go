//go:build unix

package app_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

func TestATaskThatNeedsAPersistentTaskFailsBeforeAnythingRuns(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"shinsoku.json": `{"tasks": {"dev": {"command": "touch ran", "persistent": true}, "e2e": {"command": "touch ran", "dependsOn": ["dev"]}}}`})
	r := cli(t, newEnv(t, dir), "run")
	if r.code == 0 || !strings.Contains(r.stderr, `needs "dev", a persistent task`) {
		t.Fatalf("code %d\n%s", r.code, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
		t.Fatal("a task ran")
	}
}

func TestPersistentTasksNeedAsMuchConcurrencyAsThereAreOfThem(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"shinsoku.json": `{"tasks": {"a": {"command": "touch ran", "persistent": true}, "b": {"command": "touch ran", "persistent": true}}}`})
	r := cli(t, newEnv(t, dir), "run", "--concurrency", "1")
	if r.code == 0 || !strings.Contains(r.stderr, "2 persistent tasks") {
		t.Fatalf("code %d\n%s", r.code, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
		t.Fatal("a task ran")
	}
}

func TestAPersistentTaskIsNeverServedFromTheCache(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"shinsoku.json": `{"cache": {"agreements": 1}, "tasks": {"dev": {"command": "true", "persistent": true, "inputs": ["a.txt"], "outputs": []}}}`,
		"a.txt":         "a\n",
	})
	env := newEnv(t, dir)
	for range 3 {
		rep := runReport(t, cli(t, env, "run", "--json"))
		for _, s := range rep.Steps {
			if s.Cache != nil && s.Cache.Decision == "served" {
				t.Fatalf("a persistent task was served from the cache: %+v", s.Cache)
			}
		}
	}
}

func TestWithTasksStartTogetherAndStopTogetherOnCancel(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"web.up", "db.up"} {
		if err := syscall.Mkfifo(filepath.Join(dir, n), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeFiles(t, dir, map[string]string{"shinsoku.json": `{"tasks": {
  "web": {"command": "echo up > web.up; exec sleep 3600", "persistent": true, "with": ["db"]},
  "db": {"command": "echo up > db.up; exec sleep 3600", "persistent": true}
}}`})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var out, errOut bytes.Buffer
	code := make(chan int, 1)
	env := newEnv(t, dir)
	go func() { code <- app.Run(ctx, env, []string{"run", "web", "--concurrency", "2"}, &out, &errOut) }()
	for _, n := range []string{"web.up", "db.up"} {
		raw, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil || strings.TrimSpace(string(raw)) != "up" {
			t.Fatalf("%s: %v %q", n, err, raw)
		}
	}
	cancel()
	if got := <-code; got == 0 {
		t.Fatalf("a cancelled run exits 0\n%s", errOut.String())
	}
	if !strings.Contains(out.String()+errOut.String(), "CANCELLED") {
		t.Fatalf("output\n%s\n%s", out.String(), errOut.String())
	}
}
