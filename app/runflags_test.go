package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

const flagsProject = `version: 1
gates:
  check:
    steps:
      - id: a
        run: echo a
      - id: b
        run: echo b
        needs: [a]
`

func flagsEnv(t *testing.T, files map[string]string) app.Env {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, files)
	return newEnv(t, dir)
}

func TestTheConcurrencyKeySetsTheJobsAndTheFlagWins(t *testing.T) {
	file := map[string]string{"shinsoku.json": `{"concurrency": "1", "tasks": {"a": {"command": "echo a"}, "b": {"command": "echo b"}}}`}
	if r := cli(t, flagsEnv(t, file), "run"); r.code != app.ExitOK || !strings.Contains(r.stdout, ", 1 jobs") {
		t.Fatalf("key: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if r := cli(t, flagsEnv(t, file), "run", "--concurrency=3"); r.code != app.ExitOK || !strings.Contains(r.stdout, ", 3 jobs") {
		t.Fatalf("flag: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	bad := map[string]string{"shinsoku.json": `{"concurrency": "0", "tasks": {"a": {"command": "echo a"}}}`}
	if r := cli(t, flagsEnv(t, bad), "run"); r.code != app.ExitUsage || !strings.Contains(r.stderr, `concurrency of the configuration: "0"`) {
		t.Fatalf("bad key: %d %s", r.code, r.stderr)
	}
}

func TestParallelRunsTheNamedTaskWithoutItsNeedsAndSaysItIsDeprecated(t *testing.T) {
	r := cli(t, flagsEnv(t, map[string]string{"shinsoku.yml": flagsProject}), "run", "b", "--parallel", "--concurrency=1")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, "check: 1 steps") || strings.Contains(r.stdout, "start    a") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if strings.Count(r.stderr, "--parallel is deprecated") != 1 {
		t.Fatalf("deprecation line:\n%s", r.stderr)
	}
}

func TestDaemonFlagsAreIgnoredWithOneLineEach(t *testing.T) {
	r := cli(t, flagsEnv(t, map[string]string{"shinsoku.yml": flagsProject}), "run", "--no-daemon")
	if r.code != app.ExitOK || strings.Count(r.stderr, "--no-daemon is deprecated and ignored") != 1 || !strings.Contains(r.stdout, "check: 2 steps") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
}

func TestGlobalDepsReachTheKey(t *testing.T) {
	p := envProjectWith(t)
	key := func(content string, flags ...string) string {
		t.Helper()
		writeFiles(t, p.dir, map[string]string{".env": content})
		return planKeys2(t, p, flags...)
	}
	if key("A=1") != key("A=2") {
		t.Fatal("a file outside the inputs changed the key without --global-deps")
	}
	if key("A=1", "--global-deps=.env") == key("A=2", "--global-deps=.env") {
		t.Fatal("a --global-deps file changed and the key did not")
	}
}

func TestFrameworkInferenceFalseDeclaresNoFrameworkPrefix(t *testing.T) {
	p := envProjectWith(t, "VITE_KEY=1")
	writeFiles(t, p.dir, map[string]string{"package.json": `{"devDependencies": {"vite": "5.0.0"}}`})
	if r := cli(t, p.env, "run", "--env-mode=strict", "--framework-inference=false"); r.code != app.ExitOK {
		t.Fatalf("%d %s %s", r.code, r.stdout, r.stderr)
	}
	seen, err := os.ReadFile(filepath.Join(p.dir, "seen.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(seen), "VITE_KEY") {
		t.Errorf("an inferred prefix was declared:\n%s", seen)
	}
}
