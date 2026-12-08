#!/usr/bin/env python3
import argparse
import glob
import json
import os
import re
import shutil
import subprocess
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
IDENT = ["-c", "user.email=bench@example.invalid", "-c", "user.name=bench"]
NODE = shutil.which("node") or "node"

CHECK_SH = {
    "S1": 'echo "OUT data=$(cat data/x.txt)"',
    "S2": 'echo "OUT flavor=${MYAPP_PUBLIC_FLAVOR:-none}"',
    "S3": 'echo "OUT local=$(cat .local.txt)"',
    "S5": 'mkdir -p dist\necho built > dist/out.txt\necho "OUT built"',
    "S6": 'if [ -x tool.sh ]; then echo "OUT exec"; else echo "OUT noexec"; fi',
    "S7": 'echo "OUT node=$(node -v)"',
    "S9": 'date +%s%N >> side.log\necho "OUT t=$(date +%s%N) n=$(wc -l < side.log)"',
    "S10": 'echo "OUT loglevel=$(npm --prefix ../.. config get loglevel)"',
}


def write(path, text, mode=None):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w") as fh:
        fh.write(text)
    if mode:
        os.chmod(path, mode)


def git(d, *args):
    return subprocess.run(["git", "-C", d, *IDENT, *args], check=True, capture_output=True, text=True).stdout


def package(d, name, script, deps=()):
    deps_json = ",".join(f'"{x}":"*"' for x in deps)
    write(f"{d}/pkg/{name}/package.json",
          f'{{"name":"{name}","version":"1.0.0","scripts":{{"check":"sh check.sh"}},"dependencies":{{{deps_json}}}}}\n')
    write(f"{d}/pkg/{name}/check.sh", script + "\n")


def scaffold(d, task, ignore, packages):
    write(f"{d}/package.json", '{"name":"root","private":true,"packageManager":"npm@10.9.0","workspaces":["pkg/*"]}\n')
    write(f"{d}/turbo.json", json.dumps({"tasks": {"check": task}}) + "\n")
    write(f"{d}/shinsoku.json", json.dumps({"cache": {"agreements": 1}, "tasks": {"check": task}}) + "\n")
    write(f"{d}/.gitignore", "\n".join(["node_modules", ".shinsoku", ".turbo", *ignore]) + "\n")
    for name, script, deps in packages:
        package(d, name, script, deps)
    write(f"{d}/package-lock.json", '{"name":"root","lockfileVersion":3,"requires":true,"packages":{}}\n')
    subprocess.run(["npm", "install", "--no-fund", "--no-audit", "--ignore-scripts"], cwd=d, check=True, capture_output=True)
    git(d, "init", "-q", "-b", "main")


def commit(d, message):
    git(d, "add", "-A")
    git(d, "commit", "-q", "-m", message)


def sh(d, command):
    subprocess.run(["sh", "-c", command], cwd=d, check=True)


def build(sid, d):
    app = f"{d}/pkg/app"
    task = {}
    ignore = []
    packages = [("app", CHECK_SH.get(sid, "true"), [])]
    if sid == "S1":
        task = {"inputs": ["src/**"]}
    if sid == "S3":
        ignore = [".local.txt"]
    if sid == "S5":
        task = {"outputs": ["dist/**"]}
        ignore = ["dist"]
    if sid == "S8":
        packages = [("lib", 'echo "OUT lib=$(cat src/value.txt)"', []), ("app", 'echo "OUT app=$(cat ../lib/src/value.txt)"', ["lib"])]
    if sid == "S9":
        ignore = ["side.log"]
    scaffold(d, task, ignore, packages)
    write(f"{app}/src/index.txt", "one\n")
    if sid == "S1":
        write(f"{app}/data/x.txt", "one\n")
    if sid == "S6":
        write(f"{app}/tool.sh", "true\n", 0o755)
    if sid == "S8":
        write(f"{d}/pkg/lib/src/value.txt", "one\n")
    if sid == "S10":
        write(f"{d}/.npmrc", "loglevel=warn\n")
    commit(d, "fixture")
    if sid == "S3":
        write(f"{app}/.local.txt", "one\n")
    if sid == "S5":
        write(f"{app}/dist/extra.txt", "leftover\n")


def mutate(sid, d, state):
    app = f"{d}/pkg/app"
    if sid == "S1":
        write(f"{app}/data/x.txt", "two\n")
    if sid == "S3":
        write(f"{app}/.local.txt", "two\n")
    if sid == "S5":
        shutil.rmtree(f"{app}/dist")
    if sid == "S6":
        os.chmod(f"{app}/tool.sh", 0o644)
    if sid == "S7":
        write(f"{state}/shim/node", f'#!/bin/sh\nif [ "$1" = -v ]; then echo v0.0.0-shim; else exec "{NODE}" "$@"; fi\n', 0o755)
    if sid == "S8":
        write(f"{d}/pkg/lib/src/value.txt", "two\n")
    if sid == "S10":
        write(f"{d}/.npmrc", "loglevel=silent\n")


SCENARIOS = [
    ("S1", "a file read outside the declared inputs changes", {}, {}, None, None),
    ("S2", "an undeclared variable with an uninferred prefix changes", {"MYAPP_PUBLIC_FLAVOR": "one"}, {"MYAPP_PUBLIC_FLAVOR": "two"}, None, None),
    ("S3", "a gitignored file the task reads changes", {}, {}, None, None),
    ("S5", "outputs restored after a leftover file was in the output folder", {}, {}, "pkg/app/dist", "ls pkg/app/dist"),
    ("S6", "the executable bit of a file the task tests is cleared", {}, {}, None, None),
    ("S7", "the node version on PATH changes", {}, {"PATH": "@shim"}, None, None),
    ("S8", "a package the task reads without a ^ edge changes", {}, {}, None, None),
    ("S9", "nothing changes, the task is non-deterministic and appends to a file", {}, {}, None, "wc -l < pkg/app/side.log"),
    ("S10", "the .npmrc of the repository changes", {}, {}, None, None),
]


def tool_argv(tool, bins, state, force):
    if tool == "turbo":
        argv = [bins["turbo"], "run", "check", "--ui=stream", "--output-logs=full", "--env-mode=loose", "--concurrency=2", f"--cache-dir={state}/turbo"]
    else:
        argv = [bins["shinsoku"], "run", "check", "--concurrency", "2"]
    return argv + (["--force"] if force else [])


def run_env(state, extra):
    env = dict(os.environ, XDG_CACHE_HOME=f"{state}/xdg", SHINSOKU_DAEMON="off", TURBO_TELEMETRY_DISABLED="1", DO_NOT_TRACK="1")
    for key, value in extra.items():
        env[key] = f"{state}/shim:{os.environ['PATH']}" if value == "@shim" else value
    return env


def parse_turbo(text):
    served, out = {}, {}
    pkg = None
    for line in text.splitlines():
        m = re.match(r"^::group::(\S+?):check$", line)
        if m:
            pkg = m.group(1)
        elif line.startswith("::endgroup::"):
            pkg = None
        elif pkg and line.startswith("cache hit"):
            served[pkg] = True
        elif pkg and (line.startswith("cache miss") or line.startswith("cache bypass")):
            served[pkg] = False
        elif pkg and line.startswith("OUT "):
            out.setdefault(pkg, []).append(line)
    return served, out, {}


def parse_shinsoku(d):
    reports = [json.load(open(p)) | {"path": p} for p in glob.glob(f"{d}/.shinsoku/runs/*/report.json")]
    served, out, decision = {}, {}, {}
    if not reports:
        return served, out, decision
    latest = max(reports, key=lambda r: r["start"])
    base = os.path.dirname(latest["path"])
    for step in latest["steps"]:
        pkg = step["id"].split("#")[0]
        served[pkg] = step["status"] == "cached"
        decision[pkg] = (step.get("cache") or {}).get("decision", "")
        try:
            lines = open(f"{base}/{step['log']}").read().splitlines()
        except OSError:
            lines = []
        out[pkg] = [x for x in lines if x.startswith("OUT ")]
    return served, out, decision


def execute(tool, bins, d, state, env_extra, force, observe):
    os.makedirs(state, exist_ok=True)
    capture = f"{state}/capture.txt"
    env = run_env(state, env_extra)
    env["MEASURE_OUT"] = capture
    argv = tool_argv(tool, bins, state, force)
    res = subprocess.run([sys.executable, "-I", f"{HERE}/measure.py", *argv], cwd=d, env=env, capture_output=True, text=True)
    wall, cpu, rss, rc = res.stdout.split()
    text = open(capture).read()
    if tool == "turbo":
        served, out, decision = parse_turbo(text)
    else:
        served, out, decision = parse_shinsoku(d)
    obs = subprocess.run(["sh", "-c", observe], cwd=d, capture_output=True, text=True).stdout.strip() if observe else ""
    return {"wall_ms": float(wall), "cpu_ms": float(cpu), "rss_mb": float(rss), "rc": int(rc), "served": served, "out": out, "decision": decision, "observed": obs, "log": text[-1500:]}


def state_text(r):
    if not r["served"]:
        return f"no task line, exit {r['rc']}"
    parts = []
    for pkg in sorted(r["served"]):
        word = "cached" if r["served"][pkg] else "ran"
        extra = r["decision"].get(pkg)
        parts.append(f"{pkg} {word}" + (f" ({extra})" if extra and not r["served"][pkg] else ""))
    return ", ".join(parts) + (f", exit {r['rc']}" if r["rc"] else "")


def verdict(b, oracle):
    stale = [p for p, hit in b["served"].items() if hit and b["out"].get(p) != oracle["out"].get(p)]
    if any(b["served"].values()) and (b["rc"] != oracle["rc"] or b["observed"] != oracle["observed"]):
        stale.append("exit or files")
    if stale:
        return "STALE PASS (" + ", ".join(stale) + ")"
    if any(b["served"].values()):
        return "hit, same as the oracle"
    return "ran, correct"


def scenario(sid, tool, phase, bins, work):
    spec = next(s for s in SCENARIOS if s[0] == sid)
    _, mutation, env_a, env_b, clean, observe = spec
    d, state = f"{work}/{sid}-{phase}/tree", f"{work}/{sid}-{phase}/state"
    shutil.rmtree(f"{work}/{sid}-{phase}", ignore_errors=True)
    os.makedirs(state)
    build(sid, d)
    first = execute(tool, bins, d, state, env_a, False, observe)
    if phase == "trusted":
        write(f"{d}/.bench-mark", "1\n")
        git(d, "add", "-f", ".bench-mark")
        git(d, "commit", "-q", "-m", "mark 1")
        execute(tool, bins, d, state, env_a, False, observe)
    mutate(sid, d, state)
    second = execute(tool, bins, d, state, env_b, False, observe)
    if clean:
        shutil.rmtree(f"{d}/{clean}", ignore_errors=True)
    oracle = execute(tool, bins, d, state, env_b, True, observe)
    return {"scenario": sid, "tool": tool, "phase": phase, "mutation": mutation, "first": state_text(first), "second": state_text(second),
            "verdict": verdict(second, oracle), "wall_ms": second["wall_ms"], "cpu_ms": second["cpu_ms"], "rss_mb": second["rss_mb"],
            "detail": {"first": first, "second": second, "oracle": oracle}}


def affected(tool, bins, d, state):
    env = run_env(state, {"TURBO_SCM_BASE": "origin/main", "SHINSOKU_SCM_BASE": "origin/main"})
    if tool == "turbo":
        argv = [bins["turbo"], "run", "check", "--affected", "--dry=json", f"--cache-dir={state}/turbo"]
    else:
        argv = [bins["shinsoku"], "run", "check", "--affected", "--dry=json"]
    res = subprocess.run(argv, cwd=d, env=env, capture_output=True, text=True)
    try:
        data = json.loads(res.stdout)
    except ValueError:
        return None, res.stderr[-300:]
    if tool == "turbo":
        return sorted(t["taskId"] for t in data["tasks"]), ""
    return sorted(s["id"] for wave in data["waves"] for s in wave), ""


def shallow(tool, bins, work):
    root = f"{work}/S12"
    shutil.rmtree(root, ignore_errors=True)
    origin, state = f"{root}/origin", f"{root}/state"
    os.makedirs(state)
    scaffold(origin, {}, [], [("lib", 'echo "OUT lib"', []), ("app", 'echo "OUT app"', ["lib"]), ("solo", 'echo "OUT solo"', [])])
    commit(origin, "fixture")
    git(origin, "switch", "-q", "-c", "feat")
    write(f"{origin}/pkg/lib/src/value.txt", "two\n")
    commit(origin, "change lib")
    git(origin, "switch", "-q", "main")
    clones = {"full history": ["clone", "-q", "--branch", "feat", f"file://{origin}", f"{root}/deep"],
              "depth 1": ["clone", "-q", "--depth", "1", "--no-single-branch", "--branch", "feat", f"file://{origin}", f"{root}/shallow"]}
    sets = {}
    for label, argv in clones.items():
        subprocess.run(["git", *argv], check=True, capture_output=True)
        sets[label] = affected(tool, bins, argv[-1], state)
    deep, flat = sets["full history"][0], sets["depth 1"][0]
    if deep is None or flat is None:
        word = "ERROR: " + (sets["depth 1"][1] or sets["full history"][1]).strip().replace("\n", " ")
    elif flat == deep:
        word = "same selection"
    elif set(flat) > set(deep):
        word = "OVER-RUN: " + ", ".join(sorted(set(flat) - set(deep))) + " extra"
    else:
        word = "UNDER-RUN (stale risk): " + ", ".join(sorted(set(deep) - set(flat))) + " missing"
    return {"scenario": "S12", "tool": tool, "phase": "-", "mutation": "a branch of one commit that changes lib, cloned with depth 1", "first": f"full history: {deep}",
            "second": f"depth 1: {flat}", "verdict": word, "wall_ms": None, "cpu_ms": None, "rss_mb": None, "detail": sets}


def cell(v, unit):
    return "n/a" if v is None else f"{v:.0f} {unit}"


def table(rows):
    head = "| Scenario | Tool | Mutation | First run | Second run | Verdict | Wall | CPU | RAM |\n|---|---|---|---|---|---|---:|---:|---:|"
    lines = [head]
    for r in rows:
        name = r["tool"] if r["phase"] == "-" else f"{r['tool']} ({r['phase']})"
        lines.append(f"| {r['scenario']} | {name} | {r['mutation']} | {r['first']} | {r['second']} | {r['verdict']} | {cell(r['wall_ms'], 'ms')} | {cell(r['cpu_ms'], 'ms')} | {cell(r['rss_mb'], 'MB')} |")
    return "\n".join(lines)


def main():
    ap = argparse.ArgumentParser(description="Stale-pass scenarios S1-S12: the same fixture through turbo and shinsoku, judged against a --force run.")
    ap.add_argument("--shinsoku", required=True)
    ap.add_argument("--turbo", required=True)
    ap.add_argument("--work", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--only", default="", help="comma separated scenario ids")
    args = ap.parse_args()
    bins = {"shinsoku": os.path.abspath(args.shinsoku), "turbo": os.path.abspath(args.turbo)}
    work = os.path.abspath(args.work)
    wanted = set(filter(None, args.only.split(",")))
    rows = []
    for sid, *_ in SCENARIOS:
        if wanted and sid not in wanted:
            continue
        rows.append(scenario(sid, "turbo", "-", bins, work))
        rows.append(scenario(sid, "shinsoku", "untrusted", bins, work))
        rows.append(scenario(sid, "shinsoku", "trusted", bins, work))
    if not wanted or "S12" in wanted:
        rows.append(shallow("turbo", bins, work))
        rows.append(shallow("shinsoku", bins, work))
    json.dump(rows, open(args.out, "w"), indent=1)
    print(table(rows))
    print("\nUntrusted: the task ran once before the mutation. Trusted: it agreed once on another tree first (`cache: {agreements: 1}`).")
    print("Oracle: the same tool with --force on the mutated tree. Stale pass: served from the cache and its output, exit code or files differ from the oracle.")
    print("One sample per row; wall, CPU and RAM are of the second run and are not a benchmark.")


main()
