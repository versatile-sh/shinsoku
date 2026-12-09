package app

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/versatile-sh/shinsoku/config/yamlfile"
	"github.com/versatile-sh/shinsoku/core/plan"
	"github.com/versatile-sh/shinsoku/core/sched"
	"github.com/versatile-sh/shinsoku/port"
	textreport "github.com/versatile-sh/shinsoku/report/text"
	"github.com/versatile-sh/shinsoku/schema"
	"github.com/versatile-sh/shinsoku/store/fs"
	"github.com/versatile-sh/shinsoku/tui/term"
)

const defaultGate = "check"

func (env Env) store() fs.Store {
	return fs.Store{Root: filepath.Join(env.Dir, ".shinsoku", "runs")}
}

func loadConfig(env Env) (port.Config, error) {
	found := present(env, env.Registry.Formats)
	if len(found) == 0 {
		found = present(env, env.Registry.Fallbacks)
	}
	switch len(found) {
	case 0:
		names := make([]string, len(env.Registry.Formats))
		for i, f := range env.Registry.Formats {
			names[i] = f.File()
		}
		return port.Config{}, fmt.Errorf("no %s in %s, and no turbo.json to read instead (fix: shinsoku init)", strings.Join(names, " or "), env.Dir)
	case 1:
	default:
		return port.Config{}, badUsage(fmt.Sprintf("both %s and %s are in %s, and shinsoku reads one (fix: keep one of them)", found[0].File(), found[1].File(), env.Dir))
	}
	data, err := os.ReadFile(env.file(found[0].File()))
	if err != nil {
		return port.Config{}, err
	}
	cfg, err := found[0].Parse(found[0].File(), data)
	if err != nil {
		return port.Config{}, err
	}
	if cfg, err = expandWorkspace(env, cfg, found[0].File(), data); err != nil {
		return port.Config{}, err
	}
	declares := found[0].File() != yamlfile.Name
	for i := range cfg.Gates {
		withGlobalInputs(&cfg.Gates[i])
		if declares {
			cfg.Gates[i].EnvMode = cmp.Or(cfg.Gates[i].EnvMode, envStrict)
		}
	}
	return cfg, nil
}

func withGlobalInputs(g *port.Gate) {
	if len(g.Inputs) == 0 {
		return
	}
	rooted := make([]string, len(g.Inputs))
	for i, glob := range g.Inputs {
		body, neg := strings.CutPrefix(glob, "!")
		rooted[i] = port.TurboRoot + strings.TrimPrefix(body, "./")
		if neg {
			rooted[i] = "!" + rooted[i]
		}
	}
	for i, s := range g.Steps {
		if len(s.Inputs) > 0 || s.DefaultInputs {
			g.Steps[i].Inputs = slices.Concat(rooted, s.Inputs)
		}
	}
}

func (env Env) file(name string) string {
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(env.Dir, name)
}

func present(env Env, formats []port.ConfigFormat) []port.ConfigFormat {
	var found []port.ConfigFormat
	for _, f := range formats {
		if _, err := os.Stat(env.file(f.File())); err == nil {
			found = append(found, f)
		}
	}
	return found
}

func expandWorkspace(env Env, cfg port.Config, file string, data []byte) (port.Config, error) {
	var script string
	refs := false
	for _, g := range cfg.Gates {
		if i := slices.IndexFunc(g.Steps, func(s port.Step) bool { return s.Script }); i >= 0 && script == "" {
			script = g.Steps[i].ID
		}
		refs = refs || slices.ContainsFunc(g.Steps, func(s port.Step) bool { return slices.ContainsFunc(s.Needs, plan.WorkspaceNeed) })
	}
	if script == "" {
		for i, g := range cfg.Gates {
			if refs {
				if _, err := plan.Expand(g, port.Workspace{}); err != nil {
					return port.Config{}, fmt.Errorf("%s: %w", file, err)
				}
			}
			resolved, err := plan.DependencyOutputs(g)
			if err != nil {
				return port.Config{}, fmt.Errorf("%s: %w", file, err)
			}
			cfg.Gates[i] = resolved
		}
		return cfg, nil
	}
	if env.SinglePackage {
		return expandSingle(env, cfg, file, script)
	}
	w, ok, err := env.Registry.Workspace.Workspace(env.Dir)
	if err != nil {
		return port.Config{}, err
	}
	if !ok {
		return expandSingle(env, cfg, file, script)
	}
	if w, err = packageFiles(env, w, file, data, &cfg); err != nil {
		return port.Config{}, err
	}
	for i, g := range cfg.Gates {
		if cfg.Gates[i], err = plan.Expand(g, w); err != nil {
			return port.Config{}, fmt.Errorf("%s: %w", file, err)
		}
	}
	return cfg, nil
}

func expandSingle(env Env, cfg port.Config, file, script string) (port.Config, error) {
	manager, scripts, ok, err := env.workspaceFiles().Single(env.Dir)
	if err != nil {
		return port.Config{}, err
	}
	if !ok {
		return port.Config{}, fmt.Errorf("%s: task %q has no command, so it runs the package.json script %q, and %s holds no package.json (fix: give the task a command)", file, script, script, env.Dir)
	}
	for i, g := range cfg.Gates {
		if cfg.Gates[i], err = plan.ExpandSingle(g, manager, scripts); err != nil {
			return port.Config{}, fmt.Errorf("%s: %w", file, err)
		}
	}
	return cfg, nil
}

func formatFiles(env Env) []string {
	var out []string
	for _, f := range slices.Concat(env.Registry.Formats, env.Registry.Fallbacks) {
		out = append(out, f.File())
	}
	return out
}

func pickGate(cfg port.Config, name string) (port.Gate, error) {
	names := make([]string, len(cfg.Gates))
	for i, g := range cfg.Gates {
		names[i] = g.Name
		if g.Name == name {
			return g, nil
		}
	}
	if name == "" && len(cfg.Gates) == 1 {
		return cfg.Gates[0], nil
	}
	if name == "" {
		if i := slices.Index(names, defaultGate); i >= 0 {
			return cfg.Gates[i], nil
		}
		return port.Gate{}, badUsage("several gates and none is called check: pass --gate with one of " + strings.Join(names, ", "))
	}
	return port.Gate{}, badUsage(fmt.Sprintf("no gate %q in the configuration: use one of %s", name, strings.Join(names, ", ")))
}

func oneOptional(positional []string, what string) (string, error) {
	switch len(positional) {
	case 0:
		return "", nil
	case 1:
		return positional[0], nil
	default:
		return "", badUsage(fmt.Sprintf("expected at most one %s, got %s", what, strings.Join(positional, " ")))
	}
}

type runSpec struct {
	gate       port.Gate
	jobs       int
	failFast   bool
	always     bool
	keepTmp    bool
	label      string
	asJSON     bool
	allowDirty bool
	executor   port.Executor
	logs       string
	summarize  bool
	cache      *cacheSpec
	ui         string
	affected   map[string]string
	logOrder   string
	logPrefix  bool
	records    *recordLog
	showHash   bool
}

func execute(ctx context.Context, env Env, spec runSpec, stdout, stderr io.Writer) (schema.Report, port.RunDir, error) {
	live := &lockedWriter{w: liveOut(spec.asJSON, stdout, stderr)}
	g := spec.gate
	starts := make(chan gitState, 1)
	go func() {
		git, ok := env.Registry.Repo.Head(ctx, env.Dir)
		starts <- gitState{git, ok}
	}()
	var early *earlyPrepare
	if spec.cache != nil && len(g.Steps) > 0 && !usesIsolation(g) {
		early = startPrepare(ctx, env, spec.cache, g, !spec.cache.mode.Read, false)
	}
	if err := checkIsolation(ctx, env, g, spec.allowDirty); err != nil {
		return schema.Report{}, port.RunDir{}, err
	}
	if err := ignoreStateDir(env.Dir); err != nil {
		return schema.Report{}, port.RunDir{}, err
	}
	mode, jobs := schema.ModeParallel, spec.jobs
	report := schema.Report{Schema: schema.Version, Tool: "shinsoku", Version: Version, Gate: g.Name, Label: spec.label, Mode: mode, Jobs: jobs, FailFast: spec.failFast, HostCPUs: env.CPUs}
	start := <-starts
	head := "nogit"
	if start.ok {
		report.Git = &start.git
		head = cmp.Or(start.git.Head, "nocommit")
	}
	report.Start = env.Now().UTC()
	store := env.store()
	dir, err := store.Create(runName(env.Now(), head, mode, spec.label))
	if err != nil {
		return schema.Report{}, port.RunDir{}, err
	}
	report.Name = dir.Name
	if err := store.Save(dir, report); err != nil {
		return schema.Report{}, port.RunDir{}, err
	}
	shown := func(path string) string {
		if rel, err := filepath.Rel(env.Dir, path); err == nil {
			return rel
		}
		return path
	}
	fmt.Fprintf(live, "%s: %d steps, %s, run %s\n", g.Name, len(g.Steps), modeText(mode, jobs), shown(dir.Path))
	if len(g.Steps) == 0 {
		report.Start, report.Status = env.Now().UTC(), schema.StatusUnaffected
	} else {
		runner := newStepRunner(env, spec.executor, dir)
		runner.keepTmp, runner.tui = spec.keepTmp, spec.ui == term.UITUI
		if spec.ui != term.UITUI {
			runner.tty = env.Terminal
		}
		if usesIsolation(g) {
			runner.prefix = projectPrefix(ctx, env)
		}
		if spec.cache != nil {
			writeOnly := !spec.cache.mode.Read
			if runner.cache, err = openCache(ctx, env, spec.cache, g, report, writeOnly, live, early); err != nil {
				return schema.Report{}, port.RunDir{}, err
			}
		}
		var output *taskOutput
		switch {
		case spec.ui != term.UITUI && !spec.asJSON:
			output = newTaskOutput(live, spec.logOrder, spec.logPrefix, runner.log)
		case spec.records != nil:
			output = newTaskOutput(&lockedWriter{w: io.Discard}, orderStream, false, runner.log)
		}
		if output != nil {
			output.rec = spec.records
		}
		lines := liveLines{inner: cacheObserver{inner: textreport.Live{W: live, Log: func(id string) string { return shown(runner.log(id)) }}, rc: runner.cache, w: live}, w: live, flag: spec.logs, per: perTaskLogs(g), served: runner.cache.plannedServed, servedNow: runner.cache.servedNow, key: runner.cache.keyOf, out: output, showHash: spec.showHash}
		s := sched.Scheduler{Now: env.Now, Observer: lines, Run: runner.run}
		opts := sched.Options{Jobs: jobs, FailFast: spec.failFast, Always: spec.always}
		var res sched.Result
		if spec.ui == term.UITUI {
			var tee sched.Observer
			if spec.records != nil {
				tee = outputObserver{out: output}
			}
			res = runInTerminal(ctx, env, s, g, opts, tee, live, liveOut(spec.asJSON, stdout, stderr), term.Config{Color: useColor(env), RunPath: shown(dir.Path), LogPath: runner.log, Shown: shown, Input: runner.input})
		} else {
			res = s.Execute(ctx, g, opts)
		}
		output.close()
		report.Start, report.WallMS, report.Status = res.Start.UTC(), res.Wall.Milliseconds(), res.Status
		runner.finish(res.Steps)
		var end gitState
		end.git, end.ok = env.Registry.Repo.Head(ctx, env.Dir)
		if report.Git != nil {
			report.Git.EndTree = endState(end.git)
		}
		report.Steps = res.Steps
		for i := range report.Steps {
			report.Steps[i].Affected = spec.affected[report.Steps[i].ID]
		}
		if err := runner.cache.commit(&report, end); err != nil {
			return schema.Report{}, port.RunDir{}, err
		}
		runner.cache.finish(report.Steps)
		report.Status = cachedStatus(report.Status, report.Steps)
	}
	if err := store.Save(dir, report); err != nil {
		return schema.Report{}, port.RunDir{}, err
	}
	if spec.summarize {
		fmt.Fprintf(live, "summary  %s\n", shown(filepath.Join(dir.Path, fs.ReportFile)))
	}
	if spec.asJSON {
		if err := env.Registry.reporter(true).Run(stdout, dir, report); err != nil {
			return schema.Report{}, port.RunDir{}, err
		}
		return report, dir, nil
	}
	if report.Status == schema.StatusUnaffected {
		fmt.Fprintf(live, "NOTHING AFFECTED: %s unaffected, none ran: shinsoku report %s\n", plural(len(report.Steps), "step"), dir.Name)
		return report, dir, nil
	}
	if report.Status == schema.StatusCached {
		fmt.Fprintf(live, "ALL CACHED: no step ran, every result was served from the cache%s: shinsoku report %s\n", countsText(report.Steps), dir.Name)
		return report, dir, nil
	}
	counts := countsText(report.Steps)
	fmt.Fprintf(live, "%s in %s%s: shinsoku report %s\n", strings.ToUpper(string(report.Status)), textDuration(report.WallMS), counts, dir.Name)
	return report, dir, nil
}

type liveLines struct {
	inner     sched.Observer
	w         io.Writer
	flag      string
	per       map[string]string
	served    func(id string) bool
	servedNow func(id string) bool
	key       func(id string) string
	out       *taskOutput
	showHash  bool
}

func (l liveLines) mode(id string) string {
	if l.flag != "" {
		return l.flag
	}
	return cmp.Or(l.per[id], logsFull)
}

func (l liveLines) Started(s port.Step) {
	switch l.mode(s.ID) {
	case logsFull:
		l.inner.Started(s)
		l.out.start(s.ID)
	case logsNewOnly:
		if !l.served(s.ID) {
			l.inner.Started(s)
			l.out.start(s.ID)
		}
	case logsErrorsOnly:
		if !l.showHash {
			return
		}
		if l.served(s.ID) {
			fmt.Fprintf(l.w, "%s: cache hit, replaying logs (no errors) %s\n", s.ID, cmp.Or(l.key(s.ID), "-"))
			return
		}
		fmt.Fprintf(l.w, "%s: cache miss, executing %s (only logging errors)\n", s.ID, cmp.Or(l.key(s.ID), "-"))
	}
}

func (l liveLines) shows(r schema.StepRun) bool {
	switch l.mode(r.ID) {
	case logsFull:
		return true
	case logsNewOnly:
		return !l.servedNow(r.ID)
	case logsErrorsOnly:
		return r.Status == schema.StatusFailed || r.Status == schema.StatusTimedOut
	}
	return false
}

func (l liveLines) Finished(r schema.StepRun) {
	l.out.finish(r.ID, l.shows(r))
	switch mode := l.mode(r.ID); {
	case mode == logsNone:
	case mode == logsErrorsOnly && (r.Status == schema.StatusPassed || r.Status == schema.StatusUnaffected):
	case mode == logsHashOnly && r.Status != schema.StatusFailed && r.Status != schema.StatusTimedOut:
		fmt.Fprintf(l.w, "hash     %s  %s\n", r.ID, cmp.Or(l.key(r.ID), "-"))
	default:
		l.inner.Finished(r)
	}
}

func reportCmd(env Env, args []string, stdout, stderr io.Writer) error {
	c, _ := findCommand("report")
	fs := flagSet(c)
	asJSON := fs.Bool("json", false, "")
	cwd := fs.String("cwd", "", "")
	positional, err := parseArgs(c, fs, args)
	if err != nil {
		return err
	}
	if env, err = env.at(*cwd); err != nil {
		return err
	}
	ref, err := oneOptional(positional, "run")
	if err != nil {
		return err
	}
	store := env.store()
	var (
		r   schema.Report
		dir port.RunDir
	)
	if ref == "" {
		r, dir, err = store.Latest()
	} else {
		r, dir, err = store.Load(ref)
	}
	if err != nil {
		return err
	}
	if r.Status == "" {
		return unfinished(dir.Name)
	}
	return env.Registry.reporter(*asJSON).Run(stdout, dir, r)
}

func unfinished(name string) error {
	return fmt.Errorf("run %s did not finish: it is still running, or shinsoku was stopped before it wrote the result", name)
}

var nonLabel = sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(`[^a-z0-9]+`) })

func runName(now time.Time, head string, mode schema.Mode, label string) string {
	name := fmt.Sprintf("%s-%s-%s", now.UTC().Format("20060102T150405Z"), head, mode)
	if l := strings.Trim(nonLabel().ReplaceAllString(strings.ToLower(label), "-"), "-"); l != "" {
		if len(l) > 40 {
			l = strings.TrimRight(l[:40], "-")
		}
		name += "-" + l
	}
	return name
}

func modeText(mode schema.Mode, jobs int) string {
	return fmt.Sprintf("%s, %d jobs", mode, jobs)
}

func textDuration(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	if d >= time.Minute {
		return d.Round(time.Second).String()
	}
	return d.Round(10 * time.Millisecond).String()
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func endState(end schema.Git) string {
	if end.Tree != "" {
		return end.Tree
	}
	return schema.Unhashable + cmp.Or(end.TreeError, "the repository could not be read")
}

type gitState struct {
	git schema.Git
	ok  bool
}

func perTaskLogs(g port.Gate) map[string]string {
	out := map[string]string{}
	for _, s := range g.Steps {
		if s.OutputLogs != "" {
			out[s.ID] = s.OutputLogs
		}
	}
	return out
}
