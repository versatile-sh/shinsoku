#!/usr/bin/env python3
"""Diagnostic of the npm workspace gap: per task env, command line and ancestry under both tools, exec counts and CPU by concurrency.

usage: diag.py --shinsoku BIN --turbo BIN --work DIR
"""
import argparse
import collections
import json
import os
import shutil
import subprocess
import sys

import matrix

HERE = os.path.dirname(os.path.abspath(__file__))


def prepare(work):
    root = f"{work}/diag"
    matrix.js_workspace(root, 36, 8)
    shutil.copy(f"{HERE}/diag-task.sh", f"{root}/diag-task.sh")
    for top in ("packages", "apps"):
        for d in os.listdir(f"{root}/{top}"):
            path = f"{root}/{top}/{d}/package.json"
            with open(path) as fh:
                pkg = json.load(fh)
            pkg["scripts"]["envdump"] = "sh ../../diag-task.sh"
            with open(path, "w") as fh:
                json.dump(pkg, fh)
    for name in ("turbo.json", "shinsoku.json"):
        with open(f"{root}/{name}") as fh:
            cfg = json.load(fh)
        cfg["globalPassThroughEnv"] = ["WATCH_MARK", "DIAG_OUT"]
        cfg["tasks"]["envdump"] = {"cache": False}
        with open(f"{root}/{name}", "w") as fh:
            json.dump(cfg, fh)
    matrix.sh(["git", "add", "-A"], cwd=root)
    matrix.sh(["git", *matrix.IDENT, "commit", "-qm", "diag"], cwd=root)
    return root


def fixture(root, work):
    fx = matrix.Fixture("diag", root, "js", "packages/p18/src/m0.js")
    fx.state = f"{work}/state/diag"
    return fx


def argv(tool, bins, fx, tasks, conc):
    cache = f"{fx.state}/turbo"
    if tool == "shinsoku":
        return [bins[tool], "run", *tasks, "--concurrency", str(conc)]
    return [bins["turbo"], "run", *tasks, f"--concurrency={conc}", "--continue=always", f"--cache-dir={cache}"]


def run(cmd, fx, extra_env=None, prefix=()):
    env = fx.env()
    env.update(extra_env or {})
    return subprocess.run([*prefix, *cmd], cwd=fx.root, env=env, capture_output=True, text=True)


def measure(cmd, fx):
    env = fx.env()
    out = subprocess.run([sys.executable, "-I", f"{HERE}/measure.py", *cmd], cwd=fx.root, env=env, capture_output=True, text=True)
    return out.stdout.split()


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--shinsoku", required=True)
    ap.add_argument("--turbo", required=True)
    ap.add_argument("--work", required=True)
    a = ap.parse_args()
    work = os.path.abspath(a.work)
    bins = {"shinsoku": os.path.abspath(a.shinsoku), "turbo": os.path.abspath(a.turbo)}
    root = prepare(work)
    fx = fixture(root, work)

    print("## command line, env and ancestry of one task (p1)")
    dumps = {}
    for tool in bins:
        fx.clean()
        out = f"{work}/dump-{tool}"
        shutil.rmtree(out, ignore_errors=True)
        r = run(argv(tool, bins, fx, ["envdump"], 4), fx, {"DIAG_OUT": out})
        print(f"{tool} exit {r.returncode}")
        with open(f"{out}/p1.txt") as fh:
            dumps[tool] = fh.read().splitlines()
    split = {t: (d[:d.index("--- cwd " + root + "/packages/p1")] if ("--- cwd " + root + "/packages/p1") in d else d) for t, d in dumps.items()}
    envs = {t: dict(l.split("=", 1) for l in d if "=" in l and not l.startswith("---") and l.split("=", 1)[0].replace("_", "").isalnum()) for t, d in split.items()}
    for key in sorted(set(envs["shinsoku"]) | set(envs["turbo"])):
        s, t = envs["shinsoku"].get(key), envs["turbo"].get(key)
        if s != t:
            print(f"env {key}: shinsoku={s!r} turbo={t!r}")
    for tool, d in dumps.items():
        i = next((n for n, l in enumerate(d) if l.startswith("--- cwd")), 0)
        print(f"--- {tool} tail")
        print("\n".join(d[i:]))

    print("## exec counts of a cold build lint test run (concurrency 4)")
    if shutil.which("strace"):
        for tool in bins:
            fx.clean()
            log = f"{work}/strace-{tool}.txt"
            run(argv(tool, bins, fx, ["build", "lint", "test"], 4), fx, prefix=["strace", "-f", "-qq", "-e", "trace=execve", "-o", log])
            names = collections.Counter()
            with open(log, errors="replace") as fh:
                for line in fh:
                    if "execve(" in line and "ENOENT" not in line and "= 0" in line:
                        q = line.split('execve("', 1)[1].split('"', 1)[0]
                        names[os.path.basename(q)] += 1
            print(f"{tool}: {sum(names.values())} execs {dict(names.most_common(8))}")
    else:
        print("strace missing")

    print("## cold build lint test: wall ms, cpu ms, rss MB, exit by concurrency")
    for conc in (1, 2, 4, 10):
        for tool in bins:
            fx.clean()
            print(f"conc {conc} {tool}: {measure(argv(tool, bins, fx, ['build', 'lint', 'test'], conc), fx)}")

    print("## shinsoku report.json (cold, concurrency 4)")
    fx.clean()
    run(argv("shinsoku", bins, fx, ["build", "lint", "test"], 4), fx)
    runs = sorted(os.listdir(f"{root}/.shinsoku/runs"))
    with open(f"{root}/.shinsoku/runs/{runs[-1]}/report.json") as fh:
        rep = json.load(fh)
    steps = rep.get("steps", [])
    print("keys", sorted(rep), "steps", len(steps), "step keys", sorted(steps[0]) if steps else None)
    cpu = sum(s.get("cpu_ms", s.get("cpu", 0)) for s in steps if isinstance(s.get("cpu_ms", s.get("cpu", 0)), (int, float)))
    print("sum step cpu", cpu)
    if steps:
        print(json.dumps(steps[0]))


if __name__ == "__main__":
    main()
