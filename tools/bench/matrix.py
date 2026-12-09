#!/usr/bin/env python3
"""Scenario matrix: times shinsoku and the reference runner on the same fixtures, reps interleaved and alternated.

usage: matrix.py --shinsoku BIN --turbo BIN --work DIR --reps N --out results.json [--go-fixtures DIR] [--profile-bin BIN --profiles DIR]
Prints one markdown table of medians (wall ms, CPU ms, peak RSS MB) per scenario and fixture.
"""
import argparse
import json
import os
import shutil
import signal
import statistics
import subprocess
import sys
import time

IDENT = ["-c", "user.email=bench@example.invalid", "-c", "user.name=bench"]
TOOLS = ["shinsoku", "turbo"]
OURS = ("shinsoku", "baseline")


def sh(cmd, cwd=None, env=None, check=True):
    return subprocess.run(cmd, cwd=cwd, env=env, check=check, capture_output=True, text=True)


def write(path, text):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w") as fh:
        fh.write(text)


def js_workspace(root, packages, files):
    """A layered npm workspace: each package needs two earlier ones, four apps need the last ones."""
    if os.path.isdir(root):
        shutil.rmtree(root)
    os.makedirs(root)
    tasks = {
        "build": {"dependsOn": ["^build"], "outputs": ["dist/**"]},
        "lint": {},
        "test": {"dependsOn": ["build"]},
        "wmark": {"cache": False},
    }
    write(f"{root}/package.json", json.dumps({"name": "root", "private": True, "packageManager": "npm@10.9.0", "workspaces": ["packages/*", "apps/*"]}))
    write(f"{root}/turbo.json", json.dumps({"globalPassThroughEnv": ["WATCH_MARK"], "tasks": tasks}))
    write(f"{root}/shinsoku.json", json.dumps({"globalPassThroughEnv": ["WATCH_MARK"], "cache": {"agreements": 1}, "tasks": tasks}))
    write(f"{root}/.gitignore", "node_modules\ndist\n.turbo\n.shinsoku\nout\n")
    scripts = {
        "build": "mkdir -p dist && cp -r src dist/",
        "lint": "test -d src",
        "test": "test -d dist",
        "wmark": 'touch "$WATCH_MARK/$npm_package_name"',
    }
    names = []
    for i in range(1, packages + 1):
        name = f"p{i}"
        deps = {f"p{i - 6}": "*", f"p{i - 5}": "*"} if i > 6 else {}
        write(f"{root}/packages/{name}/package.json", json.dumps({"name": name, "version": "1.0.0", "scripts": scripts, "dependencies": deps}))
        for k in range(files):
            write(f"{root}/packages/{name}/src/m{k}.js", f"export const v{k} = {i * 1000 + k};\n")
        names.append(name)
    for app in ("web", "docs", "admin", "api"):
        deps = {names[-1]: "*", names[-2]: "*"}
        write(f"{root}/apps/{app}/package.json", json.dumps({"name": app, "version": "1.0.0", "scripts": scripts, "dependencies": deps}))
        for k in range(files):
            write(f"{root}/apps/{app}/src/m{k}.js", f"export const app{k} = '{app}';\n")
        names.append(app)
    sh(["git", "init", "-q", "-b", "main"], cwd=root)
    sh(["npm", "install", "--no-fund", "--no-audit", "--ignore-scripts"], cwd=root)
    sh(["git", "add", "-A"], cwd=root)
    sh(["git", *IDENT, "commit", "-qm", "fixture"], cwd=root)
    return names


class Fixture:
    def __init__(self, name, root, kind, changed, packages=()):
        self.name, self.root, self.kind, self.changed, self.packages = name, root, kind, changed, list(packages)
        self.state = os.path.join(os.path.dirname(root), "state", name)
        self.edits = 0
        self.trusted = False

    def tasks(self, tool):
        if self.kind == "go":
            return [] if tool in OURS else ["build", "vet", "test"]
        return ["build", "lint", "test"]

    def env(self, daemon="off"):
        e = dict(os.environ)
        e.update({"XDG_CACHE_HOME": f"{self.state}/xdg", "SHINSOKU_DAEMON": daemon, "TURBO_TELEMETRY_DISABLED": "1", "DO_NOT_TRACK": "1",
                  "TURBO_NO_UPDATE_NOTIFIER": "1", "GOMAXPROCS": "4",
                  "GOCACHE": f"{self.state}/gocache"})
        return e

    def clean(self):
        self.trusted = False
        for p in (f"{self.state}/xdg", f"{self.state}/gocache", f"{self.state}/turbo", f"{self.root}/.turbo", f"{self.root}/.shinsoku"):
            shutil.rmtree(p, ignore_errors=True)
        for top in ("packages", "apps"):
            base = os.path.join(self.root, top)
            if os.path.isdir(base):
                for d in os.listdir(base):
                    shutil.rmtree(os.path.join(base, d, "dist"), ignore_errors=True)

    def commit_trust(self):
        self.edits += 1
        with open(os.path.join(self.root, ".bench-trust"), "w") as fh:
            fh.write(f"{self.edits}\n")
        sh(["git", "add", "-A"], cwd=self.root)
        sh(["git", *IDENT, "commit", "-qm", f"trust {self.edits}"], cwd=self.root)

    def change(self):
        self.edits += 1
        path = os.path.join(self.root, self.changed)
        with open(path, "a") as fh:
            fh.write(f"\n// edit {self.edits}\n")
        sh(["git", "add", "-A"], cwd=self.root)
        sh(["git", *IDENT, "commit", "-qm", f"edit {self.edits}"], cwd=self.root)


def run_argv(tool, bins, fx, extra=()):
    cache = f"{fx.state}/turbo"
    if tool in OURS:
        return [bins[tool], "run", *fx.tasks(tool), "--concurrency", "4", *extra]
    return [bins["turbo"], "run", *fx.tasks(tool), "--concurrency=4", "--continue=always", f"--cache-dir={cache}", *extra]


def measure(argv, cwd, env, log):
    with open(log, "ab") as out:
        out.write(("\n$ " + " ".join(argv) + "\n").encode())
        out.flush()
        start = time.monotonic_ns()
        proc = subprocess.Popen(argv, cwd=cwd, env=env, stdout=out, stderr=out)
        _, status, usage = os.wait4(proc.pid, 0)
        proc.returncode = os.waitstatus_to_exitcode(status)
        wall = (time.monotonic_ns() - start) / 1e6
    return {"wall": wall, "cpu": (usage.ru_utime + usage.ru_stime) * 1e3, "rss": usage.ru_maxrss / 1024, "rc": proc.returncode}


def measure_watch(argv, cwd, env, log, marks, expect, timeout=120):
    """Wall time from launch until every package task of the first watch pass has written its mark; then Ctrl-C."""
    shutil.rmtree(marks, ignore_errors=True)
    os.makedirs(marks)
    env = dict(env, WATCH_MARK=marks)
    with open(log, "ab") as out:
        out.write(("\n$ " + " ".join(argv) + "\n").encode())
        out.flush()
        start = time.monotonic_ns()
        proc = subprocess.Popen(argv, cwd=cwd, env=env, stdout=out, stderr=out, start_new_session=True)
        ready = None
        deadline = time.monotonic() + timeout
        while time.monotonic() < deadline:
            if len(os.listdir(marks)) >= expect:
                ready = (time.monotonic_ns() - start) / 1e6
                break
            if proc.poll() is not None:
                break
            time.sleep(0.005)
        try:
            os.killpg(proc.pid, signal.SIGINT)
        except ProcessLookupError:
            pass
        status, usage = None, None
        stop = time.monotonic() + 15
        while status is None:
            pid, st, ru = os.wait4(proc.pid, os.WNOHANG)
            if pid:
                status, usage = st, ru
                break
            if time.monotonic() > stop:
                os.killpg(proc.pid, signal.SIGKILL)
                stop = time.monotonic() + 15
            time.sleep(0.01)
        try:
            os.killpg(proc.pid, signal.SIGKILL)
        except ProcessLookupError:
            pass
    return {"wall": ready if ready is not None else -1, "cpu": (usage.ru_utime + usage.ru_stime) * 1e3, "rss": usage.ru_maxrss / 1024,
            "rc": 0 if ready is not None else 1}


def scenario_argv(scenario, tool, bins, fx, scratch):
    if scenario in ("cold", "hit", "changed", "hit-daemon"):
        return run_argv(tool, bins, fx)
    if scenario == "dry":
        return run_argv(tool, bins, fx, ["--dry=json"])
    if scenario == "graph":
        return run_argv(tool, bins, fx, [f"--graph={scratch}/graph-{tool}.dot"])
    if scenario == "prune":
        out = f"{scratch}/prune-{tool}"
        shutil.rmtree(out, ignore_errors=True)
        if tool in OURS:
            return [bins[tool], "prune", "web", "--out-dir", out]
        return [bins["turbo"], "prune", "web", f"--out-dir={out}"]
    if scenario == "watch":
        if tool in OURS:
            return [bins[tool], "watch", "wmark"]
        return [bins["turbo"], "watch", "wmark", f"--cache-dir={fx.state}/turbo"]
    raise ValueError(scenario)


SCENARIOS = None


def scenarios_for(fx):
    base = ["cold", "hit", "hit-daemon", "changed", "dry"]
    if fx.kind == "js":
        base += ["graph", "prune", "watch"]
    return [x for x in base if SCENARIOS is None or x in SCENARIOS]


def daemon(bins, fx, action, tool="shinsoku"):
    sh([bins[tool], "daemon", action], cwd=fx.root, env=fx.env("on"), check=False)


def seed_trust(bins, fx, log, tool="shinsoku"):
    """Earn the one agreement shinsoku needs before it serves a hit: a run on a tree other than the one its entries came from."""
    if fx.trusted:
        return
    measure(run_argv(tool, bins, fx), fx.root, fx.env(), log)
    fx.commit_trust()
    measure(run_argv(tool, bins, fx), fx.root, fx.env(), log)
    fx.trusted = True


def one(scenario, tool, bins, fx, scratch, log):
    """Prepare the state a scenario needs, then measure it once."""
    if tool == "turbo" and scenario == "hit-daemon":
        return None
    if tool in OURS and scenario != "cold":
        seed_trust(bins, fx, log, tool)
    if scenario == "cold":
        fx.clean()
    elif scenario == "changed":
        measure(run_argv(tool, bins, fx), fx.root, fx.env(), log)
        fx.change()
    else:
        measure(run_argv(tool, bins, fx), fx.root, fx.env(), log)
    argv = scenario_argv(scenario, tool, bins, fx, scratch)
    if scenario == "watch":
        return measure_watch(argv, fx.root, fx.env(), log, f"{scratch}/marks", len(fx.packages))
    if scenario == "hit-daemon":
        daemon(bins, fx, "start", tool)
        measure(argv, fx.root, fx.env("on"), log)
        r = measure(argv, fx.root, fx.env("on"), log)
        daemon(bins, fx, "stop", tool)
        return r
    return measure(argv, fx.root, fx.env(), log)


def profile(bins, fixtures, scratch, out_dir):
    os.makedirs(out_dir, exist_ok=True)
    prof_bins = dict(bins, shinsoku=bins["profile"])
    for fx in fixtures:
        for scenario in scenarios_for(fx):
            if scenario == "hit-daemon":
                continue
            log = f"{out_dir}/{fx.name}-{scenario}.log"
            if scenario == "cold":
                fx.clean()
            else:
                seed_trust(bins, fx, log)
            if scenario == "changed":
                measure(run_argv("shinsoku", bins, fx), fx.root, fx.env(), log)
                fx.change()
            elif scenario != "cold":
                measure(run_argv("shinsoku", bins, fx), fx.root, fx.env(), log)
            env = dict(fx.env(), SHINSOKU_CPUPROFILE=f"{out_dir}/{fx.name}-{scenario}.cpu.pprof", SHINSOKU_MEMPROFILE=f"{out_dir}/{fx.name}-{scenario}.allocs.pprof")
            argv = scenario_argv(scenario, "shinsoku", prof_bins, fx, scratch)
            if scenario == "watch":
                measure_watch(argv, fx.root, env, log, f"{scratch}/marks", len(fx.packages))
            else:
                measure(argv, fx.root, env, log)


def table(results, fixtures, tools):
    base = "baseline" in tools
    head = "| fixture | scenario | shinsoku wall | turbo wall | wall ratio | shinsoku CPU | turbo CPU | shinsoku RSS | turbo RSS |"
    rule = "|---|---|---:|---:|---:|---:|---:|---:|---:|"
    if base:
        head += " baseline wall | baseline CPU | baseline RSS | wall vs baseline | CPU vs baseline |"
        rule += "---:|---:|---:|---:|---:|"
    lines = [head + " exits |", rule + "---|"]
    summary = {}
    for fx in fixtures:
        for scenario in scenarios_for(fx):
            med = {}
            exits = {}
            for tool in tools:
                s = [r for r in results if r["fixture"] == fx.name and r["scenario"] == scenario and r["tool"] == tool]
                if not s:
                    continue
                med[tool] = {k: statistics.median(x[k] for x in s) for k in ("wall", "cpu", "rss")}
                med[tool]["n"] = len(s)
                exits[tool] = sorted({x["rc"] for x in s})
            summary[f"{fx.name}/{scenario}"] = {"median": med, "exits": exits}
            sk, tb = med.get("shinsoku"), med.get("turbo")

            def cell(m, k, unit):
                return f"{m[k]:.1f} {unit}" if m else "n/a"
            ratio = f"{sk['wall'] / tb['wall']:.2f}x" if sk and tb and tb["wall"] > 0 else "n/a"
            row = (f"| {fx.name} | {scenario} | {cell(sk, 'wall', 'ms')} | {cell(tb, 'wall', 'ms')} | {ratio} | {cell(sk, 'cpu', 'ms')} | "
                   f"{cell(tb, 'cpu', 'ms')} | {cell(sk, 'rss', 'MB')} | {cell(tb, 'rss', 'MB')} |")
            if base:
                bl = med.get("baseline")

                def vs(k):
                    return f"{sk[k] / bl[k]:.2f}x" if sk and bl and bl[k] > 0 else "n/a"
                row += f" {cell(bl, 'wall', 'ms')} | {cell(bl, 'cpu', 'ms')} | {cell(bl, 'rss', 'MB')} | {vs('wall')} | {vs('cpu')} |"
            lines.append(f"{row} {exits} |")
    return "\n".join(lines), summary


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--shinsoku", required=True)
    ap.add_argument("--turbo", required=True)
    ap.add_argument("--baseline", help="another shinsoku build, timed as a third tool for a before and after in one job")
    ap.add_argument("--work", required=True)
    ap.add_argument("--reps", type=int, default=5)
    ap.add_argument("--out", required=True)
    ap.add_argument("--go-fixtures")
    ap.add_argument("--profile-bin")
    ap.add_argument("--profiles")
    ap.add_argument("--only", help="comma-separated fixture names")
    ap.add_argument("--scenarios", help="comma-separated scenario names; all when empty")
    a = ap.parse_args()
    bins = {"shinsoku": os.path.abspath(a.shinsoku), "turbo": os.path.abspath(a.turbo)}
    tools = list(TOOLS)
    if a.baseline:
        bins["baseline"] = os.path.abspath(a.baseline)
        tools.append("baseline")
    work = os.path.abspath(a.work)
    scratch = f"{work}/scratch"
    os.makedirs(scratch, exist_ok=True)
    global SCENARIOS
    SCENARIOS = set(a.scenarios.split(",")) if a.scenarios else None
    keep = set(a.only.split(",")) if a.only else None
    fixtures = []
    if a.go_fixtures:
        for name, changed in (("echo", "echo.go"), ("cobra", "command.go")):
            root = os.path.join(os.path.abspath(a.go_fixtures), name)
            if os.path.isdir(root) and (keep is None or name in keep):
                fixtures.append(Fixture(name, root, "go", changed))
    for name, packages, files in (("ws40", 36, 8), ("ws300", 296, 30)):
        if keep is None or name in keep:
            names = js_workspace(f"{work}/{name}", packages, files)
            fixtures.append(Fixture(name, f"{work}/{name}", "js", f"packages/p{packages // 2}/src/m0.js", names))
    results = []
    logs = f"{work}/logs"
    os.makedirs(logs, exist_ok=True)
    for rep in range(a.reps):
        order = tools[rep % len(tools):] + tools[:rep % len(tools)]
        for fx in fixtures:
            for scenario in scenarios_for(fx):
                for tool in order:
                    r = one(scenario, tool, bins, fx, scratch, f"{logs}/{fx.name}-{scenario}-{tool}.log")
                    if r is None:
                        continue
                    results.append(dict(r, fixture=fx.name, scenario=scenario, tool=tool, rep=rep))
                    print(f"rep {rep} {fx.name} {scenario} {tool}: {r['wall']:.1f} ms wall, {r['cpu']:.1f} ms cpu, {r['rss']:.1f} MB, exit {r['rc']}",
                          file=sys.stderr, flush=True)
    md, summary = table(results, fixtures, tools)
    print(md)
    print(f"\nMedians of {a.reps} reps per cell, tool order rotated each rep. RSS is the peak of the tool and the tasks it waited for. "
          "hit-daemon is shinsoku with its daemon started; watch is the time until the first pass marked every package. "
          "shinsoku serves a hit only after one agreement on another tree, so before its warm scenarios the bench commits a file "
          "outside every input and runs it once (steady state); each fixture has its own Go build cache, cleared for cold. "
          "baseline, when given, is another shinsoku build sharing the fixture state.")
    with open(a.out, "w") as fh:
        json.dump({"results": results, "summary": summary}, fh, indent=1)
    if a.profile_bin and a.profiles:
        profile(dict(bins, profile=os.path.abspath(a.profile_bin)), fixtures, scratch, a.profiles)


if __name__ == "__main__":
    main()
