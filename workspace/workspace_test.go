package workspace_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/workspace"
)

func load(t *testing.T, files map[string]string) port.Workspace {
	t.Helper()
	w, ok, err := workspace.Load(write(t, files))
	if err != nil || !ok {
		t.Fatalf("Load: ok %v, err %v", ok, err)
	}
	return w
}

func TestLoadReadsEveryManagerLikeTheirTools(t *testing.T) {
	for _, f := range fixtures() {
		t.Run(f.name, func(t *testing.T) {
			w := load(t, f.files)
			if w.Manager != f.manager {
				t.Errorf("manager %q, want %q", w.Manager, f.manager)
			}
			paths := map[string]string{}
			for _, p := range w.Packages {
				paths[p.Name] = p.Dir
			}
			if !maps.Equal(paths, f.paths) {
				t.Errorf("packages %v, want %v", paths, f.paths)
			}
			for name, want := range f.closure {
				if got := workspace.Closure(w, name); !slices.Equal(got, want) {
					t.Errorf("closure of %s = %v, want %v", name, got, want)
				}
			}
		})
	}
}

func TestLoadKeepsScriptsAndDependents(t *testing.T) {
	w := load(t, fixtures()[0].files)
	if got := workspace.Dependents(w, "c"); !slices.Equal(got, []string{"a", "web"}) {
		t.Errorf("dependents of c = %v", got)
	}
	if got := w.Packages[0].Scripts["build"]; got != "echo a" {
		t.Errorf("script build of a = %q", got)
	}
}

func TestLoadIsNotAWorkspace(t *testing.T) {
	for name, files := range map[string]map[string]string{
		"no package.json": {"go.mod": "module x\n"},
		"single package":  {"package.json": `{"name":"one","packageManager":"npm@10.9.0"}`},
	} {
		_, ok, err := workspace.Load(write(t, files))
		if ok || err != nil {
			t.Errorf("%s: ok %v err %v, want not a workspace", name, ok, err)
		}
	}
}

func TestLoadErrorsNameTheFix(t *testing.T) {
	cases := map[string]struct {
		files map[string]string
		want  []string
	}{
		"cycle": {map[string]string{
			"package.json":     `{"name":"r","packageManager":"npm@10.9.0","workspaces":["p/*"]}`,
			"p/a/package.json": `{"name":"a","dependencies":{"b":"*"}}`,
			"p/b/package.json": `{"name":"b","devDependencies":{"a":"*"}}`,
		}, []string{"a -> b -> a", "fix: remove one"}},
		"duplicate": {map[string]string{
			"package.json":     `{"name":"r","packageManager":"npm@10.9.0","workspaces":["p/*"]}`,
			"p/a/package.json": `{"name":"a"}`,
			"p/b/package.json": `{"name":"a"}`,
		}, []string{`named "a"`, "p/a", "p/b", "fix: rename"}},
		"no manager": {map[string]string{
			"package.json":     `{"name":"r","workspaces":["p/*"]}`,
			"p/a/package.json": `{"name":"a"}`,
		}, []string{"packageManager", "fix:"}},
		"glob outside": {map[string]string{
			"package.json": `{"name":"r","packageManager":"npm@10.9.0","workspaces":["../x/*"]}`,
		}, []string{"inside the project"}},
	}
	for name, c := range cases {
		_, _, err := workspace.Load(write(t, c.files))
		if err == nil {
			t.Errorf("%s: no error", name)
			continue
		}
		for _, w := range c.want {
			if !strings.Contains(err.Error(), w) {
				t.Errorf("%s: %q lacks %q", name, err, w)
			}
		}
	}
}

func TestLoadFallsBackToTheLockfile(t *testing.T) {
	for lock, want := range map[string]string{"package-lock.json": "npm", "pnpm-lock.yaml": "pnpm", "yarn.lock": "yarn", "bun.lock": "bun"} {
		files := map[string]string{
			"package.json":     `{"name":"r","workspaces":["p/*"]}`,
			"p/a/package.json": `{"name":"a"}`,
			lock:               "",
		}
		if lock == "pnpm-lock.yaml" {
			files["pnpm-workspace.yaml"] = "packages: [p/*]\n"
		}
		if w := load(t, files); w.Manager != want {
			t.Errorf("%s: manager %q, want %q", lock, w.Manager, want)
		}
	}
}

func TestAnyManagerReadsAWorkspaceWithNoManagerAsNpm(t *testing.T) {
	dir := write(t, map[string]string{
		"package.json":     `{"name":"r","workspaces":["p/*"]}`,
		"p/a/package.json": `{"name":"a"}`,
	})
	w, ok, err := workspace.Reader{AnyManager: true}.Load(dir)
	if err != nil || !ok || w.Manager != workspace.NPM || len(w.Packages) != 1 {
		t.Fatalf("ok %v, err %v, %+v", ok, err, w)
	}
	if l, ok, err := (workspace.Reader{AnyManager: true}).ReadLayout(dir); err != nil || !ok || l.Manager != workspace.NPM {
		t.Fatalf("layout: ok %v, err %v, %+v", ok, err, l)
	}
	if _, _, err := (workspace.Reader{}).Workspace(dir); err == nil {
		t.Fatal("without AnyManager the workspace is refused")
	}
	if _, _, err := (workspace.Reader{AnyManager: true}).Workspace(write(t, map[string]string{"package.json": `{"packageManager":"deno@2","workspaces":["p/*"]}`})); err == nil {
		t.Fatal("AnyManager still refuses a manager it does not know")
	}
}
