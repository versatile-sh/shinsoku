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

type resolvedDef struct {
	Outputs    []string
	Inputs     []string
	Env        []string
	Cache      bool
	Persistent bool
}

var diamondDirs = map[string]string{"a": "packages/a", "b": "packages/b", "c": "packages/c", "d": "packages/d", "web": "apps/web"}

func diamondWithTurboFiles() map[string]string {
	files := map[string]string{}
	maps.Copy(files, graphFixture)
	delete(files, "shinsoku.json")
	files["apps/web/package.json"] = `{"name":"web","version":"1.0.0","dependencies":{"a":"*"},"scripts":{"build":"x","lint":"x","test":"x","dev":"x"}}`
	files["packages/c/package.json"] = `{"name":"c","version":"1.0.0","dependencies":{"d":"*"},"scripts":{"build":"x","test":"x","dev":"x"}}`
	files["turbo.json"] = `{
  // the diamond, with comments and trailing commas
  "$schema": "https://turborepo.dev/schema.json",
  "tasks": {
    "build": {"dependsOn": ["^build"], "outputs": ["dist/**"],},
    "lint": {"dependsOn": ["build", "d#build"]},
    /* block */
    "test": {"dependsOn": ["^lint", "lint"], "env": ["CI"]},
  },
}
`
	files["apps/web/turbo.json"] = `{
  "extends": ["//"],
  "tasks": {
    "build": {"outputs": ["$TURBO_EXTENDS$", ".next/**"], "dependsOn": ["$TURBO_EXTENDS$", "a#lint"]},
    "lint": {"cache": false, "inputs": ["src/**"]},
    "test": {"env": ["$TURBO_EXTENDS$", "DEBUG"], "outputs": ["coverage/**"]},
    "dev": {"persistent": true, "cache": false},
  },
}
`
	files["packages/c/turbo.json"] = `{
  "extends": ["//"],
  "tasks": {
    "test": {"extends": false},
    "build": {"dependsOn": ["^build"], "outputs": []},
  },
}
`
	return files
}

func turboResolved(t *testing.T, dir string, tasks ...string) (map[string]resolvedDef, map[string][]string) {
	t.Helper()
	cmd := turboCommand(append(append([]string{"run"}, tasks...), "--dry=json")...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TURBO_TELEMETRY_DISABLED=1", "DO_NOT_TRACK=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("turbo: %v", err)
	}
	var dry struct {
		Tasks []struct {
			TaskID       string   `json:"taskId"`
			Command      string   `json:"command"`
			Dependencies []string `json:"dependencies"`
			Resolved     struct {
				Outputs    []string `json:"outputs"`
				Inputs     []string `json:"inputs"`
				Env        []string `json:"env"`
				Cache      bool     `json:"cache"`
				Persistent bool     `json:"persistent"`
			} `json:"resolvedTaskDefinition"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(out, &dry); err != nil {
		t.Fatal(err)
	}
	defs, deps := map[string]resolvedDef{}, map[string][]string{}
	for _, task := range dry.Tasks {
		if task.Command == "<NONEXISTENT>" {
			continue
		}
		r := task.Resolved
		defs[task.TaskID] = resolvedDef{Outputs: slices.Sorted(slices.Values(r.Outputs)), Inputs: slices.Sorted(slices.Values(r.Inputs)), Env: slices.Sorted(slices.Values(r.Env)), Cache: r.Cache, Persistent: r.Persistent}
	}
	for id, g := range turboGraph(t, dir, tasks...) {
		deps[id] = g
	}
	return defs, deps
}

func unprefixed(pkgDir string, globs []string) []string {
	out := []string{}
	for _, g := range globs {
		out = append(out, strings.TrimPrefix(g, pkgDir+"/"))
	}
	return slices.Sorted(slices.Values(out))
}

func TestTurboJSONWithPackageFilesResolvesLikeTurborepo(t *testing.T) {
	dir, extra := jsProject(t, diamondWithTurboFiles())
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	tasks := []string{"build", "lint", "test", "dev"}
	theirs, theirDeps := turboResolved(t, dir, tasks...)
	r := cli(t, newEnv(t, dir, extra...), append(append([]string{"run"}, tasks...), "--dry=json")...)
	if r.code != 0 {
		t.Fatalf("shinsoku: %d %s", r.code, r.stderr)
	}
	var plan struct {
		Waves [][]struct {
			ID         string   `json:"id"`
			Needs      []string `json:"needs"`
			Inputs     []string `json:"inputs"`
			Outputs    []string `json:"outputs"`
			Env        []string `json:"env"`
			NoCache    bool     `json:"noCache"`
			Persistent bool     `json:"persistent"`
		} `json:"waves"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &plan); err != nil {
		t.Fatal(err)
	}
	ours, ourDeps := map[string]resolvedDef{}, map[string][]string{}
	for _, w := range plan.Waves {
		for _, s := range w {
			pkg, _, _ := strings.Cut(s.ID, "#")
			ours[s.ID] = resolvedDef{Outputs: unprefixed(diamondDirs[pkg], s.Outputs), Inputs: unprefixed(diamondDirs[pkg], s.Inputs), Env: slices.Sorted(slices.Values(append([]string{}, s.Env...))), Cache: !s.NoCache, Persistent: s.Persistent}
			ourDeps[s.ID] = slices.Sorted(slices.Values(s.Needs))
		}
	}
	for id, def := range theirs {
		if def.Env == nil {
			def.Env = []string{}
		}
		if def.Outputs == nil {
			def.Outputs = []string{}
		}
		if def.Inputs == nil {
			def.Inputs = []string{}
		}
		theirs[id] = def
	}
	for id, def := range ours {
		if def.Env == nil {
			def.Env = []string{}
		}
		ours[id] = def
	}
	if len(theirs) < 8 || !slices.Equal(theirs["web#build"].Outputs, []string{".next/**", "dist/**"}) || theirs["web#dev"].Persistent == false {
		t.Fatalf("the fixture no longer exercises the package files: %+v", theirs)
	}
	if !maps.EqualFunc(theirs, ours, func(a, b resolvedDef) bool {
		return slices.Equal(a.Outputs, b.Outputs) && slices.Equal(a.Inputs, b.Inputs) && slices.Equal(a.Env, b.Env) && a.Cache == b.Cache && a.Persistent == b.Persistent
	}) {
		t.Errorf("resolved task definitions\n turbo    %+v\n shinsoku %+v", theirs, ours)
	}
	if !maps.EqualFunc(theirDeps, ourDeps, slices.Equal) {
		t.Errorf("task graph\n turbo    %v\n shinsoku %v", theirDeps, ourDeps)
	}
}
