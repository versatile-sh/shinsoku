package app_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func pkgJSON(name string, deps ...string) string {
	body := `{"name":"` + name + `","version":"1.0.0","scripts":{"build":"echo ` + name + `"}`
	if len(deps) > 0 {
		body += `,"dependencies":{"` + strings.Join(deps, `":"*","`) + `":"*"}`
	}
	return body + "}"
}

var diamondProject = map[string]string{
	"package.json":             `{"name":"root","private":true,"packageManager":"npm@10.9.0","workspaces":["packages/*","apps/*"]}`,
	"packages/a/package.json":  pkgJSON("a", "b", "c"),
	"packages/b/package.json":  pkgJSON("b", "d"),
	"packages/c/package.json":  pkgJSON("c", "d"),
	"packages/d/package.json":  pkgJSON("d"),
	"apps/web/package.json":    pkgJSON("web", "a"),
	"shinsoku.json":            `{"tasks":{"build":{"dependsOn":["^build"]}}}`,
	".gitignore":               ".shinsoku/\n",
	"turbo.json":               `{"tasks":{"build":{"dependsOn":["^build"],"cache":false}}}`,
	"package-lock.json":        `{"name":"root","lockfileVersion":3,"requires":true,"packages":{}}`,
	"packages/d/src/index.txt": "1",
}

func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func filterProject(t *testing.T) (string, []string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir, extra := jsProject(t, diamondProject)
	gitIn(t, dir, "init", "-q", "-b", "main")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "base")
	if err := os.WriteFile(filepath.Join(dir, "packages/b/change.txt"), []byte("2"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "change b")
	return dir, extra
}

func ranSteps(t *testing.T, r result) []string {
	t.Helper()
	if r.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	var ids []string
	for _, s := range runReport(t, r).Steps {
		ids = append(ids, s.ID)
	}
	slices.Sort(ids)
	return ids
}

func TestRunFilterSelectsPackages(t *testing.T) {
	dir, extra := filterProject(t)
	cases := []struct {
		name string
		args []string
		want []string
	}{
		{"one package pulls its dependencies' tasks", []string{"--filter=b"}, []string{"b#build", "d#build"}},
		{"only skips them", []string{"build", "--only", "--filter=b"}, []string{"b#build"}},
		{"dependents", []string{"build", "--only", "--filter=...d"}, []string{"a#build", "b#build", "c#build", "d#build", "web#build"}},
		{"dependents without self", []string{"build", "--only", "--filter=...^d"}, []string{"a#build", "b#build", "c#build", "web#build"}},
		{"dependencies", []string{"build", "--only", "--filter=a..."}, []string{"a#build", "b#build", "c#build", "d#build"}},
		{"directory", []string{"build", "--only", "--filter=./packages/*"}, []string{"a#build", "b#build", "c#build", "d#build"}},
		{"directory in braces", []string{"build", "--only", "--filter={./apps/*}"}, []string{"web#build"}},
		{"glob", []string{"build", "--only", "--filter=*b"}, []string{"b#build", "web#build"}},
		{"exclusion", []string{"build", "--only", "--filter=./packages/*", "--filter=!d"}, []string{"a#build", "b#build", "c#build"}},
		{"union", []string{"build", "--only", "--filter=web", "--filter=d"}, []string{"d#build", "web#build"}},
		{"changed since the previous commit", []string{"build", "--only", "--filter=[HEAD~1]"}, []string{"b#build"}},
		{"changed range with dependents", []string{"build", "--only", "--filter=...[HEAD~1...HEAD]"}, []string{"a#build", "b#build", "web#build"}},
		{"nothing selected", []string{"build", "--only", "--filter=@none/*"}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := cli(t, newEnv(t, dir, extra...), append([]string{"run", "--json", "--no-cache", "--concurrency", "1"}, tc.args...)...)
			if got := ranSteps(t, r); !slices.Equal(got, tc.want) && (len(got) > 0 || len(tc.want) > 0) {
				t.Errorf("ran %v, want %v", got, tc.want)
			}
		})
	}
}

func TestRunFilterSeesUncommittedChanges(t *testing.T) {
	dir, extra := filterProject(t)
	if err := os.WriteFile(filepath.Join(dir, "packages/c/new.txt"), []byte("untracked"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := cli(t, newEnv(t, dir, extra...), "run", "build", "--only", "--filter=[HEAD]", "--json", "--no-cache")
	if got := ranSteps(t, r); !slices.Equal(got, []string{"c#build"}) {
		t.Errorf("ran %v", got)
	}
}

func TestFilterSyntaxAndUnknownNamesExitTwoWithTheFix(t *testing.T) {
	dir, extra := filterProject(t)
	for filter, want := range map[string]string{
		"[main...]": "fix: write [ref] or [from...to]",
		"web}":      "fix: write the directory as {./dir}",
		"^web":      "fix: write ...^name or name^...",
		"nope":      "fix: use one of a, b, c, d, web",
		"[nothere]": "fix: name a branch, tag or commit that exists",
	} {
		for _, cmd := range []string{"run", "ls", "graph"} {
			r := cli(t, newEnv(t, dir, extra...), cmd, "--filter="+filter)
			if r.code != 2 || !strings.Contains(r.stderr, want) {
				t.Errorf("%s --filter=%s: exit %d %s", cmd, filter, r.code, r.stderr)
			}
		}
	}
}

func TestLsAndGraphFilter(t *testing.T) {
	dir, extra := filterProject(t)
	ls := cli(t, newEnv(t, dir, extra...), "ls", "--packages", "--filter=...^d", "--filter=!web")
	if ls.code != 0 || strings.Contains(ls.stdout, "\n  d#build") || strings.Contains(ls.stdout, "\n  web") || strings.Contains(ls.stdout, "\n  web  ") || !strings.Contains(ls.stdout, "a#build") || !strings.Contains(ls.stdout, "workspace: npm, 3 packages") {
		t.Errorf("ls: exit %d\n%s%s", ls.code, ls.stdout, ls.stderr)
	}
	g := cli(t, newEnv(t, dir, extra...), "graph", "--filter=c")
	if g.code != 0 || !strings.Contains(g.stdout, "c#build") || !strings.Contains(g.stdout, "d#build") || strings.Contains(g.stdout, "\"a#build\"") {
		t.Errorf("graph: exit %d\n%s%s", g.code, g.stdout, g.stderr)
	}
}

func TestFilterNeedsAWorkspace(t *testing.T) {
	dir := setup(t)
	r := cli(t, newEnv(t, dir), "run", "--filter=x")
	if r.code != 2 || !strings.Contains(r.stderr, "holds no JS workspace") {
		t.Errorf("exit %d %s", r.code, r.stderr)
	}
}

func TestFilterGlobalDependencyReachesEveryPackage(t *testing.T) {
	dir, extra := filterProject(t)
	if err := os.WriteFile(filepath.Join(dir, "shinsoku.json"), []byte(`{"globalDependencies":["tsconfig.base.json"],"globalPassThroughEnv":["ORDER_LOG"],"tasks":{"build":{"dependsOn":["^build"]}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tsconfig.base.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "global")
	r := cli(t, newEnv(t, dir, extra...), "run", "build", "--only", "--filter=[HEAD~1...HEAD]", "--json", "--no-cache")
	if got := ranSteps(t, r); len(got) != 5 {
		t.Errorf("ran %v, want every package", got)
	}
}

func TestFilterShallowCloneCountsEveryPackageChangedAndSaysSo(t *testing.T) {
	src, extra := filterProject(t)
	clone := filepath.Join(t.TempDir(), "clone")
	gitIn(t, filepath.Dir(clone), "clone", "-q", "--depth", "1", "file://"+src, clone)
	r := cli(t, newEnv(t, clone, extra...), "run", "build", "--only", "--filter=[HEAD~1]", "--json", "--no-cache")
	if got := ranSteps(t, r); len(got) != 5 || !strings.Contains(r.stdout, `"level":"warn","text":"shinsoku: `) || !strings.Contains(r.stdout, "every package counts as changed") {
		t.Errorf("ran %v, records %s", got, r.stdout)
	}
}
