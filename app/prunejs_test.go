package app_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

func TestPruneOfWorkspacePackagesWritesTheDockerLayout(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "ws")
	if err := os.CopyFS(dir, os.DirFS(filepath.Join("..", "lockfile", "testdata", "prune", "npm"))); err != nil {
		t.Fatal(err)
	}
	env := newEnv(t, dir)

	res := cli(t, env, "prune", "web", "--docker", "--use-gitignore=false")
	if res.code != app.ExitOK || !strings.Contains(res.stdout, "6 workspace packages (a, b, c, d, tool, web) and package-lock.json into out") {
		t.Fatalf("prune web --docker: %d\n%s%s", res.code, res.stdout, res.stderr)
	}
	got := tree(t, filepath.Join(dir, "out"))
	for _, want := range []string{"package-lock.json", "json/package-lock.json", "json/package.json", "json/apps/web/package.json", "full/apps/web/index.js", "full/packages/tool/index.js"} {
		if !slices.Contains(got, want) {
			t.Fatalf("out lacks %s: %v", want, got)
		}
	}
	if slices.Contains(got, "full/packages/other/package.json") || slices.Contains(got, "json/apps/admin/package.json") {
		t.Fatalf("out holds a package web does not need: %v", got)
	}

	prod := cli(t, env, "prune", "web", "--production", "--out-dir", "prod")
	if prod.code != app.ExitOK || !strings.Contains(prod.stdout, "5 workspace packages") {
		t.Fatalf("prune --production: %d\n%s%s", prod.code, prod.stdout, prod.stderr)
	}

	mixed := cli(t, env, "prune", "web", "./packages/a/...", "--out-dir", "mixed")
	if mixed.code != app.ExitUsage || !strings.Contains(mixed.stderr, "not both") {
		t.Fatalf("names and Go patterns: %d\n%s", mixed.code, mixed.stderr)
	}

	typo := cli(t, env, "prune", "wbe", "--out-dir", "typo")
	if typo.code != app.ExitUsage || !strings.Contains(typo.stderr, "wbe") || !strings.Contains(typo.stderr, "fix:") {
		t.Fatalf("prune of a name no package has: %d\n%s", typo.code, typo.stderr)
	}
}

func TestPruneProductionRefusesGoPackages(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, twoPackageModule(nil))
	res := cli(t, goEnv(t, dir), "prune", "./b", "--production")
	if res.code != app.ExitUsage || !strings.Contains(res.stderr, "--production") {
		t.Fatalf("prune ./b --production: %d\n%s", res.code, res.stderr)
	}
}
