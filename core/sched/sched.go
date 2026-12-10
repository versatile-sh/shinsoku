// Package sched runs the steps of a valid gate: at most Jobs at once, a step only after its needs passed, never two holders of a lock together.
// A step starts in one pass with the tasks it lists under With; a group larger than Jobs starts alone.
package sched

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

// Options says how many steps may run at once and what a failure does.
type Options struct {
	Jobs     int
	FailFast bool
	Always   bool
}

// Runner executes one step until it ends or ctx is cancelled.
type Runner func(ctx context.Context, s port.Step) port.Outcome

// Observer hears every step start and end, from one goroutine, in the order the scheduler decided them.
type Observer interface {
	Started(s port.Step)
	Finished(r schema.StepRun)
}

// Result is a finished run: its start, wall time, overall status and one record per step in gate order.
type Result struct {
	Start  time.Time
	Wall   time.Duration
	Status schema.Status
	Steps  []schema.StepRun
}

// Scheduler runs gates with an injected runner and clock.
type Scheduler struct {
	Run      Runner
	Now      port.Clock
	Observer Observer
}

type finished struct {
	id      string
	outcome port.Outcome
	start   time.Time
	end     time.Time
}

type state struct {
	order    []port.Step
	position map[string]int
	records  []*schema.StepRun
	started  []bool
	locks    map[string]bool
	running  int
	start    time.Time
	always   bool
}

// Execute runs every step of g; a failure skips its dependents unless Always, and with FailFast or a cancelled ctx it
// stops the rest.
func (s Scheduler) Execute(ctx context.Context, g port.Gate, opt Options) Result {
	jobs := max(1, opt.Jobs)
	st := &state{
		order: slices.Clone(g.Steps), records: make([]*schema.StepRun, len(g.Steps)), started: make([]bool, len(g.Steps)),
		locks: map[string]bool{}, start: s.Now(), always: opt.Always,
	}
	st.index()
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan finished)
	stopping := false
	for {
		if ctx.Err() != nil {
			stopping = true
		}
		s.settle(st, stopping)
		s.startInOrder(runCtx, st, jobs, stopping, done)
		if st.running == 0 {
			if st.pending() == 0 {
				break
			}
			s.settle(st, true)
			continue
		}
		select {
		case f := <-done:
			st.running--
			if failed := s.finish(st, f); failed && opt.FailFast && !stopping {
				stopping = true
				cancel()
			}
		case <-ctx.Done():
			stopping = true
		}
	}
	return s.result(st, ctx.Err() != nil)
}

func (s Scheduler) startInOrder(ctx context.Context, st *state, jobs int, stopping bool, done chan<- finished) {
	for i := 0; i < len(st.order) && !stopping; i++ {
		step := st.order[i]
		if st.started[i] || st.records[i] != nil || !st.ready(step) || st.locked(step) || st.warming(step) {
			continue
		}
		group := st.group(i)
		if st.running > 0 && st.running+len(group) > jobs {
			continue
		}
		for _, j := range group {
			member := st.order[j]
			if st.locked(member) {
				continue
			}
			st.started[j] = true
			st.hold(member, true)
			st.running++
			if s.Observer != nil {
				s.Observer.Started(member)
			}
			go s.launch(ctx, member, done)
		}
	}
}

func (st *state) group(first int) []int {
	out := []int{first}
	for k := 0; k < len(out); k++ {
		for _, w := range st.order[out[k]].With {
			j := st.position[w]
			if slices.Contains(out, j) || st.started[j] || st.records[j] != nil || !st.ready(st.order[j]) {
				continue
			}
			out = append(out, j)
		}
	}
	slices.Sort(out)
	return out
}

func (s Scheduler) finish(st *state, f finished) bool {
	i := st.position[f.id]
	step := st.order[i]
	st.hold(step, false)
	rec := record(step, f, st.start)
	st.records[i] = &rec
	if s.Observer != nil {
		s.Observer.Finished(rec)
	}
	return rec.Status != schema.StatusPassed
}

func (s Scheduler) launch(ctx context.Context, step port.Step, done chan<- finished) {
	start := s.Now()
	out := s.Run(ctx, step)
	done <- finished{id: step.ID, outcome: out, start: start, end: s.Now()}
}

func (st *state) index() {
	st.position = make(map[string]int, len(st.order))
	for i, step := range st.order {
		st.position[step.ID] = i
	}
}

func (s Scheduler) settle(st *state, stopping bool) {
	for changed := true; changed; {
		changed = false
		for i, step := range st.order {
			if st.started[i] || st.records[i] != nil {
				continue
			}
			reason, stopped := st.blocked(step)
			if reason == "" && stopping {
				reason, stopped = "the run stopped before it started", true
			}
			if reason == "" {
				continue
			}
			rec := base(step)
			rec.Status, rec.Reason, rec.Stopped = schema.StatusSkipped, reason, stopped
			st.records[i] = &rec
			if s.Observer != nil {
				s.Observer.Finished(rec)
			}
			changed = true
		}
	}
}

func (s Scheduler) result(st *state, interrupted bool) Result {
	end := s.Now()
	res := Result{Start: st.start, Wall: end.Sub(st.start), Status: schema.StatusPassed}
	for _, step := range st.order {
		r := st.records[st.position[step.ID]]
		if r.Status != schema.StatusPassed {
			res.Status = schema.StatusFailed
		}
		res.Steps = append(res.Steps, *r)
	}
	if interrupted {
		res.Status = schema.StatusCancelled
	}
	return res
}

func (st *state) ready(step port.Step) bool {
	for _, n := range step.Needs {
		r := st.records[st.position[n]]
		if r == nil || !st.enough(r) {
			return false
		}
	}
	return true
}

func (st *state) enough(r *schema.StepRun) bool {
	return r.Status == schema.StatusPassed || st.always && (r.Status == schema.StatusFailed || r.Status == schema.StatusTimedOut)
}

func (st *state) blocked(step port.Step) (string, bool) {
	for _, n := range step.Needs {
		r := st.records[st.position[n]]
		if r != nil && !st.enough(r) {
			return fmt.Sprintf("needs %s, which %s", n, verb(r.Status)), r.Stopped || r.Status == schema.StatusCancelled
		}
	}
	return "", false
}

func (st *state) locked(step port.Step) bool {
	for _, l := range step.Locks {
		if st.locks[l] {
			return true
		}
	}
	return false
}

func (st *state) hold(step port.Step, on bool) {
	for _, l := range step.Locks {
		st.locks[l] = on
	}
}

func (st *state) pending() int {
	n := 0
	for i, r := range st.records {
		if r == nil && !st.started[i] {
			n++
		}
	}
	return n
}

func record(step port.Step, f finished, runStart time.Time) schema.StepRun {
	rec := base(step)
	rec.Status = f.outcome.Status
	rec.Reason = f.outcome.Reason
	rec.ExitCode = f.outcome.ExitCode
	rec.StartOffsetMS = f.start.Sub(runStart).Milliseconds()
	rec.WallMS = f.end.Sub(f.start).Milliseconds()
	rec.UserCPUMS = f.outcome.UserCPU.Milliseconds()
	rec.SystemCPUMS = f.outcome.SystemCPU.Milliseconds()
	rec.PeakRSSKiB = f.outcome.PeakRSSKiB
	return rec
}

func base(step port.Step) schema.StepRun {
	return schema.StepRun{ID: step.ID, Run: step.Run, Dir: step.Dir, Needs: step.Needs, Locks: step.Locks, ExitCode: schema.NoExit, Isolate: step.Isolate}
}

func verb(s schema.Status) string {
	switch s {
	case schema.StatusSkipped:
		return "was skipped"
	case schema.StatusTimedOut:
		return "timed out"
	case schema.StatusCancelled:
		return "was cancelled"
	default:
		return string(s)
	}
}
