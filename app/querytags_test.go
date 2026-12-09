package app_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

type taggedTask struct {
	ID   string   `json:"id"`
	Tags []string `json:"tags"`
}

func queried(t *testing.T, env app.Env, args ...string) ([]string, []string, map[string][]string) {
	t.Helper()
	r := cli(t, env, append([]string{"query"}, append(args, "--json")...)...)
	if r.code != app.ExitOK {
		t.Fatalf("%v: %d %s", args, r.code, r.stderr)
	}
	var doc struct {
		Packages []struct {
			Name string `json:"name"`
		} `json:"packages"`
		Tasks []taggedTask `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatalf("%v: %v\n%s", args, err, r.stdout)
	}
	var pkgs, ids []string
	tags := map[string][]string{}
	for _, p := range doc.Packages {
		pkgs = append(pkgs, p.Name)
	}
	for _, task := range doc.Tasks {
		ids = append(ids, task.ID)
		tags[task.ID] = task.Tags
	}
	slices.Sort(pkgs)
	slices.Sort(ids)
	return pkgs, ids, tags
}

func TestQueryTasksTakesTagSelectorsWithoutAWorkspace(t *testing.T) {
	env := flagsTaggedEnv(t)
	for filter, want := range map[string][]string{
		"tag:check":     {"lint", "test"},
		"!tag:check":    {"build", "deploy"},
		"tag:check...":  {"build", "lint", "test"},
		"...^tag:slow":  {"deploy"},
		`tag:"slow"`:    {"test"},
		"tag:Check":     nil,
		"...^tag:check": {"deploy"},
	} {
		if _, got, _ := queried(t, env, "tasks", "--filter="+filter); !slices.Equal(got, want) {
			t.Errorf("--filter=%s: %v, want %v", filter, got, want)
		}
	}
	_, ids, tags := queried(t, env, "tasks", "test", "lint", "--filter=tag:slow")
	if !slices.Equal(ids, []string{"test"}) || !slices.Equal(tags["test"], []string{"check", "slow"}) {
		t.Fatalf("named and tagged: %v %v", ids, tags)
	}
	if _, _, tags := queried(t, env, "tasks", "build"); tags["build"] != nil {
		t.Fatalf("an untagged task lists tags %v", tags["build"])
	}
}

func TestQueryTakesTagSelectorsOnPackagesAndAffected(t *testing.T) {
	dir, extra := filterProject(t)
	if err := os.WriteFile(filepath.Join(dir, "packages", "b", "turbo.json"), []byte(`{"extends":["//"],"tags":["core"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	env := newEnv(t, dir, extra...)
	if pkgs, _, _ := queried(t, env, "packages", "--filter=tag:core"); !slices.Equal(pkgs, []string{"b"}) {
		t.Errorf("packages: %v", pkgs)
	}
	if _, ids, _ := queried(t, env, "tasks", "--filter=tag:core"); !slices.Equal(ids, []string{"b#build"}) {
		t.Errorf("tasks: %v", ids)
	}
	if _, ids, _ := queried(t, env, "tasks", "--filter=b#build..."); !slices.Equal(ids, []string{"b#build", "d#build"}) {
		t.Errorf("task and its needs: %v", ids)
	}
	if pkgs, _, _ := queried(t, env, "affected", "--base=HEAD~1", "--filter=tag:core"); !slices.Equal(pkgs, []string{"b"}) {
		t.Errorf("affected packages: %v", pkgs)
	}
	if _, ids, _ := queried(t, env, "affected", "--tasks", "--base=HEAD~1", "--filter=...tag:core"); !slices.Equal(ids, []string{"a#build", "b#build", "web#build"}) {
		t.Errorf("affected tasks: %v", ids)
	}
	if pkgs, _, _ := queried(t, env, "affected", "--base=HEAD~1", "--filter=d#build"); pkgs != nil {
		t.Errorf("an unaffected package's task: %v", pkgs)
	}
	if _, ids, _ := queried(t, env, "tasks", "--filter=d", "--filter=tag:core"); !slices.Equal(ids, []string{"b#build", "d#build"}) {
		t.Errorf("a package and a task selector: %v", ids)
	}
	if _, ids, _ := queried(t, env, "tasks", "--filter=...d", "--filter=!tag:core"); !slices.Equal(ids, []string{"a#build", "c#build", "d#build", "web#build"}) {
		t.Errorf("a package selector narrowed by a task exclusion: %v", ids)
	}
	if pkgs, _, _ := queried(t, env, "packages", "--filter=d", "--filter=tag:core"); !slices.Equal(pkgs, []string{"b", "d"}) {
		t.Errorf("packages of a mixed list: %v", pkgs)
	}
}
