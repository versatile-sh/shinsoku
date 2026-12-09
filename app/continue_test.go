package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const diamond = "version: 1\ngates:\n  check:\n    steps:\n" +
	"      - id: base\n        run: exit 3\n" +
	"      - id: left\n        run: echo left\n        needs: [base]\n" +
	"      - id: right\n        run: echo right\n        needs: [base]\n" +
	"      - id: top\n        run: echo top\n        needs: [left, right]\n"

func continueProject(t *testing.T, yml string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "shinsoku.yml"), []byte(yml), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestEachContinueValueOnADiamondWhoseBaseFails(t *testing.T) {
	dir := continueProject(t, diamond)
	for _, c := range []struct {
		flag string
		ran  bool
	}{{"--continue=never", false}, {"--continue=dependencies-successful", false}, {"--continue", false}, {"--continue=always", true}} {
		r := cli(t, newEnv(t, dir), "run", c.flag)
		if r.code != 3 || !strings.Contains(r.stdout, "FAIL     base") {
			t.Fatalf("%s: exit %d, want the exit code of base\n%s%s", c.flag, r.code, r.stdout, r.stderr)
		}
		for _, id := range []string{"left", "right", "top"} {
			if ran := strings.Contains(r.stdout, "ok       "+id); ran != c.ran {
				t.Errorf("%s: %s ran %t, want %t\n%s", c.flag, id, ran, c.ran, r.stdout)
			}
		}
	}
}

func TestARunExitsWithTheHighestExitCodeOfItsFailedTasks(t *testing.T) {
	dir := continueProject(t, "version: 1\ngates:\n  check:\n    steps:\n      - id: a\n        run: exit 3\n      - id: b\n        run: exit 5\n      - id: c\n        run: \"false\"\n")
	if r := cli(t, newEnv(t, dir), "run", "--continue"); r.code != 5 {
		t.Fatalf("exit %d, want 5\n%s%s", r.code, r.stdout, r.stderr)
	}
}
