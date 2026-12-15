#!/bin/bash
set -euo pipefail
umask 077
src=$(cd "$(dirname "$0")" && pwd)
repo=$(git rev-parse --show-toplevel)
CHECK=$(mktemp -d /tmp/cot65.XXXXXX)
export CHECK
echo "$CHECK"
cd "$CHECK"
go version
archive() {
    echo "$1 $2"
    mkdir "$1"
    git -C "$repo" archive "$2" server | tar -xf - -C "$1"
}
archive base 2200a2663f0b6b55d9a8feb7fa05bb7f0b203d27
archive candidate 2913be455c064b3c3d31fc672c7e5f775cc927ed
(
    cd base/server
    cp "$src/seed.go.txt" internal/httpapi/seed_test.go
    go test -count=1 ./internal/httpapi -run '^TestSeedBackup$'
    go build -o "$CHECK/base-api" ./cmd/cotask-server
    cp "$src/tick.go.txt" internal/httpapi/tick_test.go
    sed -i '' '/if run == nil {/i\
        crashAfterAdvance(d.ID)
    ' internal/httpapi/scheduler.go
    go test -c -o "$CHECK/tick" ./internal/httpapi
)
python3 -u "$src/scheduler.py"
