package app_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
	gotestselect "github.com/versatile-sh/shinsoku/selector/gotest"
)

func TestHelpAndVersionGoToStdoutAndExitZero(t *testing.T) {
	env := newEnv(t, t.TempDir())
	for _, args := range [][]string{{"--help"}, {"help"}, {"run", "--help"}, {"help", "run"}, {"run", "-h"}, {"init", "--help"}, {"plan", "--help"}, {"ls", "--help"}, {"verify", "--help"}, {"report", "--help"}, {"compare", "--help"}, {"shadow", "--help"}, {"shadow", "status", "--help"}, {"--version"}, {"version"}} {
		r := cli(t, env, args...)
		if r.code != app.ExitOK || r.stdout == "" || r.stderr != "" {
			t.Fatalf("%v: %d\n%s%s", args, r.code, r.stdout, r.stderr)
		}
	}
	run := cli(t, env, "run", "--help").stdout
	for _, want := range []string{"usage: shinsoku run [task...] [flags]", "--filter <pattern>", "--concurrency, --jobs <n|N%>", "--dry, --dry-run[=json]", "--continue[=false]"} {
		if !strings.Contains(run, want) {
			t.Fatalf("run help lacks %q:\n%s", want, run)
		}
	}
	if strings.Index(run, "--filter") > strings.Index(run, "--label") {
		t.Fatalf("turbo flags come first:\n%s", run)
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
		"run unit#01": `"unit#01" is a shard of unit`,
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
	if !strings.Contains(full.stdout, "start    build") || !strings.Contains(full.stdout, "ok       build") || !strings.Contains(full.stdout, "summary  .shinsoku/runs/") || !strings.Contains(full.stdout, "/report.json") {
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
	for _, args := range [][]string{{"report", "--cwd", "proj"}, {"ls", "--cwd", dir}, {"verify", "--cwd", "proj"}} {
		if r := cli(t, env, args...); r.code != app.ExitOK {
			t.Fatalf("%v: %d %s", args, r.code, r.stderr)
		}
	}
	if r := cli(t, env, "run", "--cwd", "nowhere"); r.code != app.ExitUsage || !strings.Contains(r.stderr, `--cwd "nowhere" is not a directory`) {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
}

func TestDryPrintsThePlanAndPlanIsItsAlias(t *testing.T) {
	env := newEnv(t, setup(t))
	dry := cli(t, env, "run", "--dry")
	plan := cli(t, env, "plan")
	if dry.code != app.ExitOK || dry.stdout != plan.stdout || !strings.Contains(dry.stdout, "check: 4 steps in 2 waves") {
		t.Fatalf("dry:\n%s\nplan:\n%s", dry.stdout, plan.stdout)
	}
	dryJSON := cli(t, env, "run", "--dry=json")
	planOut := cli(t, env, "plan", "--json")
	var view planJSON
	if err := json.Unmarshal([]byte(dryJSON.stdout), &view); err != nil || dryJSON.stdout != planOut.stdout {
		t.Fatalf("%v\n%s\n%s", err, dryJSON.stdout, planOut.stdout)
	}
	if _, err := os.Stat(filepath.Join(env.Dir, ".shinsoku", "runs")); !os.IsNotExist(err) {
		t.Fatalf("a dry run runs nothing: %v", err)
	}
}

func TestForceIsAcceptedAndChangesNoSelection(t *testing.T) {
	env, _ := selectEnv(t, selectProject, []string{"docs/guide.md"}, nil)
	plain := runReport(t, cli(t, env, "run", "--since", "main", "--force-selection", "--executor", "script", "--json"))
	forced := runReport(t, cli(t, env, "run", "--since", "main", "--force-selection", "--force", "--executor", "script", "--json"))
	if !slices.Equal(stepStatuses(plain.Steps), stepStatuses(forced.Steps)) {
		t.Fatalf("--force changed the run: %v vs %v", stepStatuses(plain.Steps), stepStatuses(forced.Steps))
	}
	untrusted := runReport(t, cli(t, env, "run", "--since", "main", "--force", "--executor", "script", "--json"))
	if untrusted.Selection == nil || untrusted.Selection.Forced || statuses(untrusted)["web"] != schema.StatusPassed {
		t.Fatalf("--force is not --force-selection: %+v", untrusted.Selection)
	}
}

func TestFilterNarrowsSplitsAndKeepsTheCompletenessCheck(t *testing.T) {
	env, ex := selectEnv(t, selectProject, nil, nil)
	env.Registry.Selectors["gotest"] = gotestselect.Selector{Runner: anyListRunner{}}
	r := cli(t, env, "run", "--filter", "m/a", "--filter=m/c", "--executor", "script", "--json")
	rep := runReport(t, r)
	if r.code != app.ExitOK || rep.Status != schema.StatusPassed {
		t.Fatalf("%d %s\n%s", r.code, rep.Status, r.stderr)
	}
	var shards []string
	for _, s := range rep.Steps {
		if s.SplitOf == "test" {
			shards = append(shards, strings.Join(s.Run, " "))
		}
	}
	joined := strings.Join(shards, " | ")
	if !strings.Contains(joined, "m/a") || !strings.Contains(joined, "m/c") || strings.Contains(joined, "m/b") || strings.Contains(joined, "./...") {
		t.Fatalf("shards %v", shards)
	}
	if ids := stepIDs(rep.Steps); slices.Contains(ids, "docs") || slices.Contains(ids, "web") || !slices.Contains(ids, "build") {
		t.Fatalf("tasks without packages run only when needed: %v", ids)
	}
	if !strings.Contains(r.stderr, "filter   test  2 packages: m/a, m/c") || !strings.Contains(r.stderr, "filter   build  runs whole: a kept task needs it") {
		t.Fatalf("live:\n%s", r.stderr)
	}
	ex.leak = "m/b"
	leaked := cli(t, env, "run", "--filter", "m/a", "--executor", "script")
	if leaked.code != app.ExitFail || !strings.Contains(leaked.stdout, "unexpected m/b") {
		t.Fatalf("a package outside the filter fails the check: %d\n%s", leaked.code, leaked.stdout)
	}
	ex.leak = ""
	named := runReport(t, cli(t, env, "run", "docs", "--filter", "m/a", "--executor", "script", "--json"))
	if ids := stepIDs(named.Steps); !slices.Contains(ids, "docs") {
		t.Fatalf("a named task without packages runs: %v", ids)
	}
	none := cli(t, env, "run", "--filter", "m/zzz", "--executor", "script")
	if none.code != app.ExitUsage || !strings.Contains(none.stderr, "--filter m/zzz matches no package of any task (tasks with packages: test)") {
		t.Fatalf("%d %s", none.code, none.stderr)
	}
	dry := cli(t, env, "run", "--filter", "m/a", "--dry")
	if !strings.Contains(dry.stdout, "filter   test  1 package: m/a") || !strings.Contains(dry.stdout, "narrowed to 1 unit") {
		t.Fatalf("dry:\n%s", dry.stdout)
	}
}

func TestFilterAndAffectedNarrowTogether(t *testing.T) {
	env, _ := selectEnv(t, selectProject, []string{"m/c/c.go"}, []string{"m/a", "m/c"})
	lister := gotestselect.Selector{Runner: anyListRunner{}}
	env.Registry.Selectors["gotest"] = filterOnly{lister, fakeSelector{units: []string{"m/a", "m/c"}}}
	rep := runReport(t, cli(t, env, "run", "--since", "main", "--force-selection", "--filter", "m/c", "--filter", "m/d", "--executor", "script", "--json"))
	var ran []string
	for _, s := range rep.Steps {
		if s.SplitOf == "test" {
			ran = append(ran, s.Run...)
		}
	}
	joined := strings.Join(ran, " ")
	if !strings.Contains(joined, "m/c") || strings.Contains(joined, "m/a") || strings.Contains(joined, "m/d") || rep.Status != schema.StatusPassed {
		t.Fatalf("affected m/a m/c, filtered m/c m/d: %s %v", rep.Status, ran)
	}
}

type filterOnly struct {
	gotestselect.Selector
	fakeSelector
}

func (f filterOnly) Select(ctx context.Context, req port.SelectRequest) (port.Selection, error) {
	return f.fakeSelector.Select(ctx, req)
}

func TestCompareDefaultsToTheReferenceAndTheLatestFullRun(t *testing.T) {
	dir := setup(t)
	commitAll(t, dir, ".shinsoku/\nout/\n")
	env := newEnv(t, dir)
	if r := cli(t, env, "compare"); r.code != app.ExitUsage || !strings.Contains(r.stderr, "no serial run to compare against") {
		t.Fatalf("no runs: %d %s", r.code, r.stderr)
	}
	serial := runReport(t, cli(t, env, "run", "--serial", "--label", "reference", "--json"))
	parallel := runReport(t, cli(t, env, "run", "--json"))
	r := cli(t, env, "compare")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, "comparing "+serial.Name+" (serial) with "+parallel.Name+" (parallel)") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	one := cli(t, env, "compare", serial.Name)
	if one.code != app.ExitOK || !strings.Contains(one.stdout, "with "+parallel.Name) {
		t.Fatalf("%d\n%s%s", one.code, one.stdout, one.stderr)
	}
	if r := cli(t, env, "compare", "a", "b", "c"); r.code != app.ExitUsage {
		t.Fatalf("three runs: %d", r.code)
	}
}

func TestLsListsTasksAndTheirPackages(t *testing.T) {
	env, _ := selectEnv(t, selectProject, nil, nil)
	env.Registry.Selectors["gotest"] = gotestselect.Selector{Runner: anyListRunner{}}
	r := cli(t, env, "ls")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, "check: 4 tasks") || !strings.Contains(r.stdout, "test   needs build  split gotest  select gotest  run go test -count=1 ./...") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	pk := cli(t, env, "ls", "--packages")
	if !strings.Contains(pk.stdout, "5 packages: m/a m/b m/c m/d m/e") || !strings.Contains(pk.stdout, "packages: none (not a Go test task)") {
		t.Fatalf("%s%s", pk.stdout, pk.stderr)
	}
	var v struct {
		Tasks []struct {
			ID       string   `json:"id"`
			Packages []string `json:"packages"`
		} `json:"tasks"`
	}
	js := cli(t, env, "ls", "--packages", "--json")
	if err := json.Unmarshal([]byte(js.stdout), &v); err != nil || len(v.Tasks) != 4 || len(v.Tasks[3].Packages) != 5 {
		t.Fatalf("%v %s", err, js.stdout)
	}
}

func stepIDs(steps []schema.StepRun) []string {
	out := make([]string, 0, len(steps))
	for _, s := range steps {
		id := s.ID
		if s.SplitOf != "" {
			id = s.SplitOf
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

func stepStatuses(steps []schema.StepRun) []string {
	out := make([]string, len(steps))
	for i, s := range steps {
		out[i] = s.ID + "=" + string(s.Status)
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

func TestShadowWithoutBaseNeedsADefaultBranch(t *testing.T) {
	env, _ := selectEnv(t, selectProject, []string{"docs/guide.md"}, nil)
	r := cli(t, env, "shadow", "--executor", "script")
	if r.code != app.ExitUsage || !strings.Contains(r.stderr, "no default branch found") {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
}
