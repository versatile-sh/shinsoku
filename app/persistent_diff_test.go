//go:build turbodiff

package app_test

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func persistentFixture(config string) map[string]string {
	return map[string]string{
		"package.json":          `{"name":"root","private":true,"packageManager":"npm@10.9.0","workspaces":["apps/*"]}`,
		"package-lock.json":     `{"name":"root","lockfileVersion":3,"requires":true,"packages":{}}`,
		"apps/web/package.json": `{"name":"web","version":"1.0.0","scripts":{"dev":"x","e2e":"x","build":"x"}}`,
		"apps/api/package.json": `{"name":"api","version":"1.0.0","scripts":{"dev":"x","build":"x"}}`,
		"turbo.json":            config,
		"shinsoku.json":         config,
	}
}

func TestPersistentRulesMatchTurborepo(t *testing.T) {
	config := `{"tasks":{"dev":{"persistent":true,"cache":false,"with":["build"]},"build":{},"e2e":{"dependsOn":["dev"]}}}`
	dir, extra := jsProject(t, persistentFixture(config))
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	cmd := turboCommand("run", "e2e", "--dry=json")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TURBO_TELEMETRY_DISABLED=1", "DO_NOT_TRACK=1")
	theirs, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("turbo accepted a task that depends on a persistent task")
	}
	r := cli(t, newEnv(t, dir, extra...), "run", "e2e", "--dry=json")
	if r.code == 0 {
		t.Fatal("shinsoku accepted a task that depends on a persistent task")
	}
	named := 0
	for _, id := range []string{"web#dev", "web#e2e", "api#dev", "api#e2e"} {
		if strings.Contains(r.stderr, id) {
			named++
			if !strings.Contains(string(theirs), id) {
				t.Errorf("shinsoku names %s, turbo does not\nturbo: %s\nshinsoku: %s", id, theirs, r.stderr)
			}
		}
	}
	if named < 2 {
		t.Errorf("shinsoku names %d of the tasks of the refused edge: %s", named, r.stderr)
	}
}

func TestWithSelectsTheTasksTurborepoSelects(t *testing.T) {
	config := `{"tasks":{"dev":{"persistent":true,"cache":false,"with":["build"]},"build":{}}}`
	dir, extra := jsProject(t, persistentFixture(config))
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	theirs := turboGraph(t, dir, "dev")
	r := cli(t, newEnv(t, dir, extra...), "run", "dev", "--dry=json")
	if r.code != 0 {
		t.Fatalf("shinsoku: %d %s", r.code, r.stderr)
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
	if len(theirs) != 4 || !maps.EqualFunc(theirs, ours, slices.Equal) {
		t.Errorf("turbo %v\nshinsoku %v", theirs, ours)
	}
}
