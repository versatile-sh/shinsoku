//go:build unix

package app_test

import (
	"os"
	"path/filepath"
	"strconv"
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

func agentsProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"shinsoku.json": `{"agentGuidance": true, "tasks": {"t": {"command": "echo t"}}}`})
	git(t, dir, "init", "-q", "-b", "main")
	return dir
}

func TestAgentGuidanceWritesThroughALinkInsideTheProject(t *testing.T) {
	dir := agentsProject(t)
	writeFiles(t, dir, map[string]string{"docs/CLAUDE.md": "notes\n"})
	if err := os.Symlink(filepath.Join("docs", "CLAUDE.md"), filepath.Join(dir, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	if r := cli(t, newEnv(t, dir), "run"); r.code != app.ExitOK || strings.Contains(r.stderr, "agentGuidance:") {
		t.Fatalf("run: exit %d\n%s", r.code, r.stderr)
	}
	if fi, err := os.Lstat(filepath.Join(dir, "AGENTS.md")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the symlink was replaced: %v", err)
	}
	if got := readFile(t, dir, "docs/CLAUDE.md"); !strings.HasPrefix(got, "notes\n\n<!-- shinsoku agent guidance: start -->") {
		t.Fatalf("the link target holds:\n%s", got)
	}
}

func TestAgentGuidanceRemovesItsTemporaryFileWhenTheWriteFails(t *testing.T) {
	dir := agentsProject(t)
	tmp := filepath.Join(dir, "AGENTS.md.shinsoku-tmp")
	writeFiles(t, dir, map[string]string{"AGENTS.md.shinsoku-tmp": "stale\n"})
	if err := os.Chmod(tmp, 0o444); err != nil {
		t.Fatal(err)
	}
	if r := cli(t, newEnv(t, dir), "run"); r.code != app.ExitOK || strings.Count(r.stderr, "agentGuidance:") != 1 {
		t.Fatalf("run with a read-only temporary file: exit %d\n%s", r.code, r.stderr)
	}
	if _, err := os.Lstat(tmp); !os.IsNotExist(err) {
		t.Fatalf("the failed write left %s: %v", tmp, err)
	}
	if r := cli(t, newEnv(t, dir), "run"); r.code != app.ExitOK || strings.Contains(r.stderr, "agentGuidance:") {
		t.Fatalf("the next run: exit %d\n%s", r.code, r.stderr)
	}
	if got := readFile(t, dir, "AGENTS.md"); !strings.Contains(got, "<!-- shinsoku agent guidance: end -->") {
		t.Fatalf("AGENTS.md holds:\n%s", got)
	}
}

func TestAgentGuidanceFollowsAtMostEightLinksInARow(t *testing.T) {
	for _, c := range []struct {
		links int
		fails bool
	}{{8, false}, {9, true}} {
		dir := agentsProject(t)
		writeFiles(t, dir, map[string]string{"notes.md": "notes\n"})
		prev := "notes.md"
		for i := range c.links {
			name := "AGENTS.md"
			if i < c.links-1 {
				name = "hop" + strconv.Itoa(i) + ".md"
			}
			if err := os.Symlink(prev, filepath.Join(dir, name)); err != nil {
				t.Fatal(err)
			}
			prev = name
		}
		r := cli(t, newEnv(t, dir), "run")
		if r.code != app.ExitOK || strings.Contains(r.stderr, "links in a row") != c.fails {
			t.Fatalf("%d links: exit %d\n%s", c.links, r.code, r.stderr)
		}
		if got := readFile(t, dir, "notes.md"); strings.Contains(got, "shinsoku agent guidance: start") == c.fails {
			t.Fatalf("%d links: notes.md holds:\n%s", c.links, got)
		}
	}
}
