//go:build turbodiff

package app_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestWorkspaceRunsLikeTurborepo(t *testing.T) {
	if _, err := exec.LookPath("npm"); err != nil {
		t.Fatal("the comparison runs the scripts with npm, which is not on PATH")
	}
	files := map[string]string{}
	for k, v := range jsWorkspace {
		files[k] = strings.ReplaceAll(v, `"echo `, `"echo $npm_package_name:$npm_lifecycle_event >> ../../order.log; echo `)
	}
	files["turbo.json"] = `{"tasks":{"build":{"cache":false},"lint":{"dependsOn":["build"],"cache":false}}}`
	files["package-lock.json"] = `{"name":"root","lockfileVersion":3,"requires":true,"packages":{}}`
	ran := map[string][]string{}
	for _, tool := range []string{"turbo", "shinsoku"} {
		dir, _ := jsProject(t, files)
		if out, err := exec.Command("git", "-C", dir, "init", "-q").CombinedOutput(); err != nil {
			t.Fatalf("git init: %v %s", err, out)
		}
		if tool == "turbo" {
			cmd := turboCommand("run", "build", "lint", "--concurrency=1")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "TURBO_TELEMETRY_DISABLED=1", "DO_NOT_TRACK=1")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("turbo: %v\n%s", err, out)
			}
		} else if r := cli(t, newEnv(t, dir), "run", "build", "lint", "--concurrency", "1"); r.code != 0 {
			t.Fatalf("shinsoku: %d %s %s", r.code, r.stdout, r.stderr)
		}
		data, err := os.ReadFile(filepath.Join(dir, "order.log"))
		if err != nil {
			t.Fatal(err)
		}
		ran[tool] = strings.Fields(string(data))
	}
	if len(ran["turbo"]) != 5 {
		t.Fatalf("turbo ran %v, want the 5 tasks of the fixture", ran["turbo"])
	}
	for tool, order := range ran {
		for _, pkg := range []string{"@acme/ui", "web"} {
			if slices.Index(order, pkg+":build") > slices.Index(order, pkg+":lint") {
				t.Errorf("%s ran %s lint before build: %v", tool, pkg, order)
			}
		}
	}
	turbo, ours := slices.Sorted(slices.Values(ran["turbo"])), slices.Sorted(slices.Values(ran["shinsoku"]))
	if !slices.Equal(turbo, ours) {
		t.Errorf("tasks run: turbo %v, shinsoku %v", turbo, ours)
	}
}

func turboCommand(args ...string) *exec.Cmd {
	if bin := os.Getenv("SHINSOKU_TURBO"); bin != "" {
		return exec.Command(bin, args...)
	}
	return exec.Command("npx", append([]string{"-y", "turbo@2.11.14"}, args...)...)
}
