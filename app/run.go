package app

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/versatile-sh/shinsoku/cache/remote"
	"github.com/versatile-sh/shinsoku/core/cache"
	"github.com/versatile-sh/shinsoku/core/plan"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
	"github.com/versatile-sh/shinsoku/tui/term"
)

type runOptions struct {
	tasks      []string
	passArgs   []string
	gate       string
	dry        string
	graph      bool
	graphFile  string
	force      bool
	noCache    bool
	jobs       int
	failFast   bool
	always     bool
	only       bool
	filters    []string
	affected   bool
	outputLogs string
	envMode    string
	cache      string
	cacheDir   string
	sources    cache.Sources
	api        string
	token      string
	team       string
	signature  bool
	remoteWait time.Duration
	remote     *remote.Client
	logsFlag   bool
	summarize  bool
	label      string
	allowDirty bool
	keepTmp    bool
	asJSON     bool
	executor   string
	ui         string
	cwd        string
	globalDeps []string
	why        bool
	explain    bool
	against    string
	noInfer    bool
	workers    int
	parallel   bool
	jobsFlag   bool
	notices    []string
	profile    bool
	anon       bool
	profName   string
	logOrder   string
	logPrefix  string
	single     bool
	preflight  bool
	logOn      bool
	logFile    string
	uiFromEnv  bool
	otel       map[string]string
	given      remoteGiven
	env        envRest
}

type remoteGiven struct {
	cache     bool
	preflight bool
	signature bool
}

const (
	envLoose  = "loose"
	envStrict = "strict"
)

const minSignatureKey = 32

const (
	logsFull       = "full"
	logsErrorsOnly = "errors-only"
	logsNone       = "none"
	logsHashOnly   = "hash-only"
	logsNewOnly    = "new-only"
)

func parseRun(args []string, cpus int) (runOptions, error) {
	return parseRunEnv(args, cpus, noEnv)
}

func parseRunEnv(args []string, cpus int, lookup lookupFunc) (runOptions, error) {
	o := runOptions{}
	fs := flagSet(runCommand)
	otelFlags(fs, &o.otel)
	fs.Var(dryValue{mode: &o.dry}, "dry", "")
	fs.Var(dryValue{mode: &o.dry}, "dry-run", "")
	fs.Var(graphValue{on: &o.graph, file: &o.graphFile}, "graph", "")
	fs.BoolVar(&o.force, "force", false, "")
	fs.BoolVar(&o.noCache, "no-cache", false, "")
	jobs := defaultConcurrency(cpus)
	fs.StringVar(&jobs, "concurrency", jobs, "")
	fs.StringVar(&jobs, "jobs", jobs, "")
	fs.Var(continueValue{failFast: &o.failFast, always: &o.always}, "continue", "")
	fs.BoolVar(&o.failFast, "fail-fast", false, "")
	fs.BoolVar(&o.only, "only", false, "")
	filterFlag(fs, &o.filters)
	fs.BoolVar(&o.affected, "affected", false, "")
	fs.StringVar(&o.outputLogs, "output-logs", logsFull, "")
	fs.StringVar(&o.envMode, "env-mode", "", "")
	fs.StringVar(&o.cache, "cache", "local:rw", "")
	fs.StringVar(&o.cacheDir, "cache-dir", "", "")
	fs.StringVar(&o.api, "api", "", "")
	fs.StringVar(&o.token, "token", "", "")
	fs.StringVar(&o.team, "team", "", "")
	fs.BoolVar(&o.signature, "signature", false, "")
	fs.DurationVar(&o.remoteWait, "remote-timeout", 0, "")
	fs.BoolVar(&o.summarize, "summarize", false, "")
	fs.BoolVar(&o.why, "why", false, "")
	fs.StringVar(&o.gate, "gate", "", "")
	fs.StringVar(&o.label, "label", "", "")
	fs.BoolVar(&o.allowDirty, "allow-dirty", false, "")
	fs.BoolVar(&o.keepTmp, "keep-tmp", false, "")
	fs.BoolVar(&o.asJSON, "json", false, "")
	fs.StringVar(&o.executor, "executor", "local", "")
	fs.StringVar(&o.ui, "ui", "", "")
	fs.StringVar(&o.cwd, "cwd", "", "")
	fs.Var(filterValue{list: &o.globalDeps}, "global-deps", "")
	infer := true
	fs.BoolVar(&infer, "framework-inference", true, "")
	fs.IntVar(&o.workers, "cache-workers", defaultCacheWorkers, "")
	fs.BoolVar(&o.parallel, "parallel", false, "")
	var daemon, noDaemon, remoteOnly bool
	fs.BoolVar(&daemon, "daemon", false, "")
	fs.BoolVar(&noDaemon, "no-daemon", false, "")
	fs.BoolVar(&remoteOnly, "remote-only", false, "")
	seconds := 0
	fs.IntVar(&seconds, "remote-cache-timeout", 0, "")
	var anonName string
	fs.Var(graphValue{on: &o.profile, file: &o.profName}, "profile", "")
	fs.Var(graphValue{on: &o.anon, file: &anonName}, "anon-profile", "")
	fs.StringVar(&o.logOrder, "log-order", "", "")
	fs.StringVar(&o.logPrefix, "log-prefix", prefixAuto, "")
	fs.BoolVar(&o.single, "single-package", false, "")
	fs.BoolVar(&o.preflight, "preflight", false, "")
	fs.Var(graphValue{on: &o.logOn, file: &o.logFile}, "log-file", "")
	tasks, rest, err := parseArgsRest(runCommand, fs, args)
	cli := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { cli[f.Name] = true })
	if err != nil {
		return runOptions{}, err
	}
	fromEnv, err := applyEnvFlags(fs, cli, lookup, cpus)
	if err != nil {
		return runOptions{}, err
	}
	if o.env, err = readEnvRest(lookup, cli); err != nil {
		return runOptions{}, err
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	o.uiFromEnv, o.summarize = fromEnv["ui"], o.summarize || o.env.summarize
	o.given = remoteGiven{cache: set["cache"] || set["remote-only"], preflight: set["preflight"], signature: set["signature"]}
	o.tasks, o.passArgs = tasks, rest
	o.logsFlag, o.jobsFlag, o.noInfer = set["output-logs"], set["concurrency"] || set["jobs"], !infer
	if o.profile && o.anon {
		return runOptions{}, badUsage("--profile and --anon-profile write the same files: give one of them")
	}
	if o.anon {
		o.profile, o.profName = true, anonName
	}
	if o.profName != "" && !filepath.IsAbs(o.profName) && !filepath.IsLocal(o.profName) {
		return runOptions{}, badUsage(fmt.Sprintf("--profile=%s leaves the profile folder (fix: a plain name, kept under .shinsoku/profiles, or an absolute path)", o.profName))
	}
	if o.jobs, err = concurrency(jobs, cpus); err != nil {
		return runOptions{}, err
	}
	if err := o.deprecated(set, remoteOnly, seconds); err != nil {
		return runOptions{}, err
	}
	if o.sources, err = cache.ParseSources(o.cache); err != nil {
		return runOptions{}, badUsage(err.Error() + " (use local and remote with rw, r, w or nothing, for example --cache=local:r)")
	}
	if o.env.readOnly {
		o.sources.Remote.Write = false
	}
	if o.dry != "" && o.asJSON {
		o.dry = "json"
	}
	if !set["log-file"] && o.env.logFile != "" {
		o.logOn, o.logFile = true, o.env.logFile
	}
	return o, o.check()
}

const defaultCacheWorkers = 10

func (o *runOptions) deprecated(set map[string]bool, remoteOnly bool, seconds int) error {
	switch {
	case set["remote-only"] && set["cache"]:
		return badUsage("--remote-only is --cache=local:,remote:rw: give one of them")
	case set["remote-cache-timeout"] && set["remote-timeout"]:
		return badUsage("--remote-cache-timeout and --remote-timeout set the same bound: give one of them")
	case set["remote-cache-timeout"] && seconds < 1:
		return badUsage(fmt.Sprintf("--remote-cache-timeout %d: give a whole number of seconds of at least 1", seconds))
	case o.workers < 1:
		return badUsage(fmt.Sprintf("--cache-workers %d: give a whole number of at least 1", o.workers))
	}
	if set["remote-cache-timeout"] {
		o.remoteWait = time.Duration(seconds) * time.Second
	}
	if remoteOnly {
		o.cache = "local:,remote:rw"
		o.notices = append(o.notices, "--remote-only is deprecated and will be removed: use --cache=local:,remote:rw")
	}
	if o.parallel {
		o.notices = append(o.notices, "--parallel is deprecated and will be removed: it ignores the task graph and --concurrency; declare needs, persistent and with instead")
	}
	for _, name := range []string{"daemon", "no-daemon"} {
		if set[name] {
			o.notices = append(o.notices, "--"+name+" is deprecated and ignored: run uses no daemon")
		}
	}
	return nil
}

func (o runOptions) explicitLogs() string {
	if o.logsFlag {
		return o.outputLogs
	}
	return ""
}

func validLogs(mode string) bool {
	return slices.Contains([]string{logsFull, logsHashOnly, logsNewOnly, logsErrorsOnly, logsNone}, mode)
}

func (o runOptions) check() error {
	switch {
	case !validLogs(o.outputLogs):
		return badUsage(fmt.Sprintf("--output-logs %q: use full, hash-only, new-only, errors-only or none", o.outputLogs))
	case o.envMode != "" && o.envMode != envLoose && o.envMode != envStrict:
		return badUsage(fmt.Sprintf("--env-mode %q: use loose or strict", o.envMode))
	case o.logOrder != "" && o.logOrder != orderAuto && o.logOrder != orderStream && o.logOrder != orderGrouped:
		return badUsage(fmt.Sprintf("--log-order %q: use stream, grouped or auto", o.logOrder))
	case o.logPrefix != prefixAuto && o.logPrefix != prefixTask && o.logPrefix != prefixNone:
		return badUsage(fmt.Sprintf("--log-prefix %q: use task, none or auto", o.logPrefix))
	case o.ui != "" && o.ui != term.UIStream && o.ui != term.UITUI:
		return badUsage(fmt.Sprintf("--ui %q: use tui or stream", o.ui))
	case o.graph && o.dry != "":
		return badUsage("--graph prints the task graph and --dry the plan: use one of them")
	case o.only && len(o.tasks) == 0:
		return badUsage("--only runs the tasks named without the tasks they need: name at least one task")
	case o.single && (len(o.filters) > 0 || o.affected):
		return badUsage("--single-package reads the repository as one package, so --filter and --affected have no packages to choose (fix: drop one of them)")
	case len(o.passArgs) > 0 && len(o.tasks) == 0:
		return badUsage("the arguments after -- go to the tasks named on the command line: name at least one task")
	}
	for _, t := range o.tasks {
		if strings.HasPrefix(t, "-") {
			return badUsage(fmt.Sprintf("%q looks like a flag after a task name; it is not one of shinsoku run (see shinsoku run --help)", t))
		}
	}
	return nil
}

func (env Env) at(cwd string) (Env, error) {
	if cwd == "" {
		return env, nil
	}
	dir := cwd
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(env.Dir, dir)
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return Env{}, badUsage(fmt.Sprintf("--cwd %q is not a directory", cwd))
	}
	env.Dir = filepath.Clean(dir)
	return env, nil
}

func runCmd(ctx context.Context, env Env, args []string, stdout, stderr io.Writer) (err error) {
	o, err := parseRunEnv(args, env.CPUs, env.lookup)
	if err != nil {
		return err
	}
	if env, err = env.at(o.cwd); err != nil {
		return err
	}
	if o.dry == "" && !o.graph {
		var records *recordLog
		if records, stdout, stderr, err = o.openRecords(env, stdout, stderr); err != nil {
			return err
		}
		if records != nil {
			defer func() {
				flushRecords(stdout, stderr)
				if err != nil && !errors.Is(err, errFailed) {
					records.add(recordSource, levelError, err.Error())
				}
				err = errors.Join(err, records.close())
			}()
			return runRecorded(ctx, env, o, records, stdout, stderr)
		}
	}
	return runRecorded(ctx, env, o, nil, stdout, stderr)
}

func (o runOptions) openRecords(env Env, stdout, stderr io.Writer) (*recordLog, io.Writer, io.Writer, error) {
	if !o.asJSON && !o.logOn {
		return nil, stdout, stderr, nil
	}
	var ndjson io.Writer
	if o.asJSON {
		ndjson = &lockedWriter{w: stdout}
	}
	records, err := openRecordLog(env, ndjson, o.logFile, o.logOn)
	if err != nil {
		return nil, stdout, stderr, err
	}
	if o.asJSON {
		return records, &recordWriter{log: records, level: levelInfo}, &recordWriter{log: records, level: levelWarn}, nil
	}
	return records, &recordWriter{log: records, level: levelInfo, echo: stdout}, &recordWriter{log: records, level: levelWarn, echo: stderr}, nil
}

func flushRecords(writers ...io.Writer) {
	for _, w := range writers {
		if r, ok := w.(*recordWriter); ok {
			r.flush()
		}
	}
}

func runRecorded(ctx context.Context, env Env, o runOptions, records *recordLog, stdout, stderr io.Writer) error {
	env.SinglePackage = o.single
	order, err := env.logOrder(o.logOrder)
	if err != nil {
		return err
	}
	rec := startRecording(env, o)
	stdout, stderr = rec.tee(stdout, stderr)
	for _, n := range o.notices {
		fmt.Fprintf(stderr, "shinsoku: %s\n", n)
	}
	cfg, err := loadConfig(env)
	if err != nil {
		return err
	}
	for _, n := range cfg.Notices {
		fmt.Fprintf(stderr, "shinsoku: %s\n", n)
	}
	if cfg.AgentGuidance {
		if err := writeAgentGuidance(env.Dir); err != nil {
			fmt.Fprintf(stderr, "shinsoku: agentGuidance: %v\n", err)
		}
	}
	o = o.withRemote(env, cfg.Remote, stderr)
	g, err := pickGate(cfg, o.gate)
	if err != nil {
		return err
	}
	otelCfg, err := resolveOtel(cfg.Otel, o.otel, env.lookup)
	if err != nil {
		return err
	}
	token := ""
	if o.remote != nil {
		token = o.remote.Token
	}
	exporter, err := newOtelExport(otelCfg, token, env.Registry.HTTP)
	var off otelOffError
	switch {
	case errors.As(err, &off) && off.why != "":
		fmt.Fprintf(stderr, "shinsoku: %s\n", off.why)
	case err != nil && !errors.As(err, &off):
		return err
	}
	if g.Future.LongerSignatureKey && o.remote != nil && o.remote.SignKey != nil && len(o.remote.SignKey) < minSignatureKey {
		return badUsage(fmt.Sprintf("futureFlags.longerSignatureKey needs a remote cache signature key of at least %d bytes, and it has %d (fix: a longer SHINSOKU_REMOTE_CACHE_SIGNATURE_KEY)", minSignatureKey, len(o.remote.SignKey)))
	}
	if o, err = o.withConfigJobs(g, env.CPUs); err != nil {
		return err
	}
	g = withEnvMode(withArgs(withRunGraph(g, o), o), o.envMode, env.Dir, !o.noInfer)
	scoped, why, err := scopeFiltered(ctx, env, g, cfg, o, stderr)
	if err != nil {
		return err
	}
	env.logPlan(stderr, scoped, envModeOf(o.envMode, g))
	if o.parallel {
		o.jobs = max(1, len(scoped.Steps))
	}
	if o.graph {
		return graphRun(ctx, env, scoped, o.graphFile, stdout)
	}
	cached := newCacheSpec(g, o)
	if cached != nil {
		cached.perms = g.Future.HashFilePermissions
	}
	if o.explain {
		return explainRun(ctx, env, scoped, cached, o, stdout, stderr)
	}
	var prof *profiler
	if o.profile && o.dry == "" {
		prof = &profiler{origin: env.Now(), now: env.Now}
		if cached != nil {
			cached.prof = prof
		}
	}
	if o.dry != "" {
		if o.profile {
			fmt.Fprintln(stderr, "shinsoku: --dry runs no task, so --profile writes nothing")
		}
		return dryRun(ctx, env, scoped, cached, o, stdout, stderr)
	}
	if n := plan.Persistent(scoped); n > o.jobs {
		return badUsage(fmt.Sprintf("--concurrency %d is below the %d persistent tasks selected: they run together until Ctrl-C (fix: --concurrency %d or more)", o.jobs, n, n))
	}
	executor, ok := env.Registry.Executors[o.executor]
	if !ok {
		return badUsage(fmt.Sprintf("unknown executor %q, known: %s", o.executor, strings.Join(slices.Sorted(maps.Keys(env.Registry.Executors)), ", ")))
	}
	scoped, mfe, err := withMicrofrontends(env, scoped, stderr)
	if err != nil {
		return err
	}
	stopProxy, err := startMicrofrontends(ctx, mfe, stderr)
	if err != nil {
		return err
	}
	defer stopProxy()
	spec := runSpec{
		gate: scoped, jobs: o.jobs, failFast: o.failFast, always: o.always, keepTmp: o.keepTmp, label: o.label, asJSON: o.asJSON && records == nil,
		allowDirty: o.allowDirty, executor: executor, logs: o.explicitLogs(), summarize: o.summarize, cache: cached, affected: why,
		records: records, showHash: g.Future.ErrorsOnlyShowHash,
	}
	spec.ui = chooseUI(env, o, cfg, stderr)
	spec.logOrder, spec.logPrefix = order, o.logPrefix != prefixNone
	report, dir, err := execute(ctx, env, spec, stdout, stderr)
	if err != nil {
		return err
	}
	if prof != nil {
		base, err := prof.write(env.Dir, o.profName, report, o.anon)
		if err != nil {
			return fmt.Errorf("profile: %w", err)
		}
		fmt.Fprintf(stderr, "profile: %s.json (trace events) and %s.md\n", base, base)
	}
	var failed error
	if !report.Succeeded() {
		failed = highestExit(report)
	}
	if exporter != nil && o.dry == "" {
		code := 0
		var te taskExitError
		if errors.As(failed, &te) {
			code = te.code
		}
		exporter.send(ctx, report, code, stderr)
	}
	if failed != nil {
		return failed
	}
	rec.keep(env, spec, report, dir)
	return nil
}

func (o runOptions) withConfigJobs(g port.Gate, cpus int) (runOptions, error) {
	if o.jobsFlag || g.Concurrency == "" {
		return o, nil
	}
	n, err := concurrency(g.Concurrency, cpus)
	if err != nil {
		return o, badUsage(fmt.Sprintf("concurrency of the configuration: %s", strings.TrimPrefix(err.Error(), "--concurrency ")))
	}
	o.jobs = n
	return o, nil
}

func withRunGraph(g port.Gate, o runOptions) port.Gate {
	if len(o.globalDeps) > 0 {
		g.Always = slices.Concat(g.Always, o.globalDeps)
	}
	if o.parallel {
		g.Steps = slices.Clone(g.Steps)
		for i := range g.Steps {
			g.Steps[i].Needs = nil
		}
	}
	return g
}

func envModeOf(flagMode string, g port.Gate) string {
	return cmp.Or(flagMode, g.EnvMode, envLoose)
}

func withEnvMode(g port.Gate, flagMode, root string, infer bool) port.Gate {
	strict := envModeOf(flagMode, g) == envStrict
	if !strict && !infer {
		return g
	}
	g.Steps = slices.Clone(g.Steps)
	for i := range g.Steps {
		g.Steps[i].EnvStrict = strict
		if infer {
			g.Steps[i].Declared = slices.Concat(inferredEnv(filepath.Join(root, g.Steps[i].Dir)), g.Steps[i].Declared)
		}
	}
	return g
}

func withArgs(g port.Gate, o runOptions) port.Gate {
	if len(o.passArgs) == 0 {
		return g
	}
	named := map[string]bool{}
	for _, t := range o.tasks {
		for _, id := range plan.Named(g, t) {
			named[id] = true
		}
	}
	g.Steps = slices.Clone(g.Steps)
	for i, s := range g.Steps {
		if named[s.ID] {
			g.Steps[i] = plan.WithArgs(s, o.passArgs)
		}
	}
	return g
}

func scope(g port.Gate, cfg port.Config, o runOptions) (port.Gate, error) {
	var named []string
	for _, t := range o.tasks {
		if err := knownTask(g, cfg, t); err != nil {
			return port.Gate{}, err
		}
		named = append(named, plan.Named(g, t)...)
	}
	switch {
	case len(o.tasks) == 0:
		return g, nil
	case o.only:
		return plan.Only(g, named)
	default:
		return plan.Select(g, named)
	}
}

func knownTask(g port.Gate, cfg port.Config, task string) error {
	if len(plan.Named(g, task)) > 0 {
		return nil
	}
	if slices.ContainsFunc(cfg.Gates, func(other port.Gate) bool { return other.Name == task }) {
		return badUsage(fmt.Sprintf("%q is a gate, not a task of gate %s (fix: --gate %s)", task, g.Name, task))
	}
	return usageError{msg: fmt.Sprintf("no task %q in gate %s: use one of %s", task, g.Name, strings.Join(ids(g), ", ")), task: task}
}

func dryRun(ctx context.Context, env Env, g port.Gate, cached *cacheSpec, o runOptions, stdout, stderr io.Writer) error {
	asJSON := o.dry == "json"
	view := port.PlanView{Gate: g.Name}
	if len(g.Steps) > 0 {
		view.Waves = plan.Waves(g)
		if cached != nil {
			var err error
			if view.Cache, err = planCache(ctx, env, cached, g, !cached.mode.Read, stderr); err != nil {
				return err
			}
		}
	}
	return env.Registry.reporter(asJSON).Plan(stdout, view)
}

type taskExitError struct{ code int }

func (taskExitError) Error() string { return errFailed.Error() }

func (taskExitError) Is(target error) bool { return target == errFailed }

func highestExit(r schema.Report) error {
	code := ExitFail
	for _, s := range r.Steps {
		if s.Status == schema.StatusFailed && s.ExitCode > code {
			code = s.ExitCode
		}
	}
	return taskExitError{code: code}
}
