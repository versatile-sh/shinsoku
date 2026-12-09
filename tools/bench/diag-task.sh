#!/bin/sh
mkdir -p "$DIAG_OUT"
f="$DIAG_OUT/$npm_package_name.txt"
env | sort > "$f"
echo "--- cwd $(pwd)" >> "$f"
echo "--- ancestry" >> "$f"
p=$$
while [ "$p" -gt 1 ] && [ -r "/proc/$p/cmdline" ]; do
  echo "$p: $(tr '\0' ' ' < /proc/$p/cmdline)" >> "$f"
  p=$(awk '{print $4}' "/proc/$p/stat")
done
