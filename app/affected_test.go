package app_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/schema"
)

func affectedRun(t *testing.T, dir string, extra []string, args ...string) result {
	t.Helper()
	return cli(t, newEnv(t, dir, extra...), append([]string{"run", "build", "--only", "--affected", "--json", "--no-cache"}, args...)...)
}

func stepsOf(t *testing.T, r result) map[string]schema.StepRun {
	t.Helper()
	if r.code != 0 {
		t.Fatalf("exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	out := map[string]schema.StepRun{}
	for _, s := range runReport(t, r).Steps {
		out[s.ID] = s
	}
	return out
}

func idsOf(steps map[string]schema.StepRun) []string {
	var ids []string
	for id := range steps {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func writeFile(t *testing.T, dir, name, body string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAffectedSinceABaseReachesDependentsWithReasons(t *testing.T) {
	dir, extra := filterProject(t)
	steps := stepsOf(t, affectedRun(t, dir, append(extra, "SHINSOKU_SCM_BASE=HEAD~1")))
	if got := idsOf(steps); !slices.Equal(got, []string{"a#build", "b#build", "web#build"}) {
		t.Fatalf("ran %v", got)
	}
	want := map[string]string{"b#build": "changed: packages/b/change.txt", "a#build": "depends on changed b", "web#build": "depends on changed b"}
	for id, why := range want {
		if steps[id].Affected != why || steps[id].Status != schema.StatusPassed || steps[id].ExitCode != 0 {
			t.Errorf("%s: affected %q status %s exit %d, want %q", id, steps[id].Affected, steps[id].Status, steps[id].ExitCode, why)
		}
	}
}

func TestAffectedTurboBaseNameIsHonoured(t *testing.T) {
	dir, extra := filterProject(t)
	steps := stepsOf(t, affectedRun(t, dir, append(extra, "TURBO_SCM_BASE=HEAD~1")))
	if got := idsOf(steps); !slices.Equal(got, []string{"a#build", "b#build", "web#build"}) {
		t.Errorf("ran %v", got)
	}
}

func TestAffectedWithTheDefaultBaseSeesEveryKindOfChange(t *testing.T) {
	dir, extra := filterProject(t)
	if got := stepsOf(t, affectedRun(t, dir, extra)); len(got) != 0 {
		t.Fatalf("a clean tree on main affects %v", idsOf(got))
	}
	writeFile(t, dir, "packages/d/src/index.txt", "unstaged")
	writeFile(t, dir, "packages/c/fresh.txt", "untracked")
	writeFile(t, dir, "apps/web/staged.txt", "staged")
	gitIn(t, dir, "add", "apps/web/staged.txt")
	steps := stepsOf(t, affectedRun(t, dir, extra))
	if got := idsOf(steps); !slices.Equal(got, []string{"a#build", "b#build", "c#build", "d#build", "web#build"}) {
		t.Fatalf("ran %v", got)
	}
	for id, why := range map[string]string{"d#build": "changed: packages/d/src/index.txt", "c#build": "changed: packages/c/fresh.txt", "web#build": "changed: apps/web/staged.txt", "b#build": "depends on changed d"} {
		if steps[id].Affected != why {
			t.Errorf("%s affected %q, want %q", id, steps[id].Affected, why)
		}
	}
}

func TestAffectedRenameCountsBothPaths(t *testing.T) {
	dir, extra := filterProject(t)
	gitIn(t, dir, "mv", "packages/b/change.txt", "packages/c/moved.txt")
	steps := stepsOf(t, affectedRun(t, dir, extra))
	if steps["b#build"].Affected != "changed: packages/b/change.txt" || steps["c#build"].Affected != "changed: packages/c/moved.txt" {
		t.Errorf("steps %v", idsOf(steps))
	}
}

func TestAffectedHeadLimitsToCommittedChanges(t *testing.T) {
	dir, extra := filterProject(t)
	writeFile(t, dir, "packages/c/fresh.txt", "untracked")
	got := idsOf(stepsOf(t, affectedRun(t, dir, append(extra, "SHINSOKU_SCM_BASE=HEAD~1", "SHINSOKU_SCM_HEAD=HEAD"))))
	if !slices.Equal(got, []string{"a#build", "b#build", "web#build"}) {
		t.Errorf("ran %v", got)
	}
}

func TestAffectedIntersectsWithFilter(t *testing.T) {
	dir, extra := filterProject(t)
	base := append(extra, "SHINSOKU_SCM_BASE=HEAD~1")
	if got := idsOf(stepsOf(t, affectedRun(t, dir, base, "--filter=!web"))); !slices.Equal(got, []string{"a#build", "b#build"}) {
		t.Errorf("--filter=!web: %v", got)
	}
	if got := idsOf(stepsOf(t, affectedRun(t, dir, base, "--filter=web"))); !slices.Equal(got, []string{"web#build"}) {
		t.Errorf("--filter=web: %v", got)
	}
	if got := idsOf(stepsOf(t, affectedRun(t, dir, base, "--filter=d"))); len(got) != 0 {
		t.Errorf("--filter=d: %v", got)
	}
}

func TestAffectedWithDependenciesNamesThoseTasks(t *testing.T) {
	dir, extra := filterProject(t)
	r := cli(t, newEnv(t, dir, append(extra, "SHINSOKU_SCM_BASE=HEAD~1")...), "run", "--affected", "--json", "--no-cache", "--filter=!web")
	steps := stepsOf(t, r)
	if steps["d#build"].Affected != "needed by an affected task" || steps["c#build"].Affected != "needed by an affected task" {
		t.Errorf("reasons %+v", steps)
	}
}

func TestAffectedGlobalDependencyReachesEveryPackage(t *testing.T) {
	dir, extra := filterProject(t)
	writeFile(t, dir, "shinsoku.json", `{"globalDependencies":["tsconfig.base.json"],"globalPassThroughEnv":["ORDER_LOG"],"tasks":{"build":{"dependsOn":["^build"]}}}`)
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "config")
	writeFile(t, dir, "tsconfig.base.json", "{}")
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "global")
	steps := stepsOf(t, affectedRun(t, dir, append(extra, "SHINSOKU_SCM_BASE=HEAD~1")))
	if len(steps) != 5 || steps["d#build"].Affected != "global dependency tsconfig.base.json changed" {
		t.Errorf("steps %v, d: %q", idsOf(steps), steps["d#build"].Affected)
	}
}

func TestAffectedShallowCloneAffectsEverythingAndSaysSo(t *testing.T) {
	src, extra := filterProject(t)
	clone := filepath.Join(t.TempDir(), "clone")
	gitIn(t, filepath.Dir(clone), "clone", "-q", "--depth", "1", "file://"+src, clone)
	r := affectedRun(t, clone, append(extra, "SHINSOKU_SCM_BASE=HEAD~1"))
	steps := stepsOf(t, r)
	if len(steps) != 5 || !strings.Contains(r.stderr, "every package counts as affected") || !strings.Contains(steps["d#build"].Affected, "shallow clone") {
		t.Errorf("steps %v stderr %s", idsOf(steps), r.stderr)
	}
}

func TestAffectedWithoutAKnownBaseExitsTwoWithTheFix(t *testing.T) {
	dir, extra := filterProject(t)
	gitIn(t, dir, "branch", "-m", "trunk")
	r := affectedRun(t, dir, extra)
	if r.code != 2 || !strings.Contains(r.stderr, "fix: set SHINSOKU_SCM_BASE") {
		t.Errorf("exit %d %s", r.code, r.stderr)
	}
	r = affectedRun(t, dir, append(extra, "SHINSOKU_SCM_BASE=nope"))
	if r.code != 2 || !strings.Contains(r.stderr, "fix: name a branch, tag or commit") {
		t.Errorf("exit %d %s", r.code, r.stderr)
	}
}

func TestLsAffectedListsTheTasksAndWhy(t *testing.T) {
	dir, extra := filterProject(t)
	r := cli(t, newEnv(t, dir, append(extra, "SHINSOKU_SCM_BASE=HEAD~1")...), "ls", "--affected", "--json")
	if r.code != 0 {
		t.Fatalf("exit %d %s", r.code, r.stderr)
	}
	var doc struct {
		Tasks []struct {
			ID       string `json:"id"`
			Affected string `json:"affected"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &doc); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, task := range doc.Tasks {
		got[task.ID] = task.Affected
	}
	if len(got) != 3 || got["b#build"] != "changed: packages/b/change.txt" || got["web#build"] != "depends on changed b" {
		t.Errorf("ls --affected: %v", got)
	}
	text := cli(t, newEnv(t, dir, append(extra, "SHINSOKU_SCM_BASE=HEAD~1")...), "ls", "--affected")
	if !strings.Contains(text.stdout, "affected: depends on changed b") {
		t.Errorf("text:\n%s", text.stdout)
	}
}

func commitChanges(t *testing.T, dir, msg string) {
	t.Helper()
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", msg)
}

func everyPackageFor(t *testing.T, steps map[string]schema.StepRun, why string) {
	t.Helper()
	if got := idsOf(steps); !slices.Equal(got, []string{"a#build", "b#build", "c#build", "d#build", "web#build"}) {
		t.Fatalf("ran %v, want every package", got)
	}
	for id, s := range steps {
		if s.Affected != why {
			t.Errorf("%s affected %q, want %q", id, s.Affected, why)
		}
	}
}

func TestAffectedRootTurboConfigReachesEveryPackage(t *testing.T) {
	for _, name := range []string{"turbo.json", "turbo.jsonc"} {
		t.Run(name, func(t *testing.T) {
			dir, extra := filterProject(t)
			gitIn(t, dir, "rm", "-q", "shinsoku.json", "turbo.json")
			writeFile(t, dir, name, `{"globalPassThroughEnv":["ORDER_LOG"],"tasks":{"build":{"dependsOn":["^build"],"cache":false}}}`)
			commitChanges(t, dir, "turbo only")
			writeFile(t, dir, name, `{"globalPassThroughEnv":["ORDER_LOG"],"tasks":{"build":{"dependsOn":["^build"],"cache":false,"outputs":[]}}}`)
			commitChanges(t, dir, "edit turbo")
			steps := stepsOf(t, affectedRun(t, dir, append(extra, "SHINSOKU_SCM_BASE=HEAD~1")))
			everyPackageFor(t, steps, "global dependency "+name+" changed")
		})
	}
}

func TestAffectedRootPackageJSONReachesEveryPackage(t *testing.T) {
	dir, extra := filterProject(t)
	writeFile(t, dir, "package.json", `{"name":"root","private":true,"packageManager":"npm@10.9.0","workspaces":["packages/*","apps/*"],"devDependencies":{"typescript":"5.0.0"}}`)
	commitChanges(t, dir, "root deps")
	steps := stepsOf(t, affectedRun(t, dir, append(extra, "SHINSOKU_SCM_BASE=HEAD~1")))
	everyPackageFor(t, steps, "global dependency package.json changed")
}

func npmLock(leftPad, unused string) string {
	return `{"name":"root","lockfileVersion":3,"requires":true,"packages":{"":{"name":"root"},` +
		`"node_modules/left-pad":{"version":"` + leftPad + `","integrity":"sha512-` + leftPad + `"},` +
		`"node_modules/is-odd":{"version":"1.0.0","integrity":"sha512-odd"},` +
		`"node_modules/unused":{"version":"` + unused + `","integrity":"sha512-` + unused + `"}}}`
}

func lockProject(t *testing.T) (string, []string) {
	t.Helper()
	dir, extra := filterProject(t)
	writeFile(t, dir, "packages/c/package.json", `{"name":"c","version":"1.0.0","scripts":{"build":"echo c"},"dependencies":{"d":"*","left-pad":"^1.0.0"}}`)
	writeFile(t, dir, "packages/d/package.json", `{"name":"d","version":"1.0.0","scripts":{"build":"echo d"},"dependencies":{"is-odd":"^1.0.0"}}`)
	writeFile(t, dir, "package-lock.json", npmLock("1.0.0", "1.0.0"))
	commitChanges(t, dir, "external deps")
	return dir, extra
}

func TestAffectedLockfileReachesThePackagesWhoseClosureChanged(t *testing.T) {
	dir, extra := lockProject(t)
	writeFile(t, dir, "package-lock.json", npmLock("1.0.1", "1.0.0"))
	commitChanges(t, dir, "bump left-pad")
	steps := stepsOf(t, affectedRun(t, dir, append(extra, "SHINSOKU_SCM_BASE=HEAD~1")))
	if got := idsOf(steps); !slices.Equal(got, []string{"a#build", "c#build", "web#build"}) {
		t.Fatalf("ran %v", got)
	}
	for id, why := range map[string]string{"c#build": "dependencies changed in package-lock.json", "a#build": "depends on changed c", "web#build": "depends on changed c"} {
		if steps[id].Affected != why {
			t.Errorf("%s affected %q, want %q", id, steps[id].Affected, why)
		}
	}
	if got := ranSteps(t, cli(t, newEnv(t, dir, extra...), "run", "build", "--only", "--json", "--no-cache", "--filter=[HEAD~1]")); !slices.Equal(got, []string{"c#build"}) {
		t.Errorf("--filter=[HEAD~1] ran %v", got)
	}
}

func TestAffectedLockfileChangeNoPackageReachesAffectsNone(t *testing.T) {
	dir, extra := lockProject(t)
	writeFile(t, dir, "package-lock.json", npmLock("1.0.0", "2.0.0"))
	commitChanges(t, dir, "bump unused")
	if got := stepsOf(t, affectedRun(t, dir, append(extra, "SHINSOKU_SCM_BASE=HEAD~1"))); len(got) != 0 {
		t.Errorf("ran %v", idsOf(got))
	}
}

func TestAffectedUncommittedLockfileChangeCounts(t *testing.T) {
	dir, extra := lockProject(t)
	writeFile(t, dir, "package-lock.json", npmLock("1.0.1", "1.0.0"))
	if got := idsOf(stepsOf(t, affectedRun(t, dir, extra))); !slices.Equal(got, []string{"a#build", "c#build", "web#build"}) {
		t.Errorf("ran %v", got)
	}
}

func TestAffectedLockfileThatCannotBeComparedReachesEveryPackage(t *testing.T) {
	dir, extra := lockProject(t)
	writeFile(t, dir, "package-lock.json", "{")
	commitChanges(t, dir, "broken lock")
	writeFile(t, dir, "package-lock.json", npmLock("1.0.0", "1.0.0"))
	commitChanges(t, dir, "fixed lock")
	steps := stepsOf(t, affectedRun(t, dir, append(extra, "SHINSOKU_SCM_BASE=HEAD~1")))
	if got := idsOf(steps); len(got) != 5 {
		t.Fatalf("ran %v, want every package", got)
	}
	if why := steps["d#build"].Affected; !strings.HasPrefix(why, "package-lock.json changed and the dependency closures cannot be compared: ") {
		t.Errorf("d affected %q", why)
	}
}

func pnpmLock(leftPad string) string {
	return "lockfileVersion: '9.0'\n\nimporters:\n\n  .: {}\n\n  apps/web: {}\n\n  packages/a: {}\n\n  packages/b: {}\n\n" +
		"  packages/c:\n    dependencies:\n      left-pad:\n        specifier: ^1.0.0\n        version: " + leftPad + "\n\n" +
		"  packages/d:\n    dependencies:\n      is-odd:\n        specifier: ^1.0.0\n        version: 1.0.0\n\n" +
		"packages:\n\n  is-odd@1.0.0:\n    resolution: {integrity: sha512-odd}\n\n" +
		"  left-pad@" + leftPad + ":\n    resolution: {integrity: sha512-" + leftPad + "}\n\n" +
		"snapshots:\n\n  is-odd@1.0.0: {}\n\n  left-pad@" + leftPad + ": {}\n"
}

func TestAffectedPnpmLockfileReachesThePackageWhoseClosureChanged(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the pnpm shim is a shell script, which Windows does not run as pnpm")
	}
	dir, extra := lockProject(t)
	bin := strings.SplitN(strings.TrimPrefix(extra[0], "PATH="), ":", 2)[0]
	writeFile(t, bin, "pnpm", fakeNPM)
	if err := os.Chmod(filepath.Join(bin, "pnpm"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "rm", "-q", "package-lock.json")
	writeFile(t, dir, "package.json", `{"name":"root","private":true,"packageManager":"pnpm@9.12.0"}`)
	writeFile(t, dir, "pnpm-workspace.yaml", "packages:\n  - \"packages/*\"\n  - \"apps/*\"\n")
	writeFile(t, dir, "pnpm-lock.yaml", pnpmLock("1.0.0"))
	commitChanges(t, dir, "pnpm")
	writeFile(t, dir, "pnpm-lock.yaml", pnpmLock("1.0.1"))
	commitChanges(t, dir, "bump left-pad")
	steps := stepsOf(t, affectedRun(t, dir, append(extra, "SHINSOKU_SCM_BASE=HEAD~1")))
	if got := idsOf(steps); !slices.Equal(got, []string{"c#build"}) {
		t.Fatalf("ran %v, want c alone: pnpm links no workspace package without workspace: or linkWorkspacePackages", got)
	}
	if why := steps["c#build"].Affected; why != "dependencies changed in pnpm-lock.yaml" {
		t.Errorf("c affected %q", why)
	}
}
