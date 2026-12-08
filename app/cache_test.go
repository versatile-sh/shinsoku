package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/app"
	"github.com/versatile-sh/shinsoku/gitrepo"
	"github.com/versatile-sh/shinsoku/schema"
	gotestsplit "github.com/versatile-sh/shinsoku/splitter/gotest"
)

type treeRepo struct {
	gitrepo.Repo
	tree func() string
}

func (r treeRepo) Head(context.Context, string) (schema.Git, bool) {
	return schema.Git{Head: "abc1234", Tree: r.tree()}, true
}

type cacheProject struct {
	dir  string
	env  app.Env
	tree string
}

func newCacheProject(t *testing.T, gateYML string, files map[string]string) *cacheProject {
	t.Helper()
	p := &cacheProject{dir: t.TempDir(), tree: "tree-1"}
	writeFiles(t, p.dir, files)
	writeFiles(t, p.dir, map[string]string{"shinsoku.yml": gateYML})
	p.env = newEnv(t, p.dir)
	p.env.Registry.Repo = treeRepo{tree: func() string { return p.tree }}
	return p
}

func (p *cacheProject) commit(n int) {
	p.tree = fmt.Sprintf("tree-%d", n)
}

func (p *cacheProject) run(t *testing.T, args ...string) (result, runJSON) {
	t.Helper()
	r := cli(t, p.env, append([]string{"run", "--json"}, args...)...)
	return r, runReport(t, r)
}

func (p *cacheProject) runText(t *testing.T, args ...string) (result, runJSON) {
	t.Helper()
	r := cli(t, p.env, append([]string{"run"}, args...)...)
	return r, runReport(t, cli(t, p.env, "report", "--json"))
}

func byID(r runJSON) map[string]schema.StepRun {
	out := map[string]schema.StepRun{}
	for _, s := range r.Steps {
		out[s.ID] = s
	}
	return out
}

type statusJSON struct {
	Entries int `json:"entries"`
	Steps   []struct {
		ID         string `json:"id"`
		Entries    int    `json:"entries"`
		Streak     int    `json:"streak"`
		Trusted    bool   `json:"trusted"`
		Served     int    `json:"served"`
		Agreements int    `json:"agreements"`
		Misses     int    `json:"misses"`
		Flaky      int    `json:"flaky"`
	} `json:"steps"`
}

func (p *cacheProject) status(t *testing.T, id string) (statusJSON, int, int, int) {
	t.Helper()
	r := cli(t, p.env, "cache", "status", "--json")
	var s statusJSON
	if err := json.Unmarshal([]byte(r.stdout), &s); err != nil {
		t.Fatalf("cache status: %v\n%s%s", err, r.stdout, r.stderr)
	}
	for _, st := range s.Steps {
		if st.ID == id {
			return s, st.Entries, st.Streak, st.Misses
		}
	}
	return s, 0, 0, 0
}

const passFail = `version: 1
gates:
  check:
    cache: {agreements: 1}
    steps:
      - id: ok
        run: echo ok
        inputs: ["src/**"]
      - id: bad
        run: exit 3
        inputs: ["src/**"]
`

func TestOnlyPassingStepsAreStoredAndACachedStepIsNeverCountedAsPassed(t *testing.T) {
	p := newCacheProject(t, passFail, map[string]string{"src/a.txt": "a"})
	first, one := p.run(t)
	if first.code != app.ExitFail || one.Cache.Stored != 1 || byID(one)["ok"].Cache.Decision != schema.CacheAbsent {
		t.Fatalf("first: %d %+v\n%s", first.code, one.Cache, first.stderr)
	}
	if _, n, _, _ := p.status(t, "bad"); n != 0 {
		t.Fatalf("a failed step was stored: %d entries", n)
	}
	p.commit(2)
	_, two := p.run(t)
	if s := byID(two)["ok"]; s.Status != schema.StatusPassed || s.Cache.Decision != schema.CacheShadow || s.Cache.Verdict != schema.VerdictAgree {
		t.Fatalf("second ok %+v %+v", s, s.Cache)
	}
	p.commit(3)
	third, three := p.runText(t)
	ok := byID(three)["ok"]
	if third.code != app.ExitFail || three.Status != schema.StatusFailed || ok.Status != schema.StatusCached || ok.Cache.From != two.Name || !strings.Contains(third.stdout, "FAILED in") || !strings.Contains(third.stdout, "(1 ran, 1 cached, 0 unaffected)") {
		t.Fatalf("third: %d %s %+v %+v\n%s", third.code, three.Status, ok, ok.Cache, third.stdout)
	}
	if !strings.Contains(third.stdout, "cached   ok  from run "+two.Name) || strings.Contains(third.stdout, "ok       ok") {
		t.Fatalf("the live line of a cached step:\n%s", third.stdout)
	}
	log, err := os.ReadFile(filepath.Join(three.Dir, ok.Log))
	if err != nil || !strings.Contains(string(log), "served from the cache") || !strings.Contains(string(log), "ok") {
		t.Fatalf("cached log %q %v", log, err)
	}
	text := cli(t, p.env, "report", three.Name)
	if !strings.Contains(text.stdout, "CACHED ok: served from the cache: run "+two.Name) || strings.Contains(text.stdout, "\nCACHED ok:\n  log") {
		t.Fatalf("report:\n%s", text.stdout)
	}
	p.commit(4)
	_, four := p.run(t, "--force")
	if s := byID(four)["ok"]; s.Status != schema.StatusPassed || s.Cache.Decision != schema.CacheWriteOnly {
		t.Fatalf("with --force a hit is never read: %+v %+v", s, s.Cache)
	}
	p.commit(5)
	_, five := p.run(t, "--no-cache")
	if s := byID(five)["ok"]; s.Status != schema.StatusPassed || s.Cache != nil || five.Cache != nil {
		t.Fatalf("with --no-cache the cache is neither read nor written: %+v %+v", s, five.Cache)
	}
	_, serial := p.run(t, "--serial")
	if s := byID(serial)["ok"]; s.Status != schema.StatusPassed || s.Cache.Decision != schema.CacheWriteOnly {
		t.Fatalf("the serial reference never reads the cache: %+v %+v", s, s.Cache)
	}
}

const undeclared = `version: 1
gates:
  check:
    cache: {agreements: 5}
    steps:
      - id: reads
        run: test "$(cat extra.txt)" = ok
        inputs: ["src/**"]
`

func TestAMissOnAnUndeclaredFileResetsTheStreakAndDeletesTheEntry(t *testing.T) {
	p := newCacheProject(t, undeclared, map[string]string{"src/a.txt": "a", "extra.txt": "ok"})
	p.run(t)
	p.commit(2)
	_, two := p.run(t)
	if v := byID(two)["reads"].Cache.Verdict; v != schema.VerdictAgree {
		t.Fatalf("second verdict %q", v)
	}
	if _, n, streak, _ := p.status(t, "reads"); n != 1 || streak != 1 {
		t.Fatalf("before the miss: %d entries, streak %d", n, streak)
	}
	writeFiles(t, p.dir, map[string]string{"extra.txt": "broken"})
	p.commit(3)
	third, three := p.run(t)
	s := byID(three)["reads"]
	if third.code != app.ExitFail || s.Status != schema.StatusFailed || s.Cache.Verdict != schema.VerdictMiss {
		t.Fatalf("third: %d %+v %+v", third.code, s, s.Cache)
	}
	for _, want := range []string{"MISS     reads", "confirmed by a rerun", "the entry is deleted and the streak reset", "key inputs: 1 files src/a.txt@", "key command: test"} {
		if !strings.Contains(third.stderr, want) {
			t.Fatalf("miss output lacks %q:\n%s", want, third.stderr)
		}
	}
	if _, n, streak, misses := p.status(t, "reads"); n != 0 || streak != 0 || misses != 1 {
		t.Fatalf("after the miss: %d entries, streak %d, misses %d", n, streak, misses)
	}
	if _, err := os.Stat(filepath.Join(three.Dir, "steps", "reads.confirm.log")); err != nil {
		t.Fatalf("the confirming rerun left no log: %v", err)
	}
}

func TestAFlakyDisagreementIsConfirmedByOneRerunBeforeItCounts(t *testing.T) {
	mark := filepath.Join(t.TempDir(), "mark")
	yml := fmt.Sprintf(`version: 1
gates:
  check:
    cache: {agreements: 5}
    steps:
      - id: flaky
        run: if [ -e "$MARK" ]; then exit 0; fi; touch "$MARK"; exit 1
        env: {MARK: %q}
        inputs: ["src/**"]
`, mark)
	p := newCacheProject(t, yml, map[string]string{"src/a.txt": "a"})
	writeFiles(t, filepath.Dir(mark), map[string]string{"mark": ""})
	p.run(t)
	p.commit(2)
	p.run(t)
	if err := os.Remove(mark); err != nil {
		t.Fatal(err)
	}
	p.commit(3)
	third, three := p.run(t)
	s := byID(three)["flaky"]
	if third.code != app.ExitFail || s.Status != schema.StatusFailed || s.Cache.Verdict != schema.VerdictFlaky {
		t.Fatalf("third: %d %+v %+v\n%s", third.code, s, s.Cache, third.stderr)
	}
	st, _, streak, misses := p.status(t, "flaky")
	if streak != 1 || misses != 0 || st.Steps[0].Flaky != 1 {
		t.Fatalf("a flake changed the streak: %+v", st)
	}
}

const producer = `version: 1
gates:
  check:
    cache: {agreements: 1}
    steps:
      - id: gen
        run: mkdir -p out && cp src/a.txt out/a.txt
        inputs: ["src/**"]
        outputs: ["out/**"]
      - id: use
        run: cat out/a.txt
        needs: [gen]
        inputs: ["use/**"]
`

func TestATrustedProducerRunsWhenItsDependentMustRun(t *testing.T) {
	p := newCacheProject(t, producer, map[string]string{"src/a.txt": "a", "use/u.txt": "u", ".gitignore": "out/\n"})
	p.run(t)
	p.commit(2)
	if _, agreed := p.run(t); byID(agreed)["gen"].Cache.Verdict != schema.VerdictAgree {
		t.Fatalf("the second run must check gen and agree: %+v", byID(agreed)["gen"].Cache)
	}
	writeFiles(t, p.dir, map[string]string{"use/u.txt": "changed"})
	p.commit(3)
	second, two := p.run(t)
	got := byID(two)
	if second.code != app.ExitOK || got["gen"].Status != schema.StatusPassed || got["gen"].Cache.Decision != schema.CacheProducer || got["use"].Cache.Decision != schema.CacheAbsent {
		t.Fatalf("second: %d gen %+v use %+v\n%s", second.code, got["gen"].Cache, got["use"].Cache, second.stderr)
	}
	p.commit(4)
	third, three := p.runText(t)
	if third.code != app.ExitOK || three.Status != schema.StatusCached || !strings.Contains(third.stdout, "ALL CACHED: no step ran") {
		t.Fatalf("third: %d %s %+v\n%s", third.code, three.Status, three.Cache, third.stdout)
	}
}

func TestATreeThatChangesDuringTheRunStoresNothing(t *testing.T) {
	p := newCacheProject(t, passFail, map[string]string{"src/a.txt": "a"})
	calls := 0
	p.env.Registry.Repo = treeRepo{tree: func() string {
		calls++
		return fmt.Sprintf("tree-%d", calls)
	}}
	_, one := p.run(t)
	if one.Cache.Stored != 0 || !strings.Contains(one.Cache.NotStored, "the tree changed while the run ran") {
		t.Fatalf("%+v", one.Cache)
	}
	if st, _, _, _ := p.status(t, "ok"); st.Entries != 0 {
		t.Fatalf("entries stored: %+v", st)
	}
}

func TestACorruptEntryIsAMissWithAWarning(t *testing.T) {
	p := newCacheProject(t, passFail, map[string]string{"src/a.txt": "a"})
	p.run(t)
	var entries []string
	if err := filepath.WalkDir(p.env.Cache, func(path string, d os.DirEntry, err error) error {
		if err == nil && strings.HasSuffix(path, ".json") && strings.Contains(path, "results") {
			entries = append(entries, path)
		}
		return err
	}); err != nil || len(entries) != 1 {
		t.Fatalf("entries %v %v", entries, err)
	}
	if err := os.WriteFile(entries[0], []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	p.commit(2)
	second, two := p.run(t)
	if !strings.Contains(second.stderr, "the entry cannot be read, so it is a miss") || byID(two)["ok"].Cache.Decision != schema.CacheAbsent || byID(two)["ok"].Status != schema.StatusPassed {
		t.Fatalf("%+v\n%s", byID(two)["ok"].Cache, second.stderr)
	}
}

func TestCacheUsageErrors(t *testing.T) {
	plain := newCacheProject(t, project, nil)
	if err := os.MkdirAll(filepath.Join(plain.dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		env  app.Env
		args []string
		want string
	}{
		{plain.env, []string{"run", "--force-cache"}, "flag provided but not defined: -force-cache"},
		{newCacheProject(t, strings.Replace(passFail, "agreements: 1", "agreements: 0", 1), nil).env, []string{"run"}, "cache agreements 0"},
		{newCacheProject(t, strings.Replace(passFail, "agreements: 1", "agreements: 1, store: s3", 1), nil).env, []string{"run"}, `unknown cache store "s3"`},
		{plain.env, []string{"cache"}, "cache takes status or clear"},
		{plain.env, []string{"cache", "status", "extra"}, "cache status takes no arguments"},
	}
	for _, c := range cases {
		r := cli(t, c.env, c.args...)
		if r.code != app.ExitUsage || !strings.Contains(r.stderr, c.want) {
			t.Errorf("%v: %d\n%s", c.args, r.code, r.stderr)
		}
	}
}

func TestCacheClearDeletesEntriesOfOneStepOrAll(t *testing.T) {
	yml := strings.Replace(passFail, "run: exit 3", "run: echo fine", 1)
	p := newCacheProject(t, yml, map[string]string{"src/a.txt": "a"})
	p.run(t)
	if r := cli(t, p.env, "cache", "clear", "--task", "ok"); !strings.Contains(r.stdout, "deleted 1 entry of task ok") {
		t.Fatalf("%s%s", r.stdout, r.stderr)
	}
	if st, _, _, _ := p.status(t, "bad"); st.Entries != 1 {
		t.Fatalf("%+v", st)
	}
	if r := cli(t, p.env, "cache", "clear"); !strings.Contains(r.stdout, "deleted 1 entry of every task") {
		t.Fatalf("%s%s", r.stdout, r.stderr)
	}
}

const keyed = `version: 1
gates:
  check:
    env: {G: "1"}
    always: ["conf/**"]
    tools: ["cat tool.txt"]
    cache: {agreements: 1}
    steps:
      - id: s
        run: echo s
        env: {X: "1"}
        inputs: ["src/**"]
        outputs: []
      - id: t
        run: echo t
        needs: [s]
        inputs: ["t/**"]
      - id: other
        run: echo other
        inputs: ["o/**"]
      - id: docs
        run: echo docs
      - id: gen
        run: echo gen
        inputs: ["g/**"]
      - id: genuse
        run: echo genuse
        needs: [gen]
        inputs: ["g/**"]
      - id: outside
        run: echo outside
        inputs: ["../elsewhere/**"]
`

func planKeys(t *testing.T, env app.Env) map[string]schema.CacheStep {
	t.Helper()
	r := cli(t, env, "plan", "--json")
	var out struct {
		Cache schema.CachePlan `json:"cache"`
	}
	if err := json.Unmarshal([]byte(r.stdout), &out); err != nil {
		t.Fatalf("plan: %v\n%s%s", err, r.stdout, r.stderr)
	}
	m := map[string]schema.CacheStep{}
	for _, s := range out.Cache.Steps {
		m[s.ID] = s
	}
	return m
}

func TestPlanSaysWhyAStepIsNeverCached(t *testing.T) {
	p := newCacheProject(t, keyed, map[string]string{"src/a": "a", "tool.txt": "v1"})
	got := planKeys(t, p.env)
	for id, want := range map[string]string{
		"docs":    "no inputs and no gotest select or split",
		"gen":     "its outputs are unknown and genuse needs it",
		"genuse":  "it needs gen, which has no key",
		"outside": "reaches outside the project",
	} {
		if got[id].Decision != schema.CacheUncacheable || !strings.Contains(got[id].Reason, want) {
			t.Errorf("%s: %+v", id, got[id])
		}
	}
	if got["s"].Decision != schema.CacheAbsent || len(got["s"].Key) != 64 {
		t.Fatalf("s: %+v", got["s"])
	}
	text := cli(t, p.env, "plan")
	if !strings.Contains(text.stdout, "cache: read-write") || !strings.Contains(text.stdout, "uncacheable  docs") {
		t.Fatalf("plan text:\n%s", text.stdout)
	}
}

func TestEachIngredientChangesTheKeyAndUnrelatedFilesDoNot(t *testing.T) {
	files := map[string]string{"src/a": "a", "t/b": "b", "o/c": "c", "conf/x": "x", "tool.txt": "v1", "mise.toml": "[tools]\n", "elsewhere.txt": "e"}
	p := newCacheProject(t, keyed, files)
	base := planKeys(t, p.env)
	same := func(name string, ids ...string) {
		t.Helper()
		now := planKeys(t, p.env)
		for _, id := range ids {
			if now[id].Key != base[id].Key {
				t.Errorf("%s changed the key of %s", name, id)
			}
		}
	}
	changed := func(name string, ids ...string) {
		t.Helper()
		now := planKeys(t, p.env)
		for _, id := range ids {
			if now[id].Key == base[id].Key {
				t.Errorf("%s did not change the key of %s", name, id)
			}
		}
	}
	restore := func() {
		for _, extra := range []string{"src/b", "o/new", "README.md"} {
			if err := os.RemoveAll(filepath.Join(p.dir, extra)); err != nil {
				t.Fatal(err)
			}
		}
		writeFiles(t, p.dir, files)
		writeFiles(t, p.dir, map[string]string{"shinsoku.yml": keyed})
	}
	writeFiles(t, p.dir, map[string]string{"elsewhere.txt": "changed", "o/new": "n", "README.md": "r"})
	same("an unrelated file", "s", "t")
	changed("a file of other's inputs", "other")
	restore()
	for _, c := range []struct {
		name  string
		files map[string]string
		ids   []string
	}{
		{"an input", map[string]string{"src/a": "a2"}, []string{"s", "t"}},
		{"a new input", map[string]string{"src/b": "b"}, []string{"s", "t"}},
		{"an always file", map[string]string{"conf/x": "x2"}, []string{"s", "t", "other"}},
		{"mise.toml", map[string]string{"mise.toml": "[tools]\ngo = \"1\"\n"}, []string{"s", "other"}},
		{"a tool's output", map[string]string{"tool.txt": "v2"}, []string{"s", "t", "other"}},
		{"the step's command", map[string]string{"shinsoku.yml": strings.Replace(keyed, "run: echo s", "run: echo s2", 1)}, []string{"s", "t"}},
		{"the step's env", map[string]string{"shinsoku.yml": strings.Replace(keyed, `env: {X: "1"}`, `env: {X: "2"}`, 1)}, []string{"s", "t"}},
		{"the gate's env", map[string]string{"shinsoku.yml": strings.Replace(keyed, `env: {G: "1"}`, `env: {G: "2"}`, 1)}, []string{"s", "t", "other"}},
		{"the step's dir", map[string]string{"shinsoku.yml": strings.Replace(keyed, "run: echo s\n", "run: echo s\n        dir: src\n", 1)}, []string{"s"}},
		{"the step's definition", map[string]string{"shinsoku.yml": strings.Replace(keyed, "run: echo s\n", "run: echo s\n        timeout: 5m\n", 1)}, []string{"s"}},
	} {
		writeFiles(t, p.dir, c.files)
		changed(c.name, c.ids...)
		restore()
	}
	writeFiles(t, p.dir, map[string]string{"shinsoku.yml": strings.Replace(keyed, "run: echo other", "run: echo other2", 1)})
	same("another step's definition", "s", "t")
	restore()
	saved := p.env.Environ
	p.env.Environ = append(slices.Clone(saved), "INJECT_FAIL=1")
	changed("an inherited variable", "s", "other")
	p.env.Environ = append(slices.Clone(saved), "TERM=dumb-"+t.Name(), "SHLVL=9")
	same("a volatile variable", "s", "other")
	p.env.Environ = saved
}

type closureRunner struct{ root string }

func (c closureRunner) Run(_ context.Context, _, name string, args ...string) ([]byte, error) {
	if name == "sh" {
		return []byte("go version go1.27 test\n"), nil
	}
	if name != "go" || !slices.Equal(args, []string{"list", "-deps", "-test", "-json", "./..."}) {
		return nil, fmt.Errorf("unexpected %s %v", name, args)
	}
	var b strings.Builder
	for _, p := range []string{"a", "b", "c", "d", "e"} {
		fmt.Fprintf(&b, `{"ImportPath":"m/%s","Name":"%s","Dir":%q,"Module":{"Path":"m","Main":true,"GoMod":%q},"GoFiles":["%s.go"]}`+"\n", p, p, filepath.Join(c.root, p), filepath.Join(c.root, "go.mod"), p)
	}
	return []byte(b.String()), nil
}

const shardCache = `version: 1
gates:
  check:
    cache: {agreements: 1}
    steps:
      - id: test
        run: go test -count=1 ./...
        split: {by: gotest, target: 2m, flags: "-count=1"}
`

func shardOf(t *testing.T, r runJSON, pkg string) string {
	t.Helper()
	for _, s := range r.Steps {
		if s.SplitOf == "test" && slices.Contains(strings.Fields(s.Run[0]), pkg) {
			return s.ID
		}
	}
	t.Fatalf("no shard runs %s: %+v", pkg, r.Steps)
	return ""
}

func TestShardsAreCachedOneByOneAndTheirRestoredResultsStillProveTheRun(t *testing.T) {
	files := map[string]string{"go.mod": "module m\n"}
	for _, p := range []string{"a", "b", "c", "d", "e"} {
		files[p+"/"+p+".go"] = "package " + p + "\n"
	}
	p := newCacheProject(t, shardCache, files)
	p.env.Registry.Commands = closureRunner{root: p.dir}
	p.env.Registry.Splitters[gotestsplit.Name] = gotestsplit.Splitter{Runner: anyListRunner{}}
	ex := &scriptExecutor{failures: map[string]int{}, failPkgs: map[string]int{}}
	p.env.Registry.Executors["script"] = ex
	p.run(t, "--executor", "script", "--force")
	_, two := p.run(t, "--executor", "script", "--force")
	if two.Cache.Stored < 3 {
		t.Fatalf("second run stored %+v", two.Cache)
	}
	p.commit(2)
	r, checked := p.run(t, "--executor", "script")
	if r.code != app.ExitOK || checked.Status != schema.StatusPassed {
		t.Fatalf("checking run: %d %s\n%s", r.code, checked.Status, r.stderr)
	}
	ex.ran = nil
	third, three := p.run(t, "--executor", "script")
	rest := three.Steps[len(three.Steps)-1].ID
	if third.code != app.ExitOK || three.Status != schema.StatusPassed || !slices.Equal(ex.ran, []string{rest}) {
		t.Fatalf("third: %d %s ran %v\n%s", third.code, three.Status, ex.ran, third.stderr)
	}
	for _, s := range three.Steps {
		if s.ID == "test#check" || (s.ID != rest && s.Status != schema.StatusCached) {
			t.Fatalf("%s %s %+v", s.ID, s.Status, s.Cache)
		}
		if s.ID != rest && s.Results == "" {
			t.Fatalf("%s restored no results", s.ID)
		}
	}
	cmp := cli(t, p.env, "compare", checked.Name, three.Name)
	if cmp.code != app.ExitOK || !strings.Contains(cmp.stdout, "served") || !strings.Contains(cmp.stdout, "compared as the passed results they restore") {
		t.Fatalf("compare: %d\n%s%s", cmp.code, cmp.stdout, cmp.stderr)
	}
	writeFiles(t, p.dir, map[string]string{"c/c.go": "package c\n\nconst changed = 1\n"})
	ex.ran = nil
	fourth, four := p.run(t, "--executor", "script")
	want := []string{shardOf(t, four, "m/c"), rest}
	slices.Sort(want)
	slices.Sort(ex.ran)
	if fourth.code != app.ExitOK || !slices.Equal(ex.ran, want) {
		t.Fatalf("fourth ran %v, want %v\n%s", ex.ran, want, fourth.stderr)
	}
}

const isolatedCache = `version: 1
gates:
  check:
    cache: {agreements: 1}
    steps:
      - id: iso
        run: test -f src/a.txt
        isolate: worktree
        inputs: ["src/**"]
`

func TestAnIsolatedStepKeysOnHeadAndIsNotCachedOnADirtyTree(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"shinsoku.yml": isolatedCache, "src/a.txt": "a", ".gitignore": ".shinsoku/\nsrc/ignored.txt\n"})
	git(t, dir, "init", "-q")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "init")
	env := newEnv(t, dir)
	clean := planKeys(t, env)["iso"]
	if clean.Decision != schema.CacheAbsent {
		t.Fatalf("clean: %+v", clean)
	}
	writeFiles(t, dir, map[string]string{"src/ignored.txt": "not in HEAD"})
	if got := planKeys(t, env)["iso"]; got.Key != clean.Key {
		t.Fatalf("an ignored file the worktree never has changed the key: %+v", got)
	}
	writeFiles(t, dir, map[string]string{"src/a.txt": "edited"})
	if got := planKeys(t, env)["iso"]; got.Decision != schema.CacheUncacheable || !strings.Contains(got.Reason, "uncommitted changes") {
		t.Fatalf("dirty: %+v", got)
	}
	r := cli(t, env, "run", "--allow-dirty", "--json")
	if rep := runReport(t, r); r.code != app.ExitOK || rep.Cache.Stored != 0 || byID(rep)["iso"].Cache.Decision != schema.CacheUncacheable {
		t.Fatalf("dirty run: %d %+v\n%s", r.code, rep.Cache, r.stderr)
	}
}

const needWrites = `version: 1
gates:
  check:
    cache: {agreements: 1}
    steps:
      - id: gen
        run: date +%s%N > use/gen.txt
        inputs: ["g/**"]
        outputs: ["use/gen.txt"]
      - id: use
        run: cat use/gen.txt
        needs: [gen]
        inputs: ["use/**"]
`

func TestAStepWhoseInputsANeedRewroteIsNeitherServedNorStored(t *testing.T) {
	p := newCacheProject(t, needWrites, map[string]string{"g/a": "a", "use/u.txt": "u", ".gitignore": "use/gen.txt\n"})
	for n := 1; n <= 3; n++ {
		p.commit(n)
		r, rep := p.run(t)
		use := byID(rep)["use"]
		if r.code != app.ExitOK || use.Status != schema.StatusPassed || use.Cache.Decision == schema.CacheServed || use.Cache.Stored {
			t.Fatalf("run %d: %d %s %+v\n%s", n, r.code, use.Status, use.Cache, r.stderr)
		}
	}
	if _, n, _, _ := p.status(t, "use"); n != 0 {
		t.Fatalf("use has %d entries", n)
	}
}
