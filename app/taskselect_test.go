package app_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

const taggedProject = `{
  "tasks": {
    "build": {"command": "echo build"},
    "lint": {"command": "echo lint", "tags": ["check"]},
    "test": {"command": "echo test", "dependsOn": ["build"], "tags": ["check", "slow"]},
    "deploy": {"command": "echo deploy", "dependsOn": ["test"]}
  }
}`

func listed(t *testing.T, env app.Env, args ...string) []string {
	t.Helper()
	r := cli(t, env, append([]string{"ls", "--json"}, args...)...)
	if r.code != app.ExitOK {
		t.Fatalf("%v: %d %s", args, r.code, r.stderr)
	}
	var doc struct {
		Tasks []struct {
			ID string `json:"id"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatalf("%v: %v\n%s", args, err, r.stdout)
	}
	var ids []string
	for _, task := range doc.Tasks {
		ids = append(ids, task.ID)
	}
	slices.Sort(ids)
	return ids
}

func TestTagSelectorsChooseTasksThroughTheTaskGraph(t *testing.T) {
	env := flagsTaggedEnv(t)
	for filter, want := range map[string][]string{
		"tag:check":     {"lint", "test"},
		"tag:slow":      {"test"},
		"!tag:check":    {"build", "deploy"},
		"tag:check...":  {"build", "lint", "test"},
		"...tag:slow":   {"deploy", "test"},
		"...^tag:slow":  {"deploy"},
		`tag:"check"`:   {"lint", "test"},
		"tag:Check":     nil,
		"...^tag:check": {"deploy"},
	} {
		if got := listed(t, env, "--filter="+filter); !slices.Equal(got, want) {
			t.Errorf("--filter=%s: %v, want %v", filter, got, want)
		}
	}
}

func TestATagRunKeepsTheTasksItNeedsAndTheDryPlanShowsTags(t *testing.T) {
	r := cli(t, flagsTaggedEnv(t), "run", "--filter=tag:slow", "--dry=json")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, `"id": "build"`) || strings.Contains(r.stdout, `"id": "deploy"`) || !strings.Contains(r.stdout, `"slow"`) {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
}

func flagsTaggedEnv(t *testing.T) app.Env {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"shinsoku.json": taggedProject})
	return newEnv(t, dir)
}
