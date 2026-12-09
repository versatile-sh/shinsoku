package app_test

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func futureProject(t *testing.T, flags, tasks string, files map[string]string, change string) (string, []string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	all := maps.Clone(diamondProject)
	delete(all, "turbo.json")
	all["shinsoku.json"] = `{"futureFlags":{` + flags + `},"tasks":` + tasks + `}`
	maps.Copy(all, files)
	dir, extra := jsProject(t, all)
	gitIn(t, dir, "init", "-q", "-b", "main")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "base")
	writeFile(t, dir, change, "2")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "change")
	return dir, extra
}

const srcInputs = `{"build":{"dependsOn":["^build"],"inputs":["src/**"]}}`

func TestAffectedUsingTaskInputsSkipsAPackageWhoseInputsDidNotChange(t *testing.T) {
	for _, tc := range []struct {
		name, flags, change string
		want                []string
	}{
		{"flag off counts the package", ``, "packages/b/notes.txt", []string{"a#build", "b#build", "web#build"}},
		{"flag on skips a file outside inputs", `"affectedUsingTaskInputs":true`, "packages/b/notes.txt", nil},
		{"flag on takes an input and its dependents", `"affectedUsingTaskInputs":true`, "packages/b/src/x.ts", []string{"a#build", "b#build", "web#build"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, extra := futureProject(t, tc.flags, srcInputs, nil, tc.change)
			steps := stepsOf(t, affectedRun(t, dir, append(extra, "SHINSOKU_SCM_BASE=HEAD~1")))
			ran := []string{}
			for id, s := range steps {
				if s.Status == "passed" {
					ran = append(ran, id)
				}
			}
			slices.Sort(ran)
			if !slices.Equal(ran, append([]string{}, tc.want...)) {
				t.Fatalf("ran %v, want %v", ran, tc.want)
			}
			if tc.flags != "" && tc.want != nil {
				if why := steps["b#build"].Affected; why != "inputs changed: packages/b/src/x.ts" {
					t.Errorf("b#build affected %q", why)
				}
				if why := steps["a#build"].Affected; why != "needs an affected task" {
					t.Errorf("a#build affected %q", why)
				}
			}
		})
	}
}

func TestQueryAffectedFollowsTaskInputsWithTheFlag(t *testing.T) {
	dir, extra := futureProject(t, `"affectedUsingTaskInputs":true`, srcInputs, nil, "packages/b/notes.txt")
	r := cli(t, newEnv(t, dir, append(extra, "SHINSOKU_SCM_BASE=HEAD~1")...), "query", "affected", "--json")
	var doc struct {
		Affected *bool             `json:"affected"`
		Packages []json.RawMessage `json:"packages"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil || r.code != 0 {
		t.Fatalf("exit %d %v\n%s%s", r.code, err, r.stdout, r.stderr)
	}
	if doc.Affected == nil || *doc.Affected || len(doc.Packages) != 0 {
		t.Fatalf("a change outside every task's inputs affected %s", r.stdout)
	}
}

func TestFilterUsingTasksMatchesARangeAgainstTaskInputs(t *testing.T) {
	cases := []struct {
		name, change, filter string
		want                 []string
	}{
		{"a file outside inputs selects nothing", "packages/b/notes.txt", "--filter=[HEAD~1]", nil},
		{"an input selects that task alone", "packages/d/src/index.txt", "--filter=[HEAD~1]", []string{"d#build"}},
		{"dependents follow the task graph", "packages/d/src/index.txt", "--filter=...[HEAD~1]", []string{"a#build", "b#build", "c#build", "d#build", "web#build"}},
		{"a package name still selects its tasks", "packages/b/notes.txt", "--filter=c", []string{"c#build"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir, extra := futureProject(t, `"filterUsingTasks":true`, srcInputs, nil, tc.change)
			r := cli(t, newEnv(t, dir, extra...), "run", "build", "--only", "--json", "--no-cache", tc.filter)
			if r.code != 0 {
				t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
			}
			var got []string
			for _, s := range runReport(t, r).Steps {
				got = append(got, s.ID)
			}
			slices.Sort(got)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("ran %v, want %v", got, tc.want)
			}
		})
	}
}

func TestStrictTaskEntrypointSelectionLeavesOutPackagesWithoutTheScript(t *testing.T) {
	files := map[string]string{
		"packages/a/package.json": `{"name":"a","version":"1.0.0","scripts":{"build":"true","test":"true"},"dependencies":{"b":"*","c":"*"}}`,
	}
	tasks := `{"build":{"dependsOn":["^build"]},"test":{"dependsOn":["build"]}}`
	for _, tc := range []struct {
		flags string
		want  []string
	}{
		{``, []string{"a#build", "a#test", "b#build", "c#build", "d#build", "web#build"}},
		{`"strictTaskEntrypointSelection":true`, []string{"a#build", "a#test", "b#build", "c#build", "d#build"}},
	} {
		dir, extra := futureProject(t, tc.flags, tasks, files, "packages/d/src/index.txt")
		r := cli(t, newEnv(t, dir, extra...), "run", "test", "--json", "--no-cache")
		if r.code != 0 {
			t.Fatalf("%s: exit %d\n%s%s", tc.flags, r.code, r.stdout, r.stderr)
		}
		var got []string
		for _, s := range runReport(t, r).Steps {
			got = append(got, s.ID)
		}
		slices.Sort(got)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%q: ran %v, want %v", tc.flags, got, tc.want)
		}
	}
}

func TestPruneIncludesGlobalFilesCopiesThemWithTheFlag(t *testing.T) {
	files := map[string]string{"tsconfig.base.json": "{}", "docs/notes.md": "x"}
	for _, tc := range []struct {
		flags string
		want  bool
	}{
		{``, false},
		{`"pruneIncludesGlobalFiles":true`, true},
	} {
		dir, extra := futureProject(t, tc.flags, `{"build":{"dependsOn":["^build"]}}`, files, "packages/d/src/index.txt")
		writeFile(t, dir, "shinsoku.json", strings.Replace(readFile(t, dir, "shinsoku.json"), `"tasks"`, `"globalDependencies":["tsconfig.base.json"],"tasks"`, 1))
		out := filepath.Join(t.TempDir(), "out")
		r := cli(t, newEnv(t, dir, extra...), "prune", "d", "--out-dir", out)
		if r.code != 0 {
			t.Fatalf("%q: exit %d\n%s%s", tc.flags, r.code, r.stdout, r.stderr)
		}
		_, err := os.Stat(filepath.Join(out, "tsconfig.base.json"))
		if got := err == nil; got != tc.want {
			t.Errorf("%q: tsconfig.base.json copied %v, want %v", tc.flags, got, tc.want)
		}
		if _, err := os.Stat(filepath.Join(out, "docs", "notes.md")); err == nil {
			t.Errorf("%q: a file outside the globals was copied", tc.flags)
		}
	}
}
