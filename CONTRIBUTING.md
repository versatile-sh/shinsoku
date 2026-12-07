# Contributing

## Requirements

[mise](https://mise.jdx.dev) installs the pinned toolchain from `mise.toml`: Go, golangci-lint, `vlint` and revive. Semgrep runs from `PATH`.

```sh
mise install
lefthook install
```

## The check

```sh
mise run check
```

It runs gofmt, `go vet`, the generated golangci config drift check, `vlint` with every analyzer, golangci-lint, the race tests and Semgrep on new findings. lefthook runs it before every push. Repository rules for golangci-lint go in `lint/golangci.local.yml`; regenerate the config with `vlint golangci`.

## Layout

Dependencies point inward: adapters import `port`, `schema`, `core` and the standalone libraries (`balance`, `split/...`); `core` imports only `port`, `schema` and other `core` packages; the libraries import nothing of gate but each other; `app` is the only package that sees everything.

| Folder | Role |
|---|---|
| `schema/` | `report.json`: the run record every layer shares |
| `port/` | What the core needs from outside: `StepSource`, `Executor`, `Splitter`, `Reporter`, `Store`, `Repo`, `Clock`, and the plain types they speak (`Step`, `Gate`, `Outcome`, `SplitPlan`) |
| `core/plan` | Validation, topological waves, the serial order, `--only` selection. Pure |
| `core/shard` | Expands split steps into shards (ids, inheritance, needs fan-in) or into their unsplit form. Pure |
| `core/sched` | The scheduler: jobs, needs, locks, fail-fast, cancellation. Pure: the runner and the clock are injected |
| `core/compare` | The parity verdict of two runs, test by test for a split step. Pure |
| `balance/` | Packs units with estimated costs into shards that finish together, and checks a split is complete. Standalone library |
| `split/gotest` | Lists Go packages and tests, plans balanced `go test` shards, reads test times. Standalone library |
| `gatefile/` | Reads and writes `gate.yml` |
| `source/mise` | `StepSource` over `mise tasks info` |
| `splitter/gotest` | `Splitter` over `split/gotest` and the go tool |
| `exec/local` | `Executor` on this machine: `sh -c`, process groups, rusage |
| `report/text`, `report/json` | `Reporter`s, and the live start and end lines |
| `store/fs` | `Store` under `.gate/runs` |
| `gitrepo/` | `Repo` through the git command line |
| `app/` | Flags, the registry of adapters, the exit codes |
| `cmd/gate/` | `main` |

## Extending gate

Every adapter is one entry of the registry in `app/registry.go`; the core never changes for a new one.

### A step source

A source turns a foreign task runner (make, just, npm scripts, a CI file) into a gate.

1. Create a folder named for the runner, for example `source/just/`, with a type that implements `port.StepSource`: `Gate(ctx, root, arg string, opts port.SourceOptions) (port.Gate, error)`. `root` is the project root, `arg` is what follows the colon in `--from just:<arg>`, and `opts` carries `--expand` and `--independent`: honour them if your runner nests tasks, or refuse a non-empty value with a `fix:`.
2. Return steps in file order, `Dir` relative to `root`, ids made of letters, digits, `.`, `_`, `:` and `-`. Return an error wrapping `port.ErrNotFound` for a missing task and `port.ErrInvalid`, with a `fix:`, for a construct you do not translate.
3. Put the external call behind a function field so tests read a recorded fixture from `testdata/`, as `source/mise` does.
4. Register it: `Sources: map[string]port.StepSource{"mise": mise.Source{}, "just": just.Source{}}`. `gate init --from just:check` now works.

### An executor

An executor runs one step somewhere: this machine, a container, a remote runner.

1. Implement `port.Executor`: `Execute(ctx, port.Invocation) port.Outcome`. Run `inv.Step.Run` in order and stop at the first failure; write all output to `inv.Log`; set `TMPDIR` to `inv.TmpDir`, and `GATE_RESULTS` to `inv.Results` when it is set (a split step's commands write their results there); honour `inv.Step.Timeout` and `ctx` cancellation by stopping everything the step started, then report `timed-out` or `cancelled`. Run in `inv.Dir`, which is already the worktree for an isolated step.
2. Fill `UserCPU`, `SystemCPU` and `PeakRSSKiB` when the platform can measure them; leave them zero otherwise.
3. Register it under a name in `Executors`; `gate run --executor <name>` selects it.

### A splitter

A splitter cuts one step into shards that finish together and reads back what each shard ran: pytest by file, jest by test file, cargo nextest by binary. `splitter/gotest` is the reference.

1. Create `splitter/<name>/` with a type that implements `port.Splitter`, and keep the planning logic in a standalone library beside it (as `split/gotest` is) so it can be tested without gate. Reuse `balance.Split` to pack units by cost and `balance.Verify` or `balance.Problem` to prove completeness.
2. `Whole(step)`: validate `step.Split.Options` (refuse an unknown option with a `fix:` wrapping `port.ErrInvalid`), check that `step.Run` is what the options describe, and return the unsplit command. `gate run --serial` runs it, so it is the reference.
3. `Plan(ctx, req)`: list the units under `req.Root`/`req.Step.Dir`, pack them by `req.Times` (keys are yours, written by `Read`), return one `port.Shard` per command with its estimate. With no times, spread by count over `req.Fallback` shards and return `Balanced: false` with a `Note`. The same inputs must give the same plan.
4. Every command you return, unsplit or shard, writes its machine-readable results to `"$GATE_RESULTS"` with a plain redirect or the tool's own report flag, never a pipe (`sh` has no `pipefail`, so a pipe would hide the exit status).
5. `Read(results, log)`: parse that file; write a readable text of it to `log` when `log` is not nil; return the time of each unit (summed by gate across the shards of a run, then merged into `.gate/times/<step>.json`) and the result of each test (`pass`, `fail`, `skip`), named the same way on every run so `gate compare` can match them.
6. `Verify(ctx, req)`: plan, then list the units again and fail, wrapping `balance.ErrIncomplete`, when one is in no shard, in two, or was never listed.
7. Put the external calls behind an injected runner and test with recorded output, as `splitter/gotest` does. Register it: `Splitters: map[string]port.Splitter{"gotest": …, "pytest": …}`. `split: {by: pytest}` now works.

### A reporter

1. Implement `port.Reporter`: `Run`, `Plan` and `Compare`, each writing to the given writer.
2. Register it in `Reporters`. `--json` selects `json`; the default is `text`.

## Code rules

- No inline comments. Every exported symbol has a doc comment of at most two lines; nothing else is a comment. `vlint` enforces it.
- No wall-clock reads and no environment reads outside `app/` and tests: take a `port.Clock` or a value.
- Tests run with `-race`, assert what a user can observe, and never synchronise with sleeps: core tests use a fake runner and a fake clock.
- A test never skips silently.

## Pull requests

One concern per commit, each commit building. Open the pull request against `main` from a feature branch; it is merged with a merge commit after the check is green. Never push to `main`.

## Releases

Each release has an entry in [CHANGELOG.md](CHANGELOG.md) and an annotated tag `vX.Y.Z` on `main`.
