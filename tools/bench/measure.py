#!/usr/bin/env python3
# usage: measure.py <command> [args...]; prints "wall_ms cpu_ms rss_mb exit" of the child; its output is discarded, or written to $MEASURE_OUT when set.
import os
import sys
import time

sink = os.environ.get("MEASURE_OUT")
devnull = os.open(sink, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o644) if sink else os.open(os.devnull, os.O_WRONLY)
actions = [(os.POSIX_SPAWN_DUP2, devnull, 1), (os.POSIX_SPAWN_DUP2, devnull, 2)]
start = time.monotonic_ns()
pid = os.posix_spawnp(sys.argv[1], sys.argv[1:], os.environ, file_actions=actions)
_, status, usage = os.wait4(pid, 0)
wall = time.monotonic_ns() - start
print(f"{wall / 1e6:.2f} {(usage.ru_utime + usage.ru_stime) * 1e3:.2f} {usage.ru_maxrss / 1024:.2f} {os.waitstatus_to_exitcode(status)}")
