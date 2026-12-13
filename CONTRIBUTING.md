# Contributing

## Requirements

[mise](https://mise.jdx.dev) installs the pinned toolchain from `mise.toml`: Go, golangci-lint, `vlint` and revive. Semgrep runs from `PATH`.

By taking part you agree to the [Code of Conduct](CODE_OF_CONDUCT.md).

```sh
mise install
lefthook install
```

## The check

```sh
mise run check
```

It runs gofmt, `go vet`, a build and `go vet` of every package for Linux, macOS and Windows, the generated golangci config drift check, `vlint` with every analyzer, golangci-lint, the race tests and Semgrep on new findings. lefthook runs it before every push. Repository rules for golangci-lint go in `lint/golangci.local.yml`; regenerate the config with `vlint golangci`.

## Layout

Dependencies point inward: adapters import `port`, `schema`, `core` and `golist`; `core` imports only `port`, `schema` and other `core` packages; `golist` imports nothing of shinsoku; `app` is the only package that sees everything.

| Folder | Role |
|---|---|
| `schema/` | `report.json`: the run record every layer shares |
| `port/` | What the core needs from outside: `StepSource`, `Executor`, `ConfigFormat`, `Cache`, `Reporter`, `Store`, `Repo`, `Clock`, and the plain types they speak (`Step`, `GoTask`, `Gate`, `Outcome`) |
| `core/plan` | Validation, topological waves, task selection with or without dependencies, the gate `env` merge. Pure |
| `core/sched` | The scheduler: jobs, needs, locks, fail-fast, cancellation. Pure: the runner and the clock are injected |
| `core/affect` | Globs and the `always` list a change is matched against. Pure |
| `core/cache` | The key components kept beside an entry and their differences (`Summarize`, `Differences`), the cache key from its ingredients, which steps may be cached and served, the check of a hit against a real run, and the cache streaks. Pure |
| `core/graph` | The task graph and, for a Go task, the packages it covers. Pure |
| `core/watchloop` | Which tasks a set of changed paths reaches. Pure: the reach rule is a callback |
| `golist/` | `go list` JSON: package files, imports and the closure of a Go task. Standalone library |
| `config/yamlfile`, `config/jsonfile` | `ConfigFormat`s: read, write and start `shinsoku.yml` and the `turbo.json`-shaped `shinsoku.json` into one model |
| `config/schemadoc` | The JSON Schema documents of the two configuration files and of the JSON a command prints, built from the keys the loaders check |
| `source/mise` | `StepSource` over `mise tasks info` |
| `exec/local` | `Executor` on this machine: `sh -c`, process groups, rusage |
| `report/text`, `report/json`, `report/graph` | `Reporter`s, the live start and end lines, and the task graph |
| `store/fs` | `Store` under `.shinsoku/runs` and the cache ledger `.shinsoku/cache/ledger.jsonl` |
| `artifact/` | Finds a task's declared output files and restores a stored set of them: all or none, inside the project |
| `cache/fs` | `Cache` of step results under the user cache folder |
| `cache/remote` | The Turborepo remote cache API: a client, a self-hosted server, the artifact archive and the tier that puts the client behind the local cache |
| `fingerprint/` | Hashes the ingredients of a cache key from the disk: input globs, the Go closure of a step, the inherited environment, a step definition |
| `gitrepo/` | `Repo` through the git command line: HEAD, the tree hash and whether the tree is dirty |
| `prune/` | A copy of the repository with only what named Go packages need |
| `watch/` | The file poller `shinsoku watch` runs |
| `app/` | The command table and its help, flag parsing, the registry of adapters, the exit codes |
| `cmd/shinsoku/` | `main` |

## Extending shinsoku

Every adapter is one entry of the registry in `app/registry.go`; the core never changes for a new one.

### A step source

A source turns a foreign task runner (make, just, npm scripts, a CI file) into a gate.

1. Create a folder named for the runner, for example `source/just/`, with a type that implements `port.StepSource`: `Gate(ctx, root, arg string, opts port.SourceOptions) (port.Gate, error)`. `root` is the project root, `arg` is what follows the colon in `--from just:<arg>`, and `opts` carries `--expand` and `--independent`: honour them if your runner nests tasks, or refuse a non-empty value with a `fix:`.
2. Return steps in file order, `Dir` relative to `root`, ids made of letters, digits, `.`, `_`, `:` and `-`. Return an error wrapping `port.ErrNotFound` for a missing task and `port.ErrInvalid`, with a `fix:`, for a construct you do not translate.
3. Put the external call behind a function field so tests read a recorded fixture from `testdata/`, as `source/mise` does.
4. Register it: `Sources: map[string]port.StepSource{"mise": mise.Source{}, "just": just.Source{}}`. `shinsoku init --from just:check` now works.

### An executor

An executor runs one step somewhere: this machine, a container, a remote runner.

1. Implement `port.Executor`: `Execute(ctx, port.Invocation) port.Outcome`. Run `inv.Step.Run` in order and stop at the first failure; write all output to `inv.Log`; set `TMPDIR` to `inv.TmpDir`; honour `inv.Step.Timeout` and `ctx` cancellation by stopping everything the step started, then report `timed-out` or `cancelled`. Run in `inv.Dir`, which is already the worktree for an isolated step.
2. Fill `UserCPU`, `SystemCPU` and `PeakRSSKiB` when the platform can measure them; leave them zero otherwise.
3. Register it under a name in `Executors`; `shinsoku run --executor <name>` selects it.

### A cache store

A store keeps cached step results somewhere: the user cache folder, a shared folder, a remote object store.

1. Create `cache/<name>/` with a type that implements `port.Cache`: `Get(key)`, `Put(key, entry)`, `Delete(key)` and `List()`. A key is 64 lowercase hex digits; refuse anything else with an error wrapping `port.ErrInvalid`.
2. `Get` answers `found == false` with no error for an absent key, and an error wrapping `port.ErrCorrupt` for an entry that cannot be decoded or was stored under another key: shinsoku warns and treats it as a miss. Any other error is a miss too.
3. `Put` must never leave a half-written entry visible to a concurrent `Get`: write then rename, or use the store's conditional or atomic write. Two runs may `Put` the same key at once; the last one wins.
4. The store never decides what is trusted: the streaks live in the cache ledger of the checkout, so a shared store only shares results, never trust.
5. Register a constructor under a name in `Caches`, taking the folder shinsoku computed for the project: `Caches: map[string]func(root string) port.Cache{"fs": …, "s3": …}`. `cache: {agreements: 20, store: s3}` now selects it. Test it with the `cache/fs` tests as the model, `-race` on.

### A reporter

1. Implement `port.Reporter`: `Run` and `Plan`, each writing to the given writer.
2. Register it in `Reporters`. `--json` selects `json`; the default is `text`.

## Code rules

- No inline comments. Every exported symbol has a doc comment of at most two lines; nothing else is a comment. `vlint` enforces it.
- No wall-clock reads and no environment reads outside `app/` and tests: take a `port.Clock` or a value.
- Tests run with `-race`, assert what a user can observe, and never synchronise with sleeps: core tests use a fake runner and a fake clock.
- A test never skips silently.

## Pull requests

One concern per commit, each commit building. Open the pull request against `main` from a feature branch; it is merged with a merge commit after the check is green. Never push to `main`.

## Outside contributors

The maintainers listed in [CODEOWNERS](.github/CODEOWNERS) merge their own pull requests once `mise run check` is green and the change is proven; they do not review each other, and they use the short [template](.github/PULL_REQUEST_TEMPLATE.md). Everyone else follows these rules.

1. **Issue first.** Open an issue ([performance claim](.github/ISSUE_TEMPLATE/perf-claim.yml), bug or feature) and wait until a maintainer labels it `status: ready`. A pull request for an issue that is not `status: ready` is closed with a pointer back to the issue. Typo and docs-only fixes are exempt.
2. **Open the pull request** with the [outside template](.github/PULL_REQUEST_TEMPLATE/outside.md): add `?template=outside.md` to the compare URL. The `contributor-gate` check reads the body and fails when the `Closes #N` line, a section, a filled Performance block on a `perf` title or the AI disclosure is missing, when it has more than two commits, or when the issue is not `status: ready`.
3. **Evidence.** The pull request states:
   - the intention: the problem, for whom, and what the change guarantees;
   - how the change was found: where you looked, why you looked there, the decision and the alternatives you rejected, with the numbers that rejected them;
   - proof: a test that fails before and passes after, and output identical to before except where intended. A change to caching or task selection also names the scenario of `docs/parity-scenarios.md` it affects; a change to the Turborepo compatibility runs `mise run turbo-diff` (and `mise run prune-diff` for pruning) and shows the output;
   - an independent review done before opening, with its findings.
   A performance claim also carries the exact command and corpus, the machine, at least 10 runs on both sides, and wall time, CPU and peak memory before and after (with benchstat output when the claim is on a Go benchmark), plus the peers compared when the claim is against another tool. A speedup that raises memory is not accepted unless the issue says so.
4. **Review.** A maintainer reviews before merge, and every comment is acted on or answered. A pull request without proof, or without a reply for 14 days after a maintainer asked for one, is closed; it can be reopened when the proof is there.

### What needs an accepted issue first

Anything outside the table below changes through a normal pull request that follows the rules above. These areas change only when an accepted issue (`status: ready`) names them and says why; the `contributor-gate` check warns when a pull request touches one:

| Area | Why it is protected |
| --- | --- |
| `mise.toml` | The pinned toolchain and the check command |
| `.golangci.yml, .golangci-fast.yml, .revive.toml` | Generated by go-lint; they change through go-lint and its drift check |
| `shinsoku.yml` | The gate this repository runs on itself |
| `docs/shinsoku.json.schema.json and docs/shinsoku.yml.schema.json` | The published schemas |
| `docs/parity-scenarios.md` | The stale-pass scenarios the cache claim is judged on |
| `tools/bench/fixtures.sh` | Pinned commits of the benchmark corpora |
| `LICENSE` | The licence text |
| `.github/` and `tools/` | Workflows, templates and ownership, and the gate scripts |

### AI assistance

Disclose any AI assistance in the pull request: the tool, which parts, and that you verified every line. You are responsible for everything you submit. The Intention and How this was found sections are written by you, not by a model; AI text anywhere else is marked as a quote block. A pull request that reads as autonomous or unreviewed AI output is closed, and repeated cases lose the right to contribute. Maintainer replies follow the shared [saved replies](https://github.com/versatile-sh/.github/blob/main/SAVED_REPLIES.md).

### Checks on the gate

`mise run pr-body:test` runs the tests of `tools/pr-body-check.sh`, the script behind the `contributor-gate` check.

## Licence

shinsoku is published under the MIT License. By submitting a contribution you agree that it is licensed under the same terms. No contributor licence agreement is required.

## Security

Do not open a public issue for a vulnerability; follow [SECURITY.md](SECURITY.md).

## Releases

Each release has an entry in [CHANGELOG.md](CHANGELOG.md) and an annotated tag `vX.Y.Z` on `main`.
