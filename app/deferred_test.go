package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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
