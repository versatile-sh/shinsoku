package app

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/core/cache"
)

func TestRunFlagsMapToOneSpec(t *testing.T) {
	const cpus = 8
	base := runOptions{jobs: 4, outputLogs: logsFull, executor: "local", cache: "local:rw", sources: cache.DefaultSources, workers: defaultCacheWorkers, logPrefix: prefixAuto}
	with := func(edit func(*runOptions)) runOptions {
		o := base
		edit(&o)
		return o
	}
	cases := map[string]struct {
		args []string
		want runOptions
	}{
		"no flags":            {nil, base},
		"tasks":               {[]string{"lint", "test"}, with(func(o *runOptions) { o.tasks = []string{"lint", "test"} })},
		"dry":                 {[]string{"--dry"}, with(func(o *runOptions) { o.dry = "text" })},
		"dry-run":             {[]string{"--dry-run"}, with(func(o *runOptions) { o.dry = "text" })},
		"dry=json":            {[]string{"--dry=json"}, with(func(o *runOptions) { o.dry = "json" })},
		"dry with --json":     {[]string{"--dry", "--json"}, with(func(o *runOptions) { o.dry, o.asJSON = "json", true })},
		"force":               {[]string{"--force"}, with(func(o *runOptions) { o.force = true })},
		"no-cache":            {[]string{"--no-cache"}, with(func(o *runOptions) { o.noCache = true })},
		"concurrency":         {[]string{"--concurrency", "3"}, with(func(o *runOptions) { o.jobs, o.jobsFlag = 3, true })},
		"concurrency percent": {[]string{"--concurrency=25%"}, with(func(o *runOptions) { o.jobs, o.jobsFlag = 2, true })},
		"concurrency 1":       {[]string{"--concurrency", "1"}, with(func(o *runOptions) { o.jobs, o.jobsFlag = 1, true })},
		"jobs alias":          {[]string{"--jobs", "6"}, with(func(o *runOptions) { o.jobs, o.jobsFlag = 6, true })},
		"global-deps":         {[]string{"--global-deps", ".env", "--global-deps=*.lock"}, with(func(o *runOptions) { o.globalDeps = []string{".env", "*.lock"} })},
		"no inference":        {[]string{"--framework-inference=false"}, with(func(o *runOptions) { o.noInfer = true })},
		"cache-workers":       {[]string{"--cache-workers", "4"}, with(func(o *runOptions) { o.workers = 4 })},
		"remote timeout":      {[]string{"--remote-cache-timeout=60"}, with(func(o *runOptions) { o.remoteWait = time.Minute })},
		"remote-only": {[]string{"--remote-only"}, with(func(o *runOptions) {
			o.cache, o.sources, o.given.cache = "local:,remote:rw", cache.Sources{Remote: cache.Access{Read: true, Write: true}}, true
			o.notices = []string{"--remote-only is deprecated and will be removed: use --cache=local:,remote:rw"}
		})},
		"parallel": {[]string{"--parallel"}, with(func(o *runOptions) {
			o.parallel = true
			o.notices = []string{"--parallel is deprecated and will be removed: it ignores the task graph and --concurrency; declare needs, persistent and with instead"}
		})},
		"daemon flags": {[]string{"--daemon", "--no-daemon"}, with(func(o *runOptions) {
			o.notices = []string{"--daemon is deprecated and ignored: run uses no daemon", "--no-daemon is deprecated and ignored: run uses no daemon"}
		})},
		"continue":           {[]string{"--continue"}, base},
		"continue=true":      {[]string{"--continue=true"}, base},
		"continue=deps":      {[]string{"--continue=dependencies-successful"}, base},
		"continue=false":     {[]string{"--continue=false"}, with(func(o *runOptions) { o.failFast = true })},
		"continue=never":     {[]string{"--continue=never"}, with(func(o *runOptions) { o.failFast = true })},
		"continue=always":    {[]string{"--continue=always"}, with(func(o *runOptions) { o.always = true })},
		"last continue wins": {[]string{"--continue=always", "--continue=false"}, with(func(o *runOptions) { o.failFast = true })},
		"fail-fast alias":    {[]string{"--fail-fast"}, with(func(o *runOptions) { o.failFast = true })},
		"only":               {[]string{"--only", "test"}, with(func(o *runOptions) { o.only, o.tasks = true, []string{"test"} })},
		"cache read-only": {[]string{"--cache=local:r"}, with(func(o *runOptions) {
			o.cache, o.sources, o.given.cache = "local:r", cache.Sources{Local: cache.Access{Read: true}}, true
		})},
		"cache off":        {[]string{"--cache="}, with(func(o *runOptions) { o.cache, o.sources, o.given.cache = "", cache.Sources{}, true })},
		"cache dir":        {[]string{"--cache-dir", "c"}, with(func(o *runOptions) { o.cacheDir = "c" })},
		"output-logs":      {[]string{"--output-logs=errors-only"}, with(func(o *runOptions) { o.outputLogs, o.logsFlag = logsErrorsOnly, true })},
		"output-logs none": {[]string{"--output-logs", "none"}, with(func(o *runOptions) { o.outputLogs, o.logsFlag = logsNone, true })},
		"summarize":        {[]string{"--summarize"}, with(func(o *runOptions) { o.summarize = true })},
		"graph":            {[]string{"--graph"}, with(func(o *runOptions) { o.graph = true })},
		"graph file":       {[]string{"--graph=out.mmd"}, with(func(o *runOptions) { o.graph, o.graphFile = true, "out.mmd" })},
		"ui":               {[]string{"--ui", "stream"}, with(func(o *runOptions) { o.ui = "stream" })},
		"cwd":              {[]string{"--cwd", "sub"}, with(func(o *runOptions) { o.cwd = "sub" })},
		"gate":             {[]string{"--gate", "ci"}, with(func(o *runOptions) { o.gate = "ci" })},
		"log-order":        {[]string{"--log-order=grouped"}, with(func(o *runOptions) { o.logOrder = orderGrouped })},
		"log-prefix":       {[]string{"--log-prefix", "none"}, with(func(o *runOptions) { o.logPrefix = prefixNone })},
		"profile":          {[]string{"--profile"}, with(func(o *runOptions) { o.profile = true })},
		"profile name":     {[]string{"--profile=p"}, with(func(o *runOptions) { o.profile, o.profName = true, "p" })},
		"anon-profile":     {[]string{"--anon-profile=a"}, with(func(o *runOptions) { o.profile, o.anon, o.profName = true, true, "a" })},
		"kept flags": {[]string{"--label", "x", "--allow-dirty", "--keep-tmp", "--json", "--executor", "e"}, with(func(o *runOptions) {
			o.label, o.allowDirty, o.keepTmp, o.asJSON, o.executor = "x", true, true, true, "e"
		})},
		"flags after tasks": {[]string{"test", "--force"}, with(func(o *runOptions) { o.tasks, o.force = []string{"test"}, true })},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := parseRun(c.args, cpus)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got  %+v\nwant %+v", got, c.want)
			}
		})
	}
}

func TestRunFlagsThatCannotGoTogetherAreUsageErrors(t *testing.T) {
	cases := map[string]struct {
		args []string
		want string
	}{
		"only without tasks": {[]string{"--only"}, "name at least one task"},
		"bad output-logs":    {[]string{"--output-logs", "some"}, `--output-logs "some"`},
		"bad concurrency":    {[]string{"--concurrency", "0"}, `--concurrency "0"`},
		"bad percent":        {[]string{"--concurrency", "x%"}, "a percentage must be above 0"},
		"bad continue":       {[]string{"--continue=sometimes"}, "--continue takes true, false, never"},
		"bad dry":            {[]string{"--dry=yaml"}, "--dry takes text or json"},
		"unknown flag":       {[]string{"--banana"}, "see shinsoku run --help"},
		"remote-only cache":  {[]string{"--remote-only", "--cache=local:rw"}, "give one of them"},
		"two timeouts":       {[]string{"--remote-cache-timeout=5", "--remote-timeout=5s"}, "give one of them"},
		"zero timeout":       {[]string{"--remote-cache-timeout=0"}, "--remote-cache-timeout 0"},
		"zero workers":       {[]string{"--cache-workers=0"}, "--cache-workers 0"},
		"two profiles":       {[]string{"--profile", "--anon-profile"}, "give one of them"},
		"graph and dry":      {[]string{"--graph", "--dry"}, "use one of them"},
		"bad ui":             {[]string{"--ui", "web"}, `--ui "web"`},
		"bad log-order":      {[]string{"--log-order", "random"}, `--log-order "random": use stream, grouped or auto`},
		"bad log-prefix":     {[]string{"--log-prefix=pkg"}, `--log-prefix "pkg": use task, none or auto`},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := parseRun(c.args, 8)
			var u usageError
			if !errors.As(err, &u) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want a usage error with %q", err, c.want)
			}
		})
	}
}
