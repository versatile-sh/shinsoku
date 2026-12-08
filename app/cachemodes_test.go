package app_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/app"
	"github.com/versatile-sh/shinsoku/schema"
)

const modesYML = `version: 1
gates:
  check:
    cache: {agreements: 1}
    steps:
      - id: s
        run: echo s
        inputs: ["src/**"]
`

func modesProject(t *testing.T) *cacheProject {
	t.Helper()
	return newCacheProject(t, modesYML, map[string]string{"src/a": "a"})
}

func entries(t *testing.T, p *cacheProject) int {
	t.Helper()
	_, n, _, _ := p.status(t, "s")
	return n
}

func TestAReadOnlyCacheServesAHitButNeverWritesAnEntry(t *testing.T) {
	p := modesProject(t)
	p.run(t)
	p.commit(2)
	p.run(t)
	if entries(t, p) != 1 {
		t.Fatalf("setup: %d entries", entries(t, p))
	}
	p.commit(3)
	_, rep := p.run(t, "--cache=local:r")
	if s := byID(rep)["s"]; s.Status != schema.StatusCached || s.Cache.Decision != schema.CacheServed || rep.Cache.Mode != schema.CacheRead {
		t.Fatalf("a read-only cache must serve a trusted hit: %s %+v mode %s", s.Status, s.Cache, rep.Cache.Mode)
	}
	writeFiles(t, p.dir, map[string]string{"src/a": "changed"})
	p.commit(4)
	_, rep = p.run(t, "--cache=local:r")
	s := byID(rep)["s"]
	if s.Status != schema.StatusPassed || s.Cache.Decision == schema.CacheServed || s.Cache.Stored || rep.Cache.Stored != 0 {
		t.Fatalf("a read-only cache served or stored for a different key: %s %+v", s.Status, s.Cache)
	}
	if entries(t, p) != 1 {
		t.Fatalf("a read-only run changed the entries: %d", entries(t, p))
	}
	p.commit(5)
	_, rep = p.run(t)
	if s := byID(rep)["s"]; s.Cache.Decision != schema.CacheAbsent {
		t.Fatalf("the read-only run left an entry behind: %+v", s.Cache)
	}
}

func TestAWriteOnlyCacheStoresAndNeverReads(t *testing.T) {
	p := modesProject(t)
	p.run(t)
	p.commit(2)
	p.run(t)
	p.commit(3)
	_, rep := p.run(t, "--cache=local:w")
	s := byID(rep)["s"]
	if s.Status != schema.StatusPassed || s.Cache.Decision != schema.CacheWriteOnly || rep.Cache.Mode != schema.CacheWrite {
		t.Fatalf("%s %+v mode %s", s.Status, s.Cache, rep.Cache.Mode)
	}
}

func TestAnEmptyCacheFlagTurnsTheCacheOff(t *testing.T) {
	p := modesProject(t)
	_, rep := p.run(t, "--cache=")
	if rep.Cache != nil || byID(rep)["s"].Cache != nil || entries(t, p) != 0 {
		t.Fatalf("the cache was used: %+v", rep.Cache)
	}
}

func TestACacheFlagWithABadValueExitsWithUsageError(t *testing.T) {
	p := modesProject(t)
	for _, v := range []string{"local:x", "disk:rw", "local:rw,local:r", "remote:wr"} {
		if r := cli(t, p.env, "run", "--cache="+v); r.code != app.ExitUsage || !strings.Contains(r.stderr, "--cache") {
			t.Errorf("%s: %d %s", v, r.code, r.stderr)
		}
	}
	if r := cli(t, p.env, "run", "--cache=local:rw,remote:r"); r.code != app.ExitOK || !strings.Contains(r.stderr, "no remote cache") {
		t.Errorf("remote: %d %s", r.code, r.stderr)
	}
}

func TestACacheDirMovesTheEntriesAndSeparateDirsDoNotShare(t *testing.T) {
	a, b := modesProject(t), modesProject(t)
	shared := t.TempDir()
	a.run(t, "--cache-dir", shared)
	if found, _ := filepath.Glob(filepath.Join(shared, "*", "*.json")); len(found) != 1 {
		t.Fatalf("entries in the cache dir: %v", found)
	}
	if blobs, _ := filepath.Glob(filepath.Join(a.env.Cache, "shinsoku", "results", "*", "*", "*.json")); len(blobs) != 0 {
		t.Fatalf("entries also in the default folder: %v", blobs)
	}
	_, rep := b.run(t, "--cache-dir", shared)
	if d := byID(rep)["s"].Cache.Decision; d != schema.CacheShadow {
		t.Fatalf("a project asking for the same dir finds the entry: %s", d)
	}
	c := modesProject(t)
	_, rep = c.run(t, "--cache-dir", t.TempDir())
	if d := byID(rep)["s"].Cache.Decision; d != schema.CacheAbsent {
		t.Fatalf("another dir must not share: %s", d)
	}
	_, rep = modesProject(t).run(t)
	if d := byID(rep)["s"].Cache.Decision; d != schema.CacheAbsent {
		t.Fatalf("worktrees must not share by default: %s", d)
	}
}

func evictingProject(t *testing.T, limits string) *cacheProject {
	t.Helper()
	p := newCacheProject(t, modesYML, map[string]string{"src/a": "a"})
	writeFiles(t, p.dir, map[string]string{"shinsoku.json": `{` + limits + `"cache": {"agreements": 1}, "tasks": {"s": {"command": "echo s", "inputs": ["src/**"]}}}`})
	if err := os.Remove(filepath.Join(p.dir, "shinsoku.yml")); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSizeEvictionAfterAWriteKeepsTheNewestEntry(t *testing.T) {
	p := evictingProject(t, `"cacheMaxSize": "1",`)
	p.run(t)
	if entries(t, p) != 1 {
		t.Fatalf("the entry just written must be kept: %d", entries(t, p))
	}
	writeFiles(t, p.dir, map[string]string{"src/a": "second"})
	p.commit(2)
	r := cli(t, p.env, "run")
	if r.code != app.ExitOK || !strings.Contains(r.stdout, "evicted 1 entry") || entries(t, p) != 1 {
		t.Fatalf("%d entries\n%s", entries(t, p), r.stdout)
	}
	writeFiles(t, p.dir, map[string]string{"src/a": "a"})
	p.commit(3)
	if d := planKeys(t, p.env)["s"].Decision; d != schema.CacheAbsent {
		t.Fatalf("the oldest entry must be the one evicted: %s", d)
	}
}

func TestAgeEvictionAfterAWriteRemovesOldEntries(t *testing.T) {
	p := evictingProject(t, `"cacheMaxAge": "1d",`)
	p.run(t)
	writeFiles(t, p.dir, map[string]string{"src/a": "second"})
	p.commit(2)
	p.env.Now = func() time.Time { return time.Now().Add(72 * time.Hour) }
	r := cli(t, p.env, "run")
	if r.code != app.ExitOK || entries(t, p) != 1 || !strings.Contains(r.stdout, "evicted 1 entry") {
		t.Fatalf("%d entries\n%s", entries(t, p), r.stdout)
	}
}

func TestEvictionNeverRunsInAReadOnlyRun(t *testing.T) {
	p := evictingProject(t, `"cacheMaxSize": "1",`)
	p.run(t)
	writeFiles(t, p.dir, map[string]string{"src/a": "second"})
	p.commit(2)
	r := cli(t, p.env, "run", "--cache=local:r")
	if strings.Contains(r.stdout, "evicted") || entries(t, p) != 1 {
		t.Fatalf("%d entries\n%s", entries(t, p), r.stdout)
	}
}
