package app_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

type dryStep struct {
	ID      string   `json:"id"`
	Needs   []string `json:"needs"`
	Outputs []string `json:"outputs"`
	NoCache bool     `json:"noCache"`
}

func dryPlan(t *testing.T, r result) map[string]dryStep {
	t.Helper()
	if r.code != 0 {
		t.Fatalf("exit %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	var plan struct {
		Waves [][]dryStep `json:"waves"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &plan); err != nil {
		t.Fatalf("%v\n%s", err, r.stdout)
	}
	out := map[string]dryStep{}
	for _, w := range plan.Waves {
		for _, s := range w {
			out[s.ID] = s
		}
	}
	return out
}

func turboProject(extra map[string]string) map[string]string {
	files := map[string]string{
		"package.json":             `{"name":"root","private":true,"packageManager":"npm@10.9.0","workspaces":["packages/*","apps/*"]}`,
		"packages/ui/package.json": `{"name":"ui","version":"1.0.0","scripts":{"build":"x","lint":"x"}}`,
		"apps/web/package.json":    `{"name":"web","version":"1.0.0","dependencies":{"ui":"*"},"scripts":{"build":"x","lint":"x","test":"x","dev":"x"}}`,
		"turbo.json": `{
  // root
  "$schema": "https://turborepo.dev/schema.json",
  "tags": ["x"],
  "tasks": {
    "build": {"dependsOn": ["^build"], "outputs": ["dist/**"],},
    "lint": {"dependsOn": ["build"]},
    "test": {"dependsOn": ["lint"]},
  },
}
`,
		"apps/web/turbo.json": `{
  "extends": ["//"],
  "tasks": {
    "build": {"outputs": ["$TURBO_EXTENDS$", ".next/**"], "dependsOn": ["$TURBO_EXTENDS$", "ui#lint"]},
    "lint": {"cache": false},
    "test": {"extends": false},
    "dev": {"persistent": true, "cache": false},
  },
}
`,
	}
	for k, v := range extra {
		files[k] = v
	}
	return files
}

func TestATurboJSONWithPackageFilesLoadsAndMergesLikeTurborepo(t *testing.T) {
	dir, extra := jsProject(t, turboProject(nil))
	r := cli(t, newEnv(t, dir, extra...), "run", "build", "lint", "test", "dev", "--dry=json")
	plan := dryPlan(t, r)
	if _, ok := plan["web#test"]; ok {
		t.Error("web#test runs though web excludes it")
	}
	if got := slices.Sorted(slices.Values(plan["web#build"].Needs)); !slices.Equal(got, []string{"ui#build", "ui#lint"}) {
		t.Errorf("web#build needs %v", got)
	}
	if got := plan["web#build"].Outputs; !slices.Equal(got, []string{"apps/web/dist/**", "apps/web/.next/**"}) {
		t.Errorf("web#build outputs %v", got)
	}
	if !plan["web#lint"].NoCache || plan["ui#lint"].NoCache {
		t.Errorf("cache false belongs to web#lint only: %+v %+v", plan["web#lint"], plan["ui#lint"])
	}
	if _, ok := plan["web#dev"]; !ok {
		t.Error("web#dev is missing")
	}
	if _, ok := plan["ui#dev"]; ok {
		t.Error("ui has no dev script")
	}
	if !strings.Contains(r.stderr, "turbo.json: key tags is ignored") {
		t.Errorf("stderr %q", r.stderr)
	}
}

func TestShinsokuJSONWinsOverTurboJSONButTwoTurboFilesConflict(t *testing.T) {
	dir, extra := jsProject(t, turboProject(map[string]string{"shinsoku.json": `{"tasks":{"only":{"command":"true"}}}`}))
	plan := dryPlan(t, cli(t, newEnv(t, dir, extra...), "run", "--dry=json"))
	if len(plan) != 1 || plan["only"].ID != "only" {
		t.Errorf("plan %v", plan)
	}
	dir, extra = jsProject(t, turboProject(map[string]string{"turbo.jsonc": `{"tasks":{}}`}))
	r := cli(t, newEnv(t, dir, extra...), "run", "--dry=json")
	if r.code == 0 || !strings.Contains(r.stderr, "both turbo.json and turbo.jsonc") {
		t.Errorf("exit %d\n%s", r.code, r.stderr)
	}
}

func TestAPackageFileThatBreaksARuleStopsTheLoadNamingTheFile(t *testing.T) {
	dir, extra := jsProject(t, turboProject(map[string]string{"apps/web/turbo.json": `{"extends": ["//"], "globalEnv": ["A"]}`}))
	r := cli(t, newEnv(t, dir, extra...), "run", "build", "--dry=json")
	if r.code == 0 || !strings.Contains(r.stderr, `apps/web/turbo.json: unknown key "globalEnv"`) {
		t.Errorf("exit %d\n%s", r.code, r.stderr)
	}
}
