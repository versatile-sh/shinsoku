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

// Keyed is one step before the run: its key or why it has none, its entry (Hit, from EntryTree, Unverified when it came from a
// remote cache unsigned), its streak, no inputs (Undeclared), output files (NeedsFiles) it can restore, a key made at start (Deferred).
type Keyed struct {
	Key        string
	Reason     string
	Hit        bool
	EntryTree  string
	Unverified bool
	Streak     int
	Undeclared bool
	NeedsFiles bool
	Restorable bool
	Deferred   bool
}

// Uncacheable returns why step can have no key in g, empty when it can: nothing sourced says what its result depends on,
// outputs that dependents may read but nothing restores, or a need that has no key itself.
func Uncacheable(g port.Gate, step port.Step, sourced bool, keyed map[string]Keyed) string {
	if step.NoCache {
		return "cache: false in the configuration"
	}
	if step.Persistent {
		return "a persistent task never ends, so it has no result to cache"
	}
	if !sourced {
		return "no inputs and no go task, so nothing says what its result depends on (fix: add inputs: or go:)"
	}
	if step.Isolate == port.IsolateWorktree && len(step.Outputs) > 0 {
		return "outputs are written in a throwaway checkout of an isolated step, so nothing could store them (fix: drop isolate or outputs)"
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
	}
	for _, n := range step.Needs {
		if k, ok := keyed[n]; !ok || (k.Key == "" && !k.Deferred) {
			return fmt.Sprintf("it needs %s, which has no key", n)
		}
	}
	return ""
}

// Use is the decision for one keyed step and why. A trusted hit of a step that declares no inputs is used only on
// the tree its entry was stored from, since the step may read any file of it; on any other tree it runs and is checked.
func Use(k Keyed, m Mode) (decision, why string) {
	switch {
	case !m.Read:
		decision = schema.CacheWriteOnly
	case !k.Hit:
		decision = schema.CacheAbsent
	case k.Unverified:
		return schema.CacheShadow, Unverified
	case k.NeedsFiles && !k.Restorable:
		return schema.CacheShadow, NoFiles
	case k.Streak < m.Agreements:
		decision = schema.CacheShadow
	case k.Undeclared && (m.Tree == "" || k.EntryTree != m.Tree):
		return schema.CacheShadow, UndeclaredTree
	default:
		decision = schema.CacheServed
	}
	return decision, reason(decision, k.Streak, m)
}

// NoFiles is why a hit of a step that declares output files runs: its entry holds none to restore.
const NoFiles = "hit, but its entry holds no output files to restore, so it runs and stores them"

// Unverified is why a hit from a remote cache without a verified signature runs: only a signed remote hit is ever used.
const Unverified = "hit from the remote cache without a verified signature, so it runs and is checked (fix: --signature with a shared key)"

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
		d.Trusted = m.Read && k.Streak >= m.Agreements && !k.Unverified
		switch {
		case k.Deferred:
			d.Decision, d.Reason, d.Key = schema.CacheDeferred, k.Reason, ""
		case k.Key == "":
			d.Decision, d.Reason, d.Key = schema.CacheUncacheable, k.Reason, ""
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
				if p := find(run, n); (p.OutputsSet && len(p.Outputs) == 0) || keyed[n].Restorable {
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
		return "with --force a run only stores passing results"
	case schema.CacheAbsent:
		return "no entry for this key"
	case schema.CacheShadow:
		return fmt.Sprintf("hit, but not trusted yet (%d agreements in a row, the cache needs %d): it runs and is checked", streak, m.Agreements)
	case schema.CacheServed:
		return fmt.Sprintf("hit trusted (%d agreements in a row)", streak)
	}
	return ""
}

// Deferral is why step gets its key only when it starts, empty when its key is made with the plan: it hashes deferred
// inputs, or it needs a step whose key is deferred.
func Deferral(step port.Step, keyed map[string]Keyed) string {
	if len(step.Deferred) > 0 {
		return fmt.Sprintf("it hashes inputs with mode %s when it starts, after its needs end", step.Deferred[0].Mode)
	}
	for _, n := range step.Needs {
		if keyed[n].Deferred {
			return fmt.Sprintf("it needs %s, whose key is made when it starts", n)
		}
	}
	return ""
}
