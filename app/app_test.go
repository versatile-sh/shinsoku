package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/app"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

const project = `version: 1
gates:
  check:
    steps:
      - id: build
        run: mkdir -p out && echo built > out/build.txt
      - id: unit
        run: ["test -f out/build.txt", "echo unit ok"]
        needs: [build]
        locks: [cache]
      - id: lint
        run: test -z "$INJECT_FAIL"
        locks: [cache]
      - id: docs
        run: test "$(basename "$PWD")" = sub && echo "$DOCS_MODE"
        dir: sub
        env: { DOCS_MODE: strict }
`

type result struct {
	code   int
	stdout string
	stderr string
	report string
}

func newEnv(t *testing.T, dir string, extra ...string) app.Env {
	t.Helper()
	environ := append(os.Environ(), extra...)
	return app.Env{Now: time.Now, Dir: dir, Environ: environ, CPUs: 4, Registry: app.DefaultRegistry(environ), Temp: t.TempDir(), Cache: t.TempDir(), Config: t.TempDir()}
}

func cli(t *testing.T, env app.Env, args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	code := app.Run(t.Context(), env, args, &out, &errOut)
	r := result{code: code, stdout: out.String(), stderr: errOut.String()}
	if strings.HasPrefix(r.stdout, `{"timestamp":`) {
		r.stderr = ownLines(t, r.stdout) + r.stderr
		var rep bytes.Buffer
		app.Run(t.Context(), env, append([]string{"report", "--json"}, cwdArgs(args)...), &rep, &bytes.Buffer{})
		r.report = rep.String()
	}
	return r
}

func ownLines(t *testing.T, ndjson string) string {
	t.Helper()
	var b strings.Builder
	for line := range strings.SplitSeq(strings.TrimSuffix(ndjson, "\n"), "\n") {
		var rec struct{ Source, Text string }
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("run --json printed a line that is not a record: %q: %v", line, err)
		}
		if rec.Source == "turbo" {
			b.WriteString(rec.Text + "\n")
		}
	}
	return b.String()
}

func cwdArgs(args []string) []string {
	for i, a := range args {
		switch {
		case strings.HasPrefix(a, "--cwd="):
			return []string{a}
		case a == "--cwd" && i+1 < len(args):
			return args[i : i+2]
		}
	}
	return nil
}

func setup(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "shinsoku.yml"), []byte(project), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

type runJSON struct {
	Dir string `json:"dir"`
	schema.Report
}

func runReport(t *testing.T, r result) runJSON {
	t.Helper()
	var rep runJSON
	doc := r.stdout
	if r.report != "" {
		doc = r.report
	}
	if err := json.Unmarshal([]byte(doc), &rep); err != nil {
		t.Fatalf("run --json output: %v\n%s\n%s", err, r.stdout, r.stderr)
	}
	return rep
}

func TestFailedNeedIsSkippedAndExitIsOne(t *testing.T) {
	dir := t.TempDir()
	yml := "version: 1\ngates:\n  check:\n    steps:\n      - id: a\n        run: exit 4\n      - id: b\n        run: echo b\n        needs: [a]\n"
	if err := os.WriteFile(filepath.Join(dir, "shinsoku.yml"), []byte(yml), 0o644); err != nil {
		t.Fatal(err)
	}
	r := cli(t, newEnv(t, dir), "run")
	if r.code != app.ExitFail || !strings.Contains(r.stdout, "FAIL     a") || !strings.Contains(r.stdout, "skipped  b  needs a, which failed") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
}

func TestOnlyRunsTheNamedStepsAndTheirNeeds(t *testing.T) {
	dir := setup(t)
	r := cli(t, newEnv(t, dir), "run", "unit", "--json")
	rep := runReport(t, r)
	if r.code != app.ExitOK || len(rep.Steps) != 2 || rep.Steps[0].ID != "build" || rep.Steps[1].ID != "unit" {
		t.Fatalf("%d %+v", r.code, rep.Steps)
	}
}

func TestPlanPrintsWaves(t *testing.T) {
	dir := setup(t)
	r := cli(t, newEnv(t, dir), "run", "--dry=json")
	var p struct {
		Gate  string `json:"gate"`
		Waves [][]struct {
			ID string `json:"id"`
		} `json:"waves"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &p); err != nil {
		t.Fatal(err)
	}
	if p.Gate != "check" || len(p.Waves) != 2 || len(p.Waves[0]) != 3 || p.Waves[1][0].ID != "unit" {
		t.Fatalf("dry %+v", p)
	}
	text := cli(t, newEnv(t, dir), "run", "--dry")
	if !strings.Contains(text.stdout, "check: 4 steps in 2 waves") || !strings.Contains(text.stdout, "needs build  locks cache") {
		t.Fatalf("dry:\n%s", text.stdout)
	}
}

func TestConfigErrorsExitTwoNamingTheFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "shinsoku.yml"), []byte("version: 1\ngates:\n  check:\n    steps:\n      - id: a\n        run: x\n        needz: [b]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := cli(t, newEnv(t, dir), "run")
	if r.code != app.ExitUsage || !strings.Contains(r.stderr, "shinsoku.yml: line 7: unknown key \"needz\"") {
		t.Fatalf("%d\n%s", r.code, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, ".shinsoku")); !os.IsNotExist(err) {
		t.Fatal("a run folder was created for an invalid file")
	}
	for _, args := range [][]string{{"nope"}, {"run", "--jobs", "0"}} {
		if r := cli(t, newEnv(t, dir), args...); r.code != app.ExitUsage {
			t.Errorf("%v: exit %d", args, r.code)
		}
	}
	if r := cli(t, newEnv(t, dir)); r.code != app.ExitOK || !strings.Contains(r.stdout, "usage:") {
		t.Errorf("no arguments: %d %s", r.code, r.stdout)
	}
}

type fakeSource struct{}

func (fakeSource) Gate(_ context.Context, _, arg string, _ port.SourceOptions) (port.Gate, error) {
	return port.Gate{Name: arg, Steps: []port.Step{{ID: "one", Run: []string{"echo one"}}, {ID: "two", Run: []string{"echo two"}, Needs: []string{"one"}}}}, nil
}

func TestInitWritesFromASourceAndIgnoresRuns(t *testing.T) {
	dir := t.TempDir()
	if out, err := exec.CommandContext(t.Context(), "git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	env := newEnv(t, dir)
	env.Registry.Sources["fake"] = fakeSource{}
	r := cli(t, env, "init", "--from", "fake:ci")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, "gate ci, 2 steps from fake:ci") || !strings.Contains(r.stdout, "chained in file order, as the task runner runs them: one -> two") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, ".gitignore")); !os.IsNotExist(err) {
		t.Fatalf("init must not create or edit the project's .gitignore: %v", err)
	}
	ignore, err := os.ReadFile(filepath.Join(dir, ".shinsoku", ".gitignore"))
	if err != nil || string(ignore) != "*\n" {
		t.Fatalf(".shinsoku/.gitignore %q %v", ignore, err)
	}
	if again := cli(t, env, "init"); again.code != app.ExitUsage || !strings.Contains(again.stderr, "--force") {
		t.Fatalf("overwrite without --force: %d %s", again.code, again.stderr)
	}
	forced := cli(t, env, "init", "--force")
	if forced.code != app.ExitOK || !strings.Contains(forced.stdout, "starter") {
		t.Fatalf("--force: %d %s", forced.code, forced.stdout)
	}
	if run := cli(t, env, "run"); run.code != app.ExitOK {
		t.Fatalf("starter run: %d %s%s", run.code, run.stdout, run.stderr)
	}
	if bad := cli(t, env, "init", "--force", "--from", "nosuch:x"); bad.code != app.ExitUsage || !strings.Contains(bad.stderr, "known: fake, mise") {
		t.Fatalf("unknown source: %d %s", bad.code, bad.stderr)
	}
}

func TestReportsAreKeptPerRun(t *testing.T) {
	dir := setup(t)
	env := newEnv(t, dir)
	for range 2 {
		if r := cli(t, env, "run", "--label", "same"); r.code != app.ExitOK {
			t.Fatalf("%s%s", r.stdout, r.stderr)
		}
	}
	entries, err := os.ReadDir(filepath.Join(dir, ".shinsoku", "runs"))
	if err != nil || len(entries) != 2 {
		t.Fatalf("runs %v %v", entries, err)
	}
	for _, e := range entries {
		if _, err := os.Stat(filepath.Join(dir, ".shinsoku", "runs", e.Name(), "report.json")); err != nil {
			t.Errorf("%s: %v", e.Name(), err)
		}
	}
}

func TestInitHintNamesOnlyCommandsAndFlagsThatExist(t *testing.T) {
	dir := t.TempDir()
	env := newEnv(t, dir)
	env.Registry.Sources["fake"] = fakeSource{}
	r := cli(t, env, "init", "--from", "fake:ci")
	_, hint, ok := strings.Cut(r.stdout, "next: ")
	if !ok {
		t.Fatalf("init printed no next: hint\n%s", r.stdout)
	}
	for _, step := range strings.Split(strings.TrimSpace(hint), ", then ") {
		words := strings.Fields(step)
		if len(words) < 2 || words[0] != "shinsoku" {
			t.Fatalf("hint step %q does not start with shinsoku <command>", step)
		}
		help := cli(t, env, words[1], "--help")
		if help.code != app.ExitOK {
			t.Fatalf("hint names %q, which is not a command: %d %s", words[1], help.code, help.stderr)
		}
		for _, w := range words[2:] {
			if strings.HasPrefix(w, "--") && !strings.Contains(help.stdout, w) {
				t.Fatalf("hint names the flag %s, which %s does not have", w, words[1])
			}
		}
	}
}
