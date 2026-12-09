package app_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

func TestDaemonHelperMain(t *testing.T) {
	if os.Getenv("SHINSOKU_DAEMON_HELPER") != "1" {
		return
	}
	i := slices.Index(os.Args, "--")
	os.Exit(app.Main(os.Args[i+1:], os.Stdout, os.Stderr))
}

func daemonEnv(t *testing.T) (app.Env, string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(base, "tree")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	environ := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + base, "XDG_RUNTIME_DIR=" + filepath.Join(base, "run"), "SHINSOKU_DAEMON_HELPER=1", "LANG=C"}
	env := app.Env{Dir: root, Environ: environ, CPUs: 2, Registry: app.DefaultRegistry(environ), Self: []string{exe, "-test.run=^TestDaemonHelperMain$", "--"}}
	t.Cleanup(func() { cli(t, env, "daemon", "stop") })
	return env, root
}

func TestDaemonStartRestartLogsAndClean(t *testing.T) {
	env, root := daemonEnv(t)
	if r := cli(t, env, "daemon", "logs"); r.code != app.ExitFail || !strings.Contains(r.stdout, "no daemon log") {
		t.Fatalf("logs before start: exit %d\n%s", r.code, r.stdout)
	}
	r := cli(t, env, "daemon", "start", "--idle", "1m")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, "started the daemon of "+root) {
		t.Fatalf("start: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	status := cli(t, env, "daemon", "status")
	if status.code != app.ExitOK || !strings.Contains(status.stdout, root) {
		t.Fatalf("status after start: exit %d\n%s", status.code, status.stdout)
	}
	if again := cli(t, env, "daemon", "start"); again.code != app.ExitOK || !strings.Contains(again.stdout, "already runs") {
		t.Fatalf("a second start: exit %d\n%s%s", again.code, again.stdout, again.stderr)
	}
	if info := cli(t, env, "info"); !strings.Contains(info.stdout, "daemon: running, pid ") {
		t.Fatalf("info with a daemon:\n%s", info.stdout)
	}
	if logs := cli(t, env, "daemon", "logs"); logs.code != app.ExitOK || !strings.Contains(logs.stdout, "shinsoku daemon: watching "+root) {
		t.Fatalf("logs: exit %d\n%s", logs.code, logs.stdout)
	}
	path := cli(t, env, "daemon", "logs", "--path")
	logFile := strings.TrimSpace(path.stdout)
	if path.code != app.ExitOK || !strings.HasSuffix(logFile, ".log") || !strings.HasPrefix(logFile, env.Environ[2][len("XDG_RUNTIME_DIR="):]) {
		t.Fatalf("logs --path: exit %d %q", path.code, path.stdout)
	}
	if r := cli(t, env, "daemon", "restart"); r.code != app.ExitOK || !strings.Contains(r.stdout, "started the daemon") {
		t.Fatalf("restart: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if after := cli(t, env, "daemon", "status"); after.code != app.ExitOK || after.stdout == status.stdout {
		t.Fatalf("status after restart: exit %d\n%s", after.code, after.stdout)
	}
	replay := filepath.Join(root, ".shinsoku", "cache", "replay")
	writeFiles(t, root, map[string]string{".shinsoku/cache/replay/k.json": "{}"})
	if r := cli(t, env, "daemon", "clean"); r.code != app.ExitOK || !strings.Contains(r.stdout, "removed the daemon state") {
		t.Fatalf("clean: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if r := cli(t, env, "daemon", "status"); r.code != app.ExitFail {
		t.Fatalf("status after clean: exit %d\n%s", r.code, r.stdout)
	}
	for _, gone := range []string{logFile, replay} {
		if _, err := os.Stat(gone); !os.IsNotExist(err) {
			t.Fatalf("clean left %s: %v", gone, err)
		}
	}
	if r := cli(t, env, "daemon", "status", "--path"); r.code != app.ExitUsage {
		t.Fatalf("status --path: exit %d", r.code)
	}
}

func TestDaemonStartIsRefusedWhenTheDaemonIsOff(t *testing.T) {
	env, _ := daemonEnv(t)
	env.Environ = append(env.Environ, "SHINSOKU_DAEMON=off")
	if r := cli(t, env, "daemon", "start"); r.code != app.ExitUsage || !strings.Contains(r.stderr, "the daemon is off") {
		t.Fatalf("start when off: exit %d\n%s", r.code, r.stderr)
	}
}
