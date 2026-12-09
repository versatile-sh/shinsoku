package app_test

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

type gqlNamed struct {
	Name     string `json:"name"`
	FullName string `json:"fullName"`
	Path     string `json:"path"`
	Reason   *struct {
		Typename       string   `json:"__typename"`
		FilePath       string   `json:"filePath"`
		DependencyName string   `json:"dependencyName"`
		ReasonPath     []string `json:"path"`
	} `json:"reason"`
}

type gqlArrayOut struct {
	Items            []gqlNamed   `json:"items"`
	Length           int          `json:"length"`
	WithDependencies *gqlArrayOut `json:"withDependencies"`
}

type gqlOut struct {
	Data *struct {
		Packages          *gqlArrayOut `json:"packages"`
		AffectedPackages  *gqlArrayOut `json:"affectedPackages"`
		AffectedTasks     *gqlArrayOut `json:"affectedTasks"`
		GlobalEnvironment *struct {
			Env            []string `json:"env"`
			PassThroughEnv []string `json:"passThroughEnv"`
		} `json:"globalEnvironment"`
		Package *struct {
			Name               string      `json:"name"`
			DirectDependencies gqlArrayOut `json:"directDependencies"`
			AllDependents      gqlArrayOut `json:"allDependents"`
			Tasks              struct {
				Items []struct {
					FullName           string      `json:"fullName"`
					Command            *string     `json:"command"`
					Script             *string     `json:"script"`
					DirectDependencies gqlArrayOut `json:"directDependencies"`
				} `json:"items"`
			} `json:"tasks"`
		} `json:"package"`
		Missing *struct{} `json:"missing"`
	} `json:"data"`
	Errors []struct {
		Message   string `json:"message"`
		Locations []struct {
			Line   int `json:"line"`
			Column int `json:"column"`
		} `json:"locations"`
	} `json:"errors"`
}

func gqlQuery(t *testing.T, env app.Env, args ...string) (result, gqlOut) {
	t.Helper()
	r := cli(t, env, append([]string{"query"}, args...)...)
	var out gqlOut
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("query %v printed no GraphQL response: %v\n%s\n%s", args, err, r.stdout, r.stderr)
	}
	return r, out
}

func itemNames(a *gqlArrayOut) []string {
	if a == nil {
		return nil
	}
	var names []string
	for _, item := range a.Items {
		names = append(names, item.Name+item.FullName)
	}
	return names
}

func TestGraphQLPackagesPrintsTheDocumentedShape(t *testing.T) {
	dir, extra := filterProject(t)
	r := cli(t, newEnv(t, dir, extra...), "query", "query { packages { items { name path } length } }")
	want := `{
  "data": {
    "packages": {
      "items": [
        {
          "name": "a",
          "path": "packages/a"
        },
        {
          "name": "b",
          "path": "packages/b"
        },
        {
          "name": "c",
          "path": "packages/c"
        },
        {
          "name": "d",
          "path": "packages/d"
        },
        {
          "name": "web",
          "path": "apps/web"
        }
      ],
      "length": 5
    }
  }
}
`
	if r.code != app.ExitOK || r.stdout != want {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
}

func TestGraphQLAffectedPackagesCarryTheirReason(t *testing.T) {
	dir, extra := filterProject(t)
	q := `{ affectedPackages(base: "HEAD~1") { length items { name reason { __typename ... on FileChanged { filePath } ... on DependencyChanged { dependencyName path } } } } }`
	r, out := gqlQuery(t, newEnv(t, dir, extra...), q)
	if r.code != app.ExitOK || out.Data == nil || out.Data.AffectedPackages == nil {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	got := out.Data.AffectedPackages
	if !slices.Equal(itemNames(got), []string{"a", "b", "web"}) || got.Length != 3 {
		t.Fatalf("affected %v length %d", itemNames(got), got.Length)
	}
	b, a := got.Items[1].Reason, got.Items[0].Reason
	if b == nil || b.Typename != "FileChanged" || b.FilePath != "packages/b/change.txt" {
		t.Errorf("b reason %+v", b)
	}
	if a == nil || a.Typename != "DependencyChanged" || a.DependencyName != "b" || len(a.ReasonPath) == 0 {
		t.Errorf("a reason %+v", a)
	}
}

func TestGraphQLAffectedTasksTakeVariablesAndListTheirDependencies(t *testing.T) {
	dir, extra := filterProject(t)
	env := newEnv(t, dir, extra...)
	q := `query Affected($base: String, $tasks: [String!] = ["build"]) {
  affectedTasks(base: $base, tasks: $tasks) {
    items { fullName }
    withDependencies { length items { fullName } }
  }
}`
	writeFile(t, dir, "vars.json", `{"base": "HEAD~1"}`)
	writeFile(t, dir, "affected.gql", q)
	for _, args := range [][]string{{q, "--variables", `{"base": "HEAD~1"}`}, {filepath.Join(dir, "affected.gql"), "--variables", filepath.Join(dir, "vars.json")}} {
		r, out := gqlQuery(t, env, args...)
		if r.code != app.ExitOK || out.Data == nil || out.Data.AffectedTasks == nil {
			t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
		}
		tasks := out.Data.AffectedTasks
		if !slices.Equal(itemNames(tasks), []string{"a#build", "b#build", "web#build"}) {
			t.Errorf("affected tasks %v", itemNames(tasks))
		}
		with := itemNames(tasks.WithDependencies)
		slices.Sort(with)
		if !slices.Equal(with, []string{"a#build", "b#build", "c#build", "d#build", "web#build"}) || tasks.WithDependencies.Length != 5 {
			t.Errorf("with dependencies %v", with)
		}
	}
}

func TestGraphQLPackageAndGlobalEnvironment(t *testing.T) {
	dir, extra := filterProject(t)
	writeFile(t, dir, "shinsoku.json", `{"globalEnv": ["NODE_ENV"], "globalPassThroughEnv": ["CI"], "tasks": {"build": {"dependsOn": ["^build"]}}}`)
	q := `{
  globalEnvironment { env passThroughEnv }
  package(name: "a") {
    name
    directDependencies { items { name } }
    allDependents { items { name } }
    tasks { items { fullName command script directDependencies { items { fullName } } } }
  }
  missing: package(name: "nope") { name }
}`
	r, out := gqlQuery(t, newEnv(t, dir, extra...), q)
	if r.code != app.ExitOK || out.Data == nil || out.Data.Package == nil || out.Data.GlobalEnvironment == nil {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if g := out.Data.GlobalEnvironment; !slices.Equal(g.Env, []string{"NODE_ENV"}) || !slices.Equal(g.PassThroughEnv, []string{"CI"}) {
		t.Errorf("globalEnvironment %+v", g)
	}
	p := out.Data.Package
	if p.Name != "a" || !slices.Equal(itemNames(&p.DirectDependencies), []string{"b", "c"}) || !slices.Equal(itemNames(&p.AllDependents), []string{"web"}) {
		t.Errorf("package a %+v", p)
	}
	if len(p.Tasks.Items) != 1 || p.Tasks.Items[0].FullName != "a#build" || !slices.Equal(itemNames(&p.Tasks.Items[0].DirectDependencies), []string{"b#build", "c#build"}) {
		t.Errorf("tasks of a %+v", p.Tasks)
	}
	if s := p.Tasks.Items[0].Script; s == nil || *s != "echo a" {
		t.Errorf("script %v", s)
	}
	if out.Data.Missing != nil || !strings.Contains(r.stdout, `"missing": null`) {
		t.Errorf("an unknown package is null:\n%s", r.stdout)
	}
}

func TestGraphQLSchemaPrintsTheSDL(t *testing.T) {
	dir, extra := filterProject(t)
	r := cli(t, newEnv(t, dir, extra...), "query", "--schema")
	for _, want := range []string{
		"schema {\n  query: Query\n}\n",
		"type Query {\n  packages: PackageArray!\n  package(name: String!): Package\n",
		"  affectedTasks(base: String, head: String, tasks: [String!]): TaskArray!\n",
		"type TaskArray {\n  items: [Task!]!\n  length: Int!\n  count: Int!\n  withDependencies: TaskArray!\n}\n",
		"union PackageChangeReason = FileChanged | GlobalDepsChanged | LockfileChanged | DependencyChanged | ScmError\n",
	} {
		if r.code != app.ExitOK || !strings.Contains(r.stdout, want) {
			t.Fatalf("no %q in:\n%s%s", want, r.stdout, r.stderr)
		}
	}
}

func TestGraphQLRefusesWhatItCannotAnswer(t *testing.T) {
	dir, extra := filterProject(t)
	env := newEnv(t, dir, extra...)
	cases := map[string]struct {
		query, want string
		line, col   int
	}{
		"unclosed selection":  {"{ packages { items { name }", `expected }, found "end of the query"`, 1, 28},
		"unknown field":       {"{ packages { items { nope } } }", `type Package has no field "nope"`, 1, 22},
		"unknown argument":    {`{ packages(name: "a") { length } }`, `has no argument "name"`, 1, 18},
		"missing argument":    {"{ package { name } }", "needs the argument name: String!", 1, 3},
		"undeclared variable": {"{ affectedPackages(base: $base) { length } }", "variable $base is not defined", 1, 26},
		"scalar selection":    {"{ packages { length { x } } }", "takes no selection", 1, 14},
		"object without one":  {"{ packages }", "needs a selection", 1, 3},
		"mutation":            {"mutation { packages { length } }", "only query operations", 1, 1},
	}
	for name, c := range cases {
		r, out := gqlQuery(t, env, c.query)
		if r.code != app.ExitUsage || len(out.Errors) != 1 || !strings.Contains(out.Errors[0].Message, c.want) {
			t.Errorf("%s: exit %d\n%s", name, r.code, r.stdout)
			continue
		}
		if l := out.Errors[0].Locations; len(l) != 1 || l[0].Line != c.line || l[0].Column != c.col {
			t.Errorf("%s: locations %+v", name, l)
		}
	}
	for _, args := range [][]string{{"--schema", "{ packages { length } }"}, {"--variables", `{"x": 1}`}, {"{ packages { length } }", "--affected"}, {"{ packages { length } }", "--variables", "{not json"}} {
		if r := cli(t, env, append([]string{"query"}, args...)...); r.code != app.ExitUsage || r.stderr == "" {
			t.Errorf("%v: exit %d %s", args, r.code, r.stderr)
		}
	}
	if r, out := gqlQuery(t, env, "{ packages { length } }", "--variables", `{"extra": "x"}`); r.code != app.ExitUsage || len(out.Errors) != 1 {
		t.Errorf("an undeclared variable value: exit %d %s", r.code, r.stdout)
	}
}

func TestGraphQLBoundsWhatAQueryMayHold(t *testing.T) {
	dir, extra := filterProject(t)
	env := newEnv(t, dir, extra...)
	cases := map[string]struct{ query, want string }{
		"deep selections": {strings.Repeat("{ packages ", 100000) + strings.Repeat("}", 100000), "nests deeper than 64 levels"},
		"deep list value": {`{ package(name: ` + strings.Repeat("[", 100000) + `"a"` + strings.Repeat("]", 100000) + `) { name } }`, "nests deeper than 64 levels"},
		"deep object":     {`{ package(name: ` + strings.Repeat("{a: ", 100000) + `1` + strings.Repeat("}", 100000) + `) { name } }`, "nests deeper than 64 levels"},
		"deep type":       {"query($n: " + strings.Repeat("[", 100000) + "String" + strings.Repeat("]", 100000) + ") { packages { length } }", "nests deeper than 64 levels"},
		"long query":      {"{ packages { length } }" + strings.Repeat(" ", 300<<10), "longer than 256 KiB"},
		"many aliases":    {"{ " + strings.Repeat("a: packages { length } ", 101) + "}", "more than 100 aliases"},
		"many fields":     {"{ packages { " + strings.Repeat("length ", 2001) + "} }", "more than 2000 fields"},
	}
	for name, c := range cases {
		r, out := gqlQuery(t, env, c.query)
		if r.code != app.ExitUsage || len(out.Errors) != 1 || !strings.Contains(out.Errors[0].Message, c.want) {
			t.Errorf("%s: exit %d\n%.300s", name, r.code, r.stdout)
		}
	}
}

func TestGraphQLLocatesAnErrorAtTheEndOfALongLine(t *testing.T) {
	dir, extra := filterProject(t)
	r, out := gqlQuery(t, newEnv(t, dir, extra...), "{\n"+strings.Repeat(" ", 200000)+"é nope }")
	if r.code != app.ExitUsage || len(out.Errors) != 1 {
		t.Fatalf("exit %d\n%.300s", r.code, r.stdout)
	}
	if l := out.Errors[0].Locations; len(l) != 1 || l[0].Line != 2 || l[0].Column != 200001 {
		t.Fatalf("locations %+v", l)
	}
}
