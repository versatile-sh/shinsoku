//go:build turbodiff

package workspace_test

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/workspace"
)

type turboList struct {
	PackageManager string `json:"packageManager"`
	Packages       struct {
		Items []struct {
			Name string `json:"name"`
			Path string `json:"path"`
		} `json:"items"`
	} `json:"packages"`
}

type turboPackages struct {
	Packages []struct {
		Name         string   `json:"name"`
		Dependencies []string `json:"dependencies"`
		Dependents   []string `json:"dependents"`
	} `json:"packages"`
}

func turbo(t *testing.T, dir string, args ...string) []byte {
	t.Helper()
	cmd := turboCommand(args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TURBO_TELEMETRY_DISABLED=1", "DO_NOT_TRACK=1", "TURBO_NO_UPDATE_NOTIFIER=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("turbo %v: %v", args, err)
	}
	return out
}

func TestLoadAgreesWithTurborepo(t *testing.T) {
	for _, f := range fixtures() {
		t.Run(f.name, func(t *testing.T) {
			files := maps.Clone(f.files)
			files["turbo.json"] = `{"tasks":{"build":{"dependsOn":["^build"]}}}`
			dir := write(t, files)
			if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
				t.Fatalf("git init: %v %s", err, out)
			}
			w, ok, err := workspace.Load(dir)
			if err != nil || !ok {
				t.Fatalf("Load: %v %v", ok, err)
			}
			var list turboList
			if err := json.Unmarshal(turbo(t, dir, "ls", "--output=json"), &list); err != nil {
				t.Fatal(err)
			}
			if got := strings.TrimRight(list.PackageManager, "0123456789"); got != w.Manager {
				t.Errorf("manager: turbo %q, shinsoku %q", list.PackageManager, w.Manager)
			}
			theirs := map[string]string{}
			for _, p := range list.Packages.Items {
				theirs[p.Name] = p.Path
			}
			ours := map[string]string{}
			args := []string{"ls"}
			for _, p := range w.Packages {
				ours[p.Name] = p.Dir
				args = append(args, p.Name)
			}
			if !maps.Equal(theirs, ours) {
				t.Fatalf("packages: turbo %v, shinsoku %v", theirs, ours)
			}
			var each turboPackages
			if err := json.Unmarshal(turbo(t, dir, append(args, "--output=json")...), &each); err != nil {
				t.Fatal(err)
			}
			for _, p := range each.Packages {
				if got := workspace.Closure(w, p.Name); !slices.Equal(got, nonNil(p.Dependencies)) {
					t.Errorf("dependencies of %s: turbo %v, shinsoku %v", p.Name, p.Dependencies, got)
				}
				if got := workspace.Dependents(w, p.Name); !slices.Equal(got, nonNil(p.Dependents)) {
					t.Errorf("dependents of %s: turbo %v, shinsoku %v", p.Name, p.Dependents, got)
				}
			}
		})
	}
}

func nonNil(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	return slices.Sorted(slices.Values(s))
}

func turboCommand(args ...string) *exec.Cmd {
	if bin := os.Getenv("SHINSOKU_TURBO"); bin != "" {
		return exec.Command(bin, args...)
	}
	return exec.Command("npx", append([]string{"-y", "turbo@2.11.14"}, args...)...)
}
