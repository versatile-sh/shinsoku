package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

func TestContinueAlwaysRunsTheTaskWhoseNeedFailed(t *testing.T) {
	dir := t.TempDir()
	yml := "version: 1\ngates:\n  check:\n    steps:\n      - id: a\n        run: exit 4\n      - id: b\n        run: echo b\n        needs: [a]\n"
	if err := os.WriteFile(filepath.Join(dir, "shinsoku.yml"), []byte(yml), 0o644); err != nil {
		t.Fatal(err)
	}
	r := cli(t, newEnv(t, dir), "run", "--continue=always")
	if r.code != app.ExitFail || !strings.Contains(r.stdout, "FAIL     a") || !strings.Contains(r.stdout, "ok       b") || strings.Contains(r.stdout, "skipped  b") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
}
