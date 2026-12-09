package app_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

func jsonCacheEnv(t *testing.T, config string, files map[string]string) app.Env {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, files)
	writeFiles(t, dir, map[string]string{"shinsoku.json": config})
	env := newEnv(t, dir)
	env.Registry.Repo = treeRepo{tree: func() string { return "tree-1" }}
	return env
}

func cachedTask(flags string) string {
	return `{"futureFlags": {` + flags + `}, "cache": {"agreements": 1}, "tasks": {"s": {"command": "echo s", "inputs": ["src/**"]}}}`
}

func TestHashFilePermissionsPutsTheExecutableBitInTheKey(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows files have no executable bit")
	}
	for flags, moves := range map[string]bool{``: false, `"hashFilePermissions": true`: true} {
		env := jsonCacheEnv(t, cachedTask(flags), map[string]string{"src/a": "a"})
		before := planKeys(t, env)["s"].Key
		if err := os.Chmod(filepath.Join(env.Dir, "src", "a"), 0o755); err != nil {
			t.Fatal(err)
		}
		after := planKeys(t, env)["s"].Key
		if len(before) != 64 || (before != after) != moves {
			t.Errorf("%q: key %s then %s, want moved %v", flags, before, after, moves)
		}
	}
}

func TestErrorsOnlyShowHashPrintsTheKeyOfATaskThatPassed(t *testing.T) {
	for flags, shows := range map[string]bool{``: false, `"errorsOnlyShowHash": true`: true} {
		env := jsonCacheEnv(t, cachedTask(flags), map[string]string{"src/a": "a"})
		key := planKeys(t, env)["s"].Key
		r := cli(t, env, "run", "--output-logs=errors-only")
		if r.code != app.ExitOK {
			t.Fatalf("%q: exit %d\n%s%s", flags, r.code, r.stdout, r.stderr)
		}
		line := "s: cache miss, executing " + key + " (only logging errors)"
		if strings.Contains(r.stdout, line) != shows || strings.Contains(r.stdout, "s: s\n") {
			t.Errorf("%q: output\n%s", flags, r.stdout)
		}
	}
}

func TestLongerSignatureKeyRefusesAShortKey(t *testing.T) {
	for flags, refused := range map[string]bool{``: false, `"longerSignatureKey": true`: true} {
		env := jsonCacheEnv(t, cachedTask(flags), map[string]string{"src/a": "a"})
		env.Environ = append(env.Environ, "SHINSOKU_REMOTE_CACHE_SIGNATURE_KEY=0123456789abcdef")
		r := cli(t, env, "run", "--cache=local:rw,remote:rw", "--api", "http://127.0.0.1:1", "--token", "tok", "--signature", "--dry")
		if got := r.code == app.ExitUsage && strings.Contains(r.stderr, "at least 32 bytes, and it has 16"); got != refused {
			t.Errorf("%q: exit %d\n%s", flags, r.code, r.stderr)
		}
	}
}

func TestGlobalInputsReachTheKeyOfEachTaskWithInputs(t *testing.T) {
	config := `{"futureFlags": {"globalConfiguration": true}, "global": {"inputs": ["tsconfig.base.json"]}, "cache": {"agreements": 1},
	  "tasks": {"s": {"command": "echo s", "inputs": ["src/**"]}, "bare": {"command": "echo bare"}}}`
	env := jsonCacheEnv(t, config, map[string]string{"src/a": "a", "tsconfig.base.json": "1"})
	before := planKeys(t, env)
	writeFiles(t, env.Dir, map[string]string{"tsconfig.base.json": "2"})
	after := planKeys(t, env)
	if before["s"].Key == "" || before["s"].Key == after["s"].Key {
		t.Errorf("a global input did not move the key: %s", before["s"].Key)
	}
	if before["bare"].Key != after["bare"].Key {
		t.Errorf("a task without inputs got the global inputs")
	}
}

func TestGithubBaseRefIsTheAffectedBaseWithTheFlag(t *testing.T) {
	for _, tc := range []struct {
		name, flags, ref string
		want             []string
	}{
		{"flag off keeps main", ``, "base", nil},
		{"local branch", `"githubActionsRemoteBaseRefFallback": true`, "base", []string{"a#build", "b#build", "web#build"}},
		{"remote branch when the local one is missing", `"githubActionsRemoteBaseRefFallback": true`, "remote-only", []string{"a#build", "b#build", "web#build"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, extra := futureProject(t, tc.flags, `{"build":{"dependsOn":["^build"]}}`, nil, "packages/b/change.txt")
			gitIn(t, dir, "branch", "base", "HEAD~1")
			gitIn(t, dir, "update-ref", "refs/remotes/origin/remote-only", "HEAD~1")
			steps := stepsOf(t, affectedRun(t, dir, append(extra, "SHINSOKU_SCM_BASE=", "TURBO_SCM_BASE=", "GITHUB_BASE_REF="+tc.ref)))
			var ran []string
			for _, id := range idsOf(steps) {
				if steps[id].Status == "passed" {
					ran = append(ran, id)
				}
			}
			if strings.Join(ran, " ") != strings.Join(tc.want, " ") {
				t.Fatalf("ran %v, want %v", ran, tc.want)
			}
		})
	}
}

func TestDescriptionIsShownByLsAndQueryTasks(t *testing.T) {
	dir, extra := futureProject(t, ``, `{"build":{"dependsOn":["^build"],"description":"compile the package"}}`, nil, "packages/b/change.txt")
	env := newEnv(t, dir, extra...)
	for _, args := range [][]string{{"ls", "b"}, {"ls", "b", "--json"}, {"query", "tasks", "--json"}, {"query", "tasks"}} {
		r := cli(t, env, args...)
		if r.code != app.ExitOK || !strings.Contains(r.stdout, "compile the package") {
			t.Errorf("%v: exit %d\n%s%s", args, r.code, r.stdout, r.stderr)
		}
	}
}
