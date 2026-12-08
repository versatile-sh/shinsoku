#!/usr/bin/env python3
# usage: summarize.py <results.tsv> <summary.json>; prints markdown tables of medians, best in bold.
import collections, json, statistics, sys

TOOLS = ["shinsoku-run", "shinsoku-dry", "shinsoku-daemon", "turbo-run", "turbo-dry"]
HEAD = {"shinsoku-run": "shinsoku run", "shinsoku-dry": "shinsoku --dry=json", "shinsoku-daemon": "shinsoku run, daemon on", "turbo-run": "turbo run", "turbo-dry": "turbo --dry=json"}
ROWS = [("Relógio", "wall", "ms"), ("CPU", "cpu", "ms"), ("RAM", "rss", "MB")]

samples = collections.defaultdict(list)
for line in open(sys.argv[1]):
    f, t, rep, wall, cpu, rss, rc = line.rstrip("\n").split("\t")
    samples[(f, t)].append({"wall": float(wall), "cpu": float(cpu), "rss": float(rss), "rc": int(rc)})

out = {}
for fixture in sorted({f for f, _ in samples}):
    print(f"### {fixture}\n")
    print("| | " + " | ".join(HEAD[t] for t in TOOLS) + " |")
    print("|---|" + "---:|" * len(TOOLS))
    out[fixture] = {}
    med = {t: {k: statistics.median(s[k] for s in samples[(fixture, t)]) for _, k, _ in ROWS} for t in TOOLS if samples[(fixture, t)]}
    for t in med:
        out[fixture][t] = {**med[t], "n": len(samples[(fixture, t)]), "exit": sorted({s["rc"] for s in samples[(fixture, t)]}), "samples": samples[(fixture, t)]}
    for label, key, unit in ROWS:
        best = min(m[key] for m in med.values())
        cells = []
        for t in TOOLS:
            if t not in med:
                cells.append("n/a")
                continue
            v = med[t][key]
            txt = f"{v:.2f} {unit}"
            cells.append(f"**{txt}**" if v == best else txt)
        print(f"| {label} | " + " | ".join(cells) + " |")
    n = len(samples[(fixture, TOOLS[0])])
    bad = {t: out[fixture][t]["exit"] for t in med if out[fixture][t]["exit"] != [0]}
    print(f"\nn={n}, medians, interleaved." + (f" Non-zero exits: {bad}" if bad else "") + "\n")
json.dump(out, open(sys.argv[2], "w"), indent=1)
