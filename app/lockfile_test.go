package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

func TestLockfileEditChangesOnlyThePackageThatReachesIt(t *testing.T) {
	files := readTree(t, filepath.Join("..", "lockfile", "testdata", "npm"))
	files["shinsoku.json"] = `{"cache":{"agreements":1},"tasks":{"build":{}}}`
	files[".gitignore"] = ".shinsoku/\nnode_modules/\n"
	dir, extra := jsProject(t, files)
	git(t, dir, "init", "-q")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "init")
	env := newEnv(t, dir, extra...)
	base := planKeys(t, env)
	for _, id := range []string{"a#build", "b#build", "c#build", "d#build"} {
		if base[id].Decision != schema.CacheAbsent || len(base[id].Key) != 64 {
			t.Fatalf("%s %+v", id, base[id])
		}
	}
	lock := filepath.Join(dir, "package-lock.json")
	body, err := os.ReadFile(lock)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "4.3.4") {
		t.Fatal("package-lock.json has no debug 4.3.4")
	}
	if err := os.WriteFile(lock, []byte(strings.ReplaceAll(string(body), "4.3.4", "4.3.5")), 0o644); err != nil {
		t.Fatal(err)
	}
	edited := planKeys(t, env)
	if edited["a#build"].Key == base["a#build"].Key || edited["a#build"].Decision == schema.CacheUncacheable {
		t.Fatalf("a after the debug bump: %+v", edited["a#build"])
	}
	for _, id := range []string{"b#build", "c#build", "d#build"} {
		if edited[id].Key != base[id].Key {
			t.Fatalf("%s changed with a's dependency: %s -> %s", id, base[id].Key, edited[id].Key)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, ".npmrc"), []byte("fund=false\nlegacy-peer-deps=true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ignored := planKeys(t, env)
	for _, id := range []string{"a#build", "b#build", "c#build", "d#build"} {
		if ignored[id].Key != edited[id].Key {
			t.Fatalf(".npmrc changed %s", id)
		}
	}
	hashed, err := app.ResolvedInputs(t.Context(), dir, port.Step{
		Package: "a", Dir: "packages/a", Inputs: []string{"$TURBO_ROOT$/package-lock.json", "package.json"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range hashed {
		if f.Path == "package-lock.json" || strings.HasSuffix(f.Path, "package-lock.json") {
			t.Fatalf("the lockfile is hashed as a file input: %+v", hashed)
		}
	}
}

func TestUnparsableLockfileMakesThePackageStepUncacheable(t *testing.T) {
	files := map[string]string{
		"package.json":            `{"name":"root","private":true,"packageManager":"npm@10.9.2","workspaces":["packages/*"]}`,
		"packages/a/package.json": `{"name":"a","version":"1.0.0","dependencies":{"ms":"2.1.3"},"scripts":{"build":"echo a"}}`,
		"package-lock.json":       `{"lockfileVersion":1,"dependencies":{"ms":{"version":"2.1.3"}}}`,
		"shinsoku.json":           `{"cache":{"agreements":1},"tasks":{"build":{}}}`,
		".gitignore":              ".shinsoku/\n",
	}
	dir, extra := jsProject(t, files)
	git(t, dir, "init", "-q")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "init")
	got := planKeys(t, newEnv(t, dir, extra...))["a#build"]
	if got.Decision != schema.CacheUncacheable || got.Key != "" || !strings.Contains(got.Reason, "lockfile version") {
		t.Fatalf("%+v", got)
	}
}

func TestGoProjectKeysStayByteIdenticalWhenALockfileAppears(t *testing.T) {
	p := newCacheProject(t, `version: 1
gates:
  check:
    cache: {agreements: 1}
    steps:
      - id: vet
        run: go vet ./...
        inputs: ["**/*.go", "go.mod"]
`, map[string]string{
		"go.mod": "module example.com/cached\n\ngo 1.21\n",
		"a/a.go": "package a\n\nfunc A() int { return 1 }\n",
	})
	before := planKeys(t, p.env)["vet"]
	if before.Decision != schema.CacheAbsent || len(before.Key) != 64 {
		t.Fatalf("%+v", before)
	}
	writeFiles(t, p.dir, map[string]string{
		"package-lock.json": `{"name":"root","lockfileVersion":3,"packages":{"node_modules/ms":{"version":"2.1.3","integrity":"sha512-abc"}}}`,
	})
	after := planKeys(t, p.env)["vet"]
	if after.Key != before.Key || after.Decision != before.Decision {
		t.Fatalf("before %+v after %+v", before, after)
	}
}

func readTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		body, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = string(body)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}
