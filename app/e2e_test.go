package app_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/versatile-sh/gate-engine/app"
)

var tinyModule = map[string]string{
	"go.mod":      "module example.com/tiny\n\ngo 1.21\n",
	"gate.yml":    "version: 1\ngates:\n  check:\n    steps:\n      - id: test\n        run: go test -count=1 ./...\n        split: {by: gotest, target: 200ms, flags: \"-count=1\"}\n",
	".gitignore":  ".gate/\n",
	"a/a.go":      "package a\n\nfunc Double(n int) int { return 2 * n }\n",
	"a/a_test.go": "package a\n\nimport \"testing\"\n\nfunc TestDouble(t *testing.T) {\n\tif Double(2) != 4 {\n\t\tt.Fatal(Double(2))\n\t}\n}\n\nfunc TestTable(t *testing.T) {\n\tfor _, n := range []int{1, 2} {\n\t\tt.Run(\"n\", func(t *testing.T) {\n\t\t\tif Double(n) != n+n {\n\t\t\t\tt.Fatal(n)\n\t\t\t}\n\t\t})\n\t}\n}\n",
	"b/b_test.go": "package b\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestSlow(t *testing.T) { time.Sleep(400 * time.Millisecond) }\n\nfunc TestQuick(t *testing.T) {}\n",
	"c/c_test.go": "package c\n\nimport \"testing\"\n\nfunc TestC(t *testing.T) {}\n\nfunc TestSkipped(t *testing.T) { t.Skip(\"not here\") }\n",
}

func TestRealGoModuleSplitRunMatchesTheSerialRun(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Fatalf("this test runs the go tool, which is not on PATH: %v", err)
	}
	dir := t.TempDir()
	for name, content := range tinyModule {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	commitAll(t, dir, ".gate/\n")
	env := newEnv(t, dir, "GOTOOLCHAIN=local", "GOFLAGS=", "GOWORK=off")
	serial := gate(t, env, "run", "--serial", "--label", "reference", "--json")
	if serial.code != app.ExitOK {
		t.Fatalf("serial: %d\n%s%s", serial.code, serial.stdout, serial.stderr)
	}
	ref := runReport(t, serial)
	times, err := os.ReadFile(filepath.Join(dir, ".gate", "times", "test.json"))
	if err != nil || !strings.Contains(string(times), `"example.com/tiny/b TestSlow"`) {
		t.Fatalf("times after the serial run: %s %v", times, err)
	}
	plan := gate(t, env, "plan")
	if plan.code != app.ExitOK || !strings.Contains(plan.stdout, "test#02") || strings.Contains(plan.stdout, "UNBALANCED") {
		t.Fatalf("plan: %d\n%s%s", plan.code, plan.stdout, plan.stderr)
	}
	if v := gate(t, env, "verify"); v.code != app.ExitOK {
		t.Fatalf("verify: %d\n%s%s", v.code, v.stdout, v.stderr)
	}
	parallel := gate(t, env, "run", "--json")
	if parallel.code != app.ExitOK {
		t.Fatalf("parallel: %d\n%s%s", parallel.code, parallel.stdout, parallel.stderr)
	}
	par := runReport(t, parallel)
	if len(par.Steps) < 2 {
		t.Fatalf("parallel steps %+v: the step was not split", par.Steps)
	}
	log, err := os.ReadFile(filepath.Join(par.Dir, par.Steps[0].Log))
	if err != nil || !strings.Contains(string(log), "ok  \texample.com/tiny/") {
		t.Fatalf("shard log %q %v", log, err)
	}
	cmp := gate(t, env, "compare", ref.Name, par.Name)
	if cmp.code != app.ExitOK || !strings.Contains(cmp.stdout, "8 tests agree") {
		t.Fatalf("compare: %d\n%s%s", cmp.code, cmp.stdout, cmp.stderr)
	}
}
