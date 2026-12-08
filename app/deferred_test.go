package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
	"github.com/versatile-sh/shinsoku/schema"
)

const jitProject = `{
  "cache": {"agreements": 1},
  "tasks": {
    "gen": {"command": "mkdir -p gen && cat src/seed > gen/out.txt", "inputs": ["src/**"], "outputs": ["gen/**"]},
    "use": {"command": "cat gen/out.txt", "dependsOn": ["gen"], "inputs": ["!gen/**", {"mode": "jit", "globs": ["gen/**"]}], "outputs": []},
    "after": {"command": "echo after", "dependsOn": ["use"], "inputs": ["src/**"]},
    "plain": {"command": "echo plain", "inputs": ["src/**"]}
  }
}`

func jitCacheProject(t *testing.T) *cacheProject {
	t.Helper()
	p := newCacheProject(t, "", map[string]string{"src/seed": "A", "shinsoku.json": jitProject})
	if err := os.Remove(filepath.Join(p.dir, "shinsoku.yml")); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestADeferredTaskAndItsDependentsHaveNoKeyInThePlan(t *testing.T) {
	plan := planKeys(t, jitCacheProject(t).env)
	for id, want := range map[string]string{"use": "mode jit", "after": "it needs use"} {
		s := plan[id]
		if s.Decision != schema.CacheDeferred || s.Key != "" || !strings.Contains(s.Reason, want) {
			t.Errorf("%s: %+v, want deferred with %q", id, s, want)
		}
	}
	for _, id := range []string{"gen", "plain"} {
		if s := plan[id]; s.Key == "" || s.Decision == schema.CacheDeferred {
			t.Errorf("%s keeps its planned key: %+v", id, s)
		}
	}
}

func TestAJitKeyHashesWhatTheNeedWroteAndOnlyItsChangeMisses(t *testing.T) {
	p := jitCacheProject(t)
	key := func() (string, string) {
		t.Helper()
		r, rep := p.run(t)
		steps := byID(rep)
		if r.code != 0 || steps["use"].Cache == nil || steps["gen"].Cache == nil {
			t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
		}
		return steps["use"].Cache.Key, steps["gen"].Cache.Key
	}
	first, gen1 := key()
	if first == "" {
		t.Fatal("the jit task got no key when it ran")
	}
	again, _ := key()
	if again != first {
		t.Fatalf("same generated file, key %s then %s: the key was made before the need wrote it", first, again)
	}
	writeFiles(t, p.dir, map[string]string{"src/seed": "B"})
	changed, gen2 := key()
	if changed == first || gen2 == gen1 {
		t.Fatalf("a changed generated file kept the jit key %s (gen %s, %s)", changed, gen1, gen2)
	}
}

const dependencyOutputsProject = `{
  "cache": {"agreements": 1},
  "tasks": {
    "build": {"command": "mkdir -p dist && cat src/seed > dist/types.d.ts && echo $$ > dist/stamp.js", "inputs": ["src/**"], "outputs": ["dist/**"]},
    "types": {"command": "cat dist/types.d.ts", "dependsOn": ["build"], "inputs": [{"mode": "dependencyOutputs", "globs": ["dist/**/*.d.ts"]}], "outputs": []}
  }
}`

func TestADependencyOutputsKeyFollowsOnlyTheSelectedOutputs(t *testing.T) {
	p := newCacheProject(t, "", map[string]string{"src/seed": "A", "shinsoku.json": dependencyOutputsProject})
	if err := os.Remove(filepath.Join(p.dir, "shinsoku.yml")); err != nil {
		t.Fatal(err)
	}
	if s := planKeys(t, p.env)["types"]; s.Decision != schema.CacheDeferred || s.Key != "" || !strings.Contains(s.Reason, "mode dependencyOutputs") {
		t.Fatalf("types in the plan: %+v, want deferred", s)
	}
	key := func() string {
		t.Helper()
		r, rep := p.run(t, "--cache=local:w")
		s := byID(rep)["types"]
		if r.code != 0 || s.Cache == nil || s.Cache.Key == "" {
			t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
		}
		return s.Cache.Key
	}
	first := key()
	if again := key(); again != first {
		t.Fatalf("only dist/stamp.js changed, outside the globs, yet the key went %s to %s", first, again)
	}
	writeFiles(t, p.dir, map[string]string{"src/seed": "B"})
	if changed := key(); changed == first {
		t.Fatal("dist/types.d.ts changed, yet the dependencyOutputs key stayed")
	}
}

func TestADependencyOutputsTaskNeedsATaskWithOutputs(t *testing.T) {
	p := newCacheProject(t, "", map[string]string{"shinsoku.json": `{"tasks": {"a": {"command": "true"}, "b": {"command": "true", "dependsOn": ["a"], "inputs": [{"mode": "dependencyOutputs", "globs": ["x"]}]}}}`})
	if err := os.Remove(filepath.Join(p.dir, "shinsoku.yml")); err != nil {
		t.Fatal(err)
	}
	if r := cli(t, p.env, "run"); r.code != app.ExitUsage || !strings.Contains(r.stderr, "declares no outputs") {
		t.Fatalf("%d\n%s", r.code, r.stderr)
	}
}
