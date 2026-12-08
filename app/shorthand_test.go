package app_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

func TestATaskNameAsTheCommandRunsIt(t *testing.T) {
	env := newEnv(t, setup(t))
	short := runReport(t, cli(t, env, "unit", "--json"))
	long := runReport(t, cli(t, env, "run", "unit", "--json"))
	if got, want := stepIDs(short.Steps), stepIDs(long.Steps); !slices.Equal(got, want) || !slices.Equal(got, []string{"build", "unit"}) {
		t.Fatalf("shinsoku unit ran %v, shinsoku run unit ran %v", got, want)
	}
	if r := cli(t, env, "lint", "docs", "--only", "--json"); r.code != app.ExitOK || !slices.Equal(stepIDs(runReport(t, r).Steps), []string{"lint", "docs"}) {
		t.Fatalf("flags after the shorthand: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
}

func TestAWordThatIsNeitherACommandNorATaskNamesBoth(t *testing.T) {
	r := cli(t, newEnv(t, setup(t)), "nope")
	for _, want := range []string{`"nope" is not a command (init, run, ls`, `no task "nope" in gate check: use one of `} {
		if r.code != app.ExitUsage || !strings.Contains(r.stderr, want) {
			t.Fatalf("%d, want %q in\n%s", r.code, want, r.stderr)
		}
	}
	if r := cli(t, newEnv(t, setup(t)), "unit", "nope"); !strings.Contains(r.stderr, `no task "nope"`) || strings.Contains(r.stderr, "is not a command") {
		t.Fatalf("a second unknown task is not a command error: %s", r.stderr)
	}
}

const passProject = `version: 1
gates:
  check:
    cache: {agreements: 1}
    steps:
      - id: dep
        run: echo dep
        inputs: ["in/**"]
        outputs: []
      - id: a
        run: echo got
        needs: [dep]
        inputs: ["in/**"]
`

func stepLog(t *testing.T, r runJSON, id string) string {
	t.Helper()
	s, ok := byID(r)[id]
	if !ok {
		t.Fatalf("no step %s in %v", id, stepIDs(r.Steps))
	}
	data, err := os.ReadFile(filepath.Join(r.Dir, s.Log))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestArgumentsAfterDashDashReachOnlyTheNamedTasksAndTheirKey(t *testing.T) {
	p := newCacheProject(t, passProject, map[string]string{"in/x.txt": "x"})
	r, rep := p.run(t, "a", "--", "--x", "two words", "it's")
	if r.code != app.ExitOK {
		t.Fatalf("%d\n%s", r.code, r.stderr)
	}
	if log := stepLog(t, rep, "a"); !strings.Contains(log, "got --x two words it's\n") {
		t.Fatalf("a did not get the arguments:\n%s", log)
	}
	if log := stepLog(t, rep, "dep"); strings.Contains(log, "--x") {
		t.Fatalf("a needed task got the arguments:\n%s", log)
	}
	_, same := p.run(t, "a", "--", "--x", "two words", "it's")
	_, other := p.run(t, "a", "--", "--y")
	_, none := p.run(t, "a")
	key := func(r runJSON, id string) string {
		s := byID(r)[id]
		if s.Cache == nil {
			t.Fatalf("%s has no cache record", id)
		}
		if s.Cache.Key == "" {
			t.Fatalf("%s has no key: %s", id, s.Cache.Reason)
		}
		return s.Cache.Key
	}
	if key(rep, "a") != key(same, "a") || key(rep, "a") == key(other, "a") || key(other, "a") == key(none, "a") {
		t.Fatalf("keys of a: %s %s %s %s", key(rep, "a"), key(same, "a"), key(other, "a"), key(none, "a"))
	}
	if key(rep, "dep") != key(other, "dep") || key(rep, "dep") != key(none, "dep") {
		t.Fatalf("the arguments changed the key of a needed task")
	}
}

func TestArgumentsAfterDashDashNeedATask(t *testing.T) {
	r := cli(t, newEnv(t, setup(t)), "run", "--", "--x")
	if r.code != app.ExitUsage || !strings.Contains(r.stderr, "the arguments after -- go to the tasks named on the command line") {
		t.Fatalf("%d %s", r.code, r.stderr)
	}
}

func TestArgumentsReachAnNpmScriptAfterDashDash(t *testing.T) {
	dir, extra := filterProject(t)
	r := cli(t, newEnv(t, dir, extra...), "build", "--json", "--no-cache", "--only", "-F", "b", "--", "--flag", "x y")
	if got := ranSteps(t, r); !slices.Equal(got, []string{"b#build"}) {
		t.Fatalf("ran %v", got)
	}
	if log := stepLog(t, runReport(t, r), "b#build"); !strings.Contains(log, "$ npm run build -- --flag 'x y'\n") {
		t.Fatalf("the script did not get the arguments:\n%s", log)
	}
}

func TestShortFilterFlagIsFilter(t *testing.T) {
	dir, extra := filterProject(t)
	for _, args := range [][]string{{"run", "build", "--only", "-F", "...d"}, {"run", "build", "--only", "-F=...d"}, {"run", "build", "--only", "--filter", "...d"}} {
		r := cli(t, newEnv(t, dir, extra...), append(args, "--json", "--no-cache")...)
		if got := ranSteps(t, r); !slices.Equal(got, []string{"a#build", "b#build", "c#build", "d#build", "web#build"}) {
			t.Fatalf("%v ran %v", args, got)
		}
	}
	for _, c := range []string{"run", "ls", "graph", "query", "boundaries", "prune"} {
		if help := cli(t, newEnv(t, dir), c, "--help").stdout; !strings.Contains(help, "--filter, -F <selector>") {
			t.Fatalf("%s help lacks -F:\n%s", c, help)
		}
	}
}
