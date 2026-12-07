# gate-engine

`gate` runs your project's full check as parallel steps, in any language, and records the status, wall time, CPU time, peak memory and log of every step. It splits a long test step into shards that finish together, from the times of earlier runs. It proves that the parallel run agrees with a serial run, test by test for a split step, so a faster check is never a different check.

## Install

Requires Go 1.27 or later, on Linux or macOS.

```sh
go install github.com/versatile-sh/gate-engine/cmd/gate@latest
```

## Quick start

A long serial check fails late, one step at a time, and leaves no record of which step failed or how long each took. `gate` runs what can run together, keeps going after a failure so one run reports every failing step, and keeps every run on disk.

```sh
gate init                              # writes gate.yml (from mise.toml's check task when there is one)
gate plan                              # the steps in waves: what can run together
gate run --serial --label reference    # the reference run, one step at a time, in file order
gate run                               # the parallel run
gate report                            # the last run: slowest steps, failures with the end of their logs
gate compare <reference run> <parallel run>
```

A run prints one line when a step starts and one when it ends:

```text
gate check: 4 steps, parallel, 8 jobs, run .gate/runs/20261207T200626Z-nogit-parallel
start    build
ok       build  300ms
start    lint
start    unit
ok       lint  500ms
ok       unit  600ms
start    integration
FAIL     integration  400ms  "sleep 0.4 && test -z \"$BREAK\"" exited 1  log .gate/runs/20261207T200626Z-nogit-parallel/steps/integration.log
FAILED in 1.31s: gate report 20261207T200626Z-nogit-parallel
```

`gate compare` prints one line per step and a verdict:

```text
SAME  build
SAME  lint
SAME  unit
DIFF  integration: status passed vs failed
DIFF: 1 of 4 steps differ between 20261207T200623Z-nogit-serial-reference and 20261207T200626Z-nogit-parallel
```

`gate` with no arguments prints the help. `plan`, `run`, `report` and `compare` take `--json`.

| Exit status | Meaning |
|---|---|
| 0 | Every step passed; `compare`: every step is the same; `verify`: every split is complete |
| 1 | A step failed, timed out, was cancelled or skipped; `compare`: a step differs; `verify`: a split drops or doubles a unit |
| 2 | Usage or configuration error; nothing ran |

### Commands

| Command | Does |
|---|---|
| `gate init [--from <source>:<arg>] [--expand t,t\|all] [--independent t,t\|all] [--force]` | Writes `gate.yml`. `--from mise:<task>` expands a mise task; `--expand` and `--independent` give one step per command of a nested task ([From mise](#from-mise)). Without `--from`, a `mise.toml` with a `check` task is used, otherwise a commented starter file is written. Refuses to overwrite without `--force`. Writes `.gate/.gitignore` (`*`) so run records never show in `git status`; the project's own `.gitignore` is never edited |
| `gate plan [gate]` | Prints the steps in waves, with their needs, locks and isolation, the shards of each split step with their estimated time, and the balance of each split. `--jobs N` is the shard count used while no time is recorded; `--serial` shows the reference run |
| `gate run [gate]` | Runs the gate. `--jobs N` (default half the CPUs), `--serial` (one step at a time, split steps unsplit), `--fail-fast`, `--only id,id` (with the steps they need; a split step's id selects all its shards), `--label text`, `--allow-dirty` (see [Isolation](#isolation)), `--keep-tmp` (keep the `TMPDIR` of failed steps), `--executor local` |
| `gate verify [gate]` | Checks, without running a step, that every split step runs each unit exactly once; exit 1 when a unit is dropped or doubled |
| `gate report [run]` | Prints the last run, or the named one |
| `gate compare <runA> <runB>` | `SAME` or `DIFF` per step; a split step is one row, compared package by package and test by test. `--allow-different-tree` accepts runs of different trees and says so in the output ([Proving a parallel gate](#proving-a-parallel-gate)) |

The default gate is the only one in the file, or the one called `check`. A run is named by its folder name or its path.

### Under mise

`gate` runs each command with `sh -c` directly, not through mise. mise runs an inline command with `sh -o errexit -c`, so `gate init --from mise` writes `set -e` in front of every generated command that holds a `;` or a newline: the generated step stops where mise stops, and the choice is visible in `gate.yml`. Commands you write yourself run as written. Run it where the project's tools are on `PATH`: in a shell with mise activated, or as `mise exec -- gate run`. Variables of mise's `[env]` section reach the steps only that way.

## gate.yml reference

```yaml
version: 1
gates:
  check:
    env: { GOWORK: "off" }
    steps:
      - id: tools
        run: go build -o .bin/ ./cmd/...
      - id: lint
        run: mise run lint
        needs: [tools]
        locks: [gocache]
        env: { FOO: bar }
        dir: sub/dir
        timeout: 30m
      - id: e2e
        run: ["cmd one", "cmd two"]
        isolate: worktree
      - id: test
        run: go test -race -count=1 -timeout 75m ./...
        needs: [tools]
        split:
          by: gotest
          target: 2m
          packages: ["./..."]
          flags: "-race -count=1 -timeout 75m"
          command: "go test {flags} {packages}"
```

| Key | Meaning |
|---|---|
| `version` | Always `1` |
| `gates` | Named gates; each has `steps`, a list run in file order when serial, and an optional `env` given to every step under the step's own `env` (the step's value wins) |
| `id` | Unique in the gate: letters, digits, `.`, `_`, `:` and `-`. Names the log file |
| `run` | One shell command, or a list run in order that stops at the first failure. Each runs with `sh -c` |
| `needs` | Ids that must pass first. A step whose need failed, timed out or was skipped is recorded as `skipped`, never as passed |
| `locks` | Named exclusive resources: two steps sharing a lock never run at the same time. Use them for a shared cache, a port, a database |
| `env` | Variables added to the inherited environment, over the gate's `env`. They also reach the listing of a split step (`go list`, `go test -list`), so a `GOFLAGS=-tags=…` plans the files the shards compile |
| `dir` | Working directory, relative to the project root |
| `timeout` | A Go duration (`90s`, `30m`). At the timeout the whole process group is killed and the step is `timed-out`. For a split step it is one deadline for all its shards, counted from the start of the first one, as in the serial run |
| `isolate` | `worktree`: run the step in a fresh detached git worktree of `HEAD` ([Isolation](#isolation)) |
| `split` | Shard the step ([Split steps](#split-steps)): `by` names the splitter, then exactly one of `target` (a duration each shard should take) or `shards` (a fixed count), then the splitter's own options. A key written twice is refused |

Every step gets its own empty `TMPDIR` outside the project, `<system temp>/gate/tmp/<project>/<run>/<id>`, removed when the step ends unless it failed and `--keep-tmp` is set; a `TMPDIR` in the step's `env` wins. When a step ends, and after each command of a `run` list, gate kills what is left of the step's process group: a server or a watcher started in the background stops with it, so a later command of the same list cannot use it. A process that leaves the group on purpose (`setsid`, a daemon that detaches) is not in the group and is not killed. Ctrl-C kills the process group of every running step. On Linux, when gate itself is killed (`kill -9`), the kernel kills the process each step command runs as (`Pdeathsig`); a process that command started in turn is not reached that way. Unknown keys, duplicate ids, unknown needs and cycles are rejected at load with a message that names the file, the step and the fix; nothing runs. `#` is reserved for shard ids and refused in an id you write.

### Split steps

A long test step finishes when its slowest package finishes. `split` cuts it into shards that each take about `target`, run in parallel like any other step, and finish together.

```sh
gate run --serial --label reference    # the unsplit reference; records the time of every package and test
gate plan                              # the shards, their estimates and the balance
gate verify                            # every package and test is in exactly one shard
gate run                               # the shards run in parallel; times are recorded again
gate compare <reference> <parallel>    # SAME: the same tests ran, with the same results
```

```text
wave 1
  vet
  test#01  est 700ms
  test#02  est 600ms
  test#03  est 310ms
wave 2
  done     needs test#01,test#02,test#03
split test by gotest: 3 shards, est max 700ms min 310ms, balance 0.44
```

- **Shards.** A split step is planned when it becomes ready, after every step it needs has passed, in the directory (or the worktree) where its shards run: a package or a test generated by a need is planned like any other. It becomes `test#01` … `test#NN` (zero padded, numbered from the slowest estimate). Each shard inherits `dir`, `env`, `needs`, `locks` and `isolate`; the step's `timeout` binds the shards together. A step that `needs: [test]` waits for every shard and for the completeness check. The same recorded times always give the same shards. `gate plan` and `gate verify` plan before anything runs, so for a split step with `needs` their shards are an estimate, and they say so.
- **Whole packages by default.** A package is never cut by test unless the step says `split: {tests: true}`: a package's tests then share one process, its `TestMain`, its process-wide state and its `-timeout`, exactly as in the serial run. A package over the target stays whole, and `gate plan` names it with its time (`example.com/m/p over target, whole (est 20s)`), so you see what to split in the code.
- **Cutting by test.** With `tests: true`, a package over the target is cut by top-level test, and its tests run in separate processes: they must not depend on one another, on shared process state or on one package timeout. `gate plan` and `gate run` say so once, and the proof against the serial run (`gate compare`) stays the judge. A package whose test names do not fit in one 64 KiB `-run` pattern stays whole, with a plan note.
- **Timeouts.** The step's `timeout:` is one deadline for the whole group, counted from the start of its first shard: when it expires every running and pending shard is `timed-out`, and so is the step, as in the serial run. `-timeout` in `flags` bounds one package binary in both modes; only for a package cut by test does it apply to each of its shards, and `gate plan` says so then.
- **No package.** When the patterns match no package (an empty module, a directory without Go files, every package excluded by build tags), the step runs its unsplit command as its only shard, so it fails with `no packages to test` exactly as the serial run does.
- **Nothing is left out.** Two shards catch what the listing did not see: for every package cut by test, a bucket runs that package with `-skip` of every listed test, and the last shard lists the packages again when it starts and runs every one no other shard names. When all shards have ended, gate lists the packages and tests again and fails the step, as `<id>#check` with its own log, when one ran in no shard or a test ran in two; every test of a package the plan cut is checked. A shard command longer than 32 KiB is written to `steps/<shard id>.<n>.sh` in the run folder and run as `sh <file>`, and the remainder shard reads its exclude list from a here-document, so no command line grows past the kernel's limit for one argument.
- **Times.** After every run, the time of each unit is recorded in `.gate/times/<step id>.json` (packages and top-level tests for `gotest`), merged over the earlier record; for a split step only when every shard passed and its completeness check passed. A package whose shard never passes is never measured: `gate plan` names the packages it estimates without a time. A cached result (`(cached)`) never replaces a measured time. A times file that cannot be read is treated as no times, with a warning. With no recorded time for any listed unit, the units are spread evenly by count over `--jobs` shards and `gate plan` says `UNBALANCED` until one run has completed. Delete the file to start over.
- **Locks.** Shards of a step with `locks` hold the same lock and run one at a time; `gate plan` warns about it. Give the shards their own cache instead when you can.
- **The reference.** `gate run --serial` runs the step unsplit, as one command, so the serial run stays the reference.
- **A plan that cannot be made.** When `gate run` cannot plan a split step (for example `go list` fails on a broken import), it says so in one line and runs the step unsplit as its only shard, so the failure shows up in the step log like on the serial run. `gate plan` and `gate verify` stay strict and stop there. A split option that breaks a rule is a configuration error everywhere.

#### The gotest splitter

| Option | Meaning |
|---|---|
| `packages` | Package patterns, default `["./..."]` |
| `flags` | Flags of `go test`, for example `"-race -count=1 -timeout 75m"`. They must hold `-count=1`, so no shard replays a cached result. Only flags gate knows to be safe when the package list is divided pass, written literally (`-name`, `-name=value`, `-name value`, one or two dashes, with or without `test.`): `-count`, `-race`, `-msan`, `-asan`, `-short`, `-v`, `-x`, `-work`, `-a`, `-fullpath`, `-p`, `-parallel`, `-shuffle`, `-cpu`, `-timeout`, `-tags`, `-vet`, `-mod`, `-modfile`, `-modcacherw`, `-overlay`, `-trimpath`, `-buildvcs`, `-cover`, `-covermode`, `-coverpkg`, `-ldflags`, `-gcflags=all=…`, `-asmflags=all=…`, `-benchmem`, `-benchtime` and the profile rates; the reason for each is in `splitter/gotest/flags.go`. Anything else is refused before anything runs, naming the field: an unknown flag, a word that is not a flag (packages go in `packages`), and any shell character (`$`, backticks, quotes, backslashes, `;`, `\|`, `&`, `<`, `>`, parentheses, globs, a leading `~` or `#`), because the shell would change the field after gate checked it. `-run`, `-skip`, `-json` and `-list` are refused: gate sets them per shard. `-bench`, `-fuzz`, `-failfast`, `-args`, `-c`, `-n`, `-exec`, `-toolexec` and the flags that write one file (`-coverprofile`, `-cpuprofile`, `-memprofile`, `-blockprofile`, `-mutexprofile`, `-trace`, `-outputdir`, `-o`) are refused with the reason. In `command`, the words before the first placeholder belong to the wrapper program and pass verbatim when they hold no shell character, flags included, and the same on every shard and on the unsplit command (for `go test` itself they are checked as `go test` flags); a word after the first placeholder and before `--` is refused, and the words after `--` get the same check as `flags`. The wrapper's own arguments are yours to vouch for: the completeness check, which fails the step unless the shards ran exactly the packages and tests of the unsplit command, is what catches one that changes the selection. The same check holds for `GOFLAGS`, split by go's own quoting rules, both in the step's `env` and as `go env GOFLAGS` reports it in the project directory when the run starts, in serial and parallel runs alike. The build flags among them (`-tags`, `-race`, `-msan`, `-asan`, `-mod`, `-modfile`, `-overlay`) are also passed to `go list` and `go test -list`, so planning sees the files the shards compile |
| `tests` | `true` lets a package over the target be cut by top-level test (see [Split steps](#split-steps)); default `false`, packages stay whole |
| `allow-cached` | `true` accepts `flags` without `-count=1`: shards may replay cached results, and those record no time |
| `command` | The command template, default `go test {flags} {packages}`; both placeholders are required. Use it for a wrapper such as `.bin/vxtest --all {packages} -- {flags}`: gate puts `-json`, `-run` and `-skip` at `{flags}`, so the wrapper must pass them to `go test`. Listing always uses `go list` and `go test -list` |

`run` must be exactly the `command` with the flags and the packages filled in; gate refuses the file otherwise and prints the `run` to write, so the unsplit and the split runs test the same packages with the same flags. Packages are packed whole by their recorded time; with `tests: true`, a package slower than `target` is cut by top-level test with an anchored `-run` pattern. Every command, unsplit or shard, is the `command` with `-json` in front of the flags, `> "$GATE_RESULTS"`: gate keeps the stream next to the step log as `steps/<id>.json`, writes its text into `steps/<id>.log` after the step ends (so the log reads like plain `go test` output, compile errors included), and reads times and test results from it. `gate plan`, `gate run` and `gate verify` run `go list` and `go test -list`, which compile the test binaries and run them to list their tests: package `init` functions and `TestMain` run during planning. With a warm build cache that takes seconds, cheap enough for a pre-push hook. When a listing fails, the error ends with the last lines of its stderr.

### Isolation

A step that writes into the tree (generated code, a formatter that rewrites files, a build that drops artefacts beside the sources) can break another step that reads the tree at the same time. `isolate: worktree` runs such a step in its own `git worktree add --detach` of `HEAD`, outside the project, under `<user cache>/gate/worktrees/<project>/<run>/<id>`, so no other step sees its files. The worktree is removed when the step passes or the run is cancelled and kept, with its path in the log and in `report.json`, when it fails; remove a kept one with `git worktree remove <path>`. A command that exits 127 in a worktree gets a hint: the file it needs is probably made by a need or untracked. When the project is a subdirectory of its repository, the step runs in the same subdirectory of the worktree.

A worktree holds `HEAD`, not your uncommitted changes, so `gate run` refuses an isolated step when the project is not a git repository or the tree is dirty. `--allow-dirty` runs `HEAD` anyway; an isolated split step is then planned in a worktree of `HEAD` too, so it plans what it runs. `.gate` never counts as a change. A fresh worktree also starts without ignored files (`node_modules`, build output): the step must create what it needs.

Use a `lock` instead when two steps share one resource that cannot be copied (a port, a database, a cache directory), or when the step must see your uncommitted changes. Use `isolate` when a step's writes into the tree are the problem.

### From mise

`gate init --from mise:<task>` reads `mise tasks info <task> --json`. Each top-level entry of the task's `run` becomes one step, chained in file order as mise runs them (each needs the one before); `gate init` prints the chain and how to release it, `--independent <entry>|all`. An id is never written with `#`:

- a command becomes a step with that command;
- a `{ task = "x" }` entry becomes the step `x`, whose `run` is the leaf command list of `x`, with nested tasks expanded in place; a nested task with another `dir` or `env` gets a `cd` and `export` prefix;
- a task's `depends` become `needs` on a step created once for each dependency, placed before its first user.

`{ tasks = [...] }` groups, `depends_post`, `wait_for`, a custom `shell` and a `run` that starts with `#!` (a script mise runs as a file with its own interpreter) are refused with a fix, because `gate.yml` has no equivalent. Read the generated file before the first run: two steps that write the same files need a lock or a `needs`.

A nested task with many commands becomes one long serial step. `--expand lint` turns each command of the task `lint` into its own step; `--expand all` does it for every task step. The ids are `lint-<tool>` when the command starts with a tool name (`lint-go-vet`, `lint-golangci-lint`, or `lint-<nested task>` for a command of a nested task) and `lint-01`, `lint-02` … otherwise. By default each command step needs the one before it, in file order, so the behaviour is unchanged, and a step that needed `lint` needs its last command. `--independent lint` (or `all`) also expands the task but drops that chain: declare it only for commands that do not depend on each other; a step that needed `lint` then needs every command step.

```sh
gate init --from mise:check --expand lint --independent test
```

## Run records

Every run writes `.gate/runs/<UTC time>-<short head commit, nocommit or nogit>-<serial|parallel>[-label]/`, with `report.json` and `steps/<id>.log`. A folder is never overwritten: a second run in the same second gets a `-2` suffix.

`report.json`, schema 1:

| Field | Meaning |
|---|---|
| `schema` | Schema version, `1` |
| `tool`, `version` | `gate` and its version |
| `name` | Folder name of the run |
| `gate`, `label` | The gate run and the `--label` |
| `git` | `{ "head": short commit, empty before the first commit, "dirty": true when the tree had changes, "tree": the hash of every tracked and untracked, not ignored file as it was on disk }`, or `null` outside a repository. The tree hash is computed in a temporary index with the skip-worktree and assume-unchanged bits cleared, so an edit to such a file counts, and into a temporary object directory removed afterwards: the project's index and `.git/objects` are never touched, and `git status` runs with `--no-optional-locks`. Nested repositories and submodules are hashed the same way and folded in, and so is the content of the target of every symlink that points outside the repository. When the hash cannot be made (an empty nested repository, a symlink to a directory outside the repository), `tree` is empty |
| `inputs` | A hash of `go version`, of `go env` for `GOOS`, `GOARCH`, `GOFLAGS`, `CGO_ENABLED`, `GOEXPERIMENT` and `GOTOOLCHAIN`, and of the `env` of every step; `go` missing counts as one value |
| `mode`, `jobs`, `fail_fast` | `serial` or `parallel`, the jobs limit, whether `--fail-fast` was set |
| `host_cpus` | CPUs of the machine |
| `start`, `wall_ms` | Start time (UTC) and wall time of the run |
| `status` | `passed`, `failed`, or `cancelled` after Ctrl-C; absent while the run is still going or after gate was killed: `report.json` is written when the run starts, and `gate report` and `gate compare` then say the run did not finish |
| `steps[]` | One entry per step, in file order |

Each step:

| Field | Meaning |
|---|---|
| `id`, `run`, `dir`, `needs`, `locks` | The step as it ran |
| `status` | `passed`, `failed`, `skipped`, `timed-out` or `cancelled` |
| `reason` | Why it did not pass: the failing command, the failed need |
| `stopped` | `true` when it was skipped because the run stopped (`--fail-fast`, Ctrl-C), not because a need failed |
| `whole` | For the shards of a split step: the unsplit command they stand for |
| `exit_code` | Exit code of the last command run; `-1` when the step never started or was killed |
| `start_offset_ms`, `wall_ms` | When it started after the run start, and how long it took |
| `user_cpu_ms`, `system_cpu_ms`, `peak_rss_kib` | CPU time and peak resident memory of its processes, from `wait4` |
| `log` | Log path relative to the run folder, absent when the step never started |
| `isolate`, `worktree` | `worktree` for an isolated step, and the path of its worktree when it failed and was kept |
| `split_of`, `splitter` | For a shard, and for the unsplit form of a split step in a serial run: the split step's id and the splitter |
| `estimate_ms` | The shard's estimated time from the recorded times; absent while none is recorded |
| `results` | The kept machine-readable results of a split step's command, `steps/<id>.json` |

A split step also writes `.gate/times/<step id>.json`: `{ "schema": 1, "step", "splitter", "units_ms": { unit: milliseconds } }`, for `gotest` one entry per package (`example.com/m/pkg`) and per top-level test (`example.com/m/pkg TestName`).

The values of a step's `env` are not copied into `report.json`. Commands are recorded as written, including the `export` prefixes `gate init --from mise` generates for nested tasks.

## Proving a parallel gate

A parallel check is only worth having if it fails and passes exactly where the serial one does.

1. On a clean tree, run the reference: `gate run --serial --label reference`.
2. Run the parallel gate on the same tree: `gate run`.
3. `gate compare <reference> <parallel>` must print `SAME` for every step and exit 0. It compares the command list, the status and the exit code of each step. It first checks the runs themselves: a run that did not finish, a cancelled run, another gate, another head commit, another tree hash, another dirty flag, a tree that could not be hashed, runs outside git, or another `inputs` hash (go version, the `go env` keys above, the env of a step) is a `DIFF` on a `run` row, because SAME needs proof that both runs saw the same files and toolchain. `--allow-different-tree` accepts another or an unknown tree and prints a `note` that says so. What the proof covers: every tracked file and every untracked file that is not ignored, in the whole repository and its nested repositories, except `.gate`, whatever the index marks unchanged; the content of symlink targets outside the repository; the toolchain and environment in `inputs`. What it does not cover: ignored files (build output, `node_modules`, a `.env`), other variables of the process environment, files outside the repository reached other than through a tracked symlink, the network and the clock. A step that generates files the repository does not ignore changes the tree of the next run, so ignore generated output (or remove it between runs), and keep ignored inputs the same between the two runs yourself. A step that was cancelled, timed out or skipped because the run stopped proves nothing and is a `DIFF`; one skipped because a need failed on both sides is `SAME`.
4. Break one step on purpose (an environment variable a step tests, or an edited file), run both again and check that `gate compare` reports the same failure on both sides, and that comparing a passing run with the broken one prints `DIFF` for that step.
5. A `DIFF` on a passing tree means two steps interfere: add a `lock` for the resource they share, or a `needs` for the order they rely on, and repeat.

`gate report` on both runs shows the total wall time against the sum of step walls: the ratio is how much parallelism the gate got.

### Proving a split step

A split step is one row of `gate compare`, whatever the number of shards on each side, and it is `SAME` only when all hold:

- **The command.** The unsplit command the shards stand for is the serial one: a split run with `-race` dropped is a `DIFF`.

- **The outcome.** The unsplit step passed and every shard passed, or the unsplit step failed and at least one shard failed. One skipped on both sides is also `SAME`.
- **The tests.** Read from the `-json` streams kept in both run folders, the same tests and subtests ran, each with the same result (`pass`, `fail`, `skip`). A test that ran on one side only is a `DIFF` that names it (`only in <run>: example.com/m/pkg.TestX`); a test that ran a different number of times on the two sides, as a doubled shard would, is a `DIFF` (`ran a different number of times`); a test that passed on one side and failed on the other is a `DIFF` (`result differs`). A missing stream of a part that ran is a `DIFF`, never a pass.
- **The packages.** Each package has the same result on both sides, aggregated over the shards that ran it: `pass`, `fail` (a failing `TestMain` or `init` included), `build-failed` or `no-tests`; a package reported on one side only is a `DIFF`.

```text
SAME  vet
SAME  test  (passed, 1 part vs 3 parts, 6 tests agree)
SAME  done
SAME: 3 steps agree between 20261207T202901Z-nogit-serial-reference and 20261207T202903Z-nogit-parallel
```

This is the proof that splitting dropped and doubled nothing on the tree it ran on. `gate verify` makes the same promise before anything runs: it lists every package and every top-level test again and checks that each falls in exactly one shard (for example that `-run '^(TestFoo)$'` does not also catch `TestFooBar`). Run `gate verify` in the pre-push hook, and the serial reference with `gate compare` whenever the shards change shape: after a big move of times, a new package, or a change of `target`.

## License

[MIT](LICENSE).
