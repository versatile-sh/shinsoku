package app_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

const singleManifest = `{"name":"app","packageManager":"npm@10.9.0","scripts":{"build":"b","lint":"l"}}`

func TestARepositoryWithoutWorkspacesRunsItsRootScriptsAsOnePackage(t *testing.T) {
	dir, extra := jsProject(t, map[string]string{
		"package.json": singleManifest,
		"turbo.json":   `{"tasks":{"build":{"dependsOn":["^build","lint"]},"lint":{},"test":{}}}`,
	})
	env := newEnv(t, dir, extra...)
	ls := cli(t, env, "ls")
	if ls.code != app.ExitOK || !strings.Contains(ls.stdout, "  build  needs lint  dir .  run npm run build") || strings.Contains(ls.stdout, "#") || strings.Contains(ls.stdout, "test") {
		t.Fatalf("ls: %d\n%s%s", ls.code, ls.stdout, ls.stderr)
	}
	if r := cli(t, env, "run", "build", "--ui=stream"); r.code != app.ExitOK {
		t.Fatalf("run: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	base := filepath.Base(dir)
	if got, want := orderLog(t, extra), []string{base + " lint", base + " build"}; !slices.Equal(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
}

func TestSinglePackageReadsAWorkspaceRootAsOnePackage(t *testing.T) {
	dir, extra := jsProject(t, map[string]string{
		"package.json":     `{"name":"r","packageManager":"npm@10.9.0","workspaces":["p/*"],"scripts":{"build":"root"}}`,
		"p/a/package.json": `{"name":"a","scripts":{"build":"a"}}`,
		"turbo.json":       `{"tasks":{"build":{}}}`,
	})
	env := newEnv(t, dir, extra...)
	if r := cli(t, env, "run", "--dry"); r.code != app.ExitOK || !strings.Contains(r.stdout, "a#build") {
		t.Fatalf("workspace: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	r := cli(t, env, "run", "--dry=json", "--single-package")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, `"build"`) || strings.Contains(r.stdout, "a#build") {
		t.Fatalf("single: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
}

func TestSinglePackageRefusesPackageTasksFiltersAndAMissingScript(t *testing.T) {
	cases := map[string]struct {
		files map[string]string
		args  []string
		want  string
	}{
		"package task": {map[string]string{"package.json": singleManifest, "turbo.json": `{"tasks":{"build":{"dependsOn":["web#build"]}}}`}, nil, "fix: name the task without package#"},
		"no script":    {map[string]string{"package.json": singleManifest, "turbo.json": `{"tasks":{"deploy":{}}}`}, nil, "root package.json, which has no script named deploy"},
		"no manager":   {map[string]string{"package.json": `{"scripts":{"build":"b"}}`, "turbo.json": `{"tasks":{"build":{}}}`}, nil, "names no package manager and there is no lockfile"},
		"filter":       {map[string]string{"package.json": singleManifest, "turbo.json": `{"tasks":{"build":{}}}`}, []string{"--single-package", "--filter=app"}, "--filter and --affected have no packages"},
		"affected":     {map[string]string{"package.json": singleManifest, "turbo.json": `{"tasks":{"build":{}}}`}, []string{"--single-package", "--affected"}, "--filter and --affected have no packages"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			dir, extra := jsProject(t, c.files)
			r := cli(t, newEnv(t, dir, extra...), append([]string{"run", "--dry"}, c.args...)...)
			if r.code != app.ExitUsage || !strings.Contains(r.stderr, c.want) {
				t.Fatalf("%d %s", r.code, r.stderr)
			}
		})
	}
}

func TestThePackageManagerCheckVariableReadsOnePackageWithNoManagerAsNpm(t *testing.T) {
	dir, extra := jsProject(t, map[string]string{"package.json": `{"scripts":{"build":"b"}}`, "turbo.json": `{"tasks":{"build":{}}}`})
	r := cli(t, newEnv(t, dir, append(extra, "TURBO_DANGEROUSLY_DISABLE_PACKAGE_MANAGER_CHECK=true")...), "ls")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, "run npm run build") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
}
