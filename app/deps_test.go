package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func depsFiles(webNeeds string) map[string]string {
	return map[string]string{
		"package.json":             `{"name":"root","private":true,"packageManager":"npm@10.9.0","workspaces":["packages/*","apps/*"]}`,
		"packages/ui/package.json": `{"name":"ui","version":"1.0.0","scripts":{"build":"x"}}`,
		"packages/ui/src/index.js": "export const v = 1;\n",
		"apps/web/package.json":    `{"name":"web","version":"1.0.0","dependencies":{"ui":"*"},"scripts":{"build":"x","test":"x"}}`,
		"apps/web/src/index.js":    "export const app = 1;\n",
		"shinsoku.json":            `{"cache":{"agreements":1},"tasks":{"build":{"dependsOn":["^build"],"inputs":["src/**"],"outputs":[]},"test":{"dependsOn":[` + webNeeds + `],"inputs":["src/**"]}}}`,
		".gitignore":               ".shinsoku/\n",
	}
}

func decisionsAfterEditingUI(t *testing.T, webNeeds string) (before, after map[string]string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir, extra := jsProject(t, depsFiles(webNeeds))
	git(t, dir, "init", "-q")
	commitChange(t, dir, "init")
	env := newEnv(t, dir, extra...)
	for i := range 3 {
		r := cli(t, env, "run", "test", "--json")
		if r.code != 0 {
			t.Fatalf("exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
		}
		before = cacheDecisions(runReport(t, r))
		if i == 0 {
			if err := os.WriteFile(filepath.Join(dir, "NOTES.md"), []byte("a new tree\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			commitChange(t, dir, "notes")
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "packages/ui/src/index.js"), []byte("export const v = 2;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	commitChange(t, dir, "edit ui")
	return before, cacheDecisions(runReport(t, cli(t, env, "run", "test", "--json")))
}

func TestAnEditToADependencyReachesTheTaskThroughCaretNeeds(t *testing.T) {
	before, got := decisionsAfterEditingUI(t, `"^build"`)
	if before["web#test"] != "served/cached" {
		t.Fatalf("before the edit: %v, want web#test served", before)
	}
	if !strings.HasPrefix(got["ui#build"], "absent") || !strings.HasPrefix(got["web#test"], "absent") {
		t.Errorf("with ^build: %v, want ui#build and web#test to miss", got)
	}
}

func TestWithoutTheEdgeADependencyEditIsNotSeen(t *testing.T) {
	before, got := decisionsAfterEditingUI(t, ``)
	if before["web#test"] != "served/cached" {
		t.Fatalf("before the edit: %v, want web#test served", before)
	}
	if got["web#test"] != "served/cached" {
		t.Errorf("without the edge: %v, want web#test served from the cache, as Turborepo does (stale source S8)", got)
	}
}

func TestAWorkspaceNeedWithoutWorkspaceTasksIsAConfigError(t *testing.T) {
	dir, extra := jsProject(t, map[string]string{"shinsoku.json": `{"tasks":{"e2e":{"command":"x","dependsOn":["web#build"]}}}`})
	r := cli(t, newEnv(t, dir, extra...), "run")
	if r.code != 2 || !strings.Contains(r.stderr, "no task of this file runs a package script") {
		t.Errorf("exit %d %s", r.code, r.stderr)
	}
}
