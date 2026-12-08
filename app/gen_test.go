package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
	"github.com/versatile-sh/shinsoku/schema"
)

func genFixture() map[string]string {
	return map[string]string{
		"package.json":             `{"name":"root","private":true,"packageManager":"npm@10.9.0","workspaces":["apps/*","packages/*"]}`,
		"package-lock.json":        `{"name":"root","lockfileVersion":3,"requires":true,"packages":{}}`,
		"packages/ui/package.json": `{"name":"ui","version":"1.0.0","scripts":{"build":"x"}}`,
		"shinsoku.json":            `{"cache":{"agreements":1},"tasks":{"build":{}}}`,
		".gitignore":               ".shinsoku/\n",
	}
}

const emptyPackage = `{
  "name": "@acme/foo",
  "version": "0.0.0",
  "private": true,
  "scripts": {
    "dev": "echo 'Add dev script here'",
    "build": "echo 'Add build script here'",
    "test": "echo 'Add test script here'",
    "lint": "echo 'Add lint script here'"
  }
}`

func TestGenWorkspacePutsAPackageInTheFolderOfItsType(t *testing.T) {
	dir, extra := jsProject(t, genFixture())
	env := newEnv(t, dir, extra...)
	r := cli(t, env, "gen", "workspace", "--name", "@acme/foo")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, "package @acme/foo joins the workspace at packages/foo") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if got := readFile(t, dir, "packages/foo/package.json"); got != emptyPackage {
		t.Fatalf("package.json\n%s", got)
	}
	if got := readFile(t, dir, "packages/foo/README.md"); got != "# `@acme/foo`" {
		t.Fatalf("README.md %q", got)
	}
	r = cli(t, env, "gen", "workspace", "--name", "site", "--type=app")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, "create apps/site/package.json") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
}

func TestGenWorkspaceDryRunWritesNothing(t *testing.T) {
	dir, extra := jsProject(t, genFixture())
	r := cli(t, newEnv(t, dir, extra...), "gen", "workspace", "--name", "foo", "--dry-run")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, "create packages/foo/README.md") || !strings.Contains(r.stdout, "nothing written") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "packages/foo")); err == nil {
		t.Fatal("a dry run wrote the package")
	}
}

func TestGenWorkspaceRefusesWhatWouldNotJoinTheGraph(t *testing.T) {
	dir, extra := jsProject(t, genFixture())
	env := newEnv(t, dir, extra...)
	for name, args := range map[string][]string{
		"outside the globs": {"--name", "foo", "--destination", "tools/foo"},
		"a taken name":      {"--name", "ui", "--destination", "apps/ui"},
		"an existing dir":   {"--name", "ui"},
		"a bad name":        {"--name", "Foo"},
		"no name":           {},
	} {
		r := cli(t, env, append([]string{"gen", "workspace"}, args...)...)
		if r.code != app.ExitUsage {
			t.Errorf("%s: %d\n%s%s", name, r.code, r.stdout, r.stderr)
		}
	}
	for _, p := range []string{"tools", "apps/ui"} {
		if _, err := os.Stat(filepath.Join(dir, p)); err == nil {
			t.Errorf("%s was written", p)
		}
	}
}

func TestAGeneratedPackageBuildsAndIsKeyedOnItsFirstRun(t *testing.T) {
	dir, extra := jsProject(t, genFixture())
	git(t, dir, "init", "-q")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "init")
	env := newEnv(t, dir, extra...)
	if r := cli(t, env, "gen", "workspace", "--name", "foo"); r.code != app.ExitOK {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	_, first := runCached(t, env)
	step := byID(first)["foo#build"]
	if step.Status != schema.StatusPassed || step.Cache == nil || step.Cache.Key == "" {
		t.Fatalf("foo#build on the first run: %+v", step)
	}
	_, second := runCached(t, env)
	again := byID(second)["foo#build"].Cache
	if again.Key != step.Cache.Key || again.Decision != schema.CacheShadow {
		t.Fatalf("second run %+v, first key %s", again, step.Cache.Key)
	}
}

func TestGenRendersAGeneratorFromItsFolder(t *testing.T) {
	files := genFixture()
	files["generators/lib/generator.json"] = `{"description":"a library","destination":"packages/{{ name | kebab }}","prompts":[{"name":"name","message":"library name","required":true},{"name":"license","default":"MIT"}]}`
	files["generators/lib/package.json.tmpl"] = `{"name":"{{ name | kebab }}","version":"0.0.0","license":"{{ license }}","scripts":{"build":"x"}}`
	files["generators/lib/src/index.ts"] = "export {}\n"
	dir, extra := jsProject(t, files)
	env := newEnv(t, dir, extra...)
	if r := cli(t, env, "gen"); r.code != app.ExitOK || !strings.Contains(r.stdout, "lib  a library") {
		t.Fatalf("list: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if r := cli(t, env, "gen", "lib"); r.code != app.ExitUsage || !strings.Contains(r.stderr, "--name (library name)") {
		t.Fatalf("missing prompt: %d\n%s", r.code, r.stderr)
	}
	r := cli(t, env, "gen", "lib", "--name", "Data Grid", "--license=Apache-2.0")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, "package data-grid joins the workspace at packages/data-grid") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if got := readFile(t, dir, "packages/data-grid/package.json"); !strings.Contains(got, `"license":"Apache-2.0"`) {
		t.Fatalf("package.json %s", got)
	}
	if r := cli(t, env, "gen", "lib", "--name", "Data Grid"); r.code != app.ExitUsage || !strings.Contains(r.stderr, "file exists") {
		t.Fatalf("second run: %d\n%s", r.code, r.stderr)
	}
	if r := cli(t, env, "gen", "lib", "--name", "Data Grid", "--force"); r.code != app.ExitOK || !strings.Contains(r.stdout, "overwrite packages/data-grid/src/index.ts") {
		t.Fatalf("force: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if r := cli(t, env, "gen", "nope"); r.code != app.ExitUsage || !strings.Contains(r.stderr, `no generator "nope"`) {
		t.Fatalf("unknown generator: %d\n%s", r.code, r.stderr)
	}
}

func TestGenDryRunFailsWhereTheRealRunWould(t *testing.T) {
	files := genFixture()
	files["generators/lib/generator.json"] = `{"destination":"packages/lib"}`
	files["generators/lib/a.txt"] = "a\n"
	files["packages/lib/a.txt"] = "mine\n"
	dir, extra := jsProject(t, files)
	env := newEnv(t, dir, extra...)
	for _, args := range [][]string{{"gen", "lib", "--dry-run"}, {"gen", "lib"}} {
		r := cli(t, env, args...)
		if r.code != app.ExitUsage || !strings.Contains(r.stderr, "packages/lib/a.txt") || strings.Contains(r.stdout, "overwrite") {
			t.Fatalf("%v: %d\n%s%s", args, r.code, r.stdout, r.stderr)
		}
	}
	if r := cli(t, env, "gen", "lib", "--dry-run", "--force"); r.code != app.ExitOK || !strings.Contains(r.stdout, "overwrite packages/lib/a.txt") {
		t.Fatalf("force: %d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if got := readFile(t, dir, "packages/lib/a.txt"); got != "mine\n" {
		t.Fatalf("a dry run wrote %q", got)
	}
}

func TestGenRefusesTwoPackagesOfOneNameInOnePlan(t *testing.T) {
	files := genFixture()
	files["generators/pair/generator.json"] = `{}`
	files["generators/pair/packages/one/package.json"] = `{"name":"same"}`
	files["generators/pair/packages/two/package.json"] = `{"name":"same"}`
	dir, extra := jsProject(t, files)
	r := cli(t, newEnv(t, dir, extra...), "gen", "pair")
	if r.code != app.ExitUsage || !strings.Contains(r.stderr, "two packages named same") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "packages/one")); err == nil {
		t.Fatal("a package was written")
	}
}

func TestGenListShowsBrokenGeneratorsAndTheHiddenWorkspace(t *testing.T) {
	files := genFixture()
	files["generators/ok/generator.json"] = `{"description":"fine"}`
	files["generators/bad/generator.json"] = `{"oops":1}`
	files["generators/workspace/generator.json"] = `{}`
	dir, extra := jsProject(t, files)
	r := cli(t, newEnv(t, dir, extra...), "gen")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, "ok  fine") || !strings.Contains(r.stdout, "bad  (broken:") || !strings.Contains(r.stderr, "generators/workspace is hidden") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
}

func TestGenRefusesAGeneratorThatIsASymlink(t *testing.T) {
	dir, extra := jsProject(t, genFixture())
	outside := t.TempDir()
	writeFiles(t, outside, map[string]string{"generator.json": `{}`, "secret.txt": "s\n"})
	if err := os.MkdirAll(filepath.Join(dir, "generators"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "generators", "ext")); err != nil {
		t.Fatal(err)
	}
	r := cli(t, newEnv(t, dir, extra...), "gen", "ext")
	if r.code != app.ExitUsage || !strings.Contains(r.stderr, "symbolic link") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "secret.txt")); err == nil {
		t.Fatal("a file was copied from outside the project")
	}
}
