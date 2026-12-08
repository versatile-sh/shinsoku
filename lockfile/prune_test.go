package lockfile_test

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/lockfile"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/workspace"
)

var update = flag.Bool("update", false, "rewrite the golden files")

var pruneManagers = []string{"npm", "pnpm", "yarn", "berry", "bun"}

var webClosure = []string{"a", "b", "c", "d", "tool", "web"}

var webProduction = []string{"a", "b", "c", "d", "web"}

func pruneFixture(t *testing.T, name string) (string, port.Workspace) {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("testdata", "prune", name))
	if err != nil {
		t.Fatal(err)
	}
	w, ok, err := workspace.Load(dir)
	if err != nil || !ok {
		t.Fatalf("workspace %s: %v %v", name, ok, err)
	}
	return dir, w
}

func prune(t *testing.T, dir string, w port.Workspace, keep []string) lockfile.Pruned {
	t.Helper()
	got, err := lockfile.Prune(os.DirFS(dir), w.Manager, w, keep)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func names(w port.Workspace) []string {
	var out []string
	for _, p := range w.Packages {
		out = append(out, p.Name)
	}
	return out
}

func TestPruneKeepingEveryPackageWritesTheLockfileUnchanged(t *testing.T) {
	for _, name := range pruneManagers {
		t.Run(name, func(t *testing.T) {
			dir, w := pruneFixture(t, name)
			got := prune(t, dir, w, names(w))
			want, err := os.ReadFile(filepath.Join(dir, got.Name))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got.Data, want) {
				t.Fatalf("%s changed with every package kept:\n%s", got.Name, got.Data)
			}
			if len(got.Manifests) != 0 {
				t.Fatalf("manifests rewritten: %v", got.Manifests)
			}
		})
	}
}

func TestPruneMatchesTheGoldenLockfile(t *testing.T) {
	for _, name := range pruneManagers {
		for _, c := range []struct {
			golden string
			keep   []string
		}{{"web", webClosure}, {"web-production", webProduction}} {
			t.Run(name+"/"+c.golden, func(t *testing.T) {
				dir, w := pruneFixture(t, name)
				got := prune(t, dir, w, c.keep)
				path := filepath.Join("testdata", "prune", "golden", name, c.golden+".lock")
				if *update {
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(path, got.Data, 0o644); err != nil {
						t.Fatal(err)
					}
				}
				want, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(got.Data, want) {
					t.Fatalf("pruned %s differs from %s:\n%s", got.Name, path, got.Data)
				}
			})
		}
	}
}

func TestPruneLeavesNoEntryOutsideTheKeptClosure(t *testing.T) {
	for _, name := range pruneManagers {
		t.Run(name, func(t *testing.T) {
			dir, w := pruneFixture(t, name)
			full := prune(t, dir, w, webClosure)
			text := string(full.Data)
			for _, gone := range []string{"is-number", "admin", "other"} {
				if strings.Contains(text, gone) {
					t.Errorf("pruned lockfile still names %q:\n%s", gone, text)
				}
			}
			if !strings.Contains(text, "semver") || (name != "yarn" && !strings.Contains(text, "tool")) {
				t.Errorf("pruned lockfile lost the dev-only workspace tool:\n%s", text)
			}
			if name == "yarn" && (strings.Contains(text, "ms@^2.1.3") || !strings.Contains(text, "\nms@2.1.3:\n")) {
				t.Errorf("yarn kept the descriptor only admin asked for:\n%s", text)
			}
			if name == "berry" && (strings.Contains(text, "ms@npm:^2.1.3") || !strings.Contains(text, "\"ms@npm:2.1.3\":\n")) {
				t.Errorf("berry kept the descriptor only admin asked for:\n%s", text)
			}
			prod := prune(t, dir, w, webProduction)
			if text := string(prod.Data); strings.Contains(text, "semver") || strings.Contains(text, "tool") {
				t.Errorf("production lockfile still names the dev-only workspace tool:\n%s", text)
			}
			if got := prod.Manifests["packages/c"]; !strings.Contains(string(got), `"d": "`) || strings.Contains(string(got), "tool") {
				t.Errorf("packages/c/package.json for production:\n%s", got)
			}
			if len(prod.Manifests) != 1 {
				t.Errorf("production rewrote %d manifests, want only packages/c", len(prod.Manifests))
			}
		})
	}
}

func TestBerryEntryWithSeveralDescriptorsCountsInTheClosure(t *testing.T) {
	dir, _ := pruneFixture(t, "berry")
	before := closures(t, dir)
	after := replaceToken(t, dir, token("berry", "ms213"))
	if after["b"] == before["b"] || after["web"] != before["web"] {
		t.Fatalf("bumping ms@npm:2.1.3, ms@npm:^2.1.3: before %v after %v", before, after)
	}
}

func TestPruneWithoutALockfileNamesTheFix(t *testing.T) {
	dir, w := pruneFixture(t, "npm")
	tmp := fixtureFrom(t, dir)
	if err := os.Remove(filepath.Join(tmp, "package-lock.json")); err != nil {
		t.Fatal(err)
	}
	_, err := lockfile.Prune(os.DirFS(tmp), w.Manager, w, []string{"d"})
	if !errors.Is(err, lockfile.ErrNoLockfile) || !strings.Contains(err.Error(), "fix:") {
		t.Fatalf("err = %v", err)
	}
	if _, err := lockfile.Prune(os.DirFS(dir), w.Manager, w, []string{"nope"}); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("unknown package: %v", err)
	}
}
