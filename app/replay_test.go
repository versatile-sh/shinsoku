package app_test

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/versatile-sh/shinsoku/schema"
)

type countingRepo struct {
	treeRepo
	heads, prefixes *atomic.Int32
}

func (r countingRepo) Head(ctx context.Context, dir string) (schema.Git, bool) {
	r.heads.Add(1)
	return r.treeRepo.Head(ctx, dir)
}

func (r countingRepo) Prefix(context.Context, string) (string, error) {
	r.prefixes.Add(1)
	return "", nil
}

const replayGate = `version: 1
gates:
  check:
    cache: {agreements: 1}
    steps:
      - id: one
        run: echo one
        inputs: ["src/**"]
      - id: two
        run: echo two
        inputs: ["src/**"]
`

func TestAFullyCachedRunReadsTheRepositoryTwiceAndStillMissesAfterAnInputChanges(t *testing.T) {
	p := newCacheProject(t, replayGate, map[string]string{"src/a.txt": "a"})
	heads, prefixes := new(atomic.Int32), new(atomic.Int32)
	p.env.Registry.Repo = countingRepo{treeRepo: treeRepo{tree: func() string { return p.tree }}, heads: heads, prefixes: prefixes}
	p.run(t)
	p.commit(2)
	p.run(t)
	p.commit(3)

	heads.Store(0)
	r, rep := p.runText(t)
	if r.code != 0 || rep.Status != schema.StatusCached || !strings.Contains(r.stdout, "ALL CACHED") {
		t.Fatalf("third: %d %s\n%s%s", r.code, rep.Status, r.stdout, r.stderr)
	}
	if got := heads.Load(); got != 2 {
		t.Fatalf("a fully cached run read the repository %d times, want 2: at the start and at the end", got)
	}
	if got := prefixes.Load(); got != 0 {
		t.Fatalf("a run without isolation asked for the project prefix %d times, want 0", got)
	}
	if rep.Git == nil || rep.Git.EndTree != rep.Git.Tree {
		t.Fatalf("end tree %+v", rep.Git)
	}

	writeFiles(t, p.dir, map[string]string{"src/a.txt": "changed"})
	p.commit(4)
	_, edited := p.run(t)
	for id, s := range byID(edited) {
		if s.Status == schema.StatusCached || s.Cache.Decision == schema.CacheServed {
			t.Fatalf("%s was served after its input changed: %+v", id, s.Cache)
		}
	}
}

func TestAFileChangedDuringAFullyCachedRunIsReported(t *testing.T) {
	p := newCacheProject(t, replayGate, map[string]string{"src/a.txt": "a"})
	p.run(t)
	p.commit(2)
	p.run(t)
	p.commit(3)
	calls := 0
	p.env.Registry.Repo = treeRepo{tree: func() string {
		calls++
		return fmt.Sprintf("tree-3-%d", calls)
	}}
	r, _ := p.runText(t)
	if !strings.Contains(r.stdout, "cache: nothing stored: the tree changed while the run ran") {
		t.Fatalf("a tree that changed during a cached run must be said:\n%s%s", r.stdout, r.stderr)
	}
}
