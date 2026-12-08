#!/usr/bin/env bash
# usage: run.sh <fixtures-dir> <shinsoku-bin> <turbo-bin> <n> <out.tsv>; interleaved microsecond-resolution measurements.
set -uo pipefail
D=$1 SHK=$2 TURBO=$3 N=$4 OUT=$5
HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
export GOMAXPROCS=4 TURBO_TELEMETRY_DISABLED=1 DO_NOT_TRACK=1
: > "$OUT"
mkdir -p "$D/state"

FIXTURES=(echo cobra js)
TOOLS=(shinsoku-run shinsoku-dry shinsoku-daemon turbo-run turbo-dry)
declare -A SHKTASKS=([echo]="" [cobra]="" [js]="build lint test")
declare -A TURBOTASKS=([echo]="build vet test" [cobra]="build vet test" [js]="build lint test")
ARGV=()
DAEMON=off

argv() {
  local fixture=$1 tool=$2 cache=$D/state/$1/turbo
  DAEMON=off
  case $tool in
    shinsoku-run) read -ra ARGV <<< "$SHK run ${SHKTASKS[$fixture]} --concurrency 4" ;;
    shinsoku-dry) read -ra ARGV <<< "$SHK run ${SHKTASKS[$fixture]} --dry=json" ;;
    shinsoku-daemon) DAEMON=on; read -ra ARGV <<< "$SHK run ${SHKTASKS[$fixture]} --concurrency 4" ;;
    turbo-run) read -ra ARGV <<< "$TURBO run ${TURBOTASKS[$fixture]} --concurrency=4 --continue=always --cache-dir=$cache" ;;
    turbo-dry) read -ra ARGV <<< "$TURBO run ${TURBOTASKS[$fixture]} --dry=json --cache-dir=$cache" ;;
  esac
}

inside() {
  local fixture=$1
  shift
  (cd "$D/$fixture" && XDG_CACHE_HOME=$D/state/$fixture/xdg SHINSOKU_DAEMON=$DAEMON "$@")
}

mark() {
  git -C "$D/$1" add -f .bench-mark
  git -C "$D/$1" -c user.email=bench@example.invalid -c user.name=bench commit -q -m "mark $2"
}

measure() {
  local fixture=$1 tool=$2 rep=$3 wall cpu rss rc
  argv "$fixture" "$tool"
  read -r wall cpu rss rc < <(inside "$fixture" python3 -I "$HERE/measure.py" "${ARGV[@]}")
  printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$fixture" "$tool" "$rep" "$wall" "$cpu" "$rss" "$rc" >> "$OUT"
}

for fixture in "${FIXTURES[@]}"; do
  if [ "$fixture" = js ]; then (cd "$D/js" && npm install --no-fund --no-audit --ignore-scripts >/dev/null 2>&1); fi
  for i in 1 2 3 4 5; do
    echo "$i" > "$D/$fixture/.bench-mark"
    mark "$fixture" "$i"
    for tool in shinsoku-run shinsoku-daemon turbo-run; do
      argv "$fixture" "$tool"
      inside "$fixture" python3 -I "$HERE/measure.py" "${ARGV[@]}" >/dev/null
    done
  done
  argv "$fixture" shinsoku-run
  inside "$fixture" "${ARGV[@]}" --dry 2>&1 | grep -E "key|cache:" | head -6 >&2
done

for fixture in "${FIXTURES[@]}"; do
  argv "$fixture" shinsoku-daemon
  (cd "$D/$fixture" && XDG_CACHE_HOME=$D/state/$fixture/xdg SHINSOKU_DAEMON=on nohup "$SHK" daemon >"$D/state/$fixture/daemon.log" 2>&1 &)
done
sleep 2
for fixture in "${FIXTURES[@]}"; do
  argv "$fixture" shinsoku-daemon
  inside "$fixture" "${ARGV[@]}" >/dev/null 2>&1
  inside "$fixture" "$SHK" daemon status >&2
done

for rep in $(seq 1 "$N"); do
  for fixture in "${FIXTURES[@]}"; do
    for tool in "${TOOLS[@]}"; do
      measure "$fixture" "$tool" "$rep"
    done
  done
done

for fixture in "${FIXTURES[@]}"; do
  DAEMON=on
  inside "$fixture" "$SHK" daemon stop >/dev/null 2>&1
done
