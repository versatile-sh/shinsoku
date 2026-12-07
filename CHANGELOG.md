# Changelog

All notable changes are listed here. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and versions follow [Semantic Versioning](https://semver.org).

## [Unreleased]

### Added

- `gate.yml` (version 1): gates of steps with `run` (one command or a list), `needs`, `locks`, `env`, `dir` and `timeout`; unknown keys, duplicate ids, unknown needs and cycles are rejected at load with the file, the step and the fix.
- `gate init`: writes `gate.yml` from a mise task (`--from mise:<task>`, each top-level `run` entry becomes a step chained in file order, task entries are expanded to their leaf commands, `depends` become `needs`, `set -e` keeps mise's errexit for commands with `;` or a newline), or a commented starter file; writes `.gate/.gitignore` and never edits the project's `.gitignore`.
- `gate plan`: the steps in waves, with needs and locks.
- `gate run`: parallel by default (`--jobs`), `--serial` for the reference run, `--fail-fast`, `--only`, `--label`; keeps going after a failure, skips the dependents of a failed step, never runs two holders of a lock together; a `TMPDIR` per step outside the project; the process group of a step is killed when it ends, times out or is cancelled.
- A run record per run under `.gate/runs/`: `report.json` (schema 1, with wall time, CPU time and peak memory from `wait4`) and one log per step; a run folder is never overwritten.
- `gate report`: steps by wall time, failures with the end of their logs, total wall against the sum of step walls.
- `gate compare`: `SAME` or `DIFF` per step and an exit code, the parity proof between a serial and a parallel run.
- `--json` on `plan`, `run`, `report` and `compare`.
- Split steps: `split: {by, target | shards, options}` shards a step at plan time into `<id>#01` … `<id>#NN`, which inherit the step and fan in for every step that needs it; the `Splitter` port with the `gotest` splitter (packages packed whole by recorded time, slow packages cut by top-level test); `gate plan` shows each shard's estimate and the balance, and says `UNBALANCED` while no time is recorded.
- Unit times recorded after every passing split step in `.gate/times/<step id>.json` from the `go test -json` stream each command writes to `$GATE_RESULTS`; the stream is kept beside the step log, and its text written into the log.
- `gate run --serial` runs a split step unsplit; `gate compare` compares a split step as one row, by outcome and by the set and result of every test, naming each test dropped, doubled or changed.
- `gate verify`: checks without running anything that every split step runs each package and test exactly once; exit 1 when one is dropped or doubled.
- `gate init --expand <task>,…|all` gives one step per command of a nested task, chained in file order; `--independent` drops the chain.
- `isolate: worktree` runs a step in a fresh detached git worktree of `HEAD`, outside the project, removed when it passes or the run is cancelled and kept when it fails; refused outside git or on a dirty tree unless `--allow-dirty`.
- `balance` and `split/gotest`: standalone libraries that pack units into shards that finish together and plan `go test` shards with a completeness check.
- A split step is planned when it becomes ready, in the directory or worktree its shards run in, with its merged `env`; a `-skip` bucket per package cut by test and a last shard that lists the packages again at run time run what the plan did not see; a check after the shards fails the step as `<id>#check` on a missing or doubled package or test.
- The gotest splitter: `-count=1` required unless `allow-cached: true`; `-bench`, `-fuzz`, `-failfast` and `-skip` refused; a `command` template with `{flags}` and `{packages}` for wrappers; listing errors end with the last lines of stderr.
- A gate-level `env`, under each step's `env`.
- `gate compare` checks the run first (cancelled or incomplete, gate, head, tree hash; `--allow-different-tree` accepts another tree with a note), refuses cancelled, timed-out and stopped steps, and compares split steps by unsplit command and package result.
- `report.json` records the tree hash, the steps skipped by a stop and the unsplit command of each shard.
- `gate run --keep-tmp`.
- The gotest splitter keeps packages whole unless `tests: true`; `gate plan` names packages over the target and packages never measured, and says when tests run in separate processes and when timeouts apply per shard.
- Refused flags are refused in every spelling (`-test.x`, in `command`, in `GOFLAGS` of the step env and of `go env`), with the flags that write one output file; long shard commands run from script files and patterns have a byte budget.
- `gate compare` needs proof of the same files: a dirty mismatch, a tree that could not be hashed and runs outside git are a `DIFF` unless `--allow-different-tree`; repositories without a commit, nested repositories and submodules are hashed.
- `gate init --from mise` refuses a `run` that starts with `#!`; an isolated step of a project in a subdirectory runs in that subdirectory of its worktree; times are recorded after the completeness check.
- The gotest splitter accepts only flags it knows to be safe when the package list is divided, in `flags`, in `command` and in every `GOFLAGS` (split by go's quoting rules); unknown flags, words that are not flags, shell characters, `-args` and `-c` are refused before anything runs, and a test fails when `go help` documents a flag the table has not decided.
- A split step whose patterns match no package runs its unsplit command, so it fails as the serial run does; its `timeout:` is one deadline for all its shards; `go env GOFLAGS` is read in the project directory; times are recorded only when every shard and the completeness check passed; the remainder shard's here-document marker never equals a package.
- The tree hash sees files marked skip-worktree or assume-unchanged and the targets of symlinks outside the repository, and writes no object into `.git/objects`; `report.json` records an `inputs` hash of the go toolchain, the go env keys that change results and every step's env, and `gate compare` is a `DIFF` when it differs.
- `report.json` is written when a run starts; `gate report` and `gate compare` say a run did not finish; on Linux a step's process dies with a killed gate.
