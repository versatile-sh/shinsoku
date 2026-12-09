package app_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

func TestDaemonCleanNeverFollowsALinkOutOfTheProject(t *testing.T) {
	env, root := daemonEnv(t)
	outside := t.TempDir()
	writeFiles(t, outside, map[string]string{"cache/replay/k.json": "{}"})
	if err := os.Symlink(outside, filepath.Join(root, ".shinsoku")); err != nil {
		t.Fatal(err)
	}
	r := cli(t, env, "daemon", "clean")
	if r.code == app.ExitOK {
		t.Fatalf("clean through a link out of the project: exit 0\n%s", r.stdout)
	}
	if got := readFile(t, outside, "cache/replay/k.json"); got != "{}" {
		t.Fatalf("the record outside the project changed: %q", got)
	}
}

func TestDaemonCleanRemovesTheRecordsThroughALinkInsideTheProject(t *testing.T) {
	env, root := daemonEnv(t)
	writeFiles(t, root, map[string]string{"state/cache/replay/k.json": "{}"})
	if err := os.Symlink("state", filepath.Join(root, ".shinsoku")); err != nil {
		t.Fatal(err)
	}
	if r := cli(t, env, "daemon", "clean"); r.code != app.ExitOK {
		t.Fatalf("clean: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(root, "state", "cache", "replay")); !os.IsNotExist(err) {
		t.Fatalf("clean left the records: %v", err)
	}
}
