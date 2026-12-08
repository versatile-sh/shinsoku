package cache

import (
	"fmt"
	"slices"
	"strings"

	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

// Mode is how a run uses the cache: Read uses and checks entries, Agreements is the streak a hit needs before it is used,
// and Tree is the content hash of the tree the run starts on ("" when it has none).
type Mode struct {
	Read       bool
	Agreements int
	Tree       string
}

// Keyed is one step before the run: its key or why it has none, its entry (Hit, from EntryTree), its streak, and whether
// it declares no inputs (Undeclared); Deferred marks a split step whose shards are keyed when the run plans them.
type Keyed struct {
	Key        string
	Reason     string
	Hit        bool
	EntryTree  string
	Streak     int
	Undeclared bool
	Deferred   bool
}

// Uncacheable returns why step can have no key in g, empty when it can: nothing sourced says what its result depends on,
// outputs that dependents may read but nothing restores, or a need that has no key itself.
func Uncacheable(g port.Gate, step port.Step, sourced bool, keyed map[string]Keyed) string {
	if step.NoCache {
		return "cache: false in the configuration"
	}
	if !sourced {
		return "no inputs and no gotest select or split, so nothing says what its result depends on (fix: add inputs:)"
	}
	var dependents []string
	for _, s := range g.Steps {
		if slices.Contains(s.Needs, step.ID) {
			dependents = append(dependents, s.ID)
		}
	}
	switch {
	case len(dependents) == 0:
	case !step.OutputsSet:
		return fmt.Sprintf("its outputs are unknown and %s needs it (fix: declare outputs: [] when it makes no file others read, or list their globs)", strings.Join(dependents, ", "))
	case step.Split != nil && len(step.Outputs) > 0:
		return fmt.Sprintf("a split step's outputs cannot be planned before it runs, and %s needs it", strings.Join(dependents, ", "))
	}
	for _, n := range step.Needs {
		if k, ok := keyed[n]; !ok || k.Key == "" {
			return fmt.Sprintf("it needs %s, which has no key", n)
		}
	}
	return ""
}

// Use is the decision for one keyed step or shard and why. A trusted hit of a step that declares no inputs is used only on
// the tree its entry was stored from, since the step may read any file of it; on any other tree it runs and is checked.
func Use(k Keyed, m Mode) (decision, why string) {
	switch {
	case !m.Read:
		decision = schema.CacheWriteOnly
	case !k.Hit:
		decision = schema.CacheAbsent
	case k.Streak < m.Agreements:
		decision = schema.CacheShadow
	case k.Undeclared && (m.Tree == "" || k.EntryTree != m.Tree):
		return schema.CacheShadow, UndeclaredTree
	default:
		decision = schema.CacheServed
	}
	return decision, reason(decision, k.Streak, m)
}

// UndeclaredTree is why a trusted hit of a step that declares no inputs runs: the tree differs from its entry's.
const UndeclaredTree = "trusted hit, but the step declares no inputs and the tree differs from its entry's, so it runs and is checked (fix: declare inputs:)"

// Decide gives the decision of every step of run, the steps that will run: a step served from the cache whose listed outputs
// a running step needs runs too (producer), and so, in turn, do the producers it needs.
func Decide(run port.Gate, keyed map[string]Keyed, m Mode) []schema.CacheStep {
	out := make([]schema.CacheStep, 0, len(run.Steps))
	index := map[string]int{}
	for _, s := range run.Steps {
		k := keyed[s.ID]
		d := schema.CacheStep{ID: s.ID, StepCache: schema.StepCache{Key: k.Key, Streak: k.Streak}}
		d.Trusted = m.Read && k.Streak >= m.Agreements
		switch {
		case k.Key == "":
			d.Decision, d.Reason, d.Key = schema.CacheUncacheable, k.Reason, ""
		case k.Deferred:
			d.Decision, d.Reason = schema.CacheShards, "each shard is keyed and decided when the run plans it"
		default:
			d.Decision, d.Reason = Use(k, m)
		}
		index[s.ID] = len(out)
		out = append(out, d)
	}
	for changed := true; changed; {
		changed = false
		for _, s := range run.Steps {
			if out[index[s.ID]].Decision == schema.CacheServed {
				continue
			}
			for _, n := range s.Needs {
				i, ok := index[n]
				if !ok || out[i].Decision != schema.CacheServed {
					continue
				}
				if p := find(run, n); p.OutputsSet && len(p.Outputs) == 0 {
					continue
				}
				out[i].Decision, out[i].Reason, changed = schema.CacheProducer, fmt.Sprintf("trusted hit, but %s needs its outputs and runs, and a hit does not restore outputs", s.ID), true
			}
		}
	}
	return out
}

func find(g port.Gate, id string) port.Step {
	for _, s := range g.Steps {
		if s.ID == id {
			return s
		}
	}
	return port.Step{}
}

func reason(decision string, streak int, m Mode) string {
	switch decision {
	case schema.CacheWriteOnly:
		return "with --force or --serial a run only stores passing results"
	case schema.CacheAbsent:
		return "no entry for this key"
	case schema.CacheShadow:
		return fmt.Sprintf("hit, but not trusted yet (%d agreements in a row, the cache needs %d): it runs and is checked", streak, m.Agreements)
	case schema.CacheServed:
		return fmt.Sprintf("hit trusted (%d agreements in a row)", streak)
	}
	return ""
}
