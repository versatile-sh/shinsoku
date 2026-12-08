package cache

import (
	"fmt"

	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

// Real is how a real run of a step ended: its status and exit code.
type Real struct {
	Status   schema.Status
	ExitCode int
}

// Check is the verdict of a real run against the stored entry of the same key: agree when status and exit match,
// miss when the run failed or the exit differs, or unproven when it timed out, was cancelled or did not run.
func Check(e port.CacheEntry, r Real) (verdict, reason string, differ []string) {
	switch r.Status {
	case schema.StatusPassed:
	case schema.StatusFailed:
		return schema.VerdictMiss, fmt.Sprintf("the entry says %s, the real run failed with exit %d", e.Status, r.ExitCode), nil
	default:
		return schema.VerdictUnproven, fmt.Sprintf("the real run ended %s, which proves nothing", r.Status), nil
	}
	if r.ExitCode != e.ExitCode {
		return schema.VerdictMiss, fmt.Sprintf("exit %d in the entry, %d in the real run", e.ExitCode, r.ExitCode), nil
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
