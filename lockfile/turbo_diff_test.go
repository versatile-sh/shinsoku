//go:build turbodiff

package lockfile_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLockfileClosureMatchesTurborepo(t *testing.T) {
	for _, name := range []string{"npm", "npm2", "pnpm", "pnpm6", "yarn", "berry", "bun"} {
		t.Run(name, func(t *testing.T) {
			dir := fixture(t, name)
			writeTurbo(t, dir)
			beforeT := turboExternal(t, dir)
			beforeS := closures(t, dir)
			if !slices.Equal(changedPkgs(beforeT, beforeT), changedPkgs(beforeS, beforeS)) {
				t.Fatal("baseline sets differ")
			}
			npmrc := fixtureFrom(t, dir)
			if err := os.WriteFile(filepath.Join(npmrc, ".npmrc"), []byte("fund=false\nlegacy-peer-deps=true\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if got, want := changedPkgs(beforeT, turboExternal(t, npmrc)), []string{}; !slices.Equal(got, want) {
				t.Errorf("turbo hashOfExternalDependencies changed after .npmrc: %v", got)
			}
			if got := changedPkgs(beforeS, closures(t, npmrc)); len(got) != 0 {
				t.Errorf("shinsoku digest changed after .npmrc: %v", got)
			}
			bumped := fixtureFrom(t, dir)
			if n := replaceLockVersion(t, bumped); n == 0 {
				t.Fatal("lockfile has no debug 4.3.4 entry")
			}
			theirs := changedPkgs(beforeT, turboExternal(t, bumped))
			ours := changedPkgs(beforeS, closures(t, bumped))
			if !slices.Equal(theirs, ours) {
				t.Errorf("packages whose external hash changed: turbo %v, shinsoku %v", theirs, ours)
			}
			if !slices.Equal(ours, []string{"a"}) {
				t.Errorf("debug 4.3.4 bump changed %v, want [a]", ours)
			}
		})
	}
}

func writeTurbo(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "turbo.json"), []byte("{\"tasks\":{\"build\":{}}}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.email=shinsoku@example.com", "-c", "user.name=shinsoku", "-c", "commit.gpgsign=false"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q")
	git("add", ".")
	git("commit", "-q", "-m", "init")
}

func turboExternal(t *testing.T, dir string) map[string]string {
	t.Helper()
	cmd := turboCommand("run", "build", "--dry=json")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TURBO_TELEMETRY_DISABLED=1", "DO_NOT_TRACK=1", "TURBO_NO_UPDATE_NOTIFIER=1")
	out, err := cmd.Output()
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			t.Fatalf("turbo: %v\n%s", err, ee.Stderr)
		}
		t.Fatal(err)
	}
	var dry struct {
		Tasks []struct {
			Package                    string `json:"package"`
			HashOfExternalDependencies string `json:"hashOfExternalDependencies"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(out, &dry); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, task := range dry.Tasks {
		if task.Package == "" || task.HashOfExternalDependencies == "" {
			t.Fatalf("turbo task %+v", task)
		}
		got[task.Package] = task.HashOfExternalDependencies
	}
	if len(got) != 4 {
		t.Fatalf("turbo packages %v", got)
	}
	return got
}

func turboCommand(args ...string) *exec.Cmd {
	if bin := os.Getenv("SHINSOKU_TURBO"); bin != "" {
		return exec.Command(bin, args...)
	}
	return exec.Command("npx", append([]string{"-y", "turbo@2.11.14"}, args...)...)
}

func replaceLockVersion(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		base := filepath.Base(p)
		if base != "package-lock.json" && base != "pnpm-lock.yaml" && base != "yarn.lock" && base != "bun.lock" {
			return nil
		}
		body, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		n += strings.Count(string(body), "4.3.4")
		return os.WriteFile(p, []byte(strings.ReplaceAll(string(body), "4.3.4", "4.3.5")), 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func changedPkgs(before, after map[string]string) []string {
	var out []string
	for pkg, sum := range before {
		if after[pkg] != sum {
			out = append(out, pkg)
		}
	}
	slices.Sort(out)
	return out
}
