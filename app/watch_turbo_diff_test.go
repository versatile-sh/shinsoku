//go:build turbodiff

package app_test

import (
	"encoding/json"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// Turborepo also schedules the needs of a task a selected package has no script for; those reach no changed file, so
// watch leaves them out and the comparison starts from the tasks that exist.
func TestWatchRerunsTheTasksTurborepoSelects(t *testing.T) {
	files := maps.Clone(graphFixture)
	for _, p := range []string{"packages/a", "packages/b", "packages/c", "packages/d", "apps/web"} {
		files[p+"/src/index.ts"] = "1\n"
	}
	dir, extra := jsProject(t, files)
	if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	tasks := []string{"build", "lint", "test"}
	pkgs := []string{"d", "c", "b", "a", "web"}
	theirs := map[string][]string{}
	for _, pkg := range pkgs {
		theirs[pkg] = turboScheduled(t, dir, append(slices.Clone(tasks), "--filter=..."+pkg)...)
	}
	w := startWatch(t, dir, extra, tasks...)
	waitFor(t, "the first run", func() bool { return w.finished() >= 1 })
	for i, pkg := range pkgs {
		dirOf := "packages/" + pkg
		if pkg == "web" {
			dirOf = "apps/web"
		}
		var ours []string
		for _, e := range w.edit(dirOf+"/src/index.ts", strings.Repeat("x", i+2)+"\n", 1) {
			ours = append(ours, strings.Replace(e, ":", "#", 1))
		}
		slices.Sort(ours)
		if !slices.Equal(theirs[pkg], ours) {
			t.Errorf("an edit in %s\n turbo    %v\n shinsoku %v", pkg, theirs[pkg], ours)
		}
	}
}

func turboScheduled(t *testing.T, dir string, args ...string) []string {
	t.Helper()
	cmd := turboCommand(append(append([]string{"run"}, args...), "--dry=json")...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TURBO_TELEMETRY_DISABLED=1", "DO_NOT_TRACK=1")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("turbo: %v", err)
	}
	var dry struct {
		Packages []string `json:"packages"`
		Tasks    []struct {
			TaskID       string   `json:"taskId"`
			Package      string   `json:"package"`
			Command      string   `json:"command"`
			Dependencies []string `json:"dependencies"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(out, &dry); err != nil {
		t.Fatal(err)
	}
	deps, real := map[string][]string{}, map[string]bool{}
	var roots []string
	for _, task := range dry.Tasks {
		deps[task.TaskID] = task.Dependencies
		real[task.TaskID] = task.Command != "<NONEXISTENT>"
		if real[task.TaskID] && slices.Contains(dry.Packages, task.Package) {
			roots = append(roots, task.TaskID)
		}
	}
	seen := map[string]bool{}
	var walk func(id string)
	walk = func(id string) {
		if seen[id] {
			return
		}
		seen[id] = true
		for _, d := range deps[id] {
			walk(d)
		}
	}
	for _, r := range roots {
		walk(r)
	}
	var scheduled []string
	for id := range seen {
		if real[id] {
			scheduled = append(scheduled, id)
		}
	}
	slices.Sort(scheduled)
	return scheduled
}
