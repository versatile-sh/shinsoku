//go:build turbodiff

package app_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func createdTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if d.IsDir() && (rel == ".git" || rel == ".turbo" || rel == ".shinsoku" || rel == "node_modules") {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			out[filepath.ToSlash(rel)] = string(b)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestGenWorkspaceCreatesTheTreeTurborepoCreates(t *testing.T) {
	for _, c := range []struct{ name, kind, dest string }{
		{"@acme/foo", "package", "packages/foo"},
		{"site", "app", "apps/site"},
	} {
		theirs, _ := jsProject(t, genFixture())
		git(t, theirs, "init", "-q")
		cmd := turboCommand("gen", "workspace", "--name", c.name, "--type", c.kind, "--empty")
		cmd.Dir = theirs
		cmd.Stdin = strings.NewReader("\nn\n")
		cmd.Env = append(os.Environ(), "TURBO_TELEMETRY_DISABLED=1", "DO_NOT_TRACK=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("turbo gen: %v\n%s", err, out)
		}
		ours, extra := jsProject(t, genFixture())
		git(t, ours, "init", "-q")
		if r := cli(t, newEnv(t, ours, extra...), "gen", "workspace", "--name", c.name, "--type", c.kind); r.code != 0 {
			t.Fatalf("shinsoku gen: %d\n%s%s", r.code, r.stdout, r.stderr)
		}
		want, got := createdTree(t, theirs), createdTree(t, ours)
		if _, ok := want[c.dest+"/package.json"]; !ok {
			t.Errorf("%s: turbo did not place the package at %s", c.name, c.dest)
		}
		for p, body := range want {
			if got[p] != body {
				t.Errorf("%s %s: shinsoku wrote %q, turbo %q", c.name, p, got[p], body)
			}
		}
		for p := range got {
			if _, ok := want[p]; !ok {
				t.Errorf("%s: shinsoku wrote %s, turbo did not", c.name, p)
			}
		}
	}
}
