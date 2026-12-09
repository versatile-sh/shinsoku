package app_test

import (
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

const outputProject = `version: 1
gates:
  check:
    steps:
      - id: a
        run: printf 'one\ntwo'
      - id: b
        run: echo bee
        needs: [a]
      - id: bad
        run: echo broke && exit 3
`

func outputEnv(t *testing.T, extra ...string) app.Env {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"shinsoku.yml": outputProject})
	return newEnv(t, dir, extra...)
}

func printedBefore(t *testing.T, out, first, second string) {
	t.Helper()
	i, j := strings.Index(out, first), strings.Index(out, second)
	if i < 0 || j < 0 || i > j {
		t.Fatalf("want %q before %q in:\n%s", first, second, out)
	}
}

func TestEveryOrderPrintsTheTaskOutputPrefixedBeforeItsEndLine(t *testing.T) {
	for _, order := range []string{"stream", "grouped", "auto"} {
		r := cli(t, outputEnv(t), "run", "--concurrency=1", "--log-order="+order)
		if r.code != app.ExitFail {
			t.Fatalf("%s: exit %d\n%s%s", order, r.code, r.stdout, r.stderr)
		}
		for _, line := range []string{"a: one\n", "a: two\n", "b: bee\n", "bad: broke\n"} {
			if !strings.Contains(r.stdout, line) {
				t.Fatalf("%s: no %q in:\n%s", order, line, r.stdout)
			}
		}
		printedBefore(t, r.stdout, "a: two\n", "ok       a")
		printedBefore(t, r.stdout, "bad: broke\n", "FAIL     bad")
	}
}

func TestGroupedOutputKeepsATaskTogether(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"shinsoku.yml": "version: 1\ngates:\n  check:\n    steps:\n      - id: x\n        run: echo x1; echo x2; echo x3\n      - id: y\n        run: echo y1; echo y2; echo y3\n"})
	r := cli(t, newEnv(t, dir, "CI=true"), "run", "--concurrency=2")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, "x: x1\nx: x2\nx: x3\n") || !strings.Contains(r.stdout, "y: y1\ny: y2\ny: y3\n") {
		t.Fatalf("grouped in CI:\n%s", r.stdout)
	}
}

func TestLogPrefixNonePrintsTheLinesBare(t *testing.T) {
	r := cli(t, outputEnv(t), "run", "--concurrency=1", "--log-prefix=none", "--log-order=stream")
	if !strings.Contains(r.stdout, "\none\ntwo\n") || strings.Contains(r.stdout, "a: one") {
		t.Fatalf("bare:\n%s", r.stdout)
	}
	if r := cli(t, outputEnv(t), "run", "--log-prefix=task"); !strings.Contains(r.stdout, "a: one\n") {
		t.Fatalf("task:\n%s", r.stdout)
	}
}

func TestOutputLogsModesActOnTaskOutput(t *testing.T) {
	errs := cli(t, outputEnv(t), "run", "--output-logs=errors-only")
	if !strings.Contains(errs.stdout, "bad: broke\n") || strings.Contains(errs.stdout, "a: one") || strings.Contains(errs.stdout, "b: bee") {
		t.Fatalf("errors-only:\n%s", errs.stdout)
	}
	for _, mode := range []string{"none", "hash-only"} {
		if r := cli(t, outputEnv(t), "run", "--output-logs="+mode); strings.Contains(r.stdout, "bad: broke") || strings.Contains(r.stdout, "a: two") || strings.Contains(r.stdout, "\nbroke\n") {
			t.Fatalf("%s:\n%s", mode, r.stdout)
		}
	}
	if r := cli(t, outputEnv(t), "run", "--json"); strings.Contains(r.stdout, "a: one") || strings.Contains(r.stderr, "a: one") || !strings.Contains(r.stdout, `"source":"a","level":"stdout","text":"one"`) {
		t.Fatalf("--json prints task output only as records:\n%s%s", r.stdout, r.stderr)
	}
}

func TestAHitReplaysItsLogInFullAndNotInNewOnly(t *testing.T) {
	p := buildProject(t, nil)
	trust(t, p)
	p.commit(3)
	full := cli(t, p.env, "run", "--log-order=stream")
	if full.code != app.ExitOK || !strings.Contains(full.stdout, "build: shinsoku: served from the cache") || !strings.Contains(full.stdout, "build: building-log-line\n") {
		t.Fatalf("full on a hit:\n%s", full.stdout)
	}
	printedBefore(t, full.stdout, "build: building-log-line\n", "cached   build")
	p.commit(4)
	fresh := cli(t, p.env, "run", "--output-logs=new-only")
	if fresh.code != app.ExitOK || strings.Contains(fresh.stdout, "build: ") || !strings.Contains(fresh.stdout, "cached   build") {
		t.Fatalf("new-only on a hit:\n%s", fresh.stdout)
	}
}

func TestBadLogFlagsExitTwo(t *testing.T) {
	for _, c := range []struct {
		env  []string
		args []string
		want string
	}{
		{nil, []string{"run", "--log-order=random"}, `--log-order "random"`},
		{nil, []string{"run", "--log-prefix=pkg"}, `--log-prefix "pkg"`},
		{[]string{"TURBO_LOG_ORDER=loud"}, []string{"run"}, `TURBO_LOG_ORDER="loud"`},
	} {
		if r := cli(t, outputEnv(t, c.env...), c.args...); r.code != app.ExitUsage || !strings.Contains(r.stderr, c.want) {
			t.Fatalf("%v %v: %d %s", c.env, c.args, r.code, r.stderr)
		}
	}
}
