package cache_test

import (
	"strings"
	"testing"

	"github.com/versatile-sh/shinsoku/core/cache"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

var entry = port.CacheEntry{
	Status:   schema.StatusPassed,
	Tests:    []port.TestResult{{Name: "m/a.TestA", Result: "pass", Package: "m/a"}, {Name: "m/a.TestB", Result: "skip", Package: "m/a"}},
	Packages: []port.TestResult{{Name: "m/a", Result: "pass"}},
}

func TestCheckAgreesOnlyOnTheSamePassAndTheSameResults(t *testing.T) {
	same := cache.Real{Status: schema.StatusPassed, Tests: entry.Tests, Packages: entry.Packages}
	if v, _, _ := cache.Check(entry, same); v != schema.VerdictAgree {
		t.Fatalf("same: %s", v)
	}
	for name, c := range map[string]struct {
		real cache.Real
		want string
	}{
		"failed":       {cache.Real{Status: schema.StatusFailed, ExitCode: 1, Tests: []port.TestResult{{Name: "m/a.TestA", Result: "fail"}}}, schema.VerdictMiss},
		"exit":         {cache.Real{Status: schema.StatusPassed, ExitCode: 3}, schema.VerdictMiss},
		"test differs": {cache.Real{Status: schema.StatusPassed, Tests: []port.TestResult{{Name: "m/a.TestA", Result: "pass"}, {Name: "m/a.TestB", Result: "pass"}}, Packages: entry.Packages}, schema.VerdictMiss},
		"new test":     {cache.Real{Status: schema.StatusPassed, Tests: append([]port.TestResult{{Name: "m/a.TestC", Result: "pass"}}, entry.Tests...), Packages: entry.Packages}, schema.VerdictMiss},
		"timed out":    {cache.Real{Status: schema.StatusTimedOut}, schema.VerdictUnproven},
		"cancelled":    {cache.Real{Status: schema.StatusCancelled}, schema.VerdictUnproven},
	} {
		v, reason, _ := cache.Check(entry, c.real)
		if v != c.want || reason == "" {
			t.Errorf("%s: %s %q, want %s", name, v, reason, c.want)
		}
	}
	_, _, differ := cache.Check(entry, cache.Real{Status: schema.StatusPassed, Tests: []port.TestResult{{Name: "m/a.TestA", Result: "fail"}}, Packages: entry.Packages})
	if !strings.Contains(strings.Join(differ, ";"), "m/a.TestA pass in the entry, fail in the real run") {
		t.Fatalf("differ %v", differ)
	}
}

func TestConfirmTurnsAMissThatDoesNotComeBackIntoAFlake(t *testing.T) {
	for _, c := range []struct{ again, want string }{
		{schema.VerdictAgree, schema.VerdictFlaky},
		{schema.VerdictMiss, schema.VerdictMiss},
		{schema.VerdictUnproven, schema.VerdictUnproven},
	} {
		if got, why := cache.Confirm(schema.VerdictMiss, "failed", c.again); got != c.want || !strings.HasPrefix(why, "failed; ") {
			t.Errorf("again %s: %s %q", c.again, got, why)
		}
	}
	if got, _ := cache.Confirm(schema.VerdictAgree, "", schema.VerdictMiss); got != schema.VerdictAgree {
		t.Fatalf("an agreement is not confirmed: %s", got)
	}
}

func check(step, def, tree, origin, verdict string) schema.CacheCheck {
	return schema.CacheCheck{Gate: "check", Step: step, Def: def, Tree: tree, OriginTree: origin, Verdict: verdict, Commit: "c"}
}

func TestStandingsCountAnAgreementOncePerTreeAndNeverOnTheEntrysOwnTree(t *testing.T) {
	checks := []schema.CacheCheck{
		check("t", "d1", "t1", "t0", schema.VerdictAgree),
		check("t", "d1", "t1", "t0", schema.VerdictAgree),
		check("t", "d1", "t2", "t2", schema.VerdictAgree),
		check("t", "d1", "t3", "t1", schema.VerdictAgree),
		check("t", "d1", "t3", "t1", schema.CacheServed),
		check("t", "d1", "t4", "t1", schema.VerdictFlaky),
		check("t", "d1", "t4", "t1", schema.VerdictUnproven),
		check("t", "d1", "t4", "", schema.CacheAbsent),
		{Gate: "other", Step: "t", Def: "d1", Tree: "t9", OriginTree: "t0", Verdict: schema.VerdictAgree},
	}
	s := cache.Standings(checks, "check")
	if len(s) != 1 || s[0].Streak != 2 || s[0].Agreements != 4 || s[0].Served != 1 || s[0].Flaky != 1 || s[0].Unproven != 1 || s[0].Absent != 1 {
		t.Fatalf("%+v", s)
	}
	if got := cache.Streaks(checks, "check", map[string]string{"t": "d1"}); got["t"] != 2 {
		t.Fatalf("streaks %v", got)
	}
	if got := cache.Streaks(checks, "check", map[string]string{"t": "d2"}); got["t"] != 0 {
		t.Fatalf("a new definition kept the streak: %v", got)
	}
}

func TestAMissResetsTheStreakAndANewDefinitionStartsOver(t *testing.T) {
	checks := []schema.CacheCheck{
		check("t", "d1", "t1", "t0", schema.VerdictAgree),
		check("t", "d1", "t2", "t0", schema.VerdictAgree),
		check("t", "d1", "t3", "t0", schema.VerdictMiss),
		check("t", "d1", "t4", "t0", schema.VerdictAgree),
		check("t", "d2", "t5", "t0", schema.VerdictAgree),
	}
	s := cache.Standings(checks[:4], "check")[0]
	if s.Streak != 1 || s.Misses != 1 || !strings.HasPrefix(s.LastMiss, "c: ") {
		t.Fatalf("%+v", s)
	}
	if s := cache.Standings(checks, "check")[0]; s.Streak != 1 || s.Def != "d2" {
		t.Fatalf("after a new definition %+v", s)
	}
}
