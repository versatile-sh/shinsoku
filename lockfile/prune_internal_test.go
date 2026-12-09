package lockfile

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/workspace"
)

func TestPrunedLockfileResolvesTheSameVersionsForEveryKeptPackage(t *testing.T) {
	for _, name := range []string{"npm", "pnpm", "yarn", "berry", "bun"} {
		for _, keep := range [][]string{{"a", "b", "c", "d", "tool", "web"}, {"a", "b", "c", "d", "web"}, {"b", "d"}, {"d"}} {
			t.Run(name+"/"+strings.Join(keep, "+"), func(t *testing.T) {
				dir, err := filepath.Abs(filepath.Join("testdata", "prune", name))
				if err != nil {
					t.Fatal(err)
				}
				w := loadWorkspace(t, dir)
				before := resolved(t, dir, w)
				pruned, err := Prune(os.DirFS(dir), w.Manager, w, keep)
				if err != nil {
					t.Fatal(err)
				}
				out := prunedTree(t, dir, w, keep, pruned)
				pw := loadWorkspace(t, out)
				after := resolved(t, out, pw)
				if got := slices.Sorted(maps.Keys(after)); !slices.Equal(got, keep) {
					t.Fatalf("pruned workspace holds %v, want %v", got, keep)
				}
				for _, p := range keep {
					if !slices.Equal(after[p], before[p]) {
						t.Errorf("%s resolves\n%v\nafter pruning, was\n%v", p, after[p], before[p])
					}
				}
			})
		}
	}
}

func loadWorkspace(t *testing.T, dir string) port.Workspace {
	t.Helper()
	w, ok, err := workspace.Load(dir)
	if err != nil || !ok {
		t.Fatalf("workspace %s: %v %v", dir, ok, err)
	}
	return w
}

func resolved(t *testing.T, dir string, w port.Workspace) map[string][]string {
	t.Helper()
	fsys := os.DirFS(dir)
	data, format, err := readLock(fsys, w.Manager)
	if err != nil || data == nil {
		t.Fatalf("lockfile: %v", err)
	}
	g, err := parseAs(format, data)
	if err != nil {
		t.Fatal(err)
	}
	if err := fillDirect(fsys, g, w); err != nil {
		t.Fatal(err)
	}
	out := map[string][]string{}
	for _, p := range w.Packages {
		seen := map[string]bool{}
		var got []string
		var walk func(from string, deps []lockDep)
		walk = func(from string, deps []lockDep) {
			for _, d := range deps {
				key, kind, err := g.resolve(p, from, d)
				if err != nil {
					t.Fatal(err)
				}
				if kind != hitEntry || seen[key] {
					continue
				}
				seen[key] = true
				e := g.entries[key]
				got = append(got, fmt.Sprintf("%s@%s %s %s", e.name, e.version, e.integrity, e.patch))
				walk(key, e.deps)
			}
		}
		walk(p.Dir, g.direct[p.Name])
		slices.Sort(got)
		out[p.Name] = slices.Compact(got)
	}
	return out
}

func prunedTree(t *testing.T, dir string, w port.Workspace, keep []string, pruned Pruned) string {
	t.Helper()
	out := t.TempDir()
	put := func(rel string, data []byte) {
		t.Helper()
		p := filepath.Join(out, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	copyRel := func(rel string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		put(rel, data)
	}
	copyRel("package.json")
	copyRel("pnpm-workspace.yaml")
	copyRel(".yarnrc.yml")
	put(pruned.Name, pruned.Data)
	for _, p := range w.Packages {
		if !slices.Contains(keep, p.Name) {
			continue
		}
		if data, ok := pruned.Manifests[p.Dir]; ok {
			put(p.Dir+"/package.json", data)
			continue
		}
		copyRel(p.Dir + "/package.json")
	}
	return out
}
