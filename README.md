<p align="center">
  <picture>
    <source media="(max-width: 600px) and (prefers-color-scheme: dark)" srcset="docs/assets/banner-hero-phone-dark.svg">
    <source media="(max-width: 600px)" srcset="docs/assets/banner-hero-phone-light.svg">
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/banner-hero-dark.svg">
    <img src="docs/assets/banner-hero-light.svg" alt="shinsoku: Run what changed. Skip what did not. A task runner with a result cache." width="100%">
  </picture>
</p>

<p align="center">
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-informational" alt="License: MIT"></a>
  <img src="https://img.shields.io/badge/go-1.27-informational" alt="Go 1.27">
</p>

<p align="center">
  <b><a href="#quick-start">Quick start</a></b> &nbsp;·&nbsp;
  <b><a href="#usage">Usage</a></b> &nbsp;·&nbsp;
  <a href="#configuration">Configuration</a> &nbsp;·&nbsp;
  <a href="#the-result-cache">Result cache</a> &nbsp;·&nbsp;
  <a href="#coming-from-another-runner">Coming from another runner</a> &nbsp;·&nbsp;
  <a href="CHANGELOG.md">Changelog</a>
</p>

shinsoku runs the tasks of a project in parallel and caches a result it has already agreed with. A task is a shell command. A task with `go:` names the Go packages its result depends on, so a later run can skip it when those packages are unchanged.

<a id="what-it-is"></a>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/section-what-it-is-dark.svg">
  <img src="docs/assets/section-what-it-is-light.svg" alt="What it is" width="100%">
</picture>

Tasks run together when their `needs` allow it. Two tasks that share a `lock` never run together. Each task gets its own empty `TMPDIR`. A task can run in a git worktree of `HEAD` (`isolate: worktree`). Every run is kept under `.shinsoku/runs/` with the status, wall time, CPU time, peak memory and log of each task.

The name is Japanese, 神速 (*shinsoku*), "godlike speed".

| For | You get | Start with |
|---|---|---|
| **A project whose check is a list of commands** | Those commands as tasks, a record of every run, and a cache of results that have agreed | [Quick start](#quick-start) |
| **A team that knows another runner** | `run`, `ls`, `graph`, `watch`, `prune` and `--dry`, for any command and for Go packages | [Coming from another runner](#coming-from-another-runner) |
| **A Go module** | A task keyed by the files `go list` says the packages read, including `testdata` | [Configuration](#configuration) |

<a id="status"></a>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/section-status-dark.svg">
  <img src="docs/assets/section-status-light.svg" alt="Status" width="100%">
</picture>

shinsoku is new. The race-enabled tests of this repository pass on Linux and macOS, and CI runs them on both; on Windows, CI runs the tests without the race detector. On a full run or with the `portability` label, CI also checks that one fixture gets the same keys on Linux, macOS and Windows, under shinsoku (in the default env mode and in strict mode) and under the other runner, and that the peak memory shinsoku reports on macOS agrees with `/usr/bin/time -l` within 10%. The daemon is Linux only; on macOS and Windows every run scans. No benchmark is published, so this README states no speed.

<a id="how-it-works"></a>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/section-how-it-works-dark.svg">
  <img src="docs/assets/section-how-it-works-light.svg" alt="How it works" width="100%">
</picture>

<p align="center">
  <picture>
    <source media="(max-width: 600px) and (prefers-color-scheme: dark)" srcset="docs/assets/diagram-system-phone-dark.svg">
    <source media="(max-width: 600px)" srcset="docs/assets/diagram-system-phone-light.svg">
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/diagram-system-dark.svg">
    <img src="docs/assets/diagram-system-light.svg" alt="How shinsoku works. The configuration file gives the tasks. Filters and git changes narrow them, and the scheduler runs them in parallel in waves ordered by needs. When the gate has a cache, each task with inputs or Go packages gets a key from the content of those files. A stored hit is checked against real runs until it has agreed enough times, then it is served: the command does not run and its stored outputs are put back. Otherwise the command runs in the shell and a passing result is stored, locally or in a remote cache. Every run is recorded under .shinsoku/runs and reported as text, JSON, a terminal view or OTLP." width="100%">
  </picture>
</p>

1. **Configuration.** Unknown keys, duplicate ids, unknown `needs` and cycles stop the load, with the file and the fix.
2. **Waves.** Tasks run in parallel, in waves ordered by `needs`. A task whose need failed is skipped. `--fail-fast` stops scheduling further tasks. A `go vet` or `go test` task starts only after a `go build` or `go install` task of the same directory that is ready or running has ended, whatever its result, so the packages compile once in the shared Go build cache instead of once per process.
3. **Cache.** When the gate has `cache:`, a task with `inputs:` or `go:` gets a key. A hit is checked against a real run until it has agreed enough times, then it is served and the command does not run.
4. **Records.** Every run writes `.shinsoku/runs/<run>/report.json` and one log per task.

<a id="quick-start"></a>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/section-quick-start-dark.svg">
  <img src="docs/assets/section-quick-start-light.svg" alt="Quick start" width="100%">
</picture>

Needs Go 1.27 or later. [mise](https://mise.jdx.dev) is needed only for `init --from mise`. Install from source:

```sh
go install github.com/versatile-sh/shinsoku/cmd/shinsoku@latest
```

```sh
shinsoku init                 # writes shinsoku.yml
shinsoku run --dry            # the tasks, in waves, and what the cache would do
shinsoku run                  # runs them
shinsoku report               # the latest run
```

From a mise task:

```sh
shinsoku init --from mise:check
```

<a id="usage"></a>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/section-usage-dark.svg">
  <img src="docs/assets/section-usage-light.svg" alt="Usage" width="100%">
</picture>

```text
shinsoku <command> [flags]
```

| Command | What it does |
|---|---|
| `init [--format yml\|json] [--from mise:<task>]` | Writes `shinsoku.yml` or `shinsoku.json`. `--from mise` reads one mise task. |
| `run [task...] [-- args]` | Runs the gate, or the named tasks and the tasks they need. Arguments after `--` are appended to the command of each named task (after `--` for an npm script), not of the tasks it needs, and are part of its cache key. |
| `<task...>` | Short for `run <task...>` when the first word is not a command: `shinsoku build` is `shinsoku run build`. |
| `ls [package...] [--packages] [--output=pretty\|json]` | Lists the tasks and, in a JS workspace, the package manager and every package with its directory. `ls <package...>` prints each named package: directory, the workspace packages it depends on, its dependents and its tasks. With `--packages`, lists the Go packages of each `go:` task. `--output=json` is `--json`. |
| `report [run]` | Prints a run. The default is the latest. |
| `config check [--json]` | Loads the configuration as `run` does and prints each problem with its file, line, key and fix; exit 2 when there is one. See [Editor support and `config check`](#editor-support-and-config-check). |
| `explain <task...> [--against local\|remote\|<run>] [--json]` | Says why a task missed the cache: the first key components that changed since its last stored entry. See [Why a task missed the cache](#why-a-task-missed-the-cache). |
| `schema [name] [--json]` | Lists the versioned shapes shinsoku prints or reads, or prints the JSON Schema of `shinsoku.yml`, `shinsoku.json` or `config-check`. |
| `query packages\|tasks\|affected` | The workspace packages, the tasks, or what a change affects and why, as a table or stable JSON. See [Query](#query). |
| `query '<graphql>'\|file.gql [--variables v]`, `query --schema` | A GraphQL query over the same data, printed as `{"data": ...}`; `--schema` prints the schema. See [GraphQL](#graphql). |
| `cache status` | How many entries each task has, and the agreement streak. |
| `cache clear [--task id]` | Deletes cached results of one task, or of every task. |
| `graph [--packages]` | The task graph as DOT, Mermaid, JSON, SVG or a self-contained HTML page (`--format`). `--packages` adds Go packages and their imports. |
| `boundaries [--filter s] [--json]` | Checks imports that leave their package, undeclared dependencies and tag rules. See [Boundaries](#boundaries). |
| `watch [task...] [--by package\|inputs]` | Reruns the tasks a file change reaches, until Ctrl-C. |
| `prune <package pattern...>`, `prune <workspace package...>` | A copy of the repository with only what those Go packages need, or a JS workspace cut down to those packages with a pruned lockfile: [Pruning a JS workspace](#prune-js). |
| `gen [workspace\|<generator>]` | Creates a workspace package, or renders a folder of templates. See [Generators](#generators). |
| `microfrontends [--json]` | The routing table of the workspace's `microfrontends.json`. See [Microfrontends](#microfrontends). |
| `daemon [status\|start\|stop\|restart\|clean\|logs] [--idle d]` | Watches the project tree so a run whose every task is served skips the scan. Opt in, Linux. With no argument it runs in the foreground; `start` runs it in the background. |
| `info [--json]` | The version, the executable, the daemon, the package manager, the platform (OS, architecture, CPUs, memory) and the environment (`CI`, `TERM`, `TERM_PROGRAM`, `SHELL`, whether stdin is a terminal). |
| `bin` | The path of the shinsoku executable that runs. |
| `docs [words...]` | Prints the address of this README, or of a search of the repository for the words. It opens no browser. |
| `version` (or `--version`), `help` | The version, and the command list. |

On every command, `-v`, `-vv` and `-vvv` (or `--verbosity=1`, `2`, `3`) print shinsoku's own info, debug and trace lines on stderr: for `run`, the tasks selected and the env mode; each task's needs, declared and passed-through names; and the names (never the values) of the inherited variables its key hashes. Arguments after `--` are left to the tasks. `-v` no longer prints the version.

`run` flags:

| Flag | Meaning |
|---|---|
| `--only` | Run the named tasks and not the tasks they need. |
| `--affected` | Run the tasks of the packages with changes and of the packages that depend on them. See [Affected packages](#affected). |
| `--filter <selector>`, `-F` | Run the tasks of the workspace packages the selector chooses. Repeat it to union selectors. See [Filtering packages](#filter). |
| `--dry`, `--dry-run`, `--dry=json` | Print the waves and the cache plan. Nothing runs and nothing is written. |
| `--graph[=file]` | Print the task graph instead of running: DOT on stdout, or a file ending in `.dot`, `.mmd` or `.mermaid`, `.json`, `.svg` (drawn without Graphviz) or `.html` (one page that fetches nothing). |
| `--force` | Run every task and write the cache. Do not read it. |
| `--no-cache` | Neither read nor write the cache. |
| `--concurrency`, `--jobs` | How many tasks run at once. A percentage is of the machine's CPUs (`50%`). The default is half the CPUs, or `concurrency` in `shinsoku.json` and `turbo.json`; the flag wins over the key. |
| `--global-deps <glob>` | Files that reach every task's key and every package for `--affected`, added to `globalDependencies`. Repeatable. |
| `--framework-inference=false` | Do not declare the public variable prefixes of a task's framework, so the key does not hash them. |
| `--cache-workers <n>` | How many cache restores and stores run at once (default 10). |
| `--remote-cache-timeout <seconds>` | The bound of every remote cache request, in whole seconds; the same as `--remote-timeout`. |
| `--single-package` | Read the repository as one package even when `package.json` names workspaces: a task without `command` runs the root script and is named without a package. See [Workspaces](#configuration). |
| `--preflight` | Send an `OPTIONS` request before each remote cache request, go where its `Location` points and follow redirects. The token is sent only when the preflight allows `Authorization`, only to the scheme, host and port of `--api`, and never over plain `http` to a host that is not loopback. |
| `--parallel` | Deprecated. Run the selected tasks at once, without the tasks they need and ignoring `--concurrency`. |
| `--remote-only` | Deprecated. Same as `--cache=local:,remote:rw`. |
| `--daemon`, `--no-daemon` | Deprecated and ignored. |
| `--continue[=true\|false\|always]`, `--fail-fast` | Keep going after a failure, skipping the tasks that need it (default; also `dependencies-successful`), or stop (`false`, `never`, `--fail-fast`). `always` also runs the tasks whose needs failed or timed out; a stopped run still starts nothing new. |
| `--output-logs full\|hash-only\|new-only\|errors-only\|none` | What each task shows: its output (a hit replays the cached log) and its start and end lines; only its key; only tasks that ran; only failed tasks; nothing. |
| `--log-order stream\|grouped\|auto` | Print each task output line as it comes, or a task's output together when it ends. `auto` (default) is `grouped` when `CI` is set, else `stream`; `TURBO_LOG_ORDER` sets it when the flag is absent. |
| `--log-prefix task\|none\|auto` | Put `<package>:<task>: ` (or `<step>: `) before each output line, or not. `auto` is `task`. |
| `--summarize` | Point at the run directory at the end. |
| `--profile[=name]`, `--anon-profile[=name]` | Write `<name>.json`, a Chrome trace with one event per task and phase: hash, cache read, execute, cache write; and `<name>.md`, the same times as a table. A relative name (default `profile-<UTC time>`) is kept under `.shinsoku/profiles/`, which git ignores and no input hashes, so a profiled run leaves the tree clean and the next run hits the cache; a name that climbs out of it is refused, an absolute path is used as given, and `--dry` writes nothing. Neither file holds paths, commands or variables; `--anon-profile` also replaces task names with `task-1`, `task-2`. Off, it costs nothing. |
| `--ui tui\|stream` | An interactive view, or the task output with one line per start and end. |
| `--gate name` | Which gate to run. The default is the first. |
| `--label text` | A label stored on the run name. |
| `--allow-dirty` | `isolate: worktree` may run while the tree has uncommitted changes. |
| `--keep-tmp` | Leave each task's `TMPDIR` in place. |
| `--json` | NDJSON on stdout, one record per line: `{"timestamp","source","level","text"}`. `timestamp` is Unix milliseconds; `source` is `turbo` for shinsoku's own lines and the task (`<package>#<task>` or `<step>`) for its output; `level` is `info`, `warn` or `error` for shinsoku's lines and `stdout` for task output, which shinsoku captures as one stream, so a task's stderr is also `stdout`; `text` has every escape sequence (CSI, OSC, DCS, SOS, PM, APC, the single-character ones and their 8-bit C1 forms) and every control character but tab removed. Task output follows `--output-logs`. It turns the TUI off. The run report stays in `shinsoku report --json`. With `--dry`, the plan as one JSON document. |
| `--log-file[=path]` | Also write the records of `--json` to a file, a JSON array that stays valid after every record, so an interrupted run leaves a file that parses; a process killed in the middle of a write (`kill -9`, power loss) can leave the last record torn. Created owner-only (`0600`); a path outside the project, also one that leaves it through a symbolic link, exits 2 before any task runs. The default is `.shinsoku/logs/<UTC time>.json` (the other runner keeps its logs elsewhere; shinsoku keeps its state under `.shinsoku/`, which git ignores). `TURBO_LOG_FILE=<path>` sets it when the flag is absent. Under the TUI the file holds the task output and the lines before and after the view. |
| `--executor name` | Which executor runs the commands. `local` is the default. |
| `--cwd dir` | Read the configuration and `.shinsoku/` from `dir`. |

Exit 0 when every task passed or was cached. When a task failed, `run` exits with the highest exit code of the failed tasks, as the other runner does (1 when none exited with a code above 1, such as a timeout). Exit 2 for a usage or configuration error, which a task exiting 2 shares.

Environment variables set the same options as the other runner's. A flag wins over its variable, and a variable wins over the configuration file. An empty variable is unset; a bad value exits 2 and names the variable. A switch takes `true`, `1`, `false` or `0`.

| Variable | Same as |
|---|---|
| `TURBO_FORCE` | `--force` |
| `TURBO_CACHE` | `--cache` |
| `TURBO_REMOTE_ONLY` | `--cache=local:,remote:rw`, without the deprecation line of `--remote-only`; `TURBO_CACHE` wins over it |
| `TURBO_REMOTE_CACHE_READ_ONLY` | Drops `remote` writes from the cache sources, unless `--cache` or `--remote-only` is given |
| `TURBO_CACHE_DIR` | `--cache-dir` (also for `cache status` and `cache clear`) |
| `TURBO_CACHE_MAX_AGE`, `TURBO_CACHE_MAX_SIZE` | `cacheMaxAge`, `cacheMaxSize` (`7d`, `2w`; `500MB`, `10GB`) |
| `TURBO_ENV_MODE` | `--env-mode` |
| `TURBO_CONCURRENCY` | `--concurrency` |
| `TURBO_UI` | `--ui=tui` (`true`, `1`) or `--ui=stream` (`false`, `0`); `tui` and `stream` work too. It falls back to `stream` on a non-terminal without the warning the flag prints |
| `TURBO_RUN_SUMMARY` | `--summarize` |
| `TURBO_LOG_ORDER` | `--log-order` |
| `TURBO_LOG_FILE` | A path: `--log-file=<path>`, the records of the run, after a failed run too, never on `--dry`. `true` or `1`: `--summarize`, since every run already keeps `report.json` under `.shinsoku/runs/` |
| `TURBO_REMOTE_CACHE_TIMEOUT` | `--remote-cache-timeout` |
| `TURBO_REMOTE_CACHE_UPLOAD_TIMEOUT` | The bound of each upload, in whole seconds (default: the request bound) |
| `TURBO_PREFLIGHT` | `--preflight` |
| `TURBO_TEAMID` | `--team`, after `SHINSOKU_TEAM` and `TURBO_TEAM` |
| `TURBO_ROOT_TURBO_JSON` | Read the root `turbo.json` from this path (relative to the project) instead of `turbo.json` or `turbo.jsonc`; a `shinsoku.*` file still wins. `watch` reloads when it changes |
| `TURBO_DANGEROUSLY_DISABLE_PACKAGE_MANAGER_CHECK` | `true` reads a workspace that names no package manager and has no lockfile as npm, instead of refusing it |
| `TURBO_PRINT_VERSION_DISABLED`, `TURBO_NO_UPDATE_NOTIFIER` | Accepted and ignored: shinsoku prints no version line and has no update notifier |

Each task gets `TURBO_HASH`, its cache key (only when the run has a cache and the task has a key: none with `--no-cache` or `--cache=`, or for a task whose key cannot be computed), and `TURBO_IS_TUI`, `true` under `--ui=tui` and `false` otherwise. Neither reaches a key, even when the shell that starts shinsoku already exports them; nor does any variable of the table above, so a variable changes the cache only the way its flag does.

<a id="configuration"></a>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/section-configuration-dark.svg">
  <img src="docs/assets/section-configuration-light.svg" alt="Configuration" width="100%">
</picture>

`shinsoku.yml` and `shinsoku.json` are the same configuration. One project has one of them. Unknown keys are an error.

```yaml
version: 1
gates:
  check:
    cache: {agreements: 1}
    steps:
      - id: build
        run: go build ./...
        go: {packages: [./...]}
      - id: test
        run: go test -count=1 ./...
        needs: [build]
        go:
          packages: [./...]
          flags: "-count=1"
      - id: upstream
        run: vtc run --gate test
        cache: false
```

`go.packages` is a list of `go list` patterns. An empty `go: {}` still marks the task as a Go task and lists `./...`. `go.flags` is one string of build flags passed to `go list` (`-tags`, `-mod`). `cache: false` on a task means that task is never cached.

`inputs` are globs of files the task reads, relative to the project. `outputs` are globs of files it writes; `outputs: []` says it writes none. `dir`, `env`, `timeout`, `locks` and `isolate: worktree` are per task. A gate may set `env`, `always` (globs that reach every task), `tools` (commands whose output is part of every key) and `cache`.

The tree hash that keys the cache leaves out the `.vtc/` and `.shinsoku/` folders, so the records of a run never change a key.

#### Why a task missed the cache

`shinsoku explain <task...>` recomputes the key of each task and compares its components with those stored beside the latest entry of that task. It runs nothing and writes no entry; it takes the key-changing flags of `run` (`--gate`, `--cache`, `--cache-dir`, `--env-mode`, `--api`, `--token`, `--team`, `--signature`, `--cwd`).

```
test  miss: changed since the entry of run 20261209-101500 (2026-12-09T10:15:02Z):
  need build changed
  src/a.go changed
  variable FOO changed
```

A line names a file (`changed`, `added`, `deleted`), a variable (by name, never by value), a need's key, a tool's output, the command, the flags, the directory, the isolation, a Go module, a package or the external closure, in that order. With a hit it says which cache holds the key; with no earlier entry it says so. `--against <run>` compares with the entry that run stored; `--against remote` only says whether the remote holds the key, because a remote entry keeps no components. `run --why` prints the first change next to each miss. `--json` prints `{"schema": 1, "gate", "against", "tasks": [{"task", "key", "status", "held", "decision", "reason", "previous", "differences": [{"class", "name", "change", "line"}]}]}`; see `shinsoku schema explain`.

The components are written to `.shinsoku/cache/components/` only when a miss passes and its entry is stored, never on a hit, and never read by a run. They hold names and short digests: a file path and a 16-character digest, a variable name and a digest of its value, never the value. The listing of files stops at 256 KiB and says when a change lies beyond it; the latest 8 entries of each task are kept; `cache clear` removes them.

#### Editor support and `config check`

`shinsoku init` writes the address of the JSON Schema of the file it creates: a `# yaml-language-server: $schema=...` line at the top of `shinsoku.yml`, a `$schema` key in `shinsoku.json`. An editor with a YAML or JSON language server then completes every key, shows its description and flags a mistyped one while you type. The schemas live in `docs/shinsoku.yml.schema.json` and `docs/shinsoku.json.schema.json`, are built from the keys the loader checks, and a test fails when the loader and a schema stop accepting the same keys. To add the reference to an existing file:

```yaml
# yaml-language-server: $schema=https://raw.githubusercontent.com/versatile-sh/shinsoku/main/docs/shinsoku.yml.schema.json
version: 1
gates:
  check:
    steps:
      - id: test
        run: go test ./...
```

```json
{
  "$schema": "https://raw.githubusercontent.com/versatile-sh/shinsoku/main/docs/shinsoku.json.schema.json",
  "cache": {"agreements": 20},
  "tasks": {"test": {"command": "go test ./...", "go": {}}}
}
```

`shinsoku config check [--json]` runs the same load as `run`: unknown keys, duplicate ids, unknown needs, cycles, and the cache and remote settings. It prints each problem with its file, line, key and fix, and exits 2 when there is one:

```text
shinsoku.yml: 1 problem
  shinsoku.yml:7: unknown key "nope" in a step
    fix: a step takes id, run, needs, locks, env, dir, timeout, isolate, inputs, go, outputs, cache, persistent, interactive, interruptible and with
```

`--json` prints `{"schema": 1, "file", "ok", "gates", "tasks", "problems": [{"file", "line", "key", "message", "fix"}], "notices": []}`. The line is the one the loader reports, or the first line that names the key, and is left out when neither is known. `shinsoku schema` lists every versioned shape shinsoku prints or reads with its version, and `shinsoku schema <name>` prints the JSON Schema of `shinsoku.yml`, `shinsoku.json`, `config-check` or `explain`; a version changes only when a field changes meaning or disappears.

`shinsoku.json` uses `tasks`, `command` and `dependsOn` in the shape of `turbo.json`. `go` is `{packages, flags}` on a task.

Long-running tasks take four keys, in `shinsoku.json` and `shinsoku.yml`. `persistent: true` marks a dev server: it runs until Ctrl-C, is never cached, and a task that needs it is refused at load; the run needs `--concurrency` of at least the number of persistent tasks it selects. `with: ["api"]` starts those tasks in the same pass as this one, so `shinsoku run web` brings up `api` too, and Ctrl-C stops them all with their process groups. `interactive: true` (persistent tasks only; off by default, as in the other runner's resolved task definition) means that in the stream view the first interactive task that starts gets the terminal's input as its foreground, the others get none. In the TUI view each interactive task reads a pipe: select it and press `i`, and every key you type goes to it (Ctrl-C included) until Ctrl-Z gives the keys back to the view; the input closes when the task ends. `interruptible: true` lets `shinsoku watch` cancel and restart a persistent task when a file it reaches changes; without it, watch leaves the running persistent task alone and prints a note. `interactive` and `interruptible` without `persistent` are refused.

### Reading a `turbo.json`

With no `shinsoku.yml` and no `shinsoku.json`, shinsoku reads the `turbo.json` (or `turbo.jsonc`) at the project root, so a project of the other runner runs as it is. A `shinsoku.*` file wins over `turbo.json`; two turbo files, or two shinsoku files, are an error. Every JSON file accepts `//` and `/* */` comments, trailing commas and a byte order mark.

A package directory may hold its own `turbo.json` that starts with `"extends": ["//"]`. Its `tasks` are merged over the root's for that package: a scalar it omits is inherited, an array it sets replaces the root array, and an array that starts with `"$TURBO_EXTENDS$"` appends to it (`dependsOn`, `env`, `inputs`, `outputs`, `passThroughEnv`, `with`). `"extends": false` on a task removes it from that package, or, with other keys, defines it without inheriting. A task only a package defines runs in that package. Only `["//"]` is accepted as `extends`; a package file may not hold root keys or `package#task` names. `$TURBO_DEFAULT$` and `$TURBO_ROOT$/` are read in `inputs`. `shinsoku run --dry=json` shows each resolved task: `needs`, `inputs`, `outputs`, `env`, `with`, `noCache` and `persistent`.

Keys shinsoku does not act on, by what happens:

| Key | Result |
|---|---|
| `$schema`, `tasks`, `globalDependencies`, `globalEnv`, `globalPassThroughEnv`, `envMode`, `concurrency`, `ui`, `boundaries`, `futureFlags`, `global`, `experimentalObservability`, `agentGuidance`; package `tags`; task `dependsOn`, `inputs`, `outputs`, `outputLogs`, `cache`, `env`, `passThroughEnv`, `persistent`, `interactive`, `interruptible`, `with`, `tags`, `description` | supported |
| `extends` at the root, a `futureFlags` entry shinsoku does not know, root `tags` (they label the root package), `daemon`, `noUpdateNotifier`, `dangerouslyDisablePackageManagerCheck` | ignored: `run` prints one line on stderr naming each |
| `pipeline`, an unknown key, `extends` on a root task, a root key that `globalConfiguration` moved under `global` | refused at load, naming the key and the fix |

`futureFlags` turns on these behaviours, each off by default:

| Flag | What changes |
|---|---|
| `hashFilePermissions` | the executable bit of each input file reaches the task's key |
| `errorsOnlyShowHash` | with `--output-logs=errors-only`, the line of a task that passed shows its key: `<task>: cache hit, replaying logs (no errors) <key>` or `cache miss, executing <key> (only logging errors)` |
| `longerSignatureKey` | `--signature` needs a key of at least 32 bytes; a shorter one exits 2 |
| `affectedUsingTaskInputs` | `--affected` and `query affected` select the tasks whose `inputs` match a changed file, and the tasks that depend on them, instead of every task of a changed package |
| `githubActionsRemoteBaseRefFallback` | `--affected` takes `GITHUB_BASE_REF` as the base, and `origin/<ref>` when the local branch is missing |
| `watchUsingTaskInputs` | `watch` reruns a task when a file its `inputs` match changes (`--by inputs`); a flag `--by` wins |
| `pruneIncludesGlobalFiles` | `prune` copies the files `globalDependencies` and `global.inputs` match (the ones git tracks); `!` globs exclude |
| `filterUsingTasks` | `--filter` works on tasks: `[range]` keeps the tasks whose `inputs` match a changed file, and `...` follows the task graph |
| `strictTaskEntrypointSelection` | `run <task>` starts only from packages that have the script when at least one does, so a package without it does not pull in its dependencies' tasks |
| `globalConfiguration` | the root keys move under `global`: `inputs` (was `globalDependencies`; now prepended to the `inputs` of each task that declares inputs instead of reaching the global hash), `env` (`globalEnv`), `passThroughEnv` (`globalPassThroughEnv`), and `ui`, `envMode`, `cacheDir`, `cacheMaxAge`, `cacheMaxSize`, `concurrency`, `daemon`, `noUpdateNotifier`, `dangerouslyDisablePackageManagerCheck`, `remoteCache`, `experimentalObservability` by the same name; the old root key is an error |
| `experimentalObservability` | the `experimentalObservability.otel` key is read (see below) |

`experimentalObservability.otel` exports the run's metrics once, when it ends, over OTLP `http/protobuf` to `endpoint` (https only; `/v1/metrics` is added when the URL has no path). Keys: `enabled`, `protocol`, `endpoint`, `headers`, `timeoutMs` (default 10000), `intervalMs` (kept for parity: a run exports once), `resource`, `useRemoteCacheToken` (send the remote cache token as `Authorization: Bearer`), `metrics.runSummary` (default true: `turbo.run.duration_ms`, `turbo.run.tasks.attempted`, `.failed`, `.cached`), `metrics.taskDetails` (default false: `turbo.task.duration_ms`, `turbo.task.cache.events`), `metrics.runAttributes.{id,scmRevision}` and `metrics.taskAttributes.{id,hashes}`. Each key has a variable: `TURBO_EXPERIMENTAL_OTEL_ENABLED`, `_PROTOCOL`, `_ENDPOINT`, `_HEADERS`, `_TIMEOUT_MS`, `_INTERVAL_MS`, `_RESOURCE`, `_METRICS_RUN_SUMMARY`, `_METRICS_TASK_DETAILS`, `_METRICS_RUN_ATTRIBUTES_ID`, `_METRICS_RUN_ATTRIBUTES_SCM_REVISION`, `_METRICS_TASK_ATTRIBUTES_ID`, `_METRICS_TASK_ATTRIBUTES_HASHES` and `_USE_REMOTE_CACHE_TOKEN`. Most also have a `run --experimental-otel-*` flag. A flag wins over its variable, and a variable over the file. Headers and resources are `key=value` pairs separated by commas. `grpc` (the default protocol) and an unknown protocol print one warning with the fix and export nothing, as shinsoku sends no gRPC. The export never follows a redirect, so headers and the token reach only the endpoint. `turbo.run.exit_code` is the exit code of the run, the highest exit code of its failed tasks. Task commands are not exported, as they may carry secrets. An export that fails prints one line on stderr, never a header value, and the run keeps its exit code.

A task `description` only documents it: `ls` and `query tasks` show it.

`agentGuidance: true` makes `run` keep a block in the root `AGENTS.md` (created when missing) that points agents at `shinsoku help` and this README. Only the text between `<!-- shinsoku agent guidance: start -->` and `<!-- shinsoku agent guidance: end -->` is rewritten, and only when it differs; a file with a missing or repeated marker is left as it is, with one line on stderr. When `AGENTS.md` is a relative symbolic link to a file in the project, the block goes into that file and the link stays; a link out of the project, or an absolute one, is left as it is, with one line on stderr. A failed write leaves no temporary file. `false`, the default, never touches the file.

A key that would change what a run does is refused rather than ignored. `concurrency` (`"4"`, `4` or `"50%"`) sets how many tasks `run` starts at once; `--concurrency` wins over it, and `--parallel` over both.

An `inputs` entry may be an object that hashes files when the task starts instead of when the run plans its keys: `{"mode": "jit", "globs": ["src/generated/**"]}` hashes the files those globs match (relative to the package, like plain globs) after the task's needs ended, so a file a need generates reaches the key with the content the task will read; a plain `!` exclusion does not remove them. A task with such an entry, and every task that needs it, has no key in the plan: `--dry=json` shows it with decision `deferred`, no `key`, and the reason. Tasks without one keep the key the plan made. `{"mode": "dependencyOutputs", "globs": ["dist/**/*.d.ts"], "from": ["^build"]}` hashes, when the task starts, the files a dependency declared as `outputs` that also match the globs, written relative to that dependency's package. `from` takes `dependsOn` entries (`^task`, `task`, `package#task`) and defaults to every task in `dependsOn`; it adds no edge, so each task it selects must already be in `dependsOn` and must declare `outputs`, or the run stops with the fix. A `from` that selects no task, such as `^build` in a package without dependencies, hashes nothing. `from` is valid only with this mode.

In a JS workspace, a `shinsoku.json` task without `command` is a task of every workspace package: `build` runs `npm run build` (or `pnpm`, `yarn`, `bun`) in each package that has a `build` script, as the step `<package>#build`. A package without the script has no step. `dependsOn: ["build"]` waits for the `build` of the same package, `"^build"` for the `build` of every workspace package it depends on, and `"ui#build"` for that one package's. A package without the script waits on nothing itself, but passes on what its own `dependsOn` reaches, so `^build` still orders a chain through it. A task with a `command` may name `ui#build`. Its `inputs` and `outputs` are globs of the package directory. With no `inputs`, the task is cached from the package's default files: everything git tracks there, plus untracked files git does not ignore, so `node_modules`, `dist` and `.env.local` never change the key and a new untracked `src/extra.ts` does. `$TURBO_DEFAULT$` puts that set back into an `inputs` list (`["$TURBO_DEFAULT$", "!**/*.md"]` keeps the default files except markdown). `$TURBO_ROOT$/tsconfig.base.json` reads a file from the repository root; `!$TURBO_ROOT$/` excludes one. Any other `$TURBO_` token, and a glob with `..`, is refused and the error names the fix. `shinsoku run build` runs that task of every package and what it depends on; `shinsoku run web#build` runs one. A task that reads another package without a `^` edge is not rerun when that package changes; the edge also puts the dependency's key into the task's key. The external dependencies are the other half of that key: each package task hashes the lockfile entries its own `dependencies`, `devDependencies`, `optionalDependencies` and required peers reach, including each entry's name, resolved version and integrity, and for pnpm the `patch_hash` recorded on that entry. A dependency used only by one package moves only that package's key; one shared by two moves both; a lockfile entry no package reaches moves none. The lockfile is not hashed as one file for a package task. There is no digest when the project has no lockfile. A lockfile that cannot be parsed, or a binary `bun.lockb` without `bun.lock`, makes the task uncacheable and names the fix (`bun install --save-text-lockfile` for the binary). `.npmrc` is not an input: npm, pnpm, yarn and bun do not put it in this hash. A pnpm patch counts through the hash stored in the lockfile, not through the bytes of `patches/`. An override counts because it changes the lockfile.

A repository whose `package.json` names no workspaces is one package, as is any repository run with `shinsoku run --single-package`, which ignores the workspaces `package.json` names. A task without `command` then runs the root script of its name (`build` runs `npm run build` in the root) and is named `build`, not `<package>#build`. `^build` needs nothing, since the one package has no dependencies, and `web#build` is refused with the fix. A task with no root script has no step, and a configuration whose script tasks match no root script is refused. The package manager comes from `packageManager`, `devEngines` or the lockfile, and is refused with the fix when none is there. `--filter` and `--affected` with `--single-package` exit 2: there are no packages to choose. A task's default inputs are the files of the whole repository, so a lockfile change moves its key.

The workspace is the root `package.json` `workspaces` (or `pnpm-workspace.yaml` for pnpm), with `!` excluding a folder wherever it is listed. The package manager comes from `packageManager` or `devEngines.packageManager`, else from the lockfile. A package depends on another when its `dependencies`, `optionalDependencies` or `devDependencies` name it with a specifier the manager links to the workspace: `workspace:` always; a range the package's version satisfies, `*`, `file:` or `link:` for npm, yarn and bun; only `workspace:` for pnpm unless `linkWorkspacePackages` is on. `peerDependencies` add no edge. Two packages with one name, and packages that depend on each other in a cycle, stop the load.

<a id="the-result-cache"></a>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/section-run-records-dark.svg">
  <img src="docs/assets/section-run-records-light.svg" alt="The result cache" width="100%">
</picture>

A task can be cached when it has `inputs:` or `go:`, and a workspace task with neither still is, from the package's default files. Its outputs are declared when another task needs them, and every task it needs has a key. The key covers the command, the definition, the inputs, the Go files of the package closure (build files, test files, `testdata`, and `go.mod` / `go.sum`), the tools, the keys of the tasks it needs, and, for a workspace package, the digest of its external dependency closure. That digest mixes in the package manager and the lockfile format version. It is left out of the key when it is empty, so a Go task and any task that is not a workspace package keep the key they had.

`cache: {agreements: N}` means a hit is used only after N agreeing runs in a row. Until then the command still runs and the result is checked. `--force` writes a new result and does not read one. A failed command is not stored. The ledger is `.shinsoku/cache/ledger.jsonl`. Entries live in the user cache directory, one folder per project directory, so two worktrees never share unless they are asked to.

`--cache=local:rw` is the default. `local` takes `rw`, `r` (reads a hit, stores nothing and deletes nothing, and runs no eviction), `w` (stores, never reads) or nothing; `--cache=` turns the cache off. `remote` takes the same values and needs a remote cache (see "Remote cache"); without an address it is ignored with a warning. A value that is not of this form exits 2. A read-only run still adds its checks to the ledger, so a project can earn trust from a cache it only reads; an entry is only ever read under its own key. `--cache-dir <dir>` (or `cacheDir` in `shinsoku.json`, relative to the project) keeps the entries in `<dir>`: runs, here or in other worktrees, that name the same directory share its entries. `cache status` and `cache clear` take the same flag. In `shinsoku.json`, `cacheMaxAge` (`12h`, `7d`, `2w`) and `cacheMaxSize` (`512mb`, `10gb`) evict entries after a run that stored one: the entries older than the age go, then the oldest until the total fits in the size; the entries that run just stored always stay. They need `cache`.

The key hashes the inherited variables a task declares, in both env modes, and no other. In `shinsoku.json`, `env` is either a map of values a task gets or a list of names that declares variables, with `*` wildcards and `!` exclusions (`["NEXT_PUBLIC_*", "!NEXT_PUBLIC_DEBUG"]`); `globalEnv` does the same for every task. A task whose directory has a `package.json` depending on a known framework also declares that framework's public prefixes (`NEXT_PUBLIC_*`, `VITE_*`, `NUXT_*`, `REACT_APP_*` and the like); `--framework-inference=false` turns that off. `passThroughEnv` and `globalPassThroughEnv` name variables a task sees but the key never hashes, so changing them still hits. With `shinsoku.json` or `turbo.json`, the default `strict` mode gives a task only the base variables, the variables it sets and the declared and passed-through ones. The base is what shells, tools, terminals and CI need: `PATH`, `HOME`, `USER`, `SHELL`, `PWD`, `LANG`, `TZ`, `TERM`, `CI`, the temporary folders (`TMP`, `TEMP`, `TMPDIR`), the Windows system and profile folders (`SYSTEMROOT`, `SYSTEMDRIVE`, `WINDIR`, `COMSPEC`, `PATHEXT`, `APPDATA`, `LOCALAPPDATA`, `USERPROFILE`, `HOMEDRIVE`, `HOMEPATH`, `PROGRAMDATA`, `ProgramFiles`), the loader and colour variables, and the prefixes `GITHUB_*`, `RUNNER_*`, `DOCKER_*`, `NIX_*`, `TURBO_*` and the like; the full list is `StrictBase` in `core/envpat`, the same default pass-through list as the other runner's. `--env-mode loose` (or `"envMode": "loose"` in the file) gives a task every variable. A `shinsoku.yml` gate is loose: that file cannot declare variables. Neither mode hashes the values of those base variables or of an undeclared variable: a changed `PATH`, or a changed undeclared variable, serves the old pass. Declare a variable that changes the result, for example `"env": ["PATH"]` to miss when the tools on `PATH` change. `cache.ignore-env` removes declared names from the key. Terminal and session noise and the run options are never hashed, even when declared. A task's `env` is a map or a list, not both.

A stored entry keeps the end of the log of the run that made it (up to 4 MiB) and, for a task with `outputs`, a copy of every file those globs select. A hit replays that log into the task's log and puts the files back: it writes each one with its stored mode, checks its digest first, removes any file of the output set the stored set does not hold, and refuses a path outside the project or one that crosses a symlink. If a stored file is missing or does not match, nothing on disk changes and the task runs. An entry made before outputs were stored, or by a task that declares `outputs`, is never served without its files. `outputs` is a list of globs of the project (of the package folder in a workspace) and an output must be a regular file. A task is not stored when a file of its output set was there before the run and the run left it unchanged (a leftover no source produces; fix: rebuild it in the task or remove it first). Output files must be git-ignored, or the tree check refuses to store the run. A task with `isolate: worktree` and `outputs` is not cached. `outputs: []` means logs only.

`--output-logs` takes `full` (the task output, a hit's replayed log, and the start and end lines), `hash-only` (one `hash` line with the key per task), `new-only` (no output and no start line for a task the cache serves), `errors-only` (the output and end line of failed tasks) and `none`; a `shinsoku.json` task may set `outputLogs`, and the flag wins. In the stream view the output reaches the terminal by following each task's log file, so a task still writes straight to its log file; the TUI prints no task output, and `--json` prints it only as records. The log files under `.shinsoku/runs/` always hold the replayed log.

`shinsoku watch` reruns only the steps a change reaches, with the steps they need, in graph order. A step is reached when a changed path matches the gate `always` list (every step), its `inputs`, or a file in its Go package closure; then every step that needs a reached step is reached too. Watched tasks that share a step run as one, and every run takes a lock on the steps it runs, so a shared step never runs twice at once: a task with a persistent step runs its needs under the lock, then its persistent steps under their own lock for as long as they run. A run that needs a step a persistent run of another task holds, such as its `with` sibling, fails at once with the step and the holder named, instead of waiting until watch stops. After a failed run, the next change reruns the whole task, so a red step is run and reported again until it passes. A listing error reruns every task. `watch --filter` takes every package and task selector of `run`: it watches the selected tasks that no other selected task needs, or, with tasks named, the steps of those tasks the filter keeps; a filter that keeps no task exits 2 with the fix.

In a JS workspace, `--by package` (the default, as in `<runner> watch`) reruns every task of the package that holds the changed file and of every package that depends on it, and every task whose `inputs` match, such as a `$TURBO_ROOT$/` file outside its package. `--by inputs` reruns only the tasks whose `inputs` (or default files) match, and their dependents in the task graph: an edit of a file outside a task's inputs, such as a README when `inputs` is `["src/**"]`, does not rerun it. An edit of the lockfile reruns the packages whose locked dependency closure changed (and, by package, their dependents); a lockfile that cannot be read reruns everything. An edit of any `package.json`, `turbo.json` or `pnpm-workspace.yaml`, including one of a new package, reads the configuration again and reruns everything.

A change never counts when git ignores it, when it is in `.shinsoku/`, `.git/` or `node_modules/`, or when it matches any task's declared `outputs` (a task that reads another task's output reruns only when it needs that task), so a task that writes its outputs, even tracked ones, does not loop. A file whose content and mode are the same as the last time it was seen does not count either, unless a running task may read it: an edit undone within one debounce while a task runs still restarts that task, so its result is never built from the undone content. A batch of more than 256 paths, such as a branch switch, is not compared by content. A task that rewrites an undeclared file with the same content reruns at most once; one that rewrites its own inputs while it runs keeps restarting, and with `--by package` its inputs are every file of its package that is neither git-ignored nor a declared output. A change while a task runs cancels it and the restart covers the steps of the cancelled run too; a change while the configuration is being read waits for it. A persistent task that is not `interruptible` is never restarted, and neither are the steps only it needs, so they keep their first result until it stops. Deleting a declared output from outside, such as `rm -rf dist`, reruns nothing. On Linux the tree is watched with inotify (the watcher of the daemon, run in the watch process; no daemon needed), and an overflowed queue or a moved folder reloads and reruns everything; elsewhere, or when the tree holds more than 100000 folders or a hard-linked file outside `node_modules` at start, the tree is scanned every `--interval`. A watcher that fails mid-session, such as when the root is removed or a hard link appears, stops `watch` with the reason.

**Daemon (opt-in, Linux).** `shinsoku daemon` runs in the foreground, watches the project tree with inotify and answers one question: has anything under the tree changed since a run read it? A `shinsoku run` that finds a daemon asks first. When every task of the last run was served from the cache and nothing changed, not even a file outside the keys, the run replays the output, run record and ledger lines of that run (about 2 ms) instead of scanning the tree. Any doubt means a normal scan, and the result is the same either way.

- The daemon answers only the user who started it, on a unix socket (mode 0600) in a private folder (`$XDG_RUNTIME_DIR/shinsoku`, or `shinsoku/run` under the user cache folder, mode 0700). It checks the peer uid with `SO_PEERCRED` and listens on no TCP port.
- It holds paths, stats and hashes in memory, never a task result or an environment. The replay record is a file under `.shinsoku/cache/replay/`.
- It exits after 30 minutes without a run (`--idle`) and stops on `shinsoku daemon stop`. There is one daemon per tree, user and shinsoku version, so a new build never talks to an old daemon, and a restarted daemon never serves the record of an earlier one. A lock next to the socket, held while the daemon runs, keeps a second daemon of the same tree from starting even when the first is slow to answer, and a daemon removes its socket on exit only if it is still the one it bound.
- It answers "unknown" whenever it cannot be sure: an overflowed event queue, the watch limit (100000 folders) reached, a folder moved, a folder on another device, a symlink out of the tree or into `.shinsoku`, `.vtc` or the git objects, a hard link, a clock jump, a file system other than ext4, xfs, btrfs or tmpfs, or a changed binary.
- `SHINSOKU_DAEMON=off` turns it off. It is off when `CI` is set, unless `SHINSOKU_DAEMON=on`. It never starts by itself.
- `shinsoku daemon status` prints the pid, the root, the version, the change counter and the number of folders watched.
- `shinsoku daemon start` runs it in the background, in its own session, and returns once it answers; its output goes to a log file next to its socket, mode 0600. `daemon logs` prints the last 50 lines of that log and `daemon logs --path` its path. `daemon restart` stops it, waits until it has exited and starts it. `daemon clean` stops it and removes its socket, lock file, log and the replay records under `.shinsoku/cache/replay/`, never following a link out of the project on the way there.
- An error in the daemon, the socket or the record never changes a result: the run scans.

<a id="coming-from-another-runner"></a>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/section-coming-from-turborepo-dark.svg">
  <img src="docs/assets/section-coming-from-turborepo-light.svg" alt="Coming from another runner" width="100%">
</picture>

| Other runner | shinsoku |
|---|---|
| `<runner> run <task>` | `shinsoku run <task>` |
| `<runner> ls` | `shinsoku ls` |
| `<runner> ls --affected` | `shinsoku ls --affected`: the tasks of the affected packages, each with the reason; `shinsoku ls --packages` lists the Go packages of each `go:` task |
| `<runner> run --affected` | `shinsoku run --affected`: [Affected packages](#affected) |
| `<runner> ls --output=json` | `shinsoku ls --packages --json`: the workspace packages, their paths, scripts and dependencies |
| `<runner> run build` with a `build` task in `turbo.json` | a `shinsoku.json` task `build` without `command` |
| `<runner> query affected [--tasks] [--exit-code]` | `shinsoku query affected [--tasks] [--exit-code]`: [Query](#query) |
| `<runner> query ls` | `shinsoku query packages` (`query ls` works too) |
| `<runner> query "<graphql>" [--variables file]`, `<runner> query --schema` | `shinsoku query "<graphql>" [--variables file\|json]`, `shinsoku query --schema`: [GraphQL](#graphql); the playground only with `query --playground` |
| `<runner> boundaries` | `shinsoku boundaries`: [Boundaries](#boundaries) |
| `<runner> run --graph` | `shinsoku graph` and `shinsoku run --graph` |
| `<runner> watch` | `shinsoku watch` |
| `<runner> prune <pkg> [--docker] [--production] [--out-dir] [--use-gitignore]` | `shinsoku prune <pkg> [--docker] [--production] [--out-dir] [--use-gitignore]`: [Pruning a JS workspace](#prune-js); `shinsoku prune <package pattern...>` for Go packages |
| `<runner> run --dry` | `shinsoku run --dry` |
| `<runner> gen workspace --empty` | `shinsoku gen workspace --name <name>`: [Generators](#generators) |
| `<runner> gen workspace --copy <name>` | `shinsoku gen workspace --copy <package> --name <name>`; a URL source is refused |
| `<runner> gen <generator>` | `shinsoku gen <generator>`, with a folder of templates in place of a plop file |
| `<runner> dev` with a `microfrontends.json` | `shinsoku run dev`: the same local proxy, [Microfrontends](#microfrontends) |
| `<runner> run --filter`, `<runner> ls --filter` | `shinsoku run --filter`, `ls`, `graph` and `prune --filter`: [Filtering packages](#filter) |
| `<runner> info`, `<runner> bin`, `<runner> docs` | `shinsoku info`, `shinsoku bin`, `shinsoku docs` (prints the address; no browser) |
| `<runner> daemon start\|stop\|status\|restart\|clean\|logs` | the same `shinsoku daemon` subcommands; `logs` prints the last lines instead of following the file |
| `<runner> scan`, `<runner> telemetry` | not implemented: `scan` is deprecated in the other runner, and shinsoku sends no telemetry to manage |

`shinsoku.json` reads the task fields the other runner uses (`command`, `dependsOn`, `inputs`, `outputs`, `env`, `cache`) and adds `go`.

<a id="prune-js"></a>

### Pruning a JS workspace

`shinsoku prune web` writes to `out/` the workspace packages `web` needs: `web` and every workspace package it depends on, directly or not, through `dependencies`, `devDependencies`, `optionalDependencies` or a workspace link. The lockfile is cut down to what the root package and the kept packages resolve. A kept entry is copied unchanged, except that a yarn key drops the descriptors no kept package asks for and `--production` drops the references to the packages it leaves out, so the install resolves the same versions as the original. npm (`package-lock.json` v2 and v3), pnpm (`pnpm-lock.yaml` v6 and v9), yarn 1, yarn 2 and later, and `bun.lock` are pruned. Pruning by name needs no configuration file; `--filter` reads the configuration like `run` does. Arguments that name workspace packages prune the JS workspace; Go package patterns (`./cmd/server`, `./...`) keep the Go prune; mixing the two exits 2.

With `--docker`, the layout is the one `<runner> prune --docker` writes, so a Dockerfile can cache the install layer:

| Path | Holds |
|---|---|
| `out/json/` | The root `package.json`, each kept package's `package.json`, `pnpm-workspace.yaml`, `.npmrc`, `.yarnrc.yml`, `bunfig.toml`, `.yarn/plugins`, `.yarn/releases`, `.yarn/patches`, the patch files the kept packages use, and the pruned lockfile: everything the install reads. |
| `out/full/` | The root `package.json`, the workspace files above, `.gitignore`, `.gitattributes`, the shinsoku or `turbo.json` configuration and the whole directory of each kept package. |
| `out/<lockfile>` | The pruned lockfile, and `pnpm-workspace.yaml` for pnpm. |

```dockerfile
COPY out/json/ .
RUN pnpm install --frozen-lockfile
COPY out/full/ .
RUN pnpm --filter web build
```

- `--production` follows only `dependencies`, `optionalDependencies` and `peerDependencies` between workspace packages, so a package reached only through `devDependencies` is left out. The kept manifests and the lockfile drop their references to it, so a frozen install still passes.
- `--use-gitignore` (default true) skips the files git ignores inside a kept package; `node_modules` and `.git` are always skipped. Outside a git repository nothing is skipped.
- `--filter` chooses the packages to prune instead of, or as well as, the names.
- The root `package.json` and `pnpm-workspace.yaml` keep their globs: a directory left out simply matches nothing.
- Patches survive the prune. yarn 2 and later keep a `patch:` entry and the entry it patches, including a patch applied through the root `resolutions`. pnpm keeps in `patchedDependencies` only the patches of kept packages, drops the others from the lockfile, the root `package.json` and `pnpm-workspace.yaml`, and copies only the patch files it keeps. The patch file paths come from `patchedDependencies` in `pnpm-workspace.yaml` or the root `package.json`, so a pnpm 11 lockfile, which stores only the patch hash, prunes too.
- A yarn 1 entry keeps the `<name>@<version>` descriptor a root `resolutions` entry adds to its key, so `yarn install --frozen-lockfile` accepts the pruned lockfile.
- A missing lockfile, a missing patch file the pruned lockfile names, an unknown package or an `--out-dir` that is not empty exits with the fix. In a root with no `go.mod` or `go.work`, a name no workspace package has exits 2 instead of falling through to the Go prune.

Checked in CI (`.github/workflows/prune.yml`, `go test -tags prunediff ./prune/`): for each package manager the pruned `json/` installs with `npm ci`, `pnpm install --frozen-lockfile`, `yarn install --frozen-lockfile`, `yarn install --immutable` and `bun install --frozen-lockfile`, the target runs after `full/` is copied over it, and the file tree of `out/` equals the one `<runner> prune web --docker` (the other runner 2.11.14) writes for the same fixture, with and without `--production`. A second test patches `ms` (kept) and `is-number` (left out) with `pnpm patch` and `pnpm patch-commit`, and `ms` with `yarn patch` and `yarn patch-commit -s`; the pruned `json/` installs frozen and `packages/b` loads the patched `ms`. A third test changes what the workspace resolves before it prunes: npm `overrides`, yarn 1 `resolutions`, pnpm `overrides` with a `catalog:` dependency, a workspace package reached only as a `peerDependency` (npm and pnpm, with and without `--production`), and `bun patch` of a kept and a dropped package; each pruned `json/` installs frozen, the target runs, and `packages/b` resolves the pinned or patched `ms`.

<a id="filter"></a>

### Remote cache

`--cache=local:rw,remote:rw` (or `remote:r`, `remote:w`) shares results through a server that speaks the remote cache HTTP API of the other runner: `GET`, `HEAD` and `PUT` on `/v8/artifacts/<hash>`, `teamId` or `slug` in the query, a Bearer token, `x-artifact-duration` and, with signing, `x-artifact-tag`.

A flag wins over its variable, a variable over the repository link (`shinsoku link`), and the link over the `remoteCache` key of `shinsoku.json` or `turbo.json`.

| Setting | Flag | Environment (first set wins) | Link, then `remoteCache` |
|---|---|---|---|
| Server address | `--api <url>` | `SHINSOKU_API`, `TURBO_API` | `api`, then `apiUrl` |
| Token | `--token <token>` | `SHINSOKU_TOKEN`, `TURBO_TOKEN` | the token `shinsoku login` stored for that address |
| Team | `--team <id or slug>` (`team_...` is sent as `teamId`, anything else as `slug`) | `SHINSOKU_TEAM`, `TURBO_TEAM`, `TURBO_TEAMID` | `team`, then `teamId`, then `teamSlug` |
| Signing | `--signature`, key from the environment only | `SHINSOKU_REMOTE_CACHE_SIGNATURE_KEY`, `TURBO_REMOTE_CACHE_SIGNATURE_KEY` | `signature` |
| Request bound | `--remote-timeout <duration>` or `--remote-cache-timeout <seconds>` (default 30s) | `TURBO_REMOTE_CACHE_TIMEOUT` | `timeout` (seconds) |
| Upload bound | | `TURBO_REMOTE_CACHE_UPLOAD_TIMEOUT` (seconds; default the request bound) | `uploadTimeout` (seconds) |
| Preflight | `--preflight` | `TURBO_PREFLIGHT` | `preflight` |

`remoteCache` also takes `enabled`: `false` turns the remote off unless `--cache` (or `TURBO_CACHE`, `TURBO_REMOTE_ONLY`) names it. `loginUrl` is accepted and ignored with a notice. Any other key, or a value of the wrong type, is an error.

`shinsoku login [--api <url>]` reads a token from `--token`, `SHINSOKU_TOKEN` or `TURBO_TOKEN`, or else one line of stdin, so it works in CI (`printf '%s\n' "$TOKEN" | shinsoku login --api https://cache.example`); at a terminal it asks without echo. `--manual` is accepted: there is only the manual login. It checks the token against the server and stores it only if the server takes it, in `auth.json` of the user config folder (`$XDG_CONFIG_HOME/shinsoku` or `~/.config/shinsoku` on Linux, `~/Library/Application Support/shinsoku` on macOS, `%AppData%\shinsoku` on Windows), keyed by the server address. The file is written through a new temporary file and a rename: mode `0600` on Unix and, on Windows, an ACL that grants access to the current user alone, with inheritance off. A run sends a stored token only to the address it was stored for, and on Unix ignores it with a warning when other users can read the file. The token is never printed, never in a report, a log or a profile, and never in a cache key. `shinsoku logout [--api <url>]` forgets the token of one address, or every token. Browser and SSO login of a hosted provider (`--sso-team`, `--login`) are not available: shinsoku has no login service of its own, and `cache serve` checks a static token; create the token with your provider and pass it to `login`.

`shinsoku link [--api <url>] [--scope <team>] [--yes]` writes the address and team to `.shinsoku/remote.json`; it asks first at a terminal and needs `--yes` otherwise. A linked repository uses the remote cache without a flag (`--cache=local:rw,remote:rw`, or `remote:r` under `TURBO_REMOTE_CACHE_READ_ONLY`), unless `--cache` says otherwise or `remoteCache.enabled` is `false`. `shinsoku unlink` removes the file.

- None of these variables, nor `SHINSOKU_SCM_BASE`, `SHINSOKU_SCM_HEAD`, `TURBO_SCM_BASE` and `TURBO_SCM_HEAD`, reaches a key, even in loose env mode: a new token, signing key, team or server address keeps every cached result, local and remote, and a secret is never an input of a hash.
- A local hit never waits for the network. Only a key the local cache lacks is asked of the server, and what comes back is kept locally, so the next run is a local hit. A result a run stores is uploaded with its output files and log.
- A remote failure never fails a run: the first one prints a warning, the rest of the run uses the local cache, and the request that failed is a miss. Every request ends at the timeout. The token is never printed, and never sent over plain `http` to a host that is not loopback: such an address is refused with the fix (use `https`). It is never sent to another host either: a redirect, or a preflight `Location`, to another scheme, host or port drops it.
- With `--signature` every upload is tagged with an HMAC-SHA256 of the artifact bound to its hash and team, and a download without a valid tag is a miss. Asking for signing without a key ignores the remote cache instead of running unsigned.
- An artifact that does not unpack, whose entry is not the key asked for, is not a passing result, lists a file twice or with a mode beyond the permission bits (setuid, setgid, sticky), or whose files do not match their digests is a miss and leaves nothing in the local cache.
- A remote hit is used only when it carries a verified signature (`--signature`) and the step has earned the configured agreements locally. Without `--signature`, anyone who may write to the server could plant a result, so an unsigned remote hit always runs and is checked, whatever the step's streak; its passing run then replaces it in the local cache. The local cache records that an entry came from the remote and a fingerprint of the signing key it was verified with (never the key itself), and uses the entry only while that key is the current one: after a key change, or in a run without `--signature`, it runs and is checked like an unsigned hit, so rotating a leaked key ends the trust earned under it. An entry's tree, commit and run come from the local run, never from the archive, so a step that declares no inputs is never served from the remote. A run that agrees with an unsigned remote entry is recorded but never adds to the step's streak, so planted entries cannot speed up trust.
- A signing key is one trust domain: whoever holds it can make any of its holders run their result. Give each team or project its own key and never reuse one across them; the server ignores the team, so two teams that share a key and a server also overwrite each other.
- A local entry records the entry format it was written with; an entry from an older shinsoku, including one fetched from a remote before remote entries were marked, is a miss and is stored again by the next passing run.
- The remote name of a key also covers the operating system and architecture, so a Linux artifact is never served to another platform.
- The local cache stages every remote artifact, so `local` access does not stop a remote hit or a remote-bound result from passing through it.

`shinsoku cache serve --dir <path> [--addr 127.0.0.1:8080] [--token <token>] [--max-upload <size>] [--max-store <size>]` serves the same API from a folder, for a team that wants no third-party service. It listens on `127.0.0.1` by default, and a non-loopback `--addr` is refused unless a token is set; without a token it answers only requests whose `Host` is `localhost`, a `127.0.0.0/8` address or a bracketed loopback IPv6 literal such as `[::1]`, so a web page cannot reach it through a rebound name (HTTP 403). `--max-upload` (default `1gb`) refuses a larger artifact with HTTP 413, and `--max-store` refuses an upload that would take the store past it with HTTP 507; sizes read like `cacheMaxSize`. The store counts each artifact rounded up to 4 KiB plus 4 KiB for its metadata, so empty uploads cannot fill the disk with files, and an upload holds its declared size (or `--max-upload` when it declares none) from its first byte, so concurrent uploads cannot pass the bound together. The server keeps a running total from its start, when it also deletes the temporary files an earlier run left; run one server per folder. There is no eviction: a full store stays full and every later upload gets 507, so the cache stops learning until you stop the server, delete the oldest `<hash>.artifact` and `<hash>.meta` files, and start it again. An artifact and its metadata are renamed into place after the upload, and metadata that does not match the size of its artifact is ignored; a tag read in the moment between the two renames may belong to the previous artifact, and then it fails verification, so the artifact reads as unsigned. There is no TLS, so put a proxy in front of it on a shared network; the team query is accepted and ignored, so one server is one cache. It answers an `OPTIONS` preflight without the token (HTTP 204, allowing `Authorization` and the artifact headers), so `--preflight` works against it.

The archive is a tar inside a zstd frame, the form the other runner reads, with the files at their project paths plus `.shinsoku/entry.json` and `.shinsoku/log`. The standard library has no zstd, so shinsoku writes stored (uncompressed) zstd blocks and reads stored blocks and gzip only. A download is streamed to a folder inside the local cache (`.remote` under the cache folder, not the system temp folder, which may be RAM) and unpacked from there, never held whole in memory; an archive over 1 GiB, or one whose decoded tar passes 1 GiB, is a miss. Checked against the other runner 2.11.14 (`mise run turbo-diff`): the server takes what the other runner writes with the real API, the other runner restores an artifact shinsoku wrote (also signed), and shinsoku reads the artifact the other runner wrote as a miss, since the other runner compresses its blocks. The two tools use different task hashes, so they do not hit each other's results by themselves.

### Filtering packages

`--filter` chooses workspace packages for `run`, `ls`, `graph` and `prune`; the tasks of the chosen packages run, with the tasks they need unless `--only` is set. Several `--filter` flags union, and each `!` selector then subtracts. With only `!` selectors, every package is the start.

| Selector | Chooses |
|---|---|
| `web`, `@acme/*`, `*-app` | A package by name, or every name a `*` glob matches. A name that is not a glob and matches no package stops the run with the list of names. |
| `./apps/*`, `{./apps/web}` | The packages whose directory matches the glob, relative to the project root. |
| `...web` | `web` and the packages that depend on it, directly or not. |
| `web...` | `web` and the packages it depends on. |
| `...^web`, `web^...` | The same without `web`. |
| `[HEAD~1]` | The packages with changes since the merge base of that ref and `HEAD`, including staged, unstaged and untracked files. |
| `[main...HEAD]` | The packages changed from the merge base of the two refs to the second, committed changes only. |
| `web{./apps/*}[HEAD~1]` | A name, a directory and a range together narrow to the packages that match all of them. |
| `!web`, `!./apps/*`, `!...[main...HEAD]` | The packages the selector chooses are removed from the result. |
| `tag:check`, `tag:"a label"` | The tasks whose `tags` hold the label, and the tasks of the packages whose package `turbo.json` `tags` hold it; exact and case-sensitive. `run`, `ls`, `graph`, `query` and `watch` only. |
| `...tag:check`, `tag:check...`, `...^tag:check` | The same through the task graph: the tasks that need them, or that they need, directly or not; `^` leaves the tagged tasks out. |
| `tag:check{./apps/*}[HEAD~1]` | Tagged tasks of the packages the directory and the range choose. |
| `web#build`, `...web#build` | One task, and with `...` the tasks around it in the task graph. |

Task `tags` in the root `turbo.json` or `shinsoku.json` reach the same task of every package; a package `turbo.json` replaces them, `[]` clears them and `["$TURBO_EXTENDS$", ...]` appends. Tags never change a cache key, and `--dry=json` lists them. `query tasks` and `query affected --tasks` list the tasks a task selector chooses (with their `tags` in `--json`); `query packages` and `query affected` list the packages that hold them. `boundaries` and `prune` select packages and refuse a task selector with the fix.

A rename counts both paths. A changed file reaches the package whose directory holds it; a file that matches `globalDependencies` or the default `always` list (the configuration, task runner files, `mise.toml`, `.tool-versions`) reaches every package. A changed file outside every package reaches none. A shallow clone that lacks the history a range needs counts every package as changed and says so on stderr. A syntax error or an unknown ref exits 2 with the fix. `prune --filter` prunes the chosen packages of a JS workspace, and in a repository with a `go.mod` or `go.work` at the root adds `./<dir>/...` for each chosen package to the Go package patterns. The range is read with `git diff` and `git merge-base`, because decoding a range needs delta decoding and rename rules the in-process reader does not carry.

<a id="affected"></a>

### Affected packages

`--affected` is `--filter=...[main...HEAD]` plus the staged, unstaged and untracked files: the packages with changes and the packages that depend on them. `SHINSOKU_SCM_BASE` and `SHINSOKU_SCM_HEAD` name the refs (`TURBO_SCM_BASE` and `TURBO_SCM_HEAD` work too); with a head set, only committed changes count. With no base set, the base is `main`, then `origin/main`; if neither exists the command exits 2 and names the variable to set. With `--filter`, only the packages both choose are affected.

The unit is the package: any changed file of a package affects all its tasks, and a file that matches `globalDependencies`, the default `always` list, a configuration file at the root (`shinsoku.yml`, `shinsoku.json`, `turbo.json`, `turbo.jsonc`) or the root `package.json` affects every package. A changed lockfile affects the packages whose external dependency closure (the same one the cache key uses) differs between the merge base and the head, and the packages that depend on them; when the two closures cannot be compared, every package. A rename counts both paths. A shallow clone that lacks the history counts every package as affected and says so on stderr. Each task in the run report (`shinsoku report --json`) carries `affected` (with its `status` and `exit_code`): `changed: <files>`, `depends on changed <packages>`, `global dependency <file> changed`, `dependencies changed in <lockfile>`, or `needed by an affected task` for a task an affected task needs. `ls --affected --json` carries the same field.

<a id="generators"></a>

### Generators

`shinsoku gen workspace --name <name>` adds an empty package to a JS workspace: a `package.json` with `version` `0.0.0`, `private` and placeholder `dev`, `build`, `test` and `lint` scripts, and a `README.md`, the same files `<runner> gen workspace --empty` writes. `--type app` puts it in the folder of the `apps/*` workspace glob, `--type package` (the default) in that of `packages/*`, else the first `<dir>/*` glob; a scoped name keeps only its last part for the folder. `--destination <dir>` chooses the folder. The root `package.json` and the lockfile are not changed; run the package manager's install to link it.

`shinsoku gen workspace --copy <package> --name <name>` starts the package from an existing workspace package, named or given by its folder, instead of empty: the files git tracks in it (staged additions included; untracked and ignored files, such as `node_modules` and build output, are left behind; a tracked file such as a committed `.env` is copied like any other, so review what the source tracks; a tracked file deleted from the folder is skipped) are copied with their executable bit, and only the `name` of the copy's `package.json` is rewritten, in place, so the rest of the file keeps its order and spacing. Only that top-level `package.json` makes a package; a nested one, such as `src/package.json`, is copied as a plain file. `--destination` and `--type` place it as for an empty package; a destination inside the source package, a name another package has, a folder that already holds files, a source that is not a regular file (a symbolic link) or a package without a tracked `package.json` exit 2. A URL source is refused: shinsoku fetches no code from the network, so clone the repository, add the package to the workspace and copy it by name. `--empty` is the default and cannot be given with `--copy`. `--root <dir>` is `--cwd`.

A custom generator is a folder `generators/<name>/` with a `generator.json`:

```json
{
  "description": "A library",
  "destination": "packages/{{ name | kebab }}",
  "prompts": [
    {"name": "name", "message": "library name", "required": true},
    {"name": "license", "default": "MIT"}
  ]
}
```

`shinsoku gen <name> --name "Data Grid" --license Apache-2.0` renders every other file of the folder under the destination (`--destination` overrides it). Each prompt is a flag, or an answer after `--args`, in the order `generator.json` lists the prompts (`shinsoku gen lib --args "Data Grid" Apache-2.0`); an answer and a flag for the same prompt must agree. An answer that starts with `-` goes after `--` (`--args -- -x`), which ends the flags. A required prompt without a flag or a default exits 2 and names the flag, and nothing prompts on the terminal. `args` and `root` are not prompt names, since `gen` reads them itself. `{{ name }}` stands for the value of the prompt `name`, and `{{ name | kebab }}` for it passed through a filter: `lower`, `upper`, `kebab`, `snake`, `camel` or `pascal`, chained left to right (`{{ name | kebab | upper }}`). Placeholders are expanded in every file and folder name, so `{{ name | pascal }}.tsx` names a file. Only a file ending in `.tmpl` has its content expanded too, and it loses the suffix; other files, such as code that uses `{{`, are copied as they are. A placeholder that names no prompt, an unknown filter or a `{{` without `}}` is an error that lists them. Nothing in a template runs code: a placeholder is a name and filters, nothing else. `shinsoku gen` lists the generators.

Both forms check the whole plan before writing anything:

- A path that renders outside the project, an absolute path or one with `..`, is refused, and writes go through the project root, so a symlink cannot lead out of it. A `generators/` folder or generator folder that is a symbolic link is refused.
- A file that already exists stops the command with nothing written, unless `--force`. A folder where a file goes, a file where a folder goes, or two files of the plan on one path stop it even with `--force`. `--force` replaces a symbolic link with a regular file and never writes through it, and an overwritten file takes the template's mode. A write that fails halfway removes only the files and folders it created and puts back what it replaced, content, mode and links; a file that appears after the check is never overwritten without `--force`.
- In a JS workspace, a generated `package.json` must land in a folder the workspace globs cover and carry a name no other package, and no other file of the plan, has. After writing, the workspace is read again and each new package is shown as it joins. Outside a workspace, a `package.json` is written like any other file.
- `--dry-run` prints the files that would be written and writes nothing; it fails where the real run would.

`shinsoku gen` lists a generator whose `generator.json` does not load with its error, and warns that a `generators/workspace` folder is hidden by the built-in generator.

<a id="microfrontends"></a>

### Microfrontends

A `microfrontends.json` (or `microfrontends.jsonc`) in one workspace package puts several applications behind one local port. `shinsoku run` starts the proxy when it runs the development task of one of its applications, and stops it when the run ends, Ctrl-C included, after the tasks and their process groups.

```json
{
  "applications": {
    "web": {"development": {"local": 3000}},
    "docs": {
      "routing": [{"paths": ["/docs", "/docs/:path*"]}],
      "development": {"local": 3001}
    }
  },
  "options": {"localProxyPort": 3024}
}
```

With a persistent `dev` task, `shinsoku run dev` starts `web#dev` and `docs#dev`, and `http://localhost:3024/docs/intro` reaches `docs` on port 3001 while every other path reaches `web`. `shinsoku microfrontends` prints this table, and `--json` the same as JSON.

| Key | Meaning |
|---|---|
| `applications.<name>` | One application, in file order. Its package is the workspace package `<name>`, or `packageName`. |
| `development.local` | Where it listens: a port, `host:port` or an `http://` URL with a port. Required. |
| `development.task` | The task that serves it, `dev` by default. The proxy starts when a run includes `<package>#<task>` as a persistent task. |
| `routing[].paths` | The paths it owns. The one application without `routing` is the default and takes every other path; there must be exactly one. |
| `options.localProxyPort` | The proxy port, `3024` by default. It listens on `127.0.0.1`. |

- A path pattern is matched segment by segment and case-sensitively against the path as sent, with empty segments and a trailing slash ignored: `/docs` matches `/docs` and `/docs/`, never `/docsx`; `:name` matches one segment; a last `:name*` matches any number and `:name+` at least one. An optional `:name?` or a regular expression is refused at load, as the other runner's proxy refuses it. Dot segments (`/docs/../x`) are resolved before matching, and the path is passed on as sent. The first application, in file order, with a matching pattern takes the request.
- An application that is not answering, because its task stopped or has not started, gets a 502 that names it and its task. The request never falls through to another application.
- The development task of each application gets `TURBO_PORT` and `TURBO_MFE_PORT` set to its port and `TURBO_TASK_HAS_MFE_PROXY=true`, as under the other runner, so a server can listen on the port the file names.
- A taken proxy port stops the run before any task starts and names the fix. So does an application on the proxy's own port, two applications on one address, or one key given twice. A request that comes back to the proxy carrying its `X-Shinsoku-Mfe-Hop` header gets a 508 instead of looping.
- The other runner's proxy also refuses an application port outside 3000 to 9999; shinsoku accepts any port, and any host: the file is trusted like the `package.json` scripts, and it may name a host off this machine.
- `$schema`, `version`, `options.disableOverrides`, `development.fallback`, `routing[].group`, `routing[].flag`, `assetPrefix` and `projectId` are read and ignored, with one line each on stderr from `run` and `shinsoku microfrontends`; any other key is refused. Because `assetPrefix` is ignored, a child application's assets under that prefix reach the default application unless a `paths` entry routes them. Two configuration files in one workspace are refused.
- A file that is refused stops only a run that includes the development task of an application it names (or of the package that holds it). Any other run, such as `run storybook` or `run dev --filter <other>`, prints one `microfrontends ignored` line on stderr and runs without the proxy.
- The request keeps its `Host` and gains the `X-Forwarded-*` headers.

<a id="query"></a>

### Query

`shinsoku query` answers three questions without running anything. It prints a table, or with `--json` a document whose shape only grows: a field is added under the same `schema`, never renamed or removed.

| Command | Answers |
|---|---|
| `query packages [--filter s] [--affected]` | The workspace packages: name, path, every package each depends on (directly or not), and every package that depends on it. |
| `query tasks [task...] [--filter s] [--affected]` | The tasks: id, package, needs, command, the inputs a change is matched against (root-relative globs), outputs, whether it is cached, whether it is persistent, and its `tags` (when it has any). A task selector (`--filter=tag:check`, `web#build`) chooses the tasks. |
| `query affected [--tasks [task...]] [--exit-code]` | The affected packages, or with `--tasks` their tasks, each with every reason. |

`affected` uses the base and head of [`--affected`](#affected); `--base <ref>` and `--head <ref>` override them. `--exit-code` exits 1 when anything is affected and 0 when nothing is, so a CI step can skip work; a usage or configuration error exits 2. A package's `reasons` list every cause, in this order and with no truncation:

| `kind` | Fields | Means |
|---|---|---|
| `global` | `file` | A global file changed (`globalDependencies`, the default `always` list, a root configuration file, the root `package.json`); every package lists each one. |
| `file` | `file` | A file of the package changed. A rename lists both paths. |
| `lockfile` | `file`, `detail` | The lockfile (`file`, the first lockfile among the changed files, the one `detail` names) changed and the package's external dependency closure differs, or the closures could not be compared. |
| `dependency` | `package`, `path` | A package it depends on changed; `path` is the shortest chain of workspace edges from this package to that one (`["web", "a", "b"]`). |
| `shallow` | `detail` | A shallow clone lacks the history, so every package counts. |

```json
{
  "schema": 1,
  "query": "affected",
  "base": "main",
  "affected": true,
  "packages": [
    {"name": "web", "path": "apps/web", "dependencies": ["a", "b"], "dependents": [],
     "reasons": [{"kind": "dependency", "package": "b", "path": ["web", "a", "b"]}]}
  ],
  "notes": []
}
```

Here `web` depends on `a`, which depends on `b`, so its `dependencies` (every package it depends on, directly or not) are `a` and `b`. `head` is present only when one is set; `affected` only for `query affected` and `--affected`; `packages` (for `query packages` and `query affected`) or `tasks` (for `query tasks` and `query affected --tasks`) is always present and always an array, `[]` when nothing matches. A task carries the reasons of its package. The affected set and the reason of each package agree with `<runner> query affected` (checked against the other runner 2.11.14 with `mise run turbo-diff`); where the other runner gives one reason, shinsoku lists every one.

<a id="graphql"></a>

#### GraphQL

`shinsoku query '<query>'`, or a `.gql` or `.graphql` file, runs a GraphQL query over the packages, tasks, affected packages and tasks, and the global environment, and prints `{"data": ...}`. `shinsoku query --schema` prints the schema in SDL. `--variables` takes a JSON object, or a file that holds one; `--gate` and `--cwd` apply as above, and the flags of `query packages|tasks|affected` are refused with a query.

```sh
shinsoku query 'query { packages { items { name path } } }'
shinsoku query '{ affectedPackages(base: "origin/main") { items { name reason { __typename ... on FileChanged { filePath } } } } }'
shinsoku query 'query($tasks: [String!]) { affectedTasks(tasks: $tasks) { items { fullName } withDependencies { length items { fullName } } } globalEnvironment { env passThroughEnv } }' --variables '{"tasks": ["build"]}'
```

| Root field | Returns |
|---|---|
| `packages` | Every workspace package. |
| `package(name)` | One package, or `null`. |
| `affectedPackages(base, head)` | The affected packages, each with its first `reason`. |
| `affectedTasks(base, head, tasks)` | The tasks of the affected packages, or only the tasks named. |
| `globalEnvironment` | `env` (the `globalEnv` names and the names of the values every task gets) and `passThroughEnv` of the root `shinsoku.json` or `turbo.json`; empty for `shinsoku.yml`. |

A collection has `items`, `length` and `count`, and a task collection `withDependencies` (its tasks and every task they need). A package has `name`, `path`, `tasks`, `directDependencies`, `allDependencies`, `directDependents`, `allDependents` and `reason`; a task has `name`, `fullName`, `package`, `script`, `command`, `directDependencies`, `allDependencies`, `withDependencies`, `environment`, `tags`, `inputs`, `outputs`, `cache`, `persistent` and `reason`. A `reason` is one of `FileChanged { filePath }`, `GlobalDepsChanged { filePath }`, `LockfileChanged { detail }`, `DependencyChanged { dependencyName path }` and `ScmError { message }`; select `__typename` and the fields with `... on Type { }`.

The subset is one `query` operation with an optional name and variables (with defaults), fields, aliases, arguments, inline fragments and `__typename`. Named fragments, directives, block strings, mutations and subscriptions are refused, as are an unknown field or argument, a missing required argument, an undeclared variable and a value in `--variables` the query does not declare. A query is at most 256 KiB, nests at most 64 levels (selections, list and object values, and types), and holds at most 2000 fields and 100 aliases. Each refusal prints `{"data": null, "errors": [{"message", "locations": [{"line", "column"}]}]}` and exits 2. The other runner's `packages(filter)`, `taskFilter`, package `tags`, `hash` and `logFile` are not implemented. `shinsoku query --playground [--addr host:port]` serves a small page to run queries in a browser, until Ctrl-C; it is served only on request, never by `shinsoku query` alone (which exits 2 with the usage). It listens on a loopback address only (default `127.0.0.1` on a free port, printed): a name in `--addr` must resolve to loopback addresses only, and the address it bound is checked again. It answers only requests whose `Host` is a loopback name with the port it listens on, so another site cannot reach it through DNS rebinding, takes queries only as `application/json` `POST /graphql` (a cross-site form cannot send one), and sends the page with a content security policy; a body is at most 1 MiB, and a request must arrive within 30 seconds. Each query reads the workspace again, so edits show without a restart.

<a id="boundaries"></a>

### Boundaries

`shinsoku boundaries` reads every `.js`, `.jsx`, `.ts`, `.tsx`, `.mjs`, `.cjs`, `.mts` and `.cts` file of each workspace package that git tracks or does not ignore (`node_modules` never) and reports, with the file and line:

| `kind` | When |
|---|---|
| `outside-package` | A relative, absolute or tsconfig `paths` import resolves outside the package directory. `target` is the file it reaches, and `tasks` names the cached tasks of the package whose inputs do not hash that file, so a change there would not rerun them. |
| `undeclared-dependency` | A static import, re-export, `require()` or `import()` names a package that the package's `package.json` does not list in `dependencies`, `devDependencies`, `peerDependencies` or `optionalDependencies`. Node builtins (`fs`, `node:fs`), URLs and `#` subpath imports pass; a type-only import passes when `@types/<name>` is declared. |
| `tag-denied` | A package with a tag has a dependency (or dependent), directly or through others, whose tag or name the tag's `deny` lists. `path` is the shortest chain of workspace edges, importer first. |
| `tag-not-allowed` | The same, for a package that matches nothing in the tag's `allow`; a package without tags matches nothing. |

A comment holding `@boundaries-ignore` that ends on the line before an import, or before it on its own line, skips that import, even when it follows code, as in the other runner. A tsconfig `paths` import takes the pattern TypeScript takes: an exact one, else the one with the longest prefix before `*`. Tags are the `tags` of a package `turbo.json` (or `turbo.jsonc`). The rules are the `boundaries` key of the configuration file shinsoku reads, the root `shinsoku.json` or `turbo.json`, in the other runner's shape. `shinsoku.yml` cannot declare them, and a `turbo.json` with `boundaries` next to it exits 2 with the fix, instead of lending its rules:

```json
{
  "boundaries": {
    "implicitDependencies": ["virtual-env"],
    "tags": {
      "public": {"dependencies": {"deny": ["internal"]}},
      "internal": {"dependents": {"allow": ["public", "@repo/admin"]}}
    }
  }
}
```

`allow` and `deny` take tags or package names; `"allow": []` allows nothing. `implicitDependencies` are packages any package may import without declaring them. An unknown key or a value of the wrong shape stops the load, for `run` too. A tsconfig `paths` alias is read from the package's own `tsconfig.json` (`extends` is not followed). `--filter` checks only the packages it selects. Exit 0 when there is no violation, 1 when there is one or more, 2 for a usage or configuration error. `--json` prints `{"schema": 1, "files", "packages", "violations": [...]}`; a field is only ever added under the same schema. The violations agree with `<runner> boundaries` (checked against the other runner 2.11.14 with `mise run turbo-diff`).

<a id="isolation"></a>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/section-isolation-dark.svg">
  <img src="docs/assets/section-isolation-light.svg" alt="Isolation" width="100%">
</picture>

`isolate: worktree` checks out `HEAD` into a temporary git worktree and runs the task there. The project needs a commit. A dirty tree is refused unless `--allow-dirty`. The worktree is removed when the task ends, unless the task failed and you kept it to inspect. Its key hashes the mode and object id each input has in `HEAD`, not the bytes on disk, so an edit `git status` does not report can never store the pass of `HEAD` under the edited content. The key follows the mode in `HEAD`, not the file type on disk: a regular file in `HEAD` keeps its `HEAD` key when the disk holds a symlink. A symlink in `HEAD` is keyed by its text and the `HEAD` object of its target; one that leaves the project, whose target is not in `HEAD`, or that differs from the link on disk makes the task uncacheable. Declared inputs that are not in `HEAD` are left out, as the worktree does not have them, and a submodule's files are not keyed. Filters, `core.autocrlf` and `.gitattributes` change the bytes the worktree checks out without changing the key unless `.gitattributes` is an input.

### Windows

- A command runs through `sh -c` when `sh` is on `PATH` (Git for Windows puts it there), otherwise through `cmd /d /s /c "<command>"`, so a command that starts with a quoted program keeps its quotes and no AutoRun command runs first.
- Each command runs in its own job object. When it ends, times out or is cancelled, every process it started is killed, including one in the background; if shinsoku itself dies, the job dies with it. There is no graceful stop: a cancelled command is killed at once.
- `TMPDIR`, `TEMP` and `TMP` all name the task's temporary folder. Variable names, base, declared and passed alike, match without case.
- CPU time and peak memory are those of the whole job; peak memory is the largest committed memory of one of its processes.
- Keys name files with `/` and hash the bytes on disk, so the same files give the same key as on Linux; an `isolate: worktree` task keys its inputs by their `HEAD` objects instead. A checkout with `core.autocrlf=true` has CRLF files and so other keys; `* text=auto eol=lf` in `.gitattributes` keeps LF on every system.
- Keys carry no operating system, and only declared variables reach them, so a pass recorded on Linux can be served on Windows through a shared cache, and the other way round; CI checks that one fixture gets the same keys on Linux, macOS and Windows, in the default mode and in strict mode (those jobs run with the `full` or `portability` label). To keep the systems apart, declare a variable that differs between them, such as `OS`, which Windows sets to `Windows_NT`.
- A kept input digest is reused while the file's index, size, write time and change time stay the same. Windows lets a program set the change time back, which Linux does not; a tool that rewrites a file at the same size and restores all its times gets the kept digest served.
- With `core.symlinks=false`, a symlink in git that is checked out as a plain file makes the tree unhashable. With `core.ignorecase=true`, so do two tracked paths that differ only by case but are one file on disk. The run says which paths.
- The daemon is Linux only and the interactive interface needs Linux or macOS; elsewhere the stream view is used.

<a id="license"></a>

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/assets/section-license-dark.svg">
  <img src="docs/assets/section-license-light.svg" alt="License" width="100%">
</picture>

[MIT](LICENSE).
