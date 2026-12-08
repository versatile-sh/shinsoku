//go:build linux

package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/daemon"
)

func recordingFixture(t *testing.T, quiet time.Duration) (Env, runOptions) {
	t.Helper()
	base, _ := filepath.EvalSymlinks(t.TempDir())
	root := filepath.Join(base, "repo")
	environ := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + filepath.Join(base, "home"), "XDG_RUNTIME_DIR=" + filepath.Join(base, "run"), "GIT_CONFIG_NOSYSTEM=1", "LANG=C"}
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("git", "init", "-q", "-b", "main")
	cmd.Dir, cmd.Env = root, environ
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- daemon.Serve(ctx, daemon.Options{Root: root, Version: Version, Environ: environ, Quiet: quiet, Now: time.Now})
	}()
	t.Cleanup(func() { cancel(); <-done })
	sock, _ := daemon.SocketPath(environ, root, Version)
	for range 500 {
		if daemon.Ask(sock, Version).Known {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(60 * time.Millisecond)
	session := daemon.OpenIn(root, []string{"run"}, environ, Version, time.Now)
	return Env{Dir: root, Environ: environ, Session: session, Now: time.Now}, runOptions{}
}

func TestARunStartedWhileTheTreeWasStillRecordsNothing(t *testing.T) {
	env, o := recordingFixture(t, time.Hour)
	if env.Session == nil || env.Session.Quiet() {
		t.Fatal("the fixture daemon must answer and not be quiet")
	}
	if startRecording(env, o) != nil {
		t.Fatal("a run that cannot keep a record must not collect one")
	}
}

func TestARunStartedAfterTheTreeWasQuietRecords(t *testing.T) {
	env, o := recordingFixture(t, 20*time.Millisecond)
	if !env.Session.Quiet() {
		t.Fatal("the fixture daemon must be quiet")
	}
	if startRecording(env, o) == nil {
		t.Fatal("a quiet run must collect its record")
	}
}
