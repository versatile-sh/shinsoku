package app_test

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
	"github.com/versatile-sh/shinsoku/schema"
)

const cacheGateYML = `version: 1
gates:
  check:
    cache: {agreements: %s}
    steps:
      - id: vet
        run: go vet ./...
        inputs: ["**/*.go", "go.mod"]
      - id: test-b
        run: go test -count=1 ./b/...
        select: {by: gotest, packages: ["./b/..."]}
      - id: test-c
        run: go test -count=1 ./c/...
        select: {by: gotest, packages: ["./c/..."]}
`

var cacheModule = map[string]string{
	"go.mod":      "module example.com/cached\n\ngo 1.21\n",
	".gitignore":  ".shinsoku/\n",
	"NOTES.md":    "notes\n",
	"a/a.go":      "package a\n\nfunc A() int { return 1 }\n",
	"b/b.go":      "package b\n\nimport \"example.com/cached/a\"\n\nfunc B() int { return a.A() + 1 }\n",
	"b/b_test.go": "package b\n\nimport \"testing\"\n\nfunc TestB(t *testing.T) {\n\tif B() != 2 {\n\t\tt.Fatal(B())\n\t}\n}\n",
	"c/c.go":      "package c\n\nfunc C() int { return 3 }\n",
	"c/c_test.go": "package c\n\nimport \"testing\"\n\nfunc TestC(t *testing.T) {\n\tif C() != 3 {\n\t\tt.Fatal(C())\n\t}\n}\n",
}

func commitChange(t *testing.T, dir, msg string) {
	t.Helper()
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", msg)
}

func cacheDecisions(r runJSON) map[string]string {
	out := map[string]string{}
	for _, s := range r.Steps {
		if s.Cache != nil {
			out[s.ID] = s.Cache.Decision + "/" + string(s.Status)
		}
	}
	return out
}

func TestRealGoModuleCacheEarnsTrustThenServesOnlyWhatNothingItReadsChanged(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Fatalf("this test runs the go tool, which is not on PATH: %v", err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	files := map[string]string{"shinsoku.yml": strings.Replace(cacheGateYML, "%s", "20", 1)}
	for k, v := range cacheModule {
		files[k] = v
	}
	writeFiles(t, dir, files)
	git(t, dir, "init", "-q", "-b", "main")
	commitChange(t, dir, "init")
	env := newEnv(t, dir, "GOTOOLCHAIN=local", "GOFLAGS=", "GOWORK=off")

	first := cli(t, env, "run", "--json")
	one := runReport(t, first)
	if first.code != app.ExitOK || one.Cache == nil || one.Cache.Stored != 3 || cacheDecisions(one)["test-c"] != "absent/passed" {
		t.Fatalf("first run: %d %+v %v\n%s", first.code, one.Cache, cacheDecisions(one), first.stderr)
	}

	writeFiles(t, dir, map[string]string{"NOTES.md": "notes, edited\n"})
	commitChange(t, dir, "notes")
	second := cli(t, env, "run", "--json")
	two := runReport(t, second)
	for id, d := range cacheDecisions(two) {
		if d != "shadow/passed" {
			t.Fatalf("second run: %s is %s, want a shadow hit that ran\n%s", id, d, second.stderr)
		}
	}
	for _, s := range two.Steps {
		if s.Cache.Verdict != schema.VerdictAgree {
			t.Fatalf("second run: %s verdict %q", s.ID, s.Cache.Verdict)
		}
	}
	status := cli(t, env, "cache", "status")
	if !strings.Contains(status.stdout, "test-c") || !strings.Contains(status.stdout, "3 entries") {
		t.Fatalf("cache status:\n%s%s", status.stdout, status.stderr)
	}

	writeFiles(t, dir, map[string]string{"shinsoku.yml": strings.Replace(cacheGateYML, "%s", "1", 1)})
	commitChange(t, dir, "trust the cache after one agreement")
	third := cli(t, env, "run", "--json")
	three := runReport(t, third)
	got := cacheDecisions(three)
	if third.code != app.ExitOK || got["vet"] != "served/cached" || got["test-b"] != "shadow/passed" || got["test-c"] != "shadow/passed" {
		t.Fatalf("third run: the tree changed, so only vet, which declares inputs, may be served: %d %v\n%s", third.code, got, third.stderr)
	}

	again := cli(t, env, "run")
	if again.code != app.ExitOK || !strings.Contains(again.stdout, "ALL CACHED") || !strings.Contains(again.stdout, "(0 ran, 3 cached, 0 unaffected)") {
		t.Fatalf("unchanged rerun: %d\n%s%s", again.code, again.stdout, again.stderr)
	}
	latest := runReport(t, cli(t, env, "report", "--json"))
	if latest.Status != schema.StatusCached || cacheDecisions(latest)["test-b"] != "served/cached" {
		t.Fatalf("unchanged rerun report %s %v", latest.Status, cacheDecisions(latest))
	}

	writeFiles(t, dir, map[string]string{"a/a.go": "package a\n\nfunc A() int { return 2 - 1 }\n"})
	commitChange(t, dir, "edit the leaf")
	fourth := cli(t, env, "run", "--json")
	four := runReport(t, fourth)
	got = cacheDecisions(four)
	if fourth.code != app.ExitOK || got["test-c"] != "shadow/passed" || got["test-b"] != "absent/passed" || got["vet"] != "absent/passed" || four.Status != schema.StatusPassed {
		t.Fatalf("fourth run: %d %s %v\n%s", fourth.code, four.Status, got, fourth.stderr)
	}
}
