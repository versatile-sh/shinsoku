//go:build turbodiff

package app_test

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWorkspaceRunsLikeTurborepo(t *testing.T) {
	if _, err := exec.LookPath("npm"); err != nil {
		t.Fatal("the comparison runs the scripts with npm, which is not on PATH")
	}
	files := map[string]string{}
	for k, v := range jsWorkspace {
		files[k] = strings.ReplaceAll(v, `"echo `, `"echo $npm_package_name:$npm_lifecycle_event >> ../../order.log; echo `)
	}
	files["turbo.json"] = `{"tasks":{"build":{"cache":false},"lint":{"dependsOn":["build"],"cache":false}}}`
	files["package-lock.json"] = `{"name":"root","lockfileVersion":3,"requires":true,"packages":{}}`
	ran := map[string][]string{}
	for _, tool := range []string{"turbo", "shinsoku"} {
		dir, _ := jsProject(t, files)
		if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
			t.Fatalf("git init: %v %s", err, out)
		}
		if tool == "turbo" {
			cmd := turboCommand("run", "build", "lint", "--concurrency=1")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "TURBO_TELEMETRY_DISABLED=1", "DO_NOT_TRACK=1")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("turbo: %v\n%s", err, out)
			}
		} else if r := cli(t, newEnv(t, dir), "run", "build", "lint", "--concurrency", "1"); r.code != 0 {
			t.Fatalf("shinsoku: %d %s %s", r.code, r.stdout, r.stderr)
		}
		data, err := os.ReadFile(filepath.Join(dir, "order.log"))
		if err != nil {
			t.Fatal(err)
		}
		ran[tool] = strings.Fields(string(data))
	}
	if len(ran["turbo"]) != 5 {
		t.Fatalf("turbo ran %v, want the 5 tasks of the fixture", ran["turbo"])
	}
	for tool, order := range ran {
		for _, pkg := range []string{"@acme/ui", "web"} {
			if slices.Index(order, pkg+":build") > slices.Index(order, pkg+":lint") {
				t.Errorf("%s ran %s lint before build: %v", tool, pkg, order)
			}
		}
	}
	turbo, ours := slices.Sorted(slices.Values(ran["turbo"])), slices.Sorted(slices.Values(ran["shinsoku"]))
	if !slices.Equal(turbo, ours) {
		t.Errorf("tasks run: turbo %v, shinsoku %v", turbo, ours)
	}
}

func turboCommand(args ...string) *exec.Cmd {
	if bin := os.Getenv("SHINSOKU_TURBO"); bin != "" {
		return exec.Command(bin, args...)
	}
	return exec.Command("npx", append([]string{"-y", "turbo@2.11.14"}, args...)...)
}

var graphFixture = map[string]string{
	"package.json":            `{"name":"root","private":true,"packageManager":"npm@10.9.0","workspaces":["packages/*","apps/*"]}`,
	"package-lock.json":       `{"name":"root","lockfileVersion":3,"requires":true,"packages":{}}`,
	"packages/a/package.json": `{"name":"a","version":"1.0.0","dependencies":{"b":"*","c":"*"},"scripts":{"build":"x","lint":"x"}}`,
	"packages/b/package.json": `{"name":"b","version":"1.0.0","dependencies":{"d":"*"},"scripts":{"lint":"x"}}`,
	"packages/c/package.json": `{"name":"c","version":"1.0.0","dependencies":{"d":"*"},"scripts":{"build":"x","test":"x"}}`,
	"packages/d/package.json": `{"name":"d","version":"1.0.0","scripts":{"build":"x","lint":"x"}}`,
	"apps/web/package.json":   `{"name":"web","version":"1.0.0","dependencies":{"a":"*"},"scripts":{"build":"x","lint":"x","test":"x"}}`,
	"turbo.json":              `{"tasks":{"build":{"dependsOn":["^build"]},"lint":{"dependsOn":["build","d#build"]},"test":{"dependsOn":["^lint","lint"]}}}`,
	"shinsoku.json":           `{"tasks":{"build":{"dependsOn":["^build"]},"lint":{"dependsOn":["build","d#build"]},"test":{"dependsOn":["^lint","lint"]}}}`,
}

type turboDry struct {
	Tasks []struct {
		TaskID       string   `json:"taskId"`
		Command      string   `json:"command"`
		Dependencies []string `json:"dependencies"`
	} `json:"tasks"`
}

func turboGraph(t *testing.T, dir string, tasks ...string) map[string][]string {
	t.Helper()
	cmd := turboCommand(append(append([]string{"run"}, tasks...), "--dry=json")...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TURBO_TELEMETRY_DISABLED=1", "DO_NOT_TRACK=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("turbo: %v", err)
	}
	var dry turboDry
	if err := json.Unmarshal(out, &dry); err != nil {
		t.Fatal(err)
	}
	deps, missing := map[string][]string{}, map[string]bool{}
	for _, task := range dry.Tasks {
		deps[task.TaskID] = task.Dependencies
		missing[task.TaskID] = task.Command == "<NONEXISTENT>"
	}
	var resolve func(id string) []string
	resolve = func(id string) []string {
		if !missing[id] {
			return []string{id}
		}
		var out []string
		for _, d := range deps[id] {
			out = append(out, resolve(d)...)
		}
		return out
	}
	graph := map[string][]string{}
	for id, ds := range deps {
		if missing[id] {
			continue
		}
		var all []string
		for _, d := range ds {
			all = append(all, resolve(d)...)
		}
		slices.Sort(all)
		graph[id] = slices.Compact(all)
	}
	return graph
}

func TestTaskGraphMatchesTurborepo(t *testing.T) {
	dir, extra := jsProject(t, graphFixture)
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	env := newEnv(t, dir, extra...)
	for _, tasks := range [][]string{{"build", "lint", "test"}, {"test"}, {"lint"}, {"web#test"}} {
		theirs := turboGraph(t, dir, tasks...)
		r := cli(t, env, append(append([]string{"run"}, tasks...), "--dry=json")...)
		if r.code != 0 {
			t.Fatalf("shinsoku %v: %d %s", tasks, r.code, r.stderr)
		}
		var plan struct {
			Waves [][]struct {
				ID    string   `json:"id"`
				Needs []string `json:"needs"`
			} `json:"waves"`
		}
		if err := json.Unmarshal([]byte(r.stdout), &plan); err != nil {
			t.Fatal(err)
		}
		ours := map[string][]string{}
		for _, w := range plan.Waves {
			for _, s := range w {
				ours[s.ID] = slices.Sorted(slices.Values(s.Needs))
			}
		}
		if len(theirs) == 0 || !maps.EqualFunc(theirs, ours, func(a, b []string) bool { return slices.Equal(a, b) }) {
			t.Errorf("run %v\n turbo    %v\n shinsoku %v", tasks, theirs, ours)
		}
	}
}
