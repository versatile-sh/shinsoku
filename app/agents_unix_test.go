//go:build unix

package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

func TestAgentGuidanceNeverWritesThroughASymlinkOutOfTheProject(t *testing.T) {
	dir, outside := t.TempDir(), t.TempDir()
	target := filepath.Join(outside, "AGENTS.md")
	writeFiles(t, outside, map[string]string{"AGENTS.md": "outside\n"})
	writeFiles(t, dir, map[string]string{"shinsoku.json": `{"agentGuidance": true, "tasks": {"t": {"command": "echo t"}}}`})
	if err := os.Symlink(target, filepath.Join(dir, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "init", "-q", "-b", "main")
	r := cli(t, newEnv(t, dir), "run")
	if r.code != app.ExitOK || strings.Count(r.stderr, "agentGuidance:") != 1 {
		t.Fatalf("run: exit %d\n%s", r.code, r.stderr)
	}
	if got := readFile(t, outside, "AGENTS.md"); got != "outside\n" {
		t.Fatalf("the file outside the project changed:\n%s", got)
	}
	if fi, err := os.Lstat(filepath.Join(dir, "AGENTS.md")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the symlink was replaced: %v", err)
	}
}
