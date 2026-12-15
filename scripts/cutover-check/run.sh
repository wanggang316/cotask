#!/bin/bash
set -euo pipefail
umask 077
src=$(cd "$(dirname "$0")" && pwd)
cd "$(git rev-parse --show-toplevel)"
root=$(mktemp -d /tmp/c65-check.XXXXXX)
v3=e01d4b26aad3134b1673b03b9bf611fee788d7a0
git archive "$v3" scripts/cutover | tar -C "$root" -xf -
export PYTHONPATH="$root/scripts/cutover"
echo "v3 $v3"
# Reuse the pinned build and synthetic seed without running the scheduler matrix.
sed -e 's/^archive candidate .*/archive candidate d303691dcb4c8b0f0c5bc2f4cb4fb63d79c3452f/' \
    -e '/^    cp internal\/httpapi\/scheduler.go/,/^    cp .*original.go.*scheduler.go/d' \
    -e '/^# Drive the scheduler/,/^python3 .*scheduler.py/d' \
    -e 's/\*-api tick worker/*-api worker/' \
    -e '/^python3 -u .*online.py/,$d' "$PYTHONPATH/run.sh" > "$PYTHONPATH/build.sh"
bash "$PYTHONPATH/build.sh" | tee "$root/build.log"
export CHECK
CHECK=$(head -1 "$root/build.log")
cd "$CHECK"
python3 -B -u "$src/replay.py"
python3 -B -u "$src/progress.py" | tee progress.log
python3 -B "$src/verify.py" progress.log
