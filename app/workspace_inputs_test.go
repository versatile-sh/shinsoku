package app_test

import (
	"testing"

	"github.com/versatile-sh/shinsoku/app"
	"github.com/versatile-sh/shinsoku/schema"
)

func TestWorkspaceDefaultInputsFollowGitAndNotTheIgnoredFiles(t *testing.T) {
	files := map[string]string{
		"package.json":             `{"name":"root","private":true,"packageManager":"npm@10.9.0","workspaces":["packages/*"]}`,
		"packages/ui/package.json": `{"name":"ui","version":"1.0.0","scripts":{"build":"echo ui"}}`,
		"packages/ui/src/index.ts": "export const a = 1\n",
		"packages/ui/README.md":    "# ui\n",
		".gitignore":               "node_modules/\ndist/\n.env.local\n.shinsoku/\n",
		"shinsoku.json":            `{"cache":{"agreements":1},"tasks":{"build":{}}}`,
	}
	dir, extra := jsProject(t, files)
	git(t, dir, "init", "-q")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "init")
	env := newEnv(t, dir, extra...)

	_, one := runCached(t, env)
	if byID(one)["ui#build"].Cache.Decision != schema.CacheAbsent {
		t.Fatalf("first %+v\n%s", byID(one)["ui#build"].Cache, one.Status)
	}
	_, two := runCached(t, env)
	key := byID(two)["ui#build"].Cache.Key
	if byID(two)["ui#build"].Cache.Decision != schema.CacheShadow || key == "" || key != byID(one)["ui#build"].Cache.Key {
		t.Fatalf("second %+v (first %s)", byID(two)["ui#build"].Cache, byID(one)["ui#build"].Cache.Key)
	}
	writeFiles(t, dir, map[string]string{"packages/ui/dist/out.js": "dist\n", "packages/ui/.env.local": "SECRET=1\n"})
	_, ignored := runCached(t, env)
	got := byID(ignored)["ui#build"].Cache
	if got.Key != key || got.Decision != schema.CacheShadow {
		t.Fatalf("ignored edit: key %s decision %s, want the same key still a hit", got.Key, got.Decision)
	}
	writeFiles(t, dir, map[string]string{"packages/ui/src/extra.ts": "export const extra = 1\n"})
	_, untracked := runCached(t, env)
	miss := byID(untracked)["ui#build"].Cache
	if miss.Key == key || miss.Decision != schema.CacheAbsent {
		t.Fatalf("untracked file: key %s decision %s, want a miss", miss.Key, miss.Decision)
	}
}

func runCached(t *testing.T, env app.Env) (result, runJSON) {
	t.Helper()
	r := cli(t, env, "run", "--json")
	if r.code != 0 {
		t.Fatalf("run: %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	return r, runReport(t, r)
}

func TestWorkspaceExplicitInputsStayPackageRelative(t *testing.T) {
	files := map[string]string{
		"package.json":             `{"name":"root","private":true,"packageManager":"npm@10.9.0","workspaces":["packages/*"]}`,
		"packages/ui/package.json": `{"name":"ui","version":"1.0.0","scripts":{"plain":"echo ui","docs":"echo ui"}}`,
		"packages/ui/src/index.ts": "export const a = 1\n",
		"packages/ui/src/note.md":  "# note\n",
		"packages/ui/README.md":    "# ui\n",
		"packages/ui/other.ts":     "export const other = 1\n",
		".gitignore":               ".shinsoku/\n",
		"shinsoku.json":            `{"cache":{"agreements":1},"tasks":{"plain":{"inputs":["src/**"]},"docs":{"inputs":["$TURBO_DEFAULT$","!**/*.md"]}}}`,
	}
	dir, extra := jsProject(t, files)
	git(t, dir, "init", "-q")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "init")
	env := newEnv(t, dir, extra...)
	base := planKeys(t, env)
	plain, docs := base["ui#plain"].Key, base["ui#docs"].Key
	if plain == "" || docs == "" || base["ui#plain"].Decision == schema.CacheUncacheable || base["ui#docs"].Decision == schema.CacheUncacheable {
		t.Fatalf("keys %+v %+v", base["ui#plain"], base["ui#docs"])
	}
	writeFiles(t, dir, map[string]string{"packages/ui/other.ts": "export const other = 2\n"})
	outside := planKeys(t, env)
	if outside["ui#plain"].Key != plain {
		t.Fatal("a file outside src/** changed the plain key")
	}
	writeFiles(t, dir, map[string]string{"packages/ui/other.ts": "export const other = 1\n", "packages/ui/src/index.ts": "export const a = 2\n"})
	edited := planKeys(t, env)
	if edited["ui#plain"].Key == plain || edited["ui#docs"].Key == docs {
		t.Fatal("editing a tracked source file left a key unchanged")
	}
	writeFiles(t, dir, map[string]string{"packages/ui/src/index.ts": "export const a = 1\n", "packages/ui/README.md": "# edited\n", "packages/ui/src/note.md": "# edited\n"})
	markdown := planKeys(t, env)
	if markdown["ui#docs"].Key != docs {
		t.Fatal("a markdown edit changed the key that excludes **/*.md")
	}
	if markdown["ui#plain"].Key == edited["ui#plain"].Key {
		t.Fatal("restoring the source file left the plain key on the edited content")
	}
}
