package app_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/schema"
)

var jsWorkspace = map[string]string{
	"package.json":               `{"name":"root","private":true,"packageManager":"npm@10.9.0","workspaces":["packages/*","apps/*"]}`,
	"packages/ui/package.json":   `{"name":"@acme/ui","version":"1.0.0","scripts":{"build":"echo ui","lint":"echo ui"}}`,
	"packages/util/package.json": `{"name":"util","version":"1.0.0","scripts":{"lint":"echo util"}}`,
	"apps/web/package.json":      `{"name":"web","version":"1.0.0","dependencies":{"@acme/ui":"*","util":"workspace:*"},"scripts":{"build":"echo web","lint":"echo web"}}`,
	"shinsoku.json":              `{"tasks":{"build":{},"lint":{"dependsOn":["build"]}}}`,
}

const fakeNPM = `#!/bin/sh
[ "$1" = run ] || exit 9
echo "$(basename "$PWD") $2" >> "$ORDER_LOG"
`

func jsProject(t *testing.T, files map[string]string) (string, []string) {
	t.Helper()
	dir := t.TempDir()
	for name, body := range declareStubEnv(t, files, "ORDER_LOG") {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "npm"), []byte(fakeNPM), 0o755); err != nil {
		t.Fatal(err)
	}
	order := filepath.Join(t.TempDir(), "order.log")
	return dir, []string{"PATH=" + bin + ":" + os.Getenv("PATH"), "ORDER_LOG=" + order}
}

func declareStubEnv(t *testing.T, files map[string]string, names ...string) map[string]string {
	t.Helper()
	out := make(map[string]string, len(files))
	for name, body := range files {
		out[name] = body
		if name != "turbo.json" && name != "shinsoku.json" {
			continue
		}
		var doc map[string]any
		if err := json.Unmarshal([]byte(body), &doc); err != nil {
			continue
		}
		target, key := doc, "globalPassThroughEnv"
		if flags, _ := doc["futureFlags"].(map[string]any); flags["globalConfiguration"] == true {
			global, _ := doc["global"].(map[string]any)
			if global == nil {
				global = map[string]any{}
				doc["global"] = global
			}
			target, key = global, "passThroughEnv"
		}
		list, _ := target[key].([]any)
		for _, n := range names {
			list = append(list, n)
		}
		target[key] = list
		data, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		out[name] = string(data)
	}
	return out
}

func orderLog(t *testing.T, extra []string) []string {
	t.Helper()
	data, _ := os.ReadFile(strings.TrimPrefix(extra[1], "ORDER_LOG="))
	return strings.Split(strings.TrimSpace(string(data)), "\n")
}

func TestWorkspaceTasksRunEachPackageScript(t *testing.T) {
	dir, extra := jsProject(t, jsWorkspace)
	r := cli(t, newEnv(t, dir, extra...), "run", "--json", "--concurrency", "1")
	if r.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	rep := runReport(t, r)
	var ids []string
	for _, s := range rep.Steps {
		ids = append(ids, s.ID)
		if s.Status != schema.StatusPassed {
			t.Errorf("%s %s", s.ID, s.Status)
		}
		if _, err := os.Stat(filepath.Join(rep.Dir, filepath.FromSlash(s.Log))); err != nil {
			t.Errorf("log of %s: %v", s.ID, err)
		}
	}
	slices.Sort(ids)
	if want := []string{"@acme/ui#build", "@acme/ui#lint", "util#lint", "web#build", "web#lint"}; !slices.Equal(ids, want) {
		t.Fatalf("steps %v, want %v", ids, want)
	}
	ran := orderLog(t, extra)
	for _, pkg := range []string{"ui", "web"} {
		if slices.Index(ran, pkg+" build") > slices.Index(ran, pkg+" lint") {
			t.Errorf("%s lint ran before its build: %v", pkg, ran)
		}
	}
}

func TestATaskNameSelectsThatTaskOfEveryPackage(t *testing.T) {
	dir, extra := jsProject(t, jsWorkspace)
	env := newEnv(t, dir, extra...)
	if r := cli(t, env, "run", "build"); r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if got := orderLog(t, extra); len(got) != 2 || slices.Contains(got, "util lint") {
		t.Errorf("run build ran %v", got)
	}
	r := cli(t, env, "run", "web#lint", "--json")
	var ids []string
	for _, s := range runReport(t, r).Steps {
		ids = append(ids, s.ID)
	}
	if !slices.Equal(ids, []string{"web#build", "web#lint"}) {
		t.Errorf("run web#lint ran %v", ids)
	}
	if r := cli(t, env, "run", "deploy"); r.code != 2 || !strings.Contains(r.stderr, `no task "deploy"`) {
		t.Errorf("unknown task: exit %d %s", r.code, r.stderr)
	}
}

func TestLsPackagesListsTheWorkspace(t *testing.T) {
	dir, extra := jsProject(t, jsWorkspace)
	r := cli(t, newEnv(t, dir, extra...), "ls", "--packages", "--json")
	if r.code != 0 {
		t.Fatalf("exit %d %s", r.code, r.stderr)
	}
	var doc struct {
		Workspace struct {
			Manager  string `json:"packageManager"`
			Packages []struct {
				Name         string   `json:"name"`
				Path         string   `json:"path"`
				Needs        []string `json:"needs"`
				Dependencies []string `json:"dependencies"`
				Dependents   []string `json:"dependents"`
			} `json:"packages"`
		} `json:"workspace"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatal(err)
	}
	w := doc.Workspace
	if w.Manager != "npm" || len(w.Packages) != 3 || w.Packages[2].Name != "web" || !slices.Equal(w.Packages[2].Needs, []string{"@acme/ui", "util"}) || !slices.Equal(w.Packages[0].Dependents, []string{"web"}) {
		t.Errorf("workspace %+v", w)
	}
	text := cli(t, newEnv(t, dir, extra...), "ls", "--packages")
	if !strings.Contains(text.stdout, "workspace: npm, 3 packages") || !strings.Contains(text.stdout, "needs @acme/ui,util") {
		t.Errorf("ls --packages:\n%s", text.stdout)
	}
}

func TestATaskWithoutCommandNeedsAPackageJSON(t *testing.T) {
	dir, extra := jsProject(t, map[string]string{"shinsoku.json": `{"tasks":{"build":{}}}`})
	r := cli(t, newEnv(t, dir, extra...), "run")
	if r.code != 2 || !strings.Contains(r.stderr, "holds no package.json") || !strings.Contains(r.stderr, "fix: give the task a command") {
		t.Errorf("exit %d %s", r.code, r.stderr)
	}
}

func TestLsOfAWorkspacePrintsTheManagerAndEveryPackage(t *testing.T) {
	dir, extra := jsProject(t, jsWorkspace)
	r := cli(t, newEnv(t, dir, extra...), "ls")
	if r.code != 0 || !strings.Contains(r.stdout, "workspace: npm, 3 packages") || !strings.Contains(r.stdout, "web") || !strings.Contains(r.stdout, "apps/web") {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
}

func TestLsOfPackagesPrintsTheirDirectoryDependenciesAndTasks(t *testing.T) {
	dir, extra := jsProject(t, jsWorkspace)
	env := newEnv(t, dir, extra...)
	for _, args := range [][]string{{"ls", "web", "util", "--json"}, {"ls", "web", "util", "--output=json"}} {
		r := cli(t, env, args...)
		var doc struct {
			Manager  string `json:"packageManager"`
			Packages []struct {
				Name         string   `json:"name"`
				Path         string   `json:"path"`
				Dependencies []string `json:"dependencies"`
				Dependents   []string `json:"dependents"`
				Tasks        []struct {
					Name string `json:"name"`
					ID   string `json:"id"`
				} `json:"tasks"`
			} `json:"packages"`
		}
		if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
			t.Fatalf("%v: %v\n%s%s", args, err, r.stdout, r.stderr)
		}
		if doc.Manager != "npm" || len(doc.Packages) != 2 {
			t.Fatalf("%v: %+v", args, doc)
		}
		web, util := doc.Packages[0], doc.Packages[1]
		if web.Name != "web" || web.Path != "apps/web" || !slices.Equal(web.Dependencies, []string{"@acme/ui", "util"}) || len(web.Tasks) != 2 || web.Tasks[0].Name != "build" || web.Tasks[0].ID != "web#build" {
			t.Errorf("%v: web %+v", args, web)
		}
		if util.Name != "util" || len(util.Dependencies) != 0 || !slices.Equal(util.Dependents, []string{"web"}) || len(util.Tasks) != 1 || util.Tasks[0].Name != "lint" {
			t.Errorf("%v: util %+v", args, util)
		}
	}
	text := cli(t, env, "ls", "web", "--output=pretty")
	for _, want := range []string{"web\n", "  path          apps/web\n", "  dependencies  @acme/ui, util\n", "  2 tasks\n", "    build  run "} {
		if !strings.Contains(text.stdout, want) {
			t.Errorf("ls web lacks %q:\n%s", want, text.stdout)
		}
	}
	for args, want := range map[string]string{
		"nope":             `no workspace package is named "nope"`,
		"web --filter=web": "not both",
		"--output=yaml":    "--output=yaml is not pretty or json",
	} {
		if r := cli(t, env, append([]string{"ls"}, strings.Fields(args)...)...); r.code != 2 || !strings.Contains(r.stderr, want) {
			t.Errorf("ls %s: exit %d %s", args, r.code, r.stderr)
		}
	}
}

func TestLsOfAPackageNeedsAWorkspace(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"shinsoku.yml": "version: 1\ngates:\n  check:\n    steps:\n      - id: a\n        run: \"true\"\n"})
	if r := cli(t, newEnv(t, dir), "ls", "web"); r.code != 2 || !strings.Contains(r.stderr, "holds none") {
		t.Fatalf("exit %d %s", r.code, r.stderr)
	}
}
