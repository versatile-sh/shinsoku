package lockfile_test

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"slices"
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

func TestBerryPatchFromRootResolutionsStaysInThePrunedLockfile(t *testing.T) {
	dir, w := pruneFixture(t, "berry-patched")
	text := string(prune(t, dir, w, webClosure).Data)
	for _, want := range []string{"\"ms@npm:2.1.3\":\n", "\"ms@patch:ms@npm%3A2.1.3#~/.yarn/patches/ms-npm-2.1.3-0a1b2c3d4e.patch\":\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("pruned berry lockfile lost %q:\n%s", want, text)
		}
	}
	before := closures(t, dir)
	after := replaceToken(t, dir, "feedfacefeedfacefeedfacefeedface")
	if after["b"] == before["b"] || after["admin"] != before["admin"] {
		t.Fatalf("changing the patch checksum: before %v after %v", before, after)
	}
}

func TestPNPMPrunesThePatchesOfDroppedPackages(t *testing.T) {
	dir, w := pruneFixture(t, "pnpm-patched")
	all := prune(t, dir, w, names(w))
	if len(all.Root) != 0 || !slices.Equal(slices.Sorted(slices.Values(all.Patches)), []string{"patches/is-number@7.0.0.patch", "patches/ms@2.1.3.patch"}) {
		t.Fatalf("every package kept: root %v patches %v", all.Root, all.Patches)
	}
	got := prune(t, dir, w, webClosure)
	text := string(got.Data)
	if strings.Contains(text, "is-number") || !strings.Contains(text, "patchedDependencies:\n  ms@2.1.3:\n    hash: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n    path: patches/ms@2.1.3.patch\n") {
		t.Errorf("pruned pnpm lockfile patches:\n%s", text)
	}
	if !slices.Equal(got.Patches, []string{"patches/ms@2.1.3.patch"}) {
		t.Errorf("patches = %v", got.Patches)
	}
	for _, file := range []string{"package.json", "pnpm-workspace.yaml"} {
		body := string(got.Root[file])
		if strings.Contains(body, "is-number") || !strings.Contains(body, "patches/ms@2.1.3.patch") {
			t.Errorf("%s:\n%s", file, body)
		}
	}
}

func TestPNPM11LockfileTakesThePatchFilesFromTheConfig(t *testing.T) {
	dir, w := pruneFixture(t, "pnpm11-patched")
	got := prune(t, dir, w, webClosure)
	if text := string(got.Data); strings.Contains(text, "is-number") || !strings.Contains(text, "patchedDependencies:\n  ms@2.1.3: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa\n") {
		t.Errorf("pruned pnpm 11 lockfile patches:\n%s", text)
	}
	if !slices.Equal(got.Patches, []string{"patches/ms@2.1.3.patch"}) {
		t.Errorf("patches = %v", got.Patches)
	}
	if body := string(got.Root["pnpm-workspace.yaml"]); strings.Contains(body, "is-number") || !strings.Contains(body, "  ms@2.1.3: patches/ms@2.1.3.patch\n") {
		t.Errorf("pnpm-workspace.yaml:\n%s", body)
	}
	if _, ok := got.Root["package.json"]; ok {
		t.Errorf("package.json rewritten with no pnpm.patchedDependencies:\n%s", got.Root["package.json"])
	}

	tmp := fixtureFrom(t, dir)
	conf := filepath.Join(tmp, "pnpm-workspace.yaml")
	body, err := os.ReadFile(conf)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(conf, []byte(strings.Replace(string(body), "  ms@2.1.3: patches/ms@2.1.3.patch\n", "", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = lockfile.Prune(os.DirFS(tmp), w.Manager, w, webClosure)
	if err == nil || !strings.Contains(err.Error(), "ms@2.1.3") || !strings.Contains(err.Error(), "fix:") {
		t.Fatalf("lockfile patch the config does not name: %v", err)
	}
}
