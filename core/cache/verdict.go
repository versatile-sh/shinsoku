package cache

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/core/compare"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

const listed = 5

// Real is how a real run of a step ended: its status, exit code and, for a step with a splitter, its test results.
type Real struct {
	Status   schema.Status
	ExitCode int
	Tests    []port.TestResult
	Packages []port.TestResult
}

// Check is the verdict of a real run against the stored entry of the same key: agree, miss when the run failed or its
// results differ, or unproven when it timed out, was cancelled or did not run; Differ names what differs.
func Check(e port.CacheEntry, r Real) (verdict, reason string, differ []string) {
	switch r.Status {
	case schema.StatusPassed:
	case schema.StatusFailed:
		return schema.VerdictMiss, fmt.Sprintf("the entry says %s, the real run failed with exit %d", e.Status, r.ExitCode), failed(r.Tests)
	default:
		return schema.VerdictUnproven, fmt.Sprintf("the real run ended %s, which proves nothing", r.Status), nil
	}
	if r.ExitCode != e.ExitCode {
		return schema.VerdictMiss, fmt.Sprintf("exit %d in the entry, %d in the real run", e.ExitCode, r.ExitCode), nil
	}
	differ = diff(e, r)
	if len(differ) > 0 {
		return schema.VerdictMiss, "the test results differ: " + names(differ), differ
	}
	return schema.VerdictAgree, "", nil
}

// Confirm folds the verdict of one rerun into a miss: a miss that does not come back is flaky, one that comes back is
// confirmed, and a rerun that proves nothing leaves it unproven.
func Confirm(first, firstReason, again string) (string, string) {
	if first != schema.VerdictMiss {
		return first, firstReason
	}
	switch again {
	case schema.VerdictAgree:
		return schema.VerdictFlaky, firstReason + "; the rerun agreed with the entry"
	case schema.VerdictMiss:
		return schema.VerdictMiss, firstReason + "; confirmed by a rerun"
	}
	return schema.VerdictUnproven, firstReason + "; the rerun proved nothing"
}

func diff(e port.CacheEntry, r Real) []string {
	var out []string
	pe, pr := compare.Packages(e.Packages), compare.Packages(r.Packages)
	for _, name := range slices.Sorted(maps.Keys(pe)) {
		got, ok := pr[name]
		switch {
		case !ok:
			out = append(out, "package "+name+" only in the entry")
		case got != pe[name]:
			out = append(out, fmt.Sprintf("package %s %s in the entry, %s in the real run", name, pe[name], got))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(pr)) {
		if _, ok := pe[name]; !ok {
			out = append(out, "package "+name+" only in the real run")
		}
	}
	te, tr := results(e.Tests), results(r.Tests)
	for _, name := range slices.Sorted(maps.Keys(te)) {
		got, ok := tr[name]
		switch {
		case !ok:
			out = append(out, name+" only in the entry")
		case !slices.Equal(got, te[name]):
			out = append(out, fmt.Sprintf("%s %s in the entry, %s in the real run", name, strings.Join(te[name], ","), strings.Join(got, ",")))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(tr)) {
		if _, ok := te[name]; !ok {
			out = append(out, name+" only in the real run")
		}
	}
	return out
}

func results(tests []port.TestResult) map[string][]string {
	out := map[string][]string{}
	for _, t := range tests {
		out[t.Name] = append(out[t.Name], t.Result)
	}
	for _, r := range out {
		slices.Sort(r)
	}
	return out
}

func failed(tests []port.TestResult) []string {
	var out []string
	for _, t := range tests {
		if t.Result == "fail" && !slices.Contains(out, t.Name) {
			out = append(out, t.Name)
		}
	}
	slices.Sort(out)
	return out
}

func names(list []string) string {
	if len(list) <= listed {
		return strings.Join(list, ", ")
	}
	return fmt.Sprintf("%s and %d more", strings.Join(list[:listed], ", "), len(list)-listed)
}

// Standing is the record of one step across the cache ledger of a gate: its streak for the current definition, the hits
// served, the keys found absent, the checks that agreed, missed, were flaky or unproven, and the last miss.
type Standing struct {
	ID         string
	Def        string
	Streak     int
	Served     int
	Absent     int
	Agreements int
	Misses     int
	Flaky      int
	Unproven   int
	LastMiss   string
}

// Standings reads the checks of gate in ledger order. An agreement extends the streak once per step definition and tree, and
// only on a tree other than the entry's; a miss resets it; a new definition starts it over; the rest leave it.
func Standings(checks []schema.CacheCheck, gate string) []Standing {
	var order []string
	by := map[string]*Standing{}
	counted := map[string]bool{}
	for _, c := range checks {
		if c.Gate != gate {
			continue
		}
		st := by[c.Step]
		if st == nil {
			st = &Standing{ID: c.Step}
			by[c.Step] = st
			order = append(order, c.Step)
		}
		if st.Def != c.Def {
			st.Def, st.Streak = c.Def, 0
		}
		switch c.Verdict {
		case schema.CacheServed:
			st.Served++
		case schema.CacheAbsent:
			st.Absent++
		case schema.VerdictAgree:
			st.Agreements++
			key := c.Step + "\x00" + c.Def + "\x00" + c.Tree
			if c.Tree == "" || c.Tree == c.OriginTree || counted[key] {
				continue
			}
			counted[key] = true
			st.Streak++
		case schema.VerdictMiss:
			st.Misses++
			st.Streak = 0
			st.LastMiss = c.Commit + ": " + c.Reason
		case schema.VerdictFlaky:
			st.Flaky++
		default:
			st.Unproven++
		}
	}
	out := make([]Standing, 0, len(order))
	for _, id := range order {
		out = append(out, *by[id])
	}
	return out
}

// Streaks returns the streak of every step of gate whose definition in defs is the one its streak was earned with.
func Streaks(checks []schema.CacheCheck, gate string, defs map[string]string) map[string]int {
	out := map[string]int{}
	for _, s := range Standings(checks, gate) {
		if defs[s.ID] == s.Def {
			out[s.ID] = s.Streak
		}
	}
	return out
}
