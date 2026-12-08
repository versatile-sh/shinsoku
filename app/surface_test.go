package app_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
	"github.com/versatile-sh/shinsoku/schema"
)

func TestHelpAndVersionGoToStdoutAndExitZero(t *testing.T) {
	env := newEnv(t, t.TempDir())
	for _, args := range [][]string{{"--help"}, {"help"}, {"run", "--help"}, {"help", "run"}, {"run", "-h"}, {"init", "--help"}, {"ls", "--help"}, {"report", "--help"}, {"cache", "--help"}, {"graph", "--help"}, {"--version"}, {"version"}} {
		r := cli(t, env, args...)
		if r.code != app.ExitOK || r.stdout == "" || r.stderr != "" {
			t.Fatalf("%v: %d\n%s%s", args, r.code, r.stdout, r.stderr)
		}
	}
	run := cli(t, env, "run", "--help").stdout
	for _, want := range []string{"usage: shinsoku run [task...] [flags]", "--concurrency, --jobs <n|N%>", "--dry, --dry-run[=json]", "--continue[=false]", "--force", "--filter, -F <selector>", "--affected"} {
		if !strings.Contains(run, want) {
			t.Fatalf("run help lacks %q:\n%s", want, run)
		}
	}
	if strings.Contains(run, "--serial") {
		t.Fatalf("dropped flags are still documented:\n%s", run)
	}
	if strings.Index(run, "--dry") > strings.Index(run, "--label") {
		t.Fatalf("run flags come first:\n%s", run)
	}
	if r := cli(t, env, "--version"); r.stdout != "shinsoku "+app.Version+"\n" {
		t.Fatalf("version %q", r.stdout)
	}
	if r := cli(t, env, "run", "--nope"); r.code != app.ExitUsage {
		t.Fatalf("an unknown flag stays a usage error: %d", r.code)
	}
}

func TestTasksNamedRunWithTheirNeedsAndOnlyDropsThem(t *testing.T) {
	dir := setup(t)
	env := newEnv(t, dir)
	r := runReport(t, cli(t, env, "run", "unit", "--json"))
	if ids := stepIDs(r.Steps); !slices.Equal(ids, []string{"build", "unit"}) {
		t.Fatalf("named: %v", ids)
	}
	only := cli(t, env, "run", "lint", "docs", "--only", "--json")
	if ids := stepIDs(runReport(t, only).Steps); only.code != app.ExitOK || !slices.Equal(ids, []string{"lint", "docs"}) {
		t.Fatalf("only: %d %v", only.code, ids)
	}
	for args, want := range map[string]string{
		"run unit#01": `no task "unit#01" in gate check`,
		"run nope":    `no task "nope" in gate check`,
		"run check":   `"check" is a gate, not a task`,
	} {
		r := cli(t, env, strings.Fields(args)...)
		if r.code != app.ExitUsage || !strings.Contains(r.stderr, want) {
			t.Fatalf("%s: %d %s", args, r.code, r.stderr)
		}
	}
}

func TestOnlyDropsTheNeedsOfANamedTask(t *testing.T) {
	dir := setup(t)
	if err := os.MkdirAll(filepath.Join(dir, "out"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "out", "build.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := cli(t, newEnv(t, dir), "run", "unit", "--only", "--json")
	if ids := stepIDs(runReport(t, r).Steps); r.code != app.ExitOK || !slices.Equal(ids, []string{"unit"}) {
		t.Fatalf("%d %v", r.code, ids)
	}
}

func TestContinueFalseStopsAtTheFirstFailure(t *testing.T) {
	dir := setup(t)
	for _, flag := range []string{"--continue=false", "--fail-fast"} {
		r := cli(t, newEnv(t, dir, "INJECT_FAIL=1"), "run", flag, "--json")
		if rep := runReport(t, r); r.code != app.ExitFail || !rep.FailFast {
			t.Fatalf("%s: %d fail-fast %t", flag, r.code, rep.FailFast)
		}
	}
	r := cli(t, newEnv(t, dir, "INJECT_FAIL=1"), "run", "--continue", "--json")
	if rep := runReport(t, r); r.code != app.ExitFail || rep.FailFast || len(rep.Steps) != 4 {
		t.Fatalf("--continue keeps going: %d %+v", r.code, rep.Steps)
	}
}

func TestOutputLogsAndSummarize(t *testing.T) {
	dir := setup(t)
	full := cli(t, newEnv(t, dir, "INJECT_FAIL=1"), "run", "--summarize")
	if !strings.Contains(full.stdout, "start    build") || !strings.Contains(full.stdout, "ok       build") || !strings.Contains(filepath.ToSlash(full.stdout), "summary  .shinsoku/runs/") || !strings.Contains(filepath.ToSlash(full.stdout), "/report.json") {
		t.Fatalf("full:\n%s", full.stdout)
	}
	errs := cli(t, newEnv(t, dir, "INJECT_FAIL=1"), "run", "--output-logs=errors-only")
	if strings.Contains(errs.stdout, "start    ") || strings.Contains(errs.stdout, "ok       ") || !strings.Contains(errs.stdout, "FAIL     lint") || !strings.Contains(errs.stdout, "FAILED in ") {
		t.Fatalf("errors-only:\n%s", errs.stdout)
	}
	none := cli(t, newEnv(t, dir, "INJECT_FAIL=1"), "run", "--output-logs", "none")
	if strings.Contains(none.stdout, "lint") || !strings.Contains(none.stdout, "FAILED in ") || none.code != app.ExitFail {
		t.Fatalf("none: %d\n%s", none.code, none.stdout)
	}
}

func TestCwdReadsAndWritesInThatDirectory(t *testing.T) {
	outer := t.TempDir()
	dir := filepath.Join(outer, "proj")
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shinsoku.yml"), []byte(project), 0o644); err != nil {
		t.Fatal(err)
	}
	env := newEnv(t, outer)
	if r := cli(t, env, "run", "--cwd", "proj", "lint"); r.code != app.ExitOK {
		t.Fatalf("run: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, ".shinsoku", "runs")); err != nil {
		t.Fatalf("runs are kept under --cwd: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outer, ".shinsoku")); !os.IsNotExist(err) {
		t.Fatalf("nothing is written where shinsoku started: %v", err)
	}
	for _, args := range [][]string{{"report", "--cwd", "proj"}, {"ls", "--cwd", dir}} {
		if r := cli(t, env, args...); r.code != app.ExitOK {
			t.Fatalf("%v: %d %s", args, r.code, r.stderr)
		}
	}
	if r := cli(t, env, "run", "--cwd", "nowhere"); r.code != app.ExitUsage || !strings.Contains(r.stderr, `--cwd "nowhere" is not a directory`) {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
}

func TestDryPrintsThePlan(t *testing.T) {
	env := newEnv(t, setup(t))
	dry := cli(t, env, "run", "--dry")
	if dry.code != app.ExitOK || !strings.Contains(dry.stdout, "check: 4 steps in 2 waves") {
		t.Fatalf("dry: %d\n%s%s", dry.code, dry.stdout, dry.stderr)
	}
	dryJSON := cli(t, env, "run", "--dry=json")
	var view struct {
		Waves [][]struct {
			ID string `json:"id"`
		} `json:"waves"`
	}
	if err := json.Unmarshal([]byte(dryJSON.stdout), &view); err != nil || dryJSON.code != app.ExitOK || len(view.Waves) == 0 {
		t.Fatalf("%v %d\n%s%s", err, dryJSON.code, dryJSON.stdout, dryJSON.stderr)
	}
	if alias := cli(t, env, "plan"); alias.code == app.ExitOK {
		t.Fatal("plan is not a command")
	}
	if _, err := os.Stat(filepath.Join(env.Dir, ".shinsoku", "runs")); !os.IsNotExist(err) {
		t.Fatalf("a dry run runs nothing: %v", err)
	}
}

func TestForceIsAcceptedAndMakesTheCacheWriteOnly(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"shinsoku.yml": "version: 1\ngates:\n  check:\n    cache: {agreements: 1}\n    steps:\n      - id: a\n        run: \"true\"\n        inputs: [\"**/*.txt\"]\n", "a.txt": "a\n"})
	env := newEnv(t, dir)
	plain := runReport(t, cli(t, env, "run", "--json"))
	if plain.Steps[0].Cache == nil || plain.Steps[0].Cache.Decision != schema.CacheAbsent {
		t.Fatalf("without --force: %+v", plain.Steps[0].Cache)
	}
	forced := runReport(t, cli(t, env, "run", "--force", "--json"))
	if forced.Steps[0].Cache == nil || forced.Steps[0].Cache.Decision != schema.CacheWriteOnly || forced.Cache == nil || forced.Cache.Mode != schema.CacheWrite {
		t.Fatalf("--force: step %+v run %+v", forced.Steps[0].Cache, forced.Cache)
	}
}

func TestLsListsTasksAndTheirPackages(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"go.mod":       "module example.com/m\n\ngo 1.21\n",
		"m.go":         "package m\n",
		"shinsoku.yml": "version: 1\ngates:\n  check:\n    steps:\n      - id: build\n        run: echo build\n      - id: test\n        run: go test ./...\n        go: {packages: [./...]}\n",
	})
	env := newEnv(t, dir, "GOTOOLCHAIN=local", "GOFLAGS=", "GOWORK=off")
	r := cli(t, env, "ls")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, "check: 2 tasks") || strings.Contains(r.stdout, "split ") || strings.Contains(r.stdout, "select ") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	pk := cli(t, env, "ls", "--packages")
	if pk.code != app.ExitOK || !strings.Contains(pk.stdout, "packages: none") || !strings.Contains(pk.stdout, "example.com/m") {
		t.Fatalf("%d\n%s%s", pk.code, pk.stdout, pk.stderr)
	}
	var v struct {
		Tasks []struct {
			ID       string   `json:"id"`
			Packages []string `json:"packages"`
		} `json:"tasks"`
	}
	js := cli(t, env, "ls", "--packages", "--json")
	if err := json.Unmarshal([]byte(js.stdout), &v); err != nil || len(v.Tasks) != 2 || v.Tasks[0].ID != "build" || len(v.Tasks[0].Packages) != 0 || len(v.Tasks[1].Packages) != 1 {
		t.Fatalf("%v %s", err, js.stdout)
	}
}

func stepIDs(steps []schema.StepRun) []string {
	out := make([]string, 0, len(steps))
	for _, s := range steps {
		if !slices.Contains(out, s.ID) {
			out = append(out, s.ID)
		}
	}
	return out
}

const projectJSON = `{
  "tasks": {
    "build": {"command": "mkdir -p out && echo built > out/build.txt"},
    "unit": {"command": ["test -f out/build.txt", "echo unit ok"], "dependsOn": ["build"], "locks": ["cache"]},
    "lint": {"command": "test -z \"$INJECT_FAIL\"", "locks": ["cache"]},
    "docs": {"command": "test \"$(basename \"$PWD\")\" = sub && echo \"$DOCS_MODE\"", "dir": "sub", "env": {"DOCS_MODE": "strict"}}
  }
}
`

func TestBothConfigFormatsPlanAndRunTheSame(t *testing.T) {
	yml := setup(t)
	js := t.TempDir()
	if err := os.MkdirAll(filepath.Join(js, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(js, "shinsoku.json"), []byte(projectJSON), 0o644); err != nil {
		t.Fatal(err)
	}
	a, b := cli(t, newEnv(t, yml), "run", "--dry=json"), cli(t, newEnv(t, js), "run", "--dry=json")
	if a.code != app.ExitOK || a.stdout != b.stdout {
		t.Fatalf("yml:\n%s\njson:\n%s%s", a.stdout, b.stdout, b.stderr)
	}
	r := cli(t, newEnv(t, js), "run", "--json")
	if rep := runReport(t, r); r.code != app.ExitOK || len(rep.Steps) != 4 {
		t.Fatalf("json run: %d\n%s", r.code, r.stderr)
	}
	if err := os.WriteFile(filepath.Join(js, "shinsoku.yml"), []byte(project), 0o644); err != nil {
		t.Fatal(err)
	}
	both := cli(t, newEnv(t, js), "run")
	if both.code != app.ExitUsage || !strings.Contains(both.stderr, "both shinsoku.yml and shinsoku.json are in") {
		t.Fatalf("%d %s", both.code, both.stderr)
	}
	if r := cli(t, newEnv(t, t.TempDir()), "run"); r.code != app.ExitUsage || !strings.Contains(r.stderr, "no shinsoku.yml or shinsoku.json in") {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
}

func TestInitWritesTheFormatAskedOrTheOneTheProjectUses(t *testing.T) {
	dir := t.TempDir()
	env := newEnv(t, dir)
	r := cli(t, env, "init", "--format", "json")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, "wrote shinsoku.json") {
		t.Fatalf("%d %s%s", r.code, r.stdout, r.stderr)
	}
	if p := cli(t, env, "run", "--dry"); p.code != app.ExitOK {
		t.Fatalf("the starter json plans: %d %s", p.code, p.stderr)
	}
	for _, args := range [][]string{{"init", "--format", "yml"}, {"init", "--format", "yml", "--force"}} {
		refused := cli(t, env, args...)
		if refused.code != app.ExitUsage || !strings.Contains(refused.stderr, "shinsoku.json already exists, and shinsoku reads one configuration") {
			t.Fatalf("%v: %d %s", args, refused.code, refused.stderr)
		}
	}
	if again := cli(t, env, "init"); again.code != app.ExitUsage || !strings.Contains(again.stderr, "already exists (fix: shinsoku init --force") {
		t.Fatalf("default follows the existing json: %d %s", again.code, again.stderr)
	}
	turbo := t.TempDir()
	if err := os.WriteFile(filepath.Join(turbo, "turbo.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := cli(t, newEnv(t, turbo), "init"); r.code != app.ExitOK || !strings.Contains(r.stdout, "wrote shinsoku.json") {
		t.Fatalf("turbo.json makes json the default: %d %s", r.code, r.stdout)
	}
	if r := cli(t, newEnv(t, t.TempDir()), "init", "--format", "toml"); r.code != app.ExitUsage || !strings.Contains(r.stderr, `--format "toml": use one of yml, json`) {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
}
