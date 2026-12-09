# Stale-pass scenarios against Turborepo

`tools/bench/scenarios.py` runs one small workspace fixture per scenario through the real `turbo` and through shinsoku, and judges every cache hit against an oracle. It runs only by hand, on a GitHub runner:

```
gh workflow run bench --ref <branch> -f suite=scenarios
```

The job installs turbo from npm, so it needs the network; no default run (push, pull request, schedule) starts it. Nothing here is run on a developer machine.

## Method

1. First run on the fixture (the cache is filled).
2. For the `trusted` shinsoku row only: one more run on a new commit, so the task has agreed once on another tree (`cache: {agreements: 1}`). The `untrusted` row mutates right after the first run, and the `turbo` row has no trust step.
3. The mutation of the scenario.
4. Second run, measured with `tools/bench/measure.py` (wall, CPU, peak RAM; one sample, not a benchmark).
5. Oracle: the same tool with `--force` on the mutated tree. For S5 the output folder is removed first, as on a fresh checkout.

Turbo runs with `--env-mode=loose`, the mode the issue names, and shinsoku with its default (also loose).

A **stale pass** is a task served from the cache whose task output, exit code or observed files differ from the oracle. A task that ran is correct by construction. In the untrusted row a key that still matches is `shadow`: the command runs and is checked, so the verdict is correct and the mismatch resets the streak.

## Scenarios

| Id | Mutation | Turbo | shinsoku untrusted | shinsoku trusted |
|---|---|---|---|---|
| S1 | a file read outside the declared `inputs` changes | stale | runs, checked | stale (inputs are the contract) |
| S2 | an undeclared variable with an uninferred prefix changes | stale in loose mode | stale: only declared variables are hashed | stale |
| S3 | a gitignored file the task reads changes | stale | runs, checked | stale |
| S5 | the output folder held a leftover file when the task first ran, then is removed | the artifact restores the leftover | not stored: a leftover in the output set blocks the store | not stored |
| S6 | the executable bit of a file the task tests is cleared | stale (mode not hashed) | runs, checked | stale |
| S7 | the node version on `PATH` changes (a shim answers `node -v`) | stale | stale: `PATH` is not hashed unless declared | stale |
| S8 | a package the task reads changes and there is no `^` edge | the reader is stale | runs, checked | the reader is stale |
| S9 | nothing changes; the task prints the time and appends to a file | served | runs, checked | served |
| S10 | the repository `.npmrc` changes | stale | runs, checked | stale (`.npmrc` is not an input, as the README says) |
| S12 | `--affected` in a depth 1 clone of a one-commit branch | over-runs | over-runs | |

S12 compares the tasks `--affected --dry=json` selects in a full clone and in a depth 1 clone. An over-run costs time, never a wrong pass; a smaller selection would be an under-run and is reported as one.

The last three columns are what the README and the issue lead to expect. The measured rows are in the job summary and the `scenarios` artifact of each run.

## Not covered

- S4 and S11: the issue names no behaviour for them.
- S7 on another operating system or architecture: a hosted runner has one. Only the node version is varied.
- S10 pnpm patches: the fixture uses npm; the README says a pnpm patch counts through the lockfile hash.
- A scenario that needs a v1.1 feature: none of the listed ones does.

## Measured

Run 48021565367 on `ubuntu-latest`, turbo 2.11.14, one sample per row. `stale` marks a stale pass. It predates declared-only keys: S2 and S7 ran for shinsoku then, and are stale now, as for Turborepo.

| Id | Turbo | shinsoku untrusted | shinsoku trusted |
|---|---|---|---|
| S1 | stale | ran, shadow | stale |
| S2 | stale | ran, correct | ran, correct |
| S3 | stale | ran, shadow | stale |
| S5 | stale (leftover restored) | ran, correct | ran, correct |
| S6 | stale | ran, shadow | stale |
| S7 | stale | ran, correct | ran, correct |
| S8 | stale (`app`) | ran, shadow | stale (`app`) |
| S9 | stale (served) | ran, shadow | stale (served) |
| S10 | stale | ran, shadow | stale |
| S12 | over-run (`solo#check`) | over-run (`solo#check`) | |
