#!/usr/bin/env bash
# usage: run.sh <fixtures-dir> <shinsoku-bin> <turbo-bin> <n> <out.tsv>; interleaved GNU time measurements.
set -uo pipefail
D=$1 SHK=$2 TURBO=$3 N=$4 OUT=$5
export GOMAXPROCS=4 TURBO_TELEMETRY_DISABLED=1 DO_NOT_TRACK=1
: > "$OUT"
mkdir -p "$D/state"

declare -A SHKTASKS=([echo]="" [cobra]="" [js]="build lint test")
declare -A TURBOTASKS=([echo]="build vet test" [cobra]="build vet test" [js]="build lint test")
ARGV=()

argv() {
  local fixture=$1 tool=$2 cache=$D/state/$1/turbo
  case $tool in
    shinsoku-run) read -ra ARGV <<< "$SHK run ${SHKTASKS[$fixture]} --concurrency 4" ;;
    shinsoku-dry) read -ra ARGV <<< "$SHK run ${SHKTASKS[$fixture]} --dry=json" ;;
    turbo-run) read -ra ARGV <<< "$TURBO run ${TURBOTASKS[$fixture]} --concurrency=4 --continue=always --cache-dir=$cache" ;;
    turbo-dry) read -ra ARGV <<< "$TURBO run ${TURBOTASKS[$fixture]} --dry=json --cache-dir=$cache" ;;
  esac
}

mark() {
  git -C "$D/$1" add -f .bench-mark
  git -C "$D/$1" -c user.email=bench@example.invalid -c user.name=bench commit -q -m "mark $2"
}

measure() {
  local fixture=$1 tool=$2 rep=$3 rc wall user sys rss
  argv "$fixture" "$tool"
  (cd "$D/$fixture" && XDG_CACHE_HOME=$D/state/$fixture/xdg /usr/bin/time -f '%e %U %S %M' -o "$D/state/time.out" "${ARGV[@]}" >/dev/null 2>&1)
  rc=$?
  read -r wall user sys rss < <(tail -n 1 "$D/state/time.out")
  printf '%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n' "$fixture" "$tool" "$rep" "$wall" "$user" "$sys" "$rss" "$rc" >> "$OUT"
}

for fixture in echo cobra js; do
  if [ "$fixture" = js ]; then (cd "$D/js" && npm install --no-fund --no-audit --ignore-scripts >/dev/null 2>&1); fi
  for i in 1 2 3 4 5; do
    echo "$i" > "$D/$fixture/.bench-mark"
    mark "$fixture" "$i"
    for tool in shinsoku-run turbo-run; do
      argv "$fixture" "$tool"
      (cd "$D/$fixture" && XDG_CACHE_HOME=$D/state/$fixture/xdg /usr/bin/time -o /dev/null "${ARGV[@]}" >/dev/null 2>&1)
    done
  done
  argv "$fixture" shinsoku-run
  (cd "$D/$fixture" && XDG_CACHE_HOME=$D/state/$fixture/xdg /usr/bin/time -o /dev/null "${ARGV[@]}" --dry 2>&1 | grep -E "key|cache:" | head -6 >&2)
done
for rep in $(seq 1 "$N"); do
  for fixture in echo cobra js; do
    for tool in shinsoku-run shinsoku-dry turbo-run turbo-dry; do
      measure "$fixture" "$tool" "$rep"
    done
  done
done
