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

// Standings reads the checks of gate in ledger order. An agreement extends the streak once per step definition and tree, only on
// a tree other than the entry's and never with an unverified remote entry; a miss resets it; a new definition starts it over.
func Standings(checks []schema.CacheCheck, gate string) []Standing {
	f := NewFold()
	for _, c := range checks {
		f.Add(c)
	}
	return f.Standings(gate)
}

// Fold is the standings of every gate folded from a prefix of the ledger, so a later read adds only the lines after it.
type Fold struct {
	Gates map[string]*GateFold `json:"gates"`
}

// GateFold is the fold of one gate: its steps in order of first check, their standings, and the agreements already counted.
type GateFold struct {
	Order   []string             `json:"order"`
	By      map[string]*Standing `json:"by"`
	Counted map[string]bool      `json:"counted"`
}

// NewFold returns the fold of an empty ledger.
func NewFold() *Fold {
	return &Fold{Gates: map[string]*GateFold{}}
}

// Add folds the next check of the ledger in.
func (f *Fold) Add(c schema.CacheCheck) {
	g := f.Gates[c.Gate]
	if g == nil {
		g = &GateFold{By: map[string]*Standing{}, Counted: map[string]bool{}}
		f.Gates[c.Gate] = g
	}
	st := g.By[c.Step]
	if st == nil {
		st = &Standing{ID: c.Step}
		g.By[c.Step] = st
		g.Order = append(g.Order, c.Step)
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
		if c.Unverified || c.Tree == "" || c.Tree == c.OriginTree || g.Counted[key] {
			return
		}
		g.Counted[key] = true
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

// Standings returns the standing of every step of gate, in order of first check.
func (f *Fold) Standings(gate string) []Standing {
	g := f.Gates[gate]
	if g == nil {
		return []Standing{}
	}
	out := make([]Standing, 0, len(g.Order))
	for _, id := range g.Order {
		out = append(out, *g.By[id])
	}
	return out
}

// Streaks returns the streak of every step of gate whose definition in defs is the one its streak was earned with.
func (f *Fold) Streaks(gate string, defs map[string]string) map[string]int {
	out := map[string]int{}
	for _, s := range f.Standings(gate) {
		if defs[s.ID] == s.Def {
			out[s.ID] = s.Streak
		}
	}
	return out
}

// Streaks returns the streak of every step of gate whose definition in defs is the one its streak was earned with.
func Streaks(checks []schema.CacheCheck, gate string, defs map[string]string) map[string]int {
	f := NewFold()
	for _, c := range checks {
		f.Add(c)
	}
	return f.Streaks(gate, defs)
}
