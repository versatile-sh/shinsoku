package cache_test

import (
	"encoding/json"
	"math/rand/v2"
	"reflect"
	"testing"

	"github.com/versatile-sh/shinsoku/core/cache"
	"github.com/versatile-sh/shinsoku/schema"
)

func randomChecks(r *rand.Rand, n int) []schema.CacheCheck {
	verdicts := []string{schema.CacheServed, schema.CacheAbsent, schema.VerdictAgree, schema.VerdictAgree, schema.VerdictMiss, schema.VerdictFlaky, schema.VerdictUnproven}
	pick := func(s ...string) string { return s[r.IntN(len(s))] }
	out := make([]schema.CacheCheck, n)
	for i := range out {
		out[i] = schema.CacheCheck{
			Gate: pick("check", "ci"), Step: pick("build", "test", "lint"), Def: pick("d1", "d2"),
			Tree: pick("", "t1", "t2", "t3"), OriginTree: pick("", "t1"), Verdict: verdicts[r.IntN(len(verdicts))],
			Commit: pick("c1", "c2"), Reason: pick("", "r"),
		}
	}
	return out
}

func TestAFoldResumedFromItsSavedFormEqualsOneFoldOfTheWholeLedger(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 500 {
		checks := randomChecks(r, r.IntN(60))
		cut := 0
		if len(checks) > 0 {
			cut = r.IntN(len(checks) + 1)
		}
		first := cache.NewFold()
		for _, c := range checks[:cut] {
			first.Add(c)
		}
		data, err := json.Marshal(first)
		if err != nil {
			t.Fatal(err)
		}
		resumed := &cache.Fold{}
		if err := json.Unmarshal(data, resumed); err != nil {
			t.Fatal(err)
		}
		for _, c := range checks[cut:] {
			resumed.Add(c)
		}
		for _, gate := range []string{"check", "ci", "none"} {
			want := cache.Standings(checks, gate)
			if got := resumed.Standings(gate); !reflect.DeepEqual(got, want) {
				t.Fatalf("gate %s, cut %d of %d:\ngot  %+v\nwant %+v", gate, cut, len(checks), got, want)
			}
			defs := map[string]string{"build": "d1", "test": "d2", "lint": "d1"}
			if got, want := resumed.Streaks(gate, defs), cache.Streaks(checks, gate, defs); !reflect.DeepEqual(got, want) {
				t.Fatalf("streaks of gate %s: got %v, want %v", gate, got, want)
			}
		}
	}
}

func TestAnAgreementWithAnUnverifiedRemoteEntryNeverExtendsTheStreak(t *testing.T) {
	agree := func(tree string, unverified bool) schema.CacheCheck {
		return schema.CacheCheck{Gate: "g", Step: "build", Def: "d", Tree: tree, Verdict: schema.VerdictAgree, Unverified: unverified}
	}
	got := cache.Standings([]schema.CacheCheck{agree("t1", true), agree("t2", true), agree("t3", false)}, "g")
	if len(got) != 1 || got[0].Streak != 1 || got[0].Agreements != 3 {
		t.Fatalf("%+v", got)
	}
}
