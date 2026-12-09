package app_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAStepRunsWithTheMemorySettingsOfTheShellThatStartedShinsoku(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the huge page setting is read from /proc on Linux")
	}
	status, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	i := strings.Index(string(status), "THP_enabled:")
	if i < 0 {
		t.Fatalf("/proc/self/status has no THP_enabled line:\n%s", status)
	}
	want, _, _ := strings.Cut(string(status[i:]), "\n")
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"shinsoku.yml": "version: 1\ngates:\n  check:\n    steps:\n      - id: s\n        run: grep THP_enabled /proc/self/status\n"})
	git(t, dir, "init", "-q", "-b", "main")
	r := cli(t, newEnv(t, dir), "run")
	logs, _ := filepath.Glob(filepath.Join(dir, ".shinsoku", "runs", "*", "steps", "s.log"))
	if len(logs) != 1 {
		t.Fatalf("no step log\n%s", r.stderr)
	}
	data, err := os.ReadFile(logs[0])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), want) {
		t.Fatalf("a step inherited a changed huge page setting:\n%s", data)
	}
}
