//go:build turbodiff

package app_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

func TestFilterSelectsLikeTurborepo(t *testing.T) {
	dir, extra := filterProject(t)
	if err := os.WriteFile(filepath.Join(dir, "packages/c/new.txt"), []byte("untracked"), 0o644); err != nil {
		t.Fatal(err)
	}
	selectors := [][]string{
		{"web"}, {"a", "d"}, {"*b"}, {"@none/*"}, {"a..."}, {"a^..."}, {"...d"}, {"...^d"}, {"...b..."},
		{"./packages/*"}, {"{./apps/*}"}, {"...{./packages/d}"}, {"a{./packages/*}"}, {"a{./apps/*}"},
		{"!web"}, {"!a..."}, {"./packages/*", "!./packages/d"},
		{"[HEAD~1]"}, {"[HEAD~1...HEAD]"}, {"[HEAD]"}, {"...[HEAD~1...HEAD]"}, {"[HEAD~1...HEAD]..."}, {"...^[HEAD~1]"}, {"[HEAD~1]^..."},
	}
	for _, sel := range selectors {
		var args []string
		for _, s := range sel {
			args = append(args, "--filter="+s)
		}
		cmd := turboCommand(append([]string{"run", "build", "--only", "--dry=json"}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "TURBO_TELEMETRY_DISABLED=1", "DO_NOT_TRACK=1")
		out, err := cmd.Output()
		if _, ok := err.(*exec.ExitError); ok || err != nil {
			t.Fatalf("turbo %v: %v", sel, err)
		}
		var dry struct {
			Tasks []struct {
				Package string `json:"package"`
			} `json:"tasks"`
		}
		if err := json.Unmarshal(out[slices.Index(out, '{'):], &dry); err != nil {
			t.Fatalf("turbo %v: %v", sel, err)
		}
		var want []string
		for _, task := range dry.Tasks {
			want = append(want, task.Package+"#build")
		}
		slices.Sort(want)
		r := cli(t, newEnv(t, dir, extra...), append([]string{"run", "build", "--only", "--json", "--no-cache"}, args...)...)
		if got := ranSteps(t, r); !slices.Equal(got, want) && (len(got) > 0 || len(want) > 0) {
			t.Errorf("%v: shinsoku %v, turbo %v", sel, got, want)
		}
	}
}
