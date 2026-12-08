package app

import (
	"cmp"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/versatile-sh/shinsoku/schema"
)

const (
	phaseHash       = "hash"
	phaseCacheRead  = "cache read"
	phaseExecute    = "execute"
	phaseCacheWrite = "cache write"
)

var phases = []string{phaseHash, phaseCacheRead, phaseExecute, phaseCacheWrite}

type profiler struct {
	origin time.Time
	now    func() time.Time
	mu     sync.Mutex
	spans  []span
}

type span struct {
	task, phase string
	start       time.Time
	dur         time.Duration
}

func (p *profiler) begin() time.Time {
	if p == nil {
		return time.Time{}
	}
	return p.now()
}

func (p *profiler) end(task, phase string, start time.Time) {
	if p == nil {
		return
	}
	d := p.now().Sub(start)
	p.mu.Lock()
	p.spans = append(p.spans, span{task: task, phase: phase, start: start, dur: d})
	p.mu.Unlock()
}

type traceEvent struct {
	Name string         `json:"name"`
	Cat  string         `json:"cat,omitempty"`
	Ph   string         `json:"ph"`
	TS   int64          `json:"ts"`
	Dur  int64          `json:"dur,omitempty"`
	PID  int            `json:"pid"`
	TID  int            `json:"tid"`
	Args map[string]any `json:"args,omitempty"`
}

type profile struct {
	tasks  []string
	names  map[string]string
	status map[string]schema.Status
	spans  []span
	origin time.Time
	wall   time.Duration
}

func (p *profiler) collect(r schema.Report, anon bool) profile {
	p.mu.Lock()
	spans := slices.Clone(p.spans)
	p.mu.Unlock()
	out := profile{names: map[string]string{}, status: map[string]schema.Status{}, origin: p.origin, wall: p.now().Sub(p.origin)}
	for _, s := range r.Steps {
		out.tasks = append(out.tasks, s.ID)
		out.status[s.ID] = s.Status
		if s.Status == schema.StatusPassed || s.Status == schema.StatusFailed || s.Status == schema.StatusTimedOut {
			start := r.Start.Add(time.Duration(s.StartOffsetMS) * time.Millisecond)
			spans = append(spans, span{task: s.ID, phase: phaseExecute, start: start, dur: time.Duration(s.WallMS) * time.Millisecond})
		}
	}
	for _, s := range spans {
		if !slices.Contains(out.tasks, s.task) {
			out.tasks = append(out.tasks, s.task)
		}
	}
	for i, t := range out.tasks {
		out.names[t] = t
		if anon {
			out.names[t] = fmt.Sprintf("task-%d", i+1)
		}
	}
	out.spans = spans
	return out
}

func (pr profile) trace() []traceEvent {
	tids := map[string]int{}
	events := make([]traceEvent, 0, len(pr.tasks)+len(pr.spans))
	for i, t := range pr.tasks {
		tids[t] = i + 1
		events = append(events, traceEvent{Name: "thread_name", Ph: "M", PID: 1, TID: i + 1, Args: map[string]any{"name": pr.names[t]}})
	}
	for _, s := range pr.spans {
		events = append(events, traceEvent{
			Name: s.phase, Cat: "task", Ph: "X", PID: 1, TID: tids[s.task],
			TS: s.start.Sub(pr.origin).Microseconds(), Dur: max(1, s.dur.Microseconds()),
			Args: map[string]any{"task": pr.names[s.task]},
		})
	}
	return events
}

func (pr profile) totals() map[string]map[string]time.Duration {
	out := map[string]map[string]time.Duration{}
	for _, s := range pr.spans {
		if out[s.task] == nil {
			out[s.task] = map[string]time.Duration{}
		}
		out[s.task][s.phase] += s.dur
	}
	return out
}

func (pr profile) markdown() string {
	sum := pr.totals()
	order := slices.Clone(pr.tasks)
	slices.SortStableFunc(order, func(a, b string) int { return cmp.Compare(sum[b][phaseExecute], sum[a][phaseExecute]) })
	var b strings.Builder
	fmt.Fprintf(&b, "# Run profile\n\n%d tasks in %s. Times per task and phase, slowest execution first.\n\n", len(pr.tasks), ms(pr.wall))
	b.WriteString("| Task | Status | " + strings.Join(phases, " | ") + " |\n|---|---|" + strings.Repeat("---:|", len(phases)) + "\n")
	for _, t := range order {
		row := []string{pr.names[t], string(cmp.Or(pr.status[t], "-"))}
		for _, ph := range phases {
			if d, ok := sum[t][ph]; ok {
				row = append(row, ms(d))
			} else {
				row = append(row, "-")
			}
		}
		b.WriteString("| " + strings.Join(row, " | ") + " |\n")
	}
	return b.String()
}

func ms(d time.Duration) string {
	return fmt.Sprintf("%.1f ms", float64(d.Microseconds())/1000)
}

func (p *profiler) write(dir, name string, r schema.Report, anon bool) (string, error) {
	pr := p.collect(r, anon)
	base := strings.TrimSuffix(name, ".json")
	if base == "" {
		base = filepath.Join(stateDir, "profiles", "profile-"+p.origin.UTC().Format("20060102T150405Z"))
	}
	if !filepath.IsAbs(base) {
		base = filepath.Join(dir, base)
	}
	if err := os.MkdirAll(filepath.Dir(base), 0o750); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(map[string]any{"traceEvents": pr.trace(), "displayTimeUnit": "ms"}, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(base+".json", append(data, '\n'), 0o600); err != nil {
		return "", err
	}
	return base, os.WriteFile(base+".md", []byte(pr.markdown()), 0o600)
}
