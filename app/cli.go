package app

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"
)

type option struct {
	names []string
	arg   string
	help  string
}

type command struct {
	name    string
	args    string
	summary string
	about   string
	options []option
}

var errHelp = errors.New("help printed")

var cwdOption = option{[]string{"cwd"}, "<dir>", "run as if started in <dir>: the configuration and .shinsoku/ are read from there"}

var gateOption = option{[]string{"gate"}, "<name>", "the gate of shinsoku.yml to use: default the only one, or the one named check"}

var runCommand = command{
	name: "run", args: "[task...]",
	summary: "Run the check: every task, or the tasks named and the tasks they depend on.",
	about: "A task is a step id of the configuration; shinsoku <task...> is short for shinsoku run <task...>.\n" +
		"Arguments after -- are appended to the command of each task named, not of the tasks they need, and change its key.\n" +
		"A run is kept under .shinsoku/runs/<name>/ with report.json and one log per step. In the stream view each line a task\n" +
		"writes is also printed, prefixed <package>:<task>: (or <step>: ), between the lines that say when it starts and ends.",
	options: []option{
		{[]string{"dry", "dry-run"}, "[=json]", "print the plan (waves, and the cache when one is configured) instead of running it"},
		{[]string{"graph"}, "[=file]", "print the task graph of the named tasks instead of running: DOT on stdout, or written to a file\nending in .dot, .mmd (or .mermaid), .json, .svg or .html (a self-contained page)"},
		{[]string{"force"}, "", "read no cached result: every task runs; passing results are still stored (or TURBO_FORCE=true)"},
		{[]string{"no-cache"}, "", "neither read nor store cached results"},
		{[]string{"env-mode"}, "<loose|strict>", "strict (default for shinsoku.json and turbo.json) gives a task only the base (PATH, HOME, TMP and the like)\nand the env and passThroughEnv it declares; loose (shinsoku.yml) gives it every variable;\nboth hash only the declared env (or TURBO_ENV_MODE)"},
		{[]string{"cache"}, "<local:rw,remote:r>", "what the cache may do, per source: local and remote take rw, r, w or nothing (default local:rw);\n--cache= turns the cache off; remote needs --api (see below) (or TURBO_CACHE; TURBO_REMOTE_ONLY=true is local:,remote:rw;\nTURBO_REMOTE_CACHE_READ_ONLY=true drops remote writes)"},
		{[]string{"api"}, "<url>", "remote cache API, Turborepo compatible (or SHINSOKU_API, TURBO_API); remote is ignored with a warning when it is not set"},
		{[]string{"token"}, "<token>", "Bearer token of the remote cache (or SHINSOKU_TOKEN, TURBO_TOKEN); never printed"},
		{[]string{"team"}, "<id|slug>", "team of the remote cache: an id starting team_ is sent as teamId, anything else as slug (or SHINSOKU_TEAM, TURBO_TEAM)"},
		{[]string{"signature"}, "", "sign uploads and require a valid tag on downloads, with the key in SHINSOKU_REMOTE_CACHE_SIGNATURE_KEY or TURBO_REMOTE_CACHE_SIGNATURE_KEY"},
		{[]string{"remote-timeout"}, "<duration>", "bound of every remote request (default 30s); a remote failure never fails the run"},
		{[]string{"remote-cache-timeout"}, "<seconds>", "the same bound in whole seconds (or TURBO_REMOTE_CACHE_TIMEOUT; TURBO_REMOTE_CACHE_UPLOAD_TIMEOUT bounds uploads)"},
		{[]string{"preflight"}, "", "send an OPTIONS request before each remote cache request and follow its Location and redirects;\nthe token goes only where the preflight allows Authorization (or TURBO_PREFLIGHT=true)"},
		{[]string{"remote-only"}, "", "deprecated: same as --cache=local:,remote:rw"},
		{[]string{"cache-workers"}, "<n>", "cache restores and stores running at once (default 10)"},
		{[]string{"global-deps"}, "<glob>", "files that reach every task's key and every package for --affected, as globalDependencies; repeatable"},
		{[]string{"framework-inference"}, "[=false]", "declare the public variable prefixes of a task's framework, so the key hashes them (default true)"},
		cacheDirRunOption,
		{[]string{"concurrency", "jobs"}, "<n|N%>", "tasks running at once (default half the CPUs, or concurrency in the configuration); 1 runs one at a time\n(or TURBO_CONCURRENCY, which wins over the configuration)"},
		{[]string{"single-package"}, "", "read the repository as one package: a task without command runs the root package.json script of its\nname and is named without a package, even when package.json names workspaces (a project with a package.json and\nno workspaces is read this way without the flag)"},
		{[]string{"parallel"}, "", "deprecated: run the tasks selected at once, ignoring their needs and --concurrency"},
		{[]string{"daemon", "no-daemon"}, "", "deprecated and ignored"},
		{[]string{"continue"}, "[=false]", "keep going after a failure, skipping only the tasks that need it (default true, also dependencies-successful);\n--continue=false (or never) stops everything at the first failure; --continue=always runs even the tasks whose needs failed"},
		{[]string{"fail-fast"}, "", "same as --continue=false"},
		{[]string{"only"}, "", "run only the tasks named, not the tasks they depend on"},
		filterOption,
		affectedOption,
		{[]string{"output-logs"}, "<mode>", "what a task shows: full (its output, cached output replayed, its start and end), hash-only (one line with the key),\nnew-only (output only of tasks that ran, not of those served from the cache), errors-only (output and end of tasks that\nfailed), none; a task may set outputLogs, and the flag wins"},
		{[]string{"log-order"}, "<stream|grouped|auto>", "stream prints each output line as it comes; grouped prints a task's output together when it ends;\nauto (default) is grouped when CI is set, else stream (or TURBO_LOG_ORDER); the TUI ignores it"},
		{[]string{"log-prefix"}, "<task|none|auto>", "task and auto (default) put <package>:<task>: before each output line; none prints the lines bare"},
		{[]string{"ui"}, "<tui|stream>", "what the run shows: tui, an interactive view of the tasks and their logs (default on a terminal), or stream, the start and\nend lines (default when stdout is not a terminal or CI is set); tui on a non-terminal falls back to stream with one warning;\nshinsoku.yml and shinsoku.json may set it as ui; TURBO_UI=true or false wins over the file"},
		{[]string{"summarize"}, "", "print the path of the run summary, report.json, which every run writes (or TURBO_RUN_SUMMARY=true, TURBO_LOG_FILE=true)"},
		{[]string{"log-file"}, "[=path]", "also write every record of --json to a file under the project, a JSON array kept valid after each record,\nowner-only (0600); default .shinsoku/logs/<UTC time>.json (or TURBO_LOG_FILE=<path>)"},
		{[]string{"experimental-otel-enabled"}, "[=false]", "export the run's metrics over OTLP http/protobuf when it ends (or TURBO_EXPERIMENTAL_OTEL_ENABLED);\nan export failure is printed and never fails the run"},
		{[]string{"experimental-otel-endpoint"}, "<https url>", "the collector, posted to <url>/v1/metrics when the URL has no path (or TURBO_EXPERIMENTAL_OTEL_ENDPOINT)"},
		{[]string{"experimental-otel-protocol"}, "<http/protobuf>", "the OTLP protocol; grpc exports nothing and prints the fix (or TURBO_EXPERIMENTAL_OTEL_PROTOCOL)"},
		{[]string{"experimental-otel-header"}, "<k=v,...>", "headers sent with the export, never printed; repeatable (or TURBO_EXPERIMENTAL_OTEL_HEADERS)"},
		{[]string{"experimental-otel-resource"}, "<k=v,...>", "resource attributes of the export; repeatable (or TURBO_EXPERIMENTAL_OTEL_RESOURCE)"},
		{[]string{"experimental-otel-timeout-ms", "experimental-otel-interval-ms"}, "<ms>", "bound of the export (default 10000) and the export interval, kept for parity: a run exports once"},
		{[]string{"experimental-otel-metrics-run-summary", "experimental-otel-metrics-task-details"}, "[=bool]", "send the run metrics (default true) and the per-task metrics (default false)"},
		{[]string{"experimental-otel-use-remote-cache-token"}, "[=bool]", "send the remote cache token as the Bearer authorization of the export"},
		{[]string{"profile"}, "[=name]", "write <name>.json, a Chrome trace of each task's hash, cache read, execute and cache write, and <name>.md,\na summary table, under .shinsoku/profiles unless the name is absolute (default profile-<UTC time>; nothing with --dry)"},
		{[]string{"anon-profile"}, "[=name]", "the same with task names replaced by task-1, task-2...; no paths, commands or variables are written either way"},
		gateOption,
		{[]string{"why"}, "", "print, for each task that misses the cache, the first key components that changed since its last stored entry (see shinsoku explain)"},
		{[]string{"label"}, "<text>", "text added to the run folder name"},
		{[]string{"allow-dirty"}, "", "run isolate: worktree tasks on HEAD even when the tree has uncommitted changes"},
		{[]string{"keep-tmp"}, "", "keep the TMPDIR of every task after it ends"},
		{[]string{"json"}, "", "print NDJSON records on stdout, one per line: timestamp, source (turbo or the task), level and text;\nthe report stays in shinsoku report --json; with --dry, the plan as JSON"},
		{[]string{"executor"}, "<name>", "where tasks run (default local)"},
		cwdOption,
	},
}

var commands = []command{
	{name: "init", summary: "Write the configuration, from a task runner or a commented starter.", options: []option{
		{[]string{"from"}, "<source:arg>", "read the steps from a task runner, for example mise:check"},
		{[]string{"format"}, "<yml|json>", "shinsoku.yml or shinsoku.json (default yml, or json when shinsoku.json or turbo.json exists)"},
		{[]string{"expand"}, "<task,task|all>", "nested tasks whose commands each become a step, chained in file order"},
		{[]string{"independent"}, "<task,task|all>", "expanded tasks whose commands do not depend on each other"},
		{[]string{"force"}, "", "overwrite the configuration file of the same format"},
		cwdOption,
	}},
	runCommand,
	{name: "ls", args: "[package...]", summary: "List the tasks: their needs, their command, and with --packages the Go packages.",
		about: "In a JS workspace, ls also prints the package manager and every package with its directory;\n" +
			"ls <package...> prints each named package: its directory, the workspace packages it depends on and its tasks.", options: []option{
			{[]string{"packages"}, "", "also list the Go packages each task covers"},
			filterOption,
			affectedOption,
			gateOption,
			{[]string{"json"}, "", "print JSON (the same as --output=json)"},
			{[]string{"output"}, "<pretty|json>", "the output format (default pretty)"},
			cwdOption,
		}},
	{name: "report", args: "[run]", summary: "Print the last run, or the run named.", options: []option{
		{[]string{"json"}, "", "print JSON"}, cwdOption,
	}},
	{name: "cache", args: "status|clear|serve", summary: "Show what the result cache holds, or delete entries.",
		about: "shinsoku cache status [--json] prints, per task, the entries, their size, the cache streak, hits used and checks;\nshinsoku cache clear [--task id] deletes entries. Each takes --gate and --cwd.\n" +
			"shinsoku cache serve --dir <path> [--addr host:port] [--token t] serves a remote cache over the Turborepo HTTP API from <path>."},
	explainCommand,
	loginCommand,
	logoutCommand,
	linkCommand,
	unlinkCommand,
	queryCommand,
	graphCommand,
	boundariesCommand,
	watchCommand,
	pruneCommand,
	daemonCommand,
	configCommand,
	schemaCommand,
	infoCommand,
	binCommand,
	docsCommand,
	genCommand,
	microfrontendsCommand,
}

func findCommand(name string) (command, bool) {
	for _, c := range commands {
		if c.name == name {
			return c, true
		}
	}
	return command{}, false
}

func (c command) help() string {
	var b strings.Builder
	fmt.Fprintf(&b, "usage: shinsoku %s", c.name)
	if c.args != "" {
		fmt.Fprintf(&b, " %s", c.args)
	}
	if len(c.options) > 0 {
		b.WriteString(" [flags]")
	}
	fmt.Fprintf(&b, "\n\n%s\n", c.summary)
	if c.about != "" {
		fmt.Fprintf(&b, "\n%s\n", c.about)
	}
	if len(c.options) == 0 {
		return b.String()
	}
	labels := make([]string, len(c.options))
	width := 0
	for i, o := range c.options {
		names := make([]string, len(o.names))
		for j, n := range o.names {
			names[j] = flagName(n)
		}
		labels[i] = strings.Join(names, ", ")
		if o.arg != "" {
			sep := " "
			if strings.HasPrefix(o.arg, "[") {
				sep = ""
			}
			labels[i] += sep + o.arg
		}
		width = max(width, len(labels[i]))
	}
	b.WriteString("\nflags:\n")
	for i, o := range c.options {
		lines := strings.Split(o.help, "\n")
		fmt.Fprintf(&b, "  %-*s  %s\n", width, labels[i], lines[0])
		for _, l := range lines[1:] {
			fmt.Fprintf(&b, "  %-*s  %s\n", width, "", l)
		}
	}
	return b.String()
}

func flagName(n string) string {
	if len(n) == 1 {
		return "-" + n
	}
	return "--" + n
}

func usageText() string {
	var b strings.Builder
	b.WriteString("shinsoku runs the tasks of a Go project in parallel and caches their results.\n\nusage: shinsoku <command> [flags]\n\ncommands:\n")
	width := 0
	for _, c := range commands {
		width = max(width, len(c.name))
	}
	for _, c := range commands {
		fmt.Fprintf(&b, "  %-*s %s\n", width, c.name, c.summary)
	}
	b.WriteString("\nshinsoku <task...> [flags] [-- args] is shinsoku run <task...>.\nshinsoku <command> --help prints the flags of a command; shinsoku --version prints the version;\n-v, -vv, -vvv or --verbosity=<1|2|3> print info, debug or trace lines on stderr.\n\n")
	b.WriteString("exit status: 0 passed or all cached; 1 a task failed; 2 usage or configuration error")
	return b.String()
}

func flagSet(c command) *flag.FlagSet {
	fs := flag.NewFlagSet("shinsoku "+c.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	return fs
}

func parseArgs(c command, fs *flag.FlagSet, args []string) ([]string, error) {
	positional, err := parseFlags(fs, args)
	return positional, flagError(c, err)
}

func parseArgsRest(c command, fs *flag.FlagSet, args []string) (positional, rest []string, err error) {
	positional, rest, err = parseFlagsRest(fs, args)
	return positional, rest, flagError(c, err)
}

func flagError(c command, err error) error {
	switch {
	case errors.Is(err, flag.ErrHelp):
		return helpError{c}
	case err != nil:
		return badUsage(fmt.Sprintf("%v (see shinsoku %s --help)", err, c.name))
	}
	return nil
}

type helpError struct{ c command }

func (h helpError) Error() string { return h.c.help() }

func (helpError) Is(target error) bool { return target == errHelp }

type dryValue struct{ mode *string }

func (d dryValue) String() string {
	if d.mode == nil {
		return ""
	}
	return *d.mode
}

func (d dryValue) Set(v string) error {
	switch v {
	case "true", "text":
		*d.mode = "text"
	case "json":
		*d.mode = "json"
	case "false":
		*d.mode = ""
	default:
		return fmt.Errorf("--dry takes text or json, not %q", v)
	}
	return nil
}

func (dryValue) IsBoolFlag() bool { return true }

type continueValue struct{ failFast, always *bool }

func (c continueValue) String() string {
	if c.failFast != nil && *c.failFast {
		return "false"
	}
	return "true"
}

func (c continueValue) Set(v string) error {
	switch v {
	case "true", "dependencies-successful":
		*c.failFast, *c.always = false, false
	case "false", "never":
		*c.failFast, *c.always = true, false
	case "always":
		*c.failFast, *c.always = false, true
	default:
		return fmt.Errorf("--continue takes true, false, never, dependencies-successful or always, not %q", v)
	}
	return nil
}

func (continueValue) IsBoolFlag() bool { return true }

func concurrency(text string, cpus int) (int, error) {
	if pct, ok := strings.CutSuffix(text, "%"); ok {
		n, err := strconv.ParseFloat(pct, 64)
		if err != nil || n <= 0 {
			return 0, badUsage(fmt.Sprintf("--concurrency %q: a percentage must be above 0, for example 50%%", text))
		}
		return max(1, int(float64(cpus)*n/100)), nil
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < 1 {
		return 0, badUsage(fmt.Sprintf("--concurrency %q: give a whole number of at least 1, or a percentage of the CPUs such as 50%%", text))
	}
	return n, nil
}

func defaultConcurrency(cpus int) string {
	return strconv.Itoa(max(1, cpus/2))
}

var cacheDirRunOption = option{[]string{"cache-dir"}, "<dir>", "keep cache entries in <dir> (relative to the project) instead of the user cache folder; runs that share a dir share entries\n(or TURBO_CACHE_DIR; TURBO_CACHE_MAX_AGE and TURBO_CACHE_MAX_SIZE win over cacheMaxAge and cacheMaxSize)"}
