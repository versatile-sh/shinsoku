// Package resource estimates what a step costs the machine, from the CPU time and peak memory earlier runs recorded.
package resource

import (
	"math"
	"slices"

	"github.com/versatile-sh/shinsoku/schema"
)

// Window is how many of the latest passed runs of a step an estimate reads.
const Window = 5

// Estimate is the cores a step keeps busy (CPU time over wall time) and its peak memory, each the p75 of its window.
type Estimate struct {
	CPUs   float64
	MemKiB int64
}

// Estimates reads runs, oldest first, and returns one estimate per step id that has a passed, measured run.
// Steps reused from an older run, steps that did not pass and steps with no wall time are ignored.
func Estimates(runs []schema.Report) map[string]Estimate {
	cpus := map[string][]float64{}
	mem := map[string][]int64{}
	for _, r := range runs {
		for _, s := range r.Steps {
			if s.Status != schema.StatusPassed || s.ReusedFrom != "" || s.WallMS <= 0 {
				continue
			}
			cpus[s.ID] = append(cpus[s.ID], float64(s.UserCPUMS+s.SystemCPUMS)/float64(s.WallMS))
			mem[s.ID] = append(mem[s.ID], s.PeakRSSKiB)
		}
	}
	out := make(map[string]Estimate, len(cpus))
	for id, c := range cpus {
		out[id] = Estimate{CPUs: p75(last(c)), MemKiB: p75(last(mem[id]))}
	}
	return out
}

func last[T any](v []T) []T {
	return v[max(0, len(v)-Window):]
}

func p75[T float64 | int64](v []T) T {
	s := slices.Clone(v)
	slices.Sort(s)
	return s[int(math.Ceil(0.75*float64(len(s))))-1]
}
