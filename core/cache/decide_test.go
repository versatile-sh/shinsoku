package cache_test

import (
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/core/cache"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

func TestUncacheableIsTheConservativeDefault(t *testing.T) {
	g := port.Gate{Steps: []port.Step{
		{ID: "gen", Inputs: []string{"x"}},
		{ID: "lint", Inputs: []string{"x"}, Needs: []string{"gen"}},
		{ID: "build", Inputs: []string{"x"}, Outputs: []string{"bin/**"}, OutputsSet: true},
		{ID: "test", Inputs: []string{"x"}, Needs: []string{"build"}},
		{ID: "pure", Inputs: []string{"x"}, OutputsSet: true},
		{ID: "after", Inputs: []string{"x"}, Needs: []string{"pure"}},
		{ID: "off", Inputs: []string{"x"}, NoCache: true},
		{ID: "report", Inputs: []string{"x"}, Needs: []string{"off"}},
	}}
	keyed := map[string]cache.Keyed{"build": {Key: "kb"}, "pure": {Key: "kp"}}
	for _, c := range []struct {
		id, want string
		sourced  bool
	}{
		{"lint", "no inputs and no go task", false},
		{"gen", "its outputs are unknown and lint needs it", true},
		{"build", "", true},
		{"test", "", true},
		{"pure", "", true},
		{"after", "", true},
		{"off", "cache: false", true},
		{"lint", "it needs gen, which has no key", true},
	} {
		var step port.Step
		for _, s := range g.Steps {
			if s.ID == c.id {
				step = s
			}
		}
		got := cache.Uncacheable(g, step, c.sourced, keyed)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s sourced=%v: %q, want %q", c.id, c.sourced, got, c.want)
		}
	}
}

func TestUseServesOnlyAtTheThreshold(t *testing.T) {
	m := cache.Mode{Read: true, Agreements: 3}
	for _, c := range []struct {
		hit    bool
		streak int
		mode   cache.Mode
		want   string
	}{
		{false, 9, m, schema.CacheAbsent},
		{true, 2, m, schema.CacheShadow},
		{true, 3, m, schema.CacheServed},
		{true, 9, cache.Mode{Agreements: 3}, schema.CacheWriteOnly},
	} {
		if got, _ := cache.Use(cache.Keyed{Hit: c.hit, Streak: c.streak}, c.mode); got != c.want {
			t.Errorf("hit %v streak %d %+v: %s, want %s", c.hit, c.streak, c.mode, got, c.want)
		}
	}
}

func TestATrustedHitOfAStepWithoutInputsIsServedOnlyOnTheTreeOfItsEntry(t *testing.T) {
	m := cache.Mode{Read: true, Agreements: 1, Tree: "t2"}
	for _, c := range []struct {
		name string
		k    cache.Keyed
		mode cache.Mode
		want string
	}{
		{"same tree", cache.Keyed{Hit: true, Streak: 1, Undeclared: true, EntryTree: "t2"}, m, schema.CacheServed},
		{"other tree", cache.Keyed{Hit: true, Streak: 1, Undeclared: true, EntryTree: "t1"}, m, schema.CacheShadow},
		{"entry without a tree", cache.Keyed{Hit: true, Streak: 1, Undeclared: true}, m, schema.CacheShadow},
		{"run without a tree", cache.Keyed{Hit: true, Streak: 1, Undeclared: true}, cache.Mode{Read: true, Agreements: 1}, schema.CacheShadow},
		{"declared inputs, other tree", cache.Keyed{Hit: true, Streak: 1, EntryTree: "t1"}, m, schema.CacheServed},
		{"untrusted, same tree", cache.Keyed{Hit: true, Undeclared: true, EntryTree: "t2"}, m, schema.CacheShadow},
	} {
		got, why := cache.Use(c.k, c.mode)
		if got != c.want {
			t.Errorf("%s: %s (%s), want %s", c.name, got, why, c.want)
		}
		if c.k.Undeclared && c.k.Streak >= c.mode.Agreements && got == schema.CacheShadow && why != cache.UndeclaredTree {
			t.Errorf("%s: reason %q", c.name, why)
		}
	}
	d := cache.Decide(port.Gate{Steps: []port.Step{{ID: "test"}}}, map[string]cache.Keyed{"test": {Key: "k", Hit: true, Streak: 1, Undeclared: true, EntryTree: "t1"}}, m)
	if d[0].Decision != schema.CacheShadow || d[0].Reason != cache.UndeclaredTree {
		t.Fatalf("decide: %+v", d[0])
	}
}

func TestATrustedProducerRunsWhenADependentRuns(t *testing.T) {
	run := port.Gate{Steps: []port.Step{
		{ID: "gen", Outputs: []string{"gen/**"}, OutputsSet: true},
		{ID: "build", Outputs: []string{"bin/**"}, OutputsSet: true, Needs: []string{"gen"}},
		{ID: "test", Needs: []string{"build"}},
		{ID: "pure", OutputsSet: true},
		{ID: "check", Needs: []string{"pure"}},
		{ID: "docs", Outputs: []string{"site/**"}, OutputsSet: true},
		{ID: "publish", Needs: []string{"docs"}},
	}}
	keyed := map[string]cache.Keyed{
		"gen": {Key: "1", Hit: true, Streak: 5}, "build": {Key: "2", Hit: true, Streak: 5}, "test": {Key: "3"},
		"pure": {Key: "4", Hit: true, Streak: 5}, "check": {Key: "5"},
		"docs": {Key: "6", Hit: true, Streak: 5}, "publish": {Key: "7", Hit: true, Streak: 5},
	}
	got := map[string]string{}
	for _, d := range cache.Decide(run, keyed, cache.Mode{Read: true, Agreements: 2}) {
		got[d.ID] = d.Decision
	}
	want := map[string]string{
		"gen": schema.CacheProducer, "build": schema.CacheProducer, "test": schema.CacheAbsent,
		"pure": schema.CacheServed, "check": schema.CacheAbsent, "docs": schema.CacheServed, "publish": schema.CacheServed,
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s: %s, want %s", id, got[id], w)
		}
	}
}

func TestDecideKeepsTheReasonOfUncacheableOnes(t *testing.T) {
	run := port.Gate{Steps: []port.Step{{ID: "docs"}}}
	keyed := map[string]cache.Keyed{"docs": {Reason: "no inputs"}}
	d := cache.Decide(run, keyed, cache.Mode{Read: true, Agreements: 1})
	if d[0].Decision != schema.CacheUncacheable || d[0].Reason != "no inputs" || d[0].Key != "" {
		t.Fatalf("%+v", d)
	}
}

func TestAHitOfAStepWithOutputFilesIsServedOnlyWhenItsEntryRestoresThem(t *testing.T) {
	m := cache.Mode{Read: true, Agreements: 1}
	for name, c := range map[string]struct {
		k    cache.Keyed
		want string
	}{
		"restorable":   {cache.Keyed{Hit: true, Streak: 1, NeedsFiles: true, Restorable: true}, schema.CacheServed},
		"no files":     {cache.Keyed{Hit: true, Streak: 1, NeedsFiles: true}, schema.CacheShadow},
		"no outputs":   {cache.Keyed{Hit: true, Streak: 1}, schema.CacheServed},
		"absent entry": {cache.Keyed{NeedsFiles: true}, schema.CacheAbsent},
	} {
		got, why := cache.Use(c.k, m)
		if got != c.want || (name == "no files" && why != cache.NoFiles) {
			t.Errorf("%s: %s (%s), want %s", name, got, why, c.want)
		}
	}
}

func TestARestorableProducerStaysServedWhenADependentRuns(t *testing.T) {
	run := port.Gate{Steps: []port.Step{
		{ID: "gen", Outputs: []string{"gen/**"}, OutputsSet: true},
		{ID: "use", Needs: []string{"gen"}},
	}}
	m := cache.Mode{Read: true, Agreements: 1}
	keyed := map[string]cache.Keyed{
		"gen": {Key: "g", Hit: true, Streak: 1, NeedsFiles: true, Restorable: true},
		"use": {Key: "u"},
	}
	if d := cache.Decide(run, keyed, m); d[0].Decision != schema.CacheServed {
		t.Fatalf("gen: %+v", d[0])
	}
	keyed["gen"] = cache.Keyed{Key: "g", Hit: true, Streak: 1, NeedsFiles: true}
	if d := cache.Decide(run, keyed, m); d[0].Decision != schema.CacheShadow {
		t.Fatalf("gen without files: %+v", d[0])
	}
}

func TestAnIsolatedStepWithOutputsHasNoKey(t *testing.T) {
	step := port.Step{ID: "s", Isolate: port.IsolateWorktree, Outputs: []string{"out/**"}, OutputsSet: true}
	if why := cache.Uncacheable(port.Gate{Steps: []port.Step{step}}, step, true, nil); !strings.Contains(why, "throwaway checkout") {
		t.Fatalf("reason %q", why)
	}
}

func TestAnUnverifiedRemoteHitIsNeverServedWhateverTheStreak(t *testing.T) {
	m := cache.Mode{Read: true, Agreements: 1, Tree: "t1"}
	k := cache.Keyed{Key: "k", Hit: true, Streak: 9, EntryTree: "t1", Unverified: true, Restorable: true, NeedsFiles: true}
	if got, why := cache.Use(k, m); got != schema.CacheShadow || why != cache.Unverified {
		t.Fatalf("use: %s %q", got, why)
	}
	d := cache.Decide(port.Gate{Steps: []port.Step{{ID: "build"}}}, map[string]cache.Keyed{"build": k}, m)
	if d[0].Decision != schema.CacheShadow || d[0].Trusted {
		t.Fatalf("decide: %+v", d[0])
	}
	k.Unverified = false
	if got, _ := cache.Use(k, m); got != schema.CacheServed {
		t.Fatalf("a verified hit at the threshold: %s", got)
	}
}
