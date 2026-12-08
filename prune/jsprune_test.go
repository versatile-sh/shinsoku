package prune_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/prune"
)

func jsFixture(t *testing.T, name string) string {
	t.Helper()
	dst := filepath.Join(t.TempDir(), name)
	if err := os.CopyFS(dst, os.DirFS(filepath.Join("..", "lockfile", "testdata", "prune", name))); err != nil {
		t.Fatal(err)
	}
	return dst
}

func files(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, p)
		out = append(out, filepath.ToSlash(rel))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

func with(prefix string, rels ...string) []string {
	out := make([]string, len(rels))
	for i, r := range rels {
		out[i] = prefix + r
	}
	return out
}

func sources(pkgs ...string) []string {
	var out []string
	for _, p := range pkgs {
		out = append(out, p+"/index.js", p+"/package.json")
	}
	return out
}

func manifests(pkgs ...string) []string {
	var out []string
	for _, p := range pkgs {
		out = append(out, p+"/package.json")
	}
	return out
}

var webDirs = []string{"apps/web", "packages/a", "packages/b", "packages/c", "packages/d", "packages/tool"}

func TestPruneJSDockerWritesJSONFullAndTheLockfile(t *testing.T) {
	root := jsFixture(t, "pnpm")
	writeTree(t, root, map[string]string{
		"packages/a/node_modules/x/index.js": "x",
		"packages/a/dist/out.js":             "built",
		".npmrc":                             "auto-install-peers=true\n",
		"turbo.json":                         "{}\n",
	})
	out := filepath.Join(t.TempDir(), "out")
	res, err := prune.PruneJS(prune.JSOptions{
		Root: root, Out: out, Targets: []string{"web"}, ConfigFiles: []string{"turbo.json", "shinsoku.yml"}, Docker: true,
		Ignored: func(rels []string) ([]string, error) {
			return slices.DeleteFunc(slices.Clone(rels), func(r string) bool { return !strings.HasPrefix(r, "packages/a/dist/") }), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a", "b", "c", "d", "tool", "web"}; !slices.Equal(res.Packages, want) || res.Lockfile != "pnpm-lock.yaml" {
		t.Fatalf("result %+v", res)
	}
	json := slices.Concat([]string{".npmrc", "package.json"}, manifests(webDirs...), []string{"pnpm-lock.yaml", "pnpm-workspace.yaml"})
	slices.Sort(json)
	full := slices.Concat([]string{".npmrc", "package.json", "pnpm-workspace.yaml", "turbo.json"}, sources(webDirs...))
	slices.Sort(full)
	want := slices.Concat(with("full/", full...), with("json/", json...), []string{"pnpm-lock.yaml", "pnpm-workspace.yaml"})
	slices.Sort(want)
	if got := files(t, out); !slices.Equal(got, want) {
		t.Fatalf("out tree:\n got %v\nwant %v", got, want)
	}
	lock, err := os.ReadFile(filepath.Join(out, "json", "pnpm-lock.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if top, _ := os.ReadFile(filepath.Join(out, "pnpm-lock.yaml")); string(top) != string(lock) || strings.Contains(string(lock), "is-number") {
		t.Fatalf("pruned lockfile:\n%s", lock)
	}
}

func TestPruneJSWithoutDockerWritesOneTree(t *testing.T) {
	root := jsFixture(t, "npm")
	out := filepath.Join(t.TempDir(), "out")
	if _, err := prune.PruneJS(prune.JSOptions{Root: root, Out: out, Targets: []string{"b"}}); err != nil {
		t.Fatal(err)
	}
	want := slices.Concat([]string{"package-lock.json", "package.json"}, sources("packages/b", "packages/d"))
	slices.Sort(want)
	if got := files(t, out); !slices.Equal(got, want) {
		t.Fatalf("out tree:\n got %v\nwant %v", got, want)
	}
}

func TestPruneJSProductionLeavesOutDevOnlyWorkspacePackages(t *testing.T) {
	root := jsFixture(t, "bun")
	out := filepath.Join(t.TempDir(), "out")
	res, err := prune.PruneJS(prune.JSOptions{Root: root, Out: out, Targets: []string{"web"}, Docker: true, Production: true})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a", "b", "c", "d", "web"}; !slices.Equal(res.Packages, want) {
		t.Fatalf("packages %v, want %v", res.Packages, want)
	}
	for _, dir := range []string{"json", "full"} {
		c, err := os.ReadFile(filepath.Join(out, dir, "packages", "c", "package.json"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(c), "tool") || !strings.Contains(string(c), `"d": "workspace:*"`) {
			t.Fatalf("%s/packages/c/package.json:\n%s", dir, c)
		}
		if _, err := os.Stat(filepath.Join(out, dir, "packages", "tool")); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s holds packages/tool: %v", dir, err)
		}
	}
	if lock, _ := os.ReadFile(filepath.Join(out, "bun.lock")); strings.Contains(string(lock), "tool") || strings.Contains(string(lock), "semver") {
		t.Fatalf("production lockfile:\n%s", lock)
	}
}

func TestPruneJSRefusesWhatItCannotPrune(t *testing.T) {
	root := jsFixture(t, "yarn")
	used := t.TempDir()
	writeTree(t, used, map[string]string{"keep.txt": "x"})
	for _, c := range []struct {
		name string
		o    prune.JSOptions
		want string
	}{
		{"unknown package", prune.JSOptions{Root: root, Out: filepath.Join(t.TempDir(), "o"), Targets: []string{"nope"}}, `"nope"`},
		{"used out dir", prune.JSOptions{Root: root, Out: used, Targets: []string{"web"}}, "not empty"},
		{"no target", prune.JSOptions{Root: root, Out: filepath.Join(t.TempDir(), "o")}, "no package"},
		{"no workspace", prune.JSOptions{Root: t.TempDir(), Out: filepath.Join(t.TempDir(), "o"), Targets: []string{"web"}}, "no JS workspace"},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := prune.PruneJS(c.o)
			if !errors.Is(err, prune.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %s", err, c.want)
			}
		})
	}
}

func TestPruneJSCopiesOnlyThePatchesTheKeptPackagesUse(t *testing.T) {
	for _, c := range []struct {
		fixture, lock, patch, dropped, inLock string
	}{
		{"pnpm-patched", "pnpm-lock.yaml", "patches/ms@2.1.3.patch", "patches/is-number@7.0.0.patch", "path: patches/ms@2.1.3.patch"},
		{"pnpm11-patched", "pnpm-lock.yaml", "patches/ms@2.1.3.patch", "patches/is-number@7.0.0.patch", "ms@2.1.3: aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		{"berry-patched", "yarn.lock", ".yarn/patches/ms-npm-2.1.3-0a1b2c3d4e.patch", "", "ms@patch:ms@npm%3A2.1.3#~/.yarn/patches/ms-npm-2.1.3-0a1b2c3d4e.patch"},
	} {
		t.Run(c.fixture, func(t *testing.T) {
			root := jsFixture(t, c.fixture)
			out := filepath.Join(t.TempDir(), "out")
			if _, err := prune.PruneJS(prune.JSOptions{Root: root, Out: out, Targets: []string{"web"}, Docker: true}); err != nil {
				t.Fatal(err)
			}
			got := files(t, out)
			for _, want := range []string{"json/" + c.patch, "full/" + c.patch} {
				if !slices.Contains(got, want) {
					t.Errorf("out lacks %s: %v", want, got)
				}
			}
			if c.dropped != "" && (slices.Contains(got, "json/"+c.dropped) || slices.Contains(got, "full/"+c.dropped)) {
				t.Errorf("out holds the patch of a dropped package: %v", got)
			}
			lock, err := os.ReadFile(filepath.Join(out, c.lock))
			if err != nil || !strings.Contains(string(lock), c.inLock) || strings.Contains(string(lock), "is-number") {
				t.Fatalf("pruned lockfile (%v):\n%s", err, lock)
			}
		})
	}
}

func TestPruneJSRefusesAMissingPatchFile(t *testing.T) {
	root := jsFixture(t, "pnpm-patched")
	if err := os.Remove(filepath.Join(root, "patches", "ms@2.1.3.patch")); err != nil {
		t.Fatal(err)
	}
	_, err := prune.PruneJS(prune.JSOptions{Root: root, Out: filepath.Join(t.TempDir(), "out"), Targets: []string{"web"}, Docker: true})
	if !errors.Is(err, prune.ErrInvalid) || !strings.Contains(err.Error(), "patches/ms@2.1.3.patch") {
		t.Fatalf("err = %v", err)
	}
	if _, err := prune.PruneJS(prune.JSOptions{Root: root, Out: filepath.Join(t.TempDir(), "admin"), Targets: []string{"admin"}, Docker: true}); err == nil {
		t.Fatal("admin uses the missing ms patch too")
	}
}
