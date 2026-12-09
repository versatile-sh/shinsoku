package app_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
)

const copiedManifest = `{
  "version": "1.0.0",
  "name": "ui",
  "scripts": {"build": "x", "name": "keep"}
}
`

func copyProject(t *testing.T) (string, app.Env) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	files := genFixture()
	files["packages/ui/package.json"] = copiedManifest
	files["packages/ui/src/index.ts"] = "export const ui = 1\n"
	files["packages/ui/run.sh"] = "#!/bin/sh\n"
	dir, extra := jsProject(t, files)
	if err := os.Chmod(filepath.Join(dir, "packages/ui/run.sh"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "init", "-q", "-b", "main")
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-q", "-m", "init")
	writeFiles(t, dir, map[string]string{"packages/ui/untracked.txt": "not copied", "packages/ui/node_modules/x/index.js": "ignored"})
	return dir, newEnv(t, dir, extra...)
}

func TestGenWorkspaceCopyCopiesTheTrackedFilesAndRenamesThePackage(t *testing.T) {
	dir, env := copyProject(t)
	r := cli(t, env, "gen", "workspace", "--copy", "ui", "--name", "@acme/ui2")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, "package @acme/ui2 joins the workspace at packages/ui2") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	want := strings.Replace(copiedManifest, `"name": "ui"`, `"name": "@acme/ui2"`, 1)
	if got := readFile(t, dir, "packages/ui2/package.json"); got != want {
		t.Fatalf("package.json\n%s\nwant\n%s", got, want)
	}
	if got := readFile(t, dir, "packages/ui2/src/index.ts"); got != "export const ui = 1\n" {
		t.Fatalf("src/index.ts %q", got)
	}
	for _, gone := range []string{"packages/ui2/untracked.txt", "packages/ui2/node_modules", "packages/ui2/README.md"} {
		if _, err := os.Stat(filepath.Join(dir, gone)); !os.IsNotExist(err) {
			t.Fatalf("%s was copied: %v", gone, err)
		}
	}
	if info, err := os.Stat(filepath.Join(dir, "packages/ui2/run.sh")); err != nil || runtime.GOOS != "windows" && info.Mode().Perm()&0o100 == 0 {
		t.Fatalf("run.sh lost its executable bit: %v %v", info.Mode(), err)
	}
	if got := readFile(t, dir, "packages/ui/package.json"); got != copiedManifest {
		t.Fatalf("the source changed:\n%s", got)
	}
}

func TestGenWorkspaceCopyByFolderAndDryRun(t *testing.T) {
	dir, env := copyProject(t)
	r := cli(t, env, "gen", "workspace", "--copy=packages/ui", "--name", "ui3", "--type=app", "--dry-run")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, "create apps/ui3/package.json") || !strings.Contains(r.stdout, "create apps/ui3/src/index.ts") || !strings.Contains(r.stdout, "nothing written") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "apps/ui3")); !os.IsNotExist(err) {
		t.Fatalf("the dry run wrote: %v", err)
	}
}

func TestGenWorkspaceCopyRefusesWhatItCannotCopy(t *testing.T) {
	_, env := copyProject(t)
	cases := map[string]struct {
		args []string
		want string
	}{
		"name taken":         {[]string{"--copy", "ui", "--name", "ui", "--destination", "packages/other"}, "already has a package ui"},
		"folder taken":       {[]string{"--copy", "ui", "--name", "fresh", "--destination", "packages/ui"}, "already holds files"},
		"inside the source":  {[]string{"--copy", "ui", "--name", "fresh", "--destination", "packages/ui/nested", "--force"}, "inside packages/ui"},
		"unknown package":    {[]string{"--copy", "nope", "--name", "fresh"}, "no workspace package"},
		"url":                {[]string{"--copy", "https://example.test/repo/tree/main/pkg", "--name", "fresh"}, "fetches no code from the network"},
		"copy and empty":     {[]string{"--copy", "ui", "--empty", "--name", "fresh"}, "give one of them"},
		"args on workspace":  {[]string{"--name", "fresh", "--args", "x"}, "--args answers the prompts of a generator"},
		"cwd and root apart": {[]string{"--name", "fresh", "--cwd", ".", "--root", "elsewhere"}, "both name the root"},
	}
	for name, c := range cases {
		r := cli(t, env, append([]string{"gen", "workspace"}, c.args...)...)
		if r.code != app.ExitUsage || !strings.Contains(r.stderr, c.want) {
			t.Errorf("%s: %d\n%s%s", name, r.code, r.stdout, r.stderr)
		}
	}
}

func TestGenWorkspaceCopyNeedsGit(t *testing.T) {
	dir, extra := jsProject(t, genFixture())
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	r := cli(t, newEnv(t, dir, extra...), "gen", "workspace", "--copy", "ui", "--name", "fresh")
	if r.code != app.ExitUsage || !strings.Contains(r.stderr, "files git tracks") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
}

func TestGenArgsAnswerThePromptsInOrderAndRootIsTheProject(t *testing.T) {
	files := genFixture()
	files["generators/lib/generator.json"] = `{"destination":"packages/{{ name | kebab }}","prompts":[{"name":"name","required":true},{"name":"license","default":"MIT"}]}`
	files["generators/lib/package.json.tmpl"] = `{"name":"{{ name | kebab }}","license":"{{ license }}"}`
	dir, extra := jsProject(t, files)
	env := newEnv(t, dir, extra...)
	env.Dir = t.TempDir()
	r := cli(t, env, "gen", "lib", "--root", dir, "--args", "Data Grid", "ISC")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, "package data-grid joins the workspace at packages/data-grid") {
		t.Fatalf("%d\n%s%s", r.code, r.stdout, r.stderr)
	}
	if got := readFile(t, dir, "packages/data-grid/package.json"); !strings.Contains(got, `"name":"data-grid"`) || !strings.Contains(got, `"license":"ISC"`) {
		t.Fatalf("package.json %s", got)
	}
	env.Dir = dir
	for args, want := range map[string]string{
		"--args a b c":            "3 answers",
		"--name x --args y":       "answer the same prompt",
		"--args":                  "needs at least one answer",
		"--args=Solo --dry-run x": "is not a flag",
	} {
		r := cli(t, env, append([]string{"gen", "lib"}, strings.Fields(args)...)...)
		if r.code != app.ExitUsage || !strings.Contains(r.stderr, want) {
			t.Errorf("%s: %d\n%s%s", args, r.code, r.stdout, r.stderr)
		}
	}
}
