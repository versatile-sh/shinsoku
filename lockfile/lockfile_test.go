package lockfile_test

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/lockfile"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/workspace"
)

func TestClosuresOfRealLockfiles(t *testing.T) {
	for _, name := range []string{"npm", "npm2", "pnpm", "pnpm6", "yarn", "berry", "bun"} {
		t.Run(name, func(t *testing.T) {
			dir := fixture(t, name)
			got := closures(t, dir)
			if len(got) != 4 {
				t.Fatalf("digests %v", got)
			}
			for pkg, sum := range got {
				if len(sum) != 64 {
					t.Errorf("%s digest %q", pkg, sum)
				}
			}
			if got["a"] == got["b"] || got["a"] == got["d"] || got["b"] == got["d"] || got["c"] == got["a"] {
				t.Fatalf("digests collided: %#v", got)
			}
			for pkg, sum := range readGolden(t, name) {
				if got[pkg] != sum {
					t.Errorf("%s %s = %s, golden %s", name, pkg, got[pkg], sum)
				}
			}
			again := closures(t, dir)
			for pkg, sum := range got {
				if again[pkg] != sum {
					t.Fatalf("%s digest changed across two reads", pkg)
				}
			}
			empty := got["c"]
			debug := replaceToken(t, dir, token(name, "debug"))
			if debug["a"] == got["a"] || debug["b"] != got["b"] || debug["c"] != empty || debug["d"] != got["d"] {
				t.Fatalf("debug bump: before %#v after %#v", got, debug)
			}
			shared := replaceToken(t, dir, token(name, "once"))
			if shared["a"] == got["a"] || shared["b"] == got["b"] || shared["c"] != empty || shared["d"] != got["d"] {
				t.Fatalf("once bump: before %#v after %#v", got, shared)
			}
			msA := replaceToken(t, dir, token(name, "ms212"))
			if msA["a"] == got["a"] || msA["b"] != got["b"] || msA["d"] != got["d"] {
				t.Fatalf("ms 2.1.2 bump: before %#v after %#v", got, msA)
			}
			msB := replaceToken(t, dir, token(name, "ms213"))
			if msB["b"] == got["b"] || msB["a"] != got["a"] || msB["d"] != got["d"] {
				t.Fatalf("ms 2.1.3 bump: before %#v after %#v", got, msB)
			}
			unrelated := replaceToken(t, dir, token(name, "which"))
			for pkg, sum := range got {
				if unrelated[pkg] != sum {
					t.Fatalf("which bump changed %s", pkg)
				}
			}
			drop := fixture(t, name)
			pkg := filepath.Join(drop, "packages", "a", "package.json")
			if err := dropDep(pkg, "once"); err != nil {
				t.Fatal(err)
			}
			removed := closures(t, drop)
			if removed["a"] == got["a"] || removed["b"] != got["b"] || removed["c"] != empty || removed["d"] != got["d"] {
				t.Fatalf("removing once from a: before %#v after %#v", got, removed)
			}
			npmrc := fixture(t, name)
			if err := os.WriteFile(filepath.Join(npmrc, ".npmrc"), []byte("fund=false\nlegacy-peer-deps=true\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			ignored := closures(t, npmrc)
			for pkg, sum := range got {
				if ignored[pkg] != sum {
					t.Fatalf(".npmrc changed %s", pkg)
				}
			}
		})
	}
}

func TestMissingLockfileIsEmpty(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"a","version":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := lockfile.Closures(dir, "npm", port.Workspace{})
	if err != nil || len(got) != 0 {
		t.Fatalf("got %#v err %v", got, err)
	}
}

func TestUnsupportedLockfileStopsTheKey(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("package.json", `{"name":"root","private":true,"packageManager":"npm@10.9.2","workspaces":["packages/*"]}`)
	write("packages/a/package.json", `{"name":"a","version":"1.0.0","dependencies":{"ms":"2.1.3"}}`)
	write("package-lock.json", `{"lockfileVersion":1,"dependencies":{"ms":{"version":"2.1.3"}}}`)
	w, ok, err := workspace.Load(dir)
	if err != nil || !ok {
		t.Fatal(err, ok)
	}
	if _, err := lockfile.Closures(dir, w.Manager, w); err == nil || !strings.Contains(err.Error(), "lockfile version") {
		t.Fatalf("err %v", err)
	}
	if err := os.Remove(filepath.Join(dir, "package-lock.json")); err != nil {
		t.Fatal(err)
	}
	write("package.json", `{"name":"root","private":true,"packageManager":"bun@1.4.5","workspaces":["packages/*"]}`)
	write("bun.lockb", "binary")
	w, ok, err = workspace.Load(dir)
	if err != nil || !ok {
		t.Fatal(err, ok)
	}
	if _, err := lockfile.Closures(dir, w.Manager, w); err == nil || !strings.Contains(err.Error(), "bun install --save-text-lockfile") {
		t.Fatalf("err %v", err)
	}
}

func TestPnpmPatchHashIsPartOfTheClosure(t *testing.T) {
	const base = `lockfileVersion: '9.0'
importers:
  packages/a:
    dependencies:
      once:
        specifier: 1.4.0
        version: 1.4.0(patch_hash=aaaaaaaa)
  packages/b: {}
packages:
  once@1.4.0:
    resolution: {integrity: sha512-once}
snapshots:
  once@1.4.0(patch_hash=aaaaaaaa): {}
`
	dir := t.TempDir()
	files := map[string]string{
		"package.json":             `{"name":"root","private":true,"packageManager":"pnpm@9.12.0"}`,
		"pnpm-workspace.yaml":      "packages:\n  - packages/*\n",
		"pnpm-lock.yaml":           base,
		"packages/a/package.json":  `{"name":"a","version":"1.0.0","dependencies":{"once":"1.4.0"},"scripts":{"build":"echo a"}}`,
		"packages/b/package.json":  `{"name":"b","version":"1.0.0","scripts":{"build":"echo b"}}`,
		"patches/once@1.4.0.patch": "diff\n",
	}
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := closures(t, dir)
	if got["a"] == got["b"] {
		t.Fatal("a patched dependency hashed the same as b")
	}
	if err := os.WriteFile(filepath.Join(dir, "patches", "once@1.4.0.patch"), []byte("diff changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if patched := closures(t, dir); patched["a"] != got["a"] || patched["b"] != got["b"] {
		t.Fatal("the patch file changed a digest; the lockfile hash is the record")
	}
	next := strings.ReplaceAll(base, "patch_hash=aaaaaaaa", "patch_hash=bbbbbbbb")
	if err := os.WriteFile(filepath.Join(dir, "pnpm-lock.yaml"), []byte(next), 0o644); err != nil {
		t.Fatal(err)
	}
	changed := closures(t, dir)
	if changed["a"] == got["a"] || changed["b"] != got["b"] {
		t.Fatalf("patch hash: before %#v after %#v", got, changed)
	}
}

func dropDep(path, name string) error {
	body, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var mf map[string]any
	if err := json.Unmarshal(body, &mf); err != nil {
		return err
	}
	deps, _ := mf["dependencies"].(map[string]any)
	if _, ok := deps[name]; !ok {
		return fmt.Errorf("package.json of a has no %s dependency", name)
	}
	delete(deps, name)
	next, err := json.Marshal(mf)
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(next, '\n'), 0o644)
}

func readGolden(t *testing.T, name string) map[string]string {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", name, "closures.golden"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(body)), "\n") {
		pkg, sum, ok := strings.Cut(line, " ")
		if !ok || len(sum) != 64 {
			t.Fatalf("golden line %q", line)
		}
		out[pkg] = sum
	}
	return out
}

func fixture(t *testing.T, name string) string {
	t.Helper()
	src := filepath.Join("testdata", name)
	dst := t.TempDir()
	err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		out := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		body, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(out, body, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func closures(t *testing.T, dir string) map[string]string {
	t.Helper()
	w, ok, err := workspace.Load(dir)
	if err != nil || !ok {
		t.Fatalf("workspace: %v %v", ok, err)
	}
	got, err := lockfile.Closures(dir, w.Manager, w)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func replaceToken(t *testing.T, dir, token string) map[string]string {
	t.Helper()
	next := fixtureFrom(t, dir)
	var hit bool
	err := filepath.Walk(next, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		body, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if !strings.Contains(string(body), token) {
			return nil
		}
		hit = true
		bumped := strings.Replace(string(body), token, token[:len(token)-1]+"Z", 1)
		return os.WriteFile(p, []byte(bumped), 0o644)
	})
	if err != nil || !hit {
		t.Fatalf("token %q hit %v err %v", token, hit, err)
	}
	return closures(t, next)
}

func fixtureFrom(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		out := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		body, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(out, body, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func token(manager, which string) string {
	npm := map[string]string{
		"debug": "PRWFHuSU3eDtQJPvnNY7Jcket1j0t5OuOsFzPPzsekD52Zl8qUfFIPEiswXqIvHWGVHOgX",
		"once":  "lNaJgI+2Q5URQBkccEKHTQOPaXdUxnZZElQTZY0MFUAuaEqe1E+Nyvgdz",
		"which": "GlaYyEb07DPxYCKhKzplCWBJtvxZcZMrL",
		"ms212": "sGkPx+VjMtmA6MX27oA4FBFELFCZZ4S4XqeGOXCv68tT+jb3vk",
		"ms213": "6FlzubTLZG3J2a/NVCAleEhjzq5oxgHyaCU9yYXvcLsvoVaHJq",
	}
	berry := map[string]string{
		"debug": "cedbec45298dd5c501d01b92b119cd3f",
		"once":  "5d48aca287dfefabd756621c5dfce5c9",
		"which": "449fa5c44ed120ccecfe18c433296a49",
		"ms212": "a437714e2f90dbf881b5191d35a6db79",
		"ms213": "d924b57e7312b3b63ad21fc5b3dc0af5",
	}
	if manager == "berry" {
		return berry[which]
	}
	return npm[which]
}
