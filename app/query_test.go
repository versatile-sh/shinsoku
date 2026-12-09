package app_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

type queryOut struct {
	Schema   int    `json:"schema"`
	Query    string `json:"query"`
	Base     string `json:"base"`
	Affected *bool  `json:"affected"`
	Packages []struct {
		Name         string        `json:"name"`
		Dependencies []string      `json:"dependencies"`
		Reasons      []queryReason `json:"reasons"`
	} `json:"packages"`
	Tasks []struct {
		ID      string        `json:"id"`
		Package string        `json:"package"`
		Inputs  []string      `json:"inputs"`
		Reasons []queryReason `json:"reasons"`
	} `json:"tasks"`
}

type queryReason struct {
	Kind    string   `json:"kind"`
	File    string   `json:"file"`
	Package string   `json:"package"`
	Path    []string `json:"path"`
}

func queryJSON(t *testing.T, r result) queryOut {
	t.Helper()
	var q queryOut
	if err := json.Unmarshal([]byte(r.stdout), &q); err != nil {
		t.Fatalf("query --json: %v\n%s\n%s", err, r.stdout, r.stderr)
	}
	return q
}

const affectedSinceBase = `{
  "schema": 1,
  "query": "affected",
  "base": "HEAD~1",
  "affected": true,
  "packages": [
    {
      "name": "a",
      "path": "packages/a",
      "dependencies": [
        "b",
        "c",
        "d"
      ],
      "dependents": [
        "web"
      ],
      "reasons": [
        {
          "kind": "dependency",
          "package": "b",
          "path": [
            "a",
            "b"
          ]
        }
      ]
    },
    {
      "name": "b",
      "path": "packages/b",
      "dependencies": [
        "d"
      ],
      "dependents": [
        "a",
        "web"
      ],
      "reasons": [
        {
          "kind": "file",
          "file": "packages/b/change.txt"
        }
      ]
    },
    {
      "name": "web",
      "path": "apps/web",
      "dependencies": [
        "a",
        "b",
        "c",
        "d"
      ],
      "dependents": [],
      "reasons": [
        {
          "kind": "dependency",
          "package": "b",
          "path": [
            "web",
            "a",
            "b"
          ]
        }
      ]
    }
  ],
  "notes": []
}
`

func TestQueryAffectedPrintsTheStableSchemaWithTheFileAndTheEdgeChain(t *testing.T) {
	dir, extra := filterProject(t)
	r := cli(t, newEnv(t, dir, append(extra, "SHINSOKU_SCM_BASE=HEAD~1")...), "query", "affected", "--json")
	if r.code != app.ExitOK {
		t.Fatalf("exit %d\n%s", r.code, r.stderr)
	}
	if r.stdout != affectedSinceBase {
		t.Errorf("query affected --json changed its output:\n%s", r.stdout)
	}
}

func TestQueryAffectedExitCodeSaysWhetherAnythingIsAffected(t *testing.T) {
	dir, extra := filterProject(t)
	if r := cli(t, newEnv(t, dir, extra...), "query", "affected", "--exit-code"); r.code != app.ExitOK || !strings.HasPrefix(r.stdout, "0 packages affected, from main to the working tree") {
		t.Errorf("clean tree: exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	r := cli(t, newEnv(t, dir, append(extra, "SHINSOKU_SCM_BASE=HEAD~1")...), "query", "affected", "--exit-code")
	if r.code != app.ExitFail {
		t.Fatalf("a change: exit %d, want 1\n%s%s", r.code, r.stdout, r.stderr)
	}
	for _, want := range []string{"3 packages affected, from HEAD~1 to the working tree", "b        packages/b  changed packages/b/change.txt", "depends on changed b (web -> a -> b)"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("table lacks %q:\n%s", want, r.stdout)
		}
	}
}

func TestQueryAffectedTasksCarryThePackageReasons(t *testing.T) {
	dir, extra := filterProject(t)
	q := queryJSON(t, cli(t, newEnv(t, dir, append(extra, "SHINSOKU_SCM_BASE=HEAD~1")...), "query", "affected", "--tasks", "build", "--json"))
	var ids []string
	for _, task := range q.Tasks {
		ids = append(ids, task.ID)
		if len(task.Reasons) != 1 {
			t.Errorf("%s reasons %v", task.ID, task.Reasons)
		}
	}
	if !slices.Equal(ids, []string{"a#build", "b#build", "web#build"}) || q.Query != "affected" || q.Affected == nil || !*q.Affected {
		t.Fatalf("query %q affected %v tasks %v", q.Query, q.Affected, ids)
	}
	if r := q.Tasks[1].Reasons[0]; r.Kind != "file" || r.File != "packages/b/change.txt" {
		t.Errorf("b#build reason %+v", r)
	}
}

func TestQueryAffectedNamesEveryGlobalFile(t *testing.T) {
	dir, extra := filterProject(t)
	writeFile(t, dir, "turbo.json", `{"tasks":{"build":{"dependsOn":["^build"]}}}`)
	q := queryJSON(t, cli(t, newEnv(t, dir, extra...), "query", "affected", "--json"))
	if len(q.Packages) != 5 {
		t.Fatalf("packages %d, want 5", len(q.Packages))
	}
	for _, p := range q.Packages {
		if len(p.Reasons) != 1 || p.Reasons[0].Kind != "global" || p.Reasons[0].File != "turbo.json" {
			t.Errorf("%s reasons %+v", p.Name, p.Reasons)
		}
	}
}

func TestQueryPackagesAndTasksListTheWorkspace(t *testing.T) {
	dir, extra := filterProject(t)
	env := newEnv(t, dir, extra...)
	q := queryJSON(t, cli(t, env, "query", "packages", "--filter=a...", "--json"))
	var names []string
	for _, p := range q.Packages {
		names = append(names, p.Name)
	}
	if q.Query != "packages" || q.Affected != nil || !slices.Equal(names, []string{"a", "b", "c", "d"}) || !slices.Equal(q.Packages[0].Dependencies, []string{"b", "c", "d"}) {
		t.Errorf("query packages: %q %v %+v", q.Query, names, q.Packages)
	}
	q = queryJSON(t, cli(t, env, "query", "tasks", "build", "--filter=d", "--json"))
	if len(q.Tasks) != 1 || q.Tasks[0].ID != "d#build" || !slices.Equal(q.Tasks[0].Inputs, []string{"packages/d/**"}) {
		t.Errorf("query tasks: %+v", q.Tasks)
	}
	r := cli(t, env, "query", "packages")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, "5 packages\n") || !strings.Contains(r.stdout, "web      apps/web    a,b,c,d") {
		t.Errorf("query packages table:\n%s%s", r.stdout, r.stderr)
	}
}

func TestQueryRefusesWhatItCannotAnswer(t *testing.T) {
	dir, extra := filterProject(t)
	env := newEnv(t, dir, extra...)
	for _, args := range [][]string{{"query"}, {"query", "nope"}, {"query", "affected", "build"}, {"query", "affected", "--affected"}, {"query", "packages", "--exit-code"}, {"query", "tasks", "nope"}} {
		if r := cli(t, env, args...); r.code != app.ExitUsage || r.stderr == "" {
			t.Errorf("%v: exit %d, stderr %q", args, r.code, r.stderr)
		}
	}
}

func TestQueryAffectedOnACleanTreeKeepsAnEmptyArray(t *testing.T) {
	dir, extra := filterProject(t)
	env := newEnv(t, dir, extra...)
	want := map[string]string{
		"packages": "{\n  \"schema\": 1,\n  \"query\": \"affected\",\n  \"base\": \"main\",\n  \"affected\": false,\n  \"packages\": [],\n  \"notes\": []\n}\n",
		"tasks":    "{\n  \"schema\": 1,\n  \"query\": \"affected\",\n  \"base\": \"main\",\n  \"affected\": false,\n  \"tasks\": [],\n  \"notes\": []\n}\n",
	}
	for kind, args := range map[string][]string{"packages": {"query", "affected", "--json"}, "tasks": {"query", "affected", "--tasks", "--json"}} {
		r := cli(t, env, args...)
		if r.code != app.ExitOK || r.stdout != want[kind] {
			t.Errorf("%v: exit %d\n%s%s", args, r.code, r.stdout, r.stderr)
		}
	}
	r := cli(t, env, "query", "tasks", "build", "--filter=!*", "--json")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, "\"tasks\": []") || strings.Contains(r.stdout, "packages") {
		t.Errorf("an empty task query:\n%s%s", r.stdout, r.stderr)
	}
}
