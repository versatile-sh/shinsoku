package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/versatile-sh/shinsoku/core/plan"
	"github.com/versatile-sh/shinsoku/core/watchloop"
	"github.com/versatile-sh/shinsoku/daemon"
	"github.com/versatile-sh/shinsoku/golist"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/watch"
)

var watchCommand = command{
	name: "watch", args: "[task...]",
	summary: "Run tasks, then rerun each one a file change reaches, until Ctrl-C.",
	about: "With no task, every task no other task needs is watched, which covers the whole check. A change reruns only the\n" +
		"steps it reaches, with the steps they need; tasks that share a step run as one. In a JS workspace a change in a package\n" +
		"reruns its tasks and those of every package that depends on it (--by package), or only the tasks whose inputs it\n" +
		"matches (--by inputs); a lockfile change reruns the packages whose locked dependencies changed. A change while a task\n" +
		"runs cancels that run and starts it again. A change of the configuration, of go.mod, go.sum, go.work or go.work.sum,\n" +
		"or of a package.json is read at once; files git ignores, declared outputs, files whose content did not change and\n" +
		".shinsoku/ never count. On Linux the tree is watched with inotify, elsewhere it is scanned. Ctrl-C stops the running\n" +
		"tasks and exits 0.",
	options: []option{
		{[]string{"by"}, "package|inputs", "what a workspace package task reruns on: any file of its package (default) or its inputs (the default\nwith futureFlags.watchUsingTaskInputs)"},
		{[]string{"interval"}, "<duration>", "how often the tree is scanned for changes where inotify is not used (default 500ms)"},
		{[]string{"debounce"}, "<duration>", "how long the tree must stay quiet before tasks rerun (default 200ms)"},
		filterOption,
		gateOption,
		cwdOption,
	},
}

func watchCmd(ctx context.Context, env Env, args []string, stdout, stderr io.Writer) error {
	fs := flagSet(watchCommand)
	by := fs.String("by", "", "")
	interval := fs.Duration("interval", watch.DefaultInterval, "")
	debounce := fs.Duration("debounce", watchloop.DefaultDebounce, "")
	name := fs.String("gate", "", "")
	cwd := fs.String("cwd", "", "")
	var filters []string
	filterFlag(fs, &filters)
	tasks, err := parseArgs(watchCommand, fs, args)
	if err != nil {
		return err
	}
	if *interval <= 0 || *debounce <= 0 {
		return badUsage("--interval and --debounce must be above 0")
	}
	if *by != "" && *by != watchByPackage && *by != watchByInputs {
		return badUsage(fmt.Sprintf("--by %q is not package or inputs", *by))
	}
	if env, err = env.at(*cwd); err != nil {
		return err
	}
	out := &lockedWriter{w: stdout}
	locks := newStepLocks()
	hashes := newContentHashes(env.Dir)
	var gate atomic.Pointer[port.Gate]
	load := func(ctx context.Context) (watchloop.Config, error) {
		return watchConfig(ctx, env, watchSpec{gate: *name, tasks: tasks, filters: filters, debounce: *debounce, by: *by, notes: out}, hashes, &gate)
	}
	if _, err := load(ctx); err != nil {
		return err
	}
	skip := func(dir string) bool { return dir == stateDir || path.Base(dir) == "node_modules" }
	ticker := func(d time.Duration) (<-chan time.Time, func()) {
		t := time.NewTicker(d)
		return t.C, t.Stop
	}
	var watcher port.Watcher = watch.Poller{Root: env.Dir, Interval: *interval, Skip: skip, Ticker: ticker}
	if w, err := (daemon.Changes{Root: env.Dir, Skip: skip, Ticker: ticker, Now: env.Now}).Start(); err == nil {
		watcher = w
		if c, ok := w.(io.Closer); ok {
			defer c.Close()
		}
	} else if !errors.Is(err, daemon.ErrUnsupported) {
		fmt.Fprintln(out, "inotify cannot watch the tree, scanning it instead:", err)
	}
	session := watch.Session{
		Watcher: watcher,
		Load:    load,
		Run: func(ctx context.Context, unit string, steps []string) error {
			run := func(args []string) error {
				err := runCmd(ctx, env, append([]string{"--gate", *name}, args...), out, out)
				if errors.Is(err, errFailed) {
					return errors.New("a step failed")
				}
				return err
			}
			return locks.run(ctx, *gate.Load(), unit, steps, run)
		},
		Now: env.Now, After: time.After, Out: out,
	}
	fmt.Fprintln(out, "watching: Ctrl-C to stop")
	return session.Watch(ctx)
}

type watchSpec struct {
	gate     string
	tasks    []string
	filters  []string
	debounce time.Duration
	by       string
	notes    io.Writer
}

func watchConfig(ctx context.Context, env Env, spec watchSpec, hashes *contentHashes, gate *atomic.Pointer[port.Gate]) (watchloop.Config, error) {
	hashes.reset()
	debounce, by := spec.debounce, spec.by
	cfg, err := loadConfig(env)
	if err != nil {
		return watchloop.Config{}, err
	}
	g, err := pickGate(cfg, spec.gate)
	if err != nil {
		return watchloop.Config{}, err
	}
	tasks := spec.tasks
	for _, t := range tasks {
		if err := knownTask(g, cfg, t); err != nil {
			return watchloop.Config{}, err
		}
	}
	if len(spec.filters) > 0 {
		if tasks, err = filteredRoots(ctx, env, g, tasks, spec.filters, spec.notes); err != nil {
			return watchloop.Config{}, err
		}
	}
	if len(tasks) == 0 {
		tasks = sinks(g)
	}
	if len(tasks) == 0 {
		return watchloop.Config{}, fmt.Errorf("watch: gate %s has no task to watch", g.Name)
	}
	closures := map[string][]string{}
	for _, t := range tasks {
		sub, err := plan.Select(g, plan.Named(g, t))
		if err != nil {
			return watchloop.Config{}, err
		}
		closures[t] = ids(sub)
	}
	if by == "" {
		by = watchByPackage
		if g.Future.WatchUsingTaskInputs {
			by = watchByInputs
		}
	}
	sel, err := newWatchSelector(env, g, by)
	if err != nil {
		return watchloop.Config{}, err
	}
	units := watchUnits(g, tasks, closures)
	out := watchloop.Config{
		Tasks: slices.Collect(maps.Keys(units)), Debounce: debounce, StateDir: stateDir,
		ConfigFiles: formatFiles(env),
		Reloads:     sel.graphFile,
		Reads:       func(unit, p string) bool { return sel.reads(units[unit], p) },
		Select:      func(paths []string) map[string][]string { return sel.pick(ctx, units, paths) },
		Restartable: func(unit string) bool { return restartable(g, slices.Collect(maps.Keys(units[unit].closure))) },
		Output:      sel.output,
		Unchanged:   hashes.unchanged,
	}
	gate.Store(&g)
	if ig, ok := env.Registry.Repo.(interface {
		Ignored(ctx context.Context, dir string, paths []string) ([]string, error)
	}); ok {
		out.Ignored = func(paths []string) []string {
			found, err := ig.Ignored(ctx, env.Dir, paths)
			if err != nil {
				return nil
			}
			return found
		}
	}
	return out, nil
}

func restartable(g port.Gate, closure []string) bool {
	for _, s := range g.Steps {
		if s.Persistent && !s.Interruptible && slices.Contains(closure, s.ID) {
			return false
		}
	}
	return true
}

func filteredRoots(ctx context.Context, env Env, g port.Gate, tasks, filters []string, notes io.Writer) ([]string, error) {
	keep, _, err := filteredTasks(ctx, env, g, filters, false, notes)
	if err != nil {
		return nil, err
	}
	kept := map[string]bool{}
	for _, id := range keep {
		kept[id] = true
	}
	var roots []string
	if len(tasks) > 0 {
		for _, t := range tasks {
			for _, id := range plan.Named(g, t) {
				if kept[id] && !slices.Contains(roots, id) {
					roots = append(roots, id)
				}
			}
		}
	} else {
		needed := map[string]bool{}
		for _, s := range g.Steps {
			if kept[s.ID] {
				for _, n := range slices.Concat(s.Needs, s.With) {
					needed[n] = true
				}
			}
		}
		for _, s := range g.Steps {
			if kept[s.ID] && !needed[s.ID] {
				roots = append(roots, s.ID)
			}
		}
	}
	if len(roots) == 0 {
		return nil, badUsage(fmt.Sprintf("watch: --filter %s selects no task to watch (fix: loosen the selectors, or name a task the selected packages have)", strings.Join(filters, " --filter ")))
	}
	return roots, nil
}

func sinks(g port.Gate) []string {
	needed := map[string]bool{}
	for _, s := range g.Steps {
		for _, n := range slices.Concat(s.Needs, s.With) {
			needed[n] = true
		}
	}
	var out []string
	for _, s := range g.Steps {
		if !needed[s.ID] {
			out = append(out, s.ID)
		}
	}
	return out
}

func goClosureFiles(ctx context.Context, env Env, steps []port.Step) (map[string]map[string]bool, error) {
	out := map[string]map[string]bool{}
	for _, step := range steps {
		c, err := golist.ClosureOf(ctx, goRunner(env, step), filepath.Join(env.Dir, step.Dir), step.Go.Packages)
		if err != nil {
			return nil, err
		}
		set := map[string]bool{}
		for _, pkg := range c.For(nil) {
			for _, f := range append(pkg.BuildFiles(), pkg.TestFiles()...) {
				abs := f
				if !filepath.IsAbs(abs) {
					abs = filepath.Join(pkg.Dir, f)
				}
				rel, err := filepath.Rel(env.Dir, abs)
				if err != nil {
					continue
				}
				set[filepath.ToSlash(rel)] = true
			}
		}
		out[step.ID] = set
	}
	return out, nil
}

func goRunner(env Env, step port.Step) golist.Runner {
	r := env.Registry.Commands
	if e, ok := r.(interface {
		WithEnv(map[string]string) golist.Runner
	}); ok && len(step.Env) > 0 {
		r = e.WithEnv(step.Env)
	}
	return golist.WithBuildFlags(r, golist.BuildFlags(step.Go.Flags))
}
