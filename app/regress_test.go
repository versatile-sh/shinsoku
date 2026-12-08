package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTree(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if strings.HasPrefix(content, "#!") {
			mode = 0o755
		}
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
}

func TestKeptWorktreesAndStepTempDirsLiveOutsideTheProject(t *testing.T) {
	dir := isolatedRepo(t)
	rep := runReport(t, cli(t, newEnv(t, dir), "run", "--json"))
	broken := rep.Steps[1]
	if broken.Worktree == "" || strings.HasPrefix(broken.Worktree, dir) {
		t.Fatalf("kept worktree %q must be outside the project %s", broken.Worktree, dir)
	}
	yml := "version: 1\ngates:\n  check:\n    steps:\n      - id: tmp\n        run: 'case \"$TMPDIR\" in \"$PWD\"*) exit 9;; esac; test -d \"$TMPDIR\" && touch \"$TMPDIR/x\" && echo \"$TMPDIR\" > \"$PWD/tmpdir.txt\" && false'\n      - id: own\n        run: test \"$TMPDIR\" = /custom\n        env: {TMPDIR: /custom}\n"
	plain := t.TempDir()
	writeTree(t, plain, map[string]string{"shinsoku.yml": yml})
	r := cli(t, newEnv(t, plain), "run")
	if !strings.Contains(r.stdout, "FAIL     tmp") || strings.Contains(r.stdout, "exited 9") || !strings.Contains(r.stdout, "ok       own") {
		t.Fatalf("run: %s%s", r.stdout, r.stderr)
	}
	used, err := os.ReadFile(filepath.Join(plain, "tmpdir.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(hostPath(strings.TrimSpace(string(used)))); !os.IsNotExist(err) {
		t.Fatalf("the TMPDIR of a failed step must be removed without --keep-tmp: %v", err)
	}
	kept := cli(t, newEnv(t, plain), "run", "--keep-tmp")
	used, _ = os.ReadFile(filepath.Join(plain, "tmpdir.txt"))
	if _, err := os.Stat(hostPath(strings.TrimSpace(string(used)))); err != nil {
		t.Fatalf("--keep-tmp must keep it: %v\n%s", err, kept.stdout)
	}
}

func TestGateFilesNeverDirtyTheTree(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"shinsoku.yml": "version: 1\ngates:\n  check:\n    steps:\n      - id: a\n        run: \"true\"\n"})
	git(t, dir, "init", "-q")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "init")
	cli(t, newEnv(t, dir), "run")
	second := runReport(t, cli(t, newEnv(t, dir), "run", "--json"))
	if second.Git == nil || second.Git.Dirty || second.Git.Tree == "" {
		t.Fatalf("git %+v: .shinsoku must not dirty the tree, and the tree hash must be recorded", second.Git)
	}
}

func TestCommandNotFoundInAWorktreeNamesTheCleanCheckout(t *testing.T) {
	dir := isolatedRepo(t)
	if err := os.WriteFile(filepath.Join(dir, "shinsoku.yml"), []byte("version: 1\ngates:\n  check:\n    steps:\n      - id: iso\n        run: .bin/tool\n        isolate: worktree\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "commit", "-q", "-am", "tool")
	rep := runReport(t, cli(t, newEnv(t, dir), "run", "--json"))
	if s := rep.Steps[0]; s.ExitCode != 127 || !strings.Contains(s.Reason, "clean checkout of HEAD") {
		t.Fatalf("step %+v", s)
	}
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	writeTree(t, dir, files)
}
