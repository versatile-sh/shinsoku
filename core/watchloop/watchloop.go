// Package watchloop decides what a watch session does when files change: debounce, filter, select the tasks a batch
// reaches, cancel and restart them one run at a time, reload the config and stop. Pure: time arrives in events.
package watchloop

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/versatile-sh/shinsoku/port"
)

// DefaultDebounce is how long the tree must stay quiet before a batch runs; DefaultMaxWait caps the wait under a constant stream of changes.
const (
	DefaultDebounce = 200 * time.Millisecond
	DefaultMaxWait  = 2 * time.Second
)

// ModuleFiles are the files whose change reaches every task: they can change any package.
var ModuleFiles = []string{"go.mod", "go.sum", "go.work", "go.work.sum"}

// Config is one watch session: Select maps changed paths to tasks and the steps each reruns (nil: all); Ignored, Unchanged
// and Output drop paths, Reads keeps a same-content path a running task may read (nil: all), Reloads adds config files.
type Config struct {
	Tasks       []string
	Debounce    time.Duration
	MaxWait     time.Duration
	StateDir    string
	ConfigFiles []string
	Reloads     func(path string) bool
	Select      func(paths []string) map[string][]string
	Ignored     func(paths []string) []string
	Unchanged   func(paths []string) []string
	Reads       func(task, path string) bool
	Output      func(path string) bool
	Restartable func(task string) bool
}

// Event is what the driver tells the loop.
type Event interface{ event() }

// Changed is a batch of changed paths seen at At.
type Changed struct {
	Paths []string
	At    time.Time
}

// Tick says the time At, asked for by a Wake, has come.
type Tick struct{ At time.Time }

// Finished says run Run of Task ended; Failed is true when it ended in failure, not by a cancel.
type Finished struct {
	Task   string
	Run    int
	Failed bool
}

// Reloaded is the config read again after a Reload; Err keeps the previous config.
type Reloaded struct {
	Config Config
	Err    error
}

// Interrupt asks the session to stop: every run is cancelled and Stop follows the last Finished.
type Interrupt struct{}

func (Changed) event()   {}
func (Tick) event()      {}
func (Finished) event()  {}
func (Reloaded) event()  {}
func (Interrupt) event() {}

// Action is what the loop tells the driver to do, in order.
type Action interface{ action() }

// Start runs Task as run number Run, only Steps and what they need when Steps is not nil; the driver reports its end with Finished.
type Start struct {
	Task   string
	Run    int
	Reason string
	Steps  []string
}

// Cancel stops run Run of Task; the driver still reports Finished once it has ended.
type Cancel struct {
	Task string
	Run  int
}

// Wake asks for a Tick at At.
type Wake struct{ At time.Time }

// Reload asks the driver to read the config again and answer with Reloaded.
type Reload struct{ Reason string }

// Note is a line for the user.
type Note struct{ Text string }

// Stop ends the session: nothing runs any more.
type Stop struct{}

func (Start) action()  {}
func (Cancel) action() {}
func (Wake) action()   {}
func (Reload) action() {}
func (Note) action()   {}
func (Stop) action()   {}

// Loop is the state of one watch session; it is not safe for concurrent use: one driver goroutine feeds it.
type Loop struct {
	cfg       Config
	pending   map[string]bool
	first     time.Time
	last      time.Time
	running   map[string]int
	steps     map[string][]string
	restart   map[string]string
	again     map[string][]string
	failed    map[string]bool
	runs      int
	stopping  bool
	reloading bool
}

// New returns a loop for cfg, with the default debounce and max wait when they are zero.
func New(cfg Config) (*Loop, error) {
	cfg, err := normalize(cfg)
	if err != nil {
		return nil, err
	}
	return &Loop{cfg: cfg, pending: map[string]bool{}, running: map[string]int{}, steps: map[string][]string{}, restart: map[string]string{}, again: map[string][]string{}, failed: map[string]bool{}}, nil
}

func normalize(cfg Config) (Config, error) {
	if len(cfg.Tasks) == 0 {
		return cfg, fmt.Errorf("watch: no task to watch (fix: name at least one task)")
	}
	if cfg.Select == nil {
		return cfg, fmt.Errorf("watch: no selection function")
	}
	if cfg.Debounce <= 0 {
		cfg.Debounce = DefaultDebounce
	}
	if cfg.MaxWait < cfg.Debounce {
		cfg.MaxWait = max(DefaultMaxWait, cfg.Debounce)
	}
	cfg.Tasks = slices.Sorted(slices.Values(cfg.Tasks))
	return cfg, nil
}

// Begin starts every watched task once.
func (l *Loop) Begin() []Action {
	var out []Action
	for _, t := range l.cfg.Tasks {
		out = append(out, l.start(t, "first run", nil))
	}
	return out
}

// Handle advances the loop by one event and returns the actions to take, in order.
func (l *Loop) Handle(e Event) []Action {
	switch e := e.(type) {
	case Changed:
		return l.changed(e)
	case Tick:
		return l.tick(e.At)
	case Finished:
		return l.finished(e)
	case Reloaded:
		return l.reloaded(e)
	case Interrupt:
		return l.interrupt()
	}
	return nil
}

// Running returns the tasks running now and their run numbers.
func (l *Loop) Running() map[string]int {
	return maps.Clone(l.running)
}

func (l *Loop) start(task, reason string, steps []string) Action {
	if l.failed[task] {
		steps = nil
	}
	l.runs++
	l.running[task] = l.runs
	l.steps[task] = steps
	return Start{Task: task, Run: l.runs, Reason: reason, Steps: steps}
}

func union(a, b []string) []string {
	if a == nil || b == nil {
		return nil
	}
	return slices.Compact(slices.Sorted(slices.Values(slices.Concat(a, b))))
}

func (l *Loop) watched(p string) bool {
	if p == port.Lost {
		return true
	}
	if p == "" || p == ".git" || strings.HasPrefix(p, ".git/") || strings.Contains(p, "/.git/") {
		return false
	}
	if s := l.cfg.StateDir; s != "" && (p == s || strings.HasPrefix(p, s+"/")) {
		return false
	}
	return l.cfg.Output == nil || !l.cfg.Output(p)
}

func (l *Loop) changed(e Changed) []Action {
	if l.stopping {
		return nil
	}
	added := false
	for _, p := range e.Paths {
		if l.watched(p) {
			if len(l.pending) == 0 && !added {
				l.first = e.At
			}
			l.pending[p], added = true, true
		}
	}
	if !added {
		return nil
	}
	l.last = e.At
	return []Action{Wake{At: l.deadline()}}
}

func (l *Loop) deadline() time.Time {
	d := l.last.Add(l.cfg.Debounce)
	if limit := l.first.Add(l.cfg.MaxWait); limit.Before(d) {
		return limit
	}
	return d
}

func (l *Loop) tick(at time.Time) []Action {
	if l.stopping || len(l.pending) == 0 {
		return nil
	}
	if at.Before(l.deadline()) {
		return []Action{Wake{At: l.deadline()}}
	}
	if l.reloading {
		return []Action{Wake{At: at.Add(l.cfg.Debounce)}}
	}
	paths := slices.Sorted(maps.Keys(l.pending))
	clear(l.pending)
	if slices.Contains(paths, port.Lost) {
		return l.reload("the watcher may have missed a change")
	}
	if l.cfg.Ignored != nil {
		gone := l.cfg.Ignored(paths)
		paths = slices.DeleteFunc(paths, func(p string) bool { return slices.Contains(gone, p) })
	}
	if l.cfg.Unchanged != nil && len(paths) > 0 {
		same := l.cfg.Unchanged(paths)
		paths = slices.DeleteFunc(paths, func(p string) bool { return slices.Contains(same, p) && !l.readByRunning(p) })
	}
	if len(paths) == 0 {
		return nil
	}
	if i := slices.IndexFunc(paths, l.isConfig); i >= 0 {
		return l.reload(paths[i] + " changed")
	}
	reason, picked := l.selectTasks(paths)
	var out []Action
	for _, t := range l.cfg.Tasks {
		if steps, ok := picked[t]; ok {
			out = append(out, l.rerun(t, reason, steps)...)
		}
	}
	return out
}

func (l *Loop) isConfig(p string) bool {
	return slices.Contains(l.cfg.ConfigFiles, p) || (l.cfg.Reloads != nil && l.cfg.Reloads(p))
}

func (l *Loop) readByRunning(p string) bool {
	for t := range l.running {
		if l.cfg.Reads == nil || l.cfg.Reads(t, p) {
			return true
		}
	}
	return false
}

func (l *Loop) selectTasks(paths []string) (string, map[string][]string) {
	for _, p := range paths {
		if slices.Contains(ModuleFiles, path.Base(p)) {
			every := map[string][]string{}
			for _, t := range l.cfg.Tasks {
				every[t] = nil
			}
			return p + " changed, which reaches every task", every
		}
	}
	reason := paths[0] + " changed"
	if len(paths) > 1 {
		reason = fmt.Sprintf("%s and %d more changed", paths[0], len(paths)-1)
	}
	return reason, l.cfg.Select(paths)
}

func (l *Loop) rerun(task, reason string, steps []string) []Action {
	run, busy := l.running[task]
	if !busy {
		return []Action{l.start(task, reason, steps)}
	}
	if l.cfg.Restartable != nil && !l.cfg.Restartable(task) {
		return []Action{Note{Text: task + " keeps running: it holds a persistent task that is not interruptible (" + reason + ")"}}
	}
	if _, queued := l.restart[task]; queued {
		l.restart[task] = reason
		l.again[task] = union(l.again[task], steps)
		return nil
	}
	l.restart[task] = reason
	l.again[task] = union(l.steps[task], steps)
	return []Action{Cancel{Task: task, Run: run}}
}

func (l *Loop) reload(reason string) []Action {
	l.reloading = true
	clear(l.restart)
	clear(l.again)
	out := []Action{Note{Text: reason + ": reloading the config"}}
	for _, t := range slices.Sorted(maps.Keys(l.running)) {
		out = append(out, Cancel{Task: t, Run: l.running[t]})
	}
	return append(out, Reload{Reason: reason})
}

func (l *Loop) reloaded(e Reloaded) []Action {
	l.reloading = false
	var out []Action
	if e.Err != nil {
		out = append(out, Note{Text: "config not reloaded, the previous one stays: " + e.Err.Error()})
	} else if cfg, err := normalize(e.Config); err != nil {
		out = append(out, Note{Text: "config not reloaded, the previous one stays: " + err.Error()})
	} else {
		l.cfg = cfg
	}
	if l.stopping {
		return append(out, l.stopIfIdle()...)
	}
	for _, t := range l.cfg.Tasks {
		if _, busy := l.running[t]; busy {
			l.restart[t] = "config reloaded"
			l.again[t] = nil
			continue
		}
		out = append(out, l.start(t, "config reloaded", nil))
	}
	return out
}

func (l *Loop) finished(e Finished) []Action {
	if run, ok := l.running[e.Task]; !ok || run != e.Run {
		return nil
	}
	switch {
	case e.Failed:
		l.failed[e.Task] = true
	case l.steps[e.Task] == nil:
		delete(l.failed, e.Task)
	}
	delete(l.running, e.Task)
	delete(l.steps, e.Task)
	if l.stopping {
		return l.stopIfIdle()
	}
	reason, again := l.restart[e.Task]
	if !again || l.reloading {
		return nil
	}
	steps := l.again[e.Task]
	delete(l.restart, e.Task)
	delete(l.again, e.Task)
	return []Action{l.start(e.Task, reason, steps)}
}

func (l *Loop) interrupt() []Action {
	if l.stopping {
		return nil
	}
	l.stopping = true
	clear(l.pending)
	clear(l.restart)
	clear(l.again)
	var out []Action
	for _, t := range slices.Sorted(maps.Keys(l.running)) {
		out = append(out, Cancel{Task: t, Run: l.running[t]})
	}
	return append(out, l.stopIfIdle()...)
}

func (l *Loop) stopIfIdle() []Action {
	if len(l.running) > 0 || l.reloading {
		return nil
	}
	return []Action{Stop{}}
}
