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
archive candidate 5b517ce0531aeb6f2586e3c4461ec541a5d11785
(
    cd base/server
    cp "$src/seed.go.txt" internal/httpapi/seed_test.go
    go test -count=1 ./internal/httpapi -run '^TestSeedBackup$'
    go build -o "$CHECK/base-api" ./cmd/cotask-server
    cp internal/httpapi/scheduler.go "$CHECK/original.go"
    cp "$src/tick.go.txt" internal/httpapi/tick_test.go
    sed -i '' '/if run == nil {/i\
        crashAfterAdvance(d.ID)
    ' internal/httpapi/scheduler.go
    go test -c -o "$CHECK/tick" ./internal/httpapi
    cp "$CHECK/original.go" internal/httpapi/scheduler.go
)
archive relay 9c0d2240784cdc03cb1896237ac1959a696c0809
# Drive the scheduler clock from tick while the real HTTP handlers serve the daemon.
(
    cd base/server
    sed '/go api.RunScheduler/d' cmd/cotask-server/main.go > passive.go
    go build -o "$CHECK/passive-api" passive.go
)
python3 -B "$src/test_daemon.py" 2>&1
python3 -B -u "$src/scheduler.py"
(cd candidate/server && go build -o "$CHECK/candidate-api" ./cmd/cotask-server)
# Apply COT-63/64 compatibility changes only to disposable source copies.
for pair in base:bridge candidate:recovery; do
    dir=${pair#*:}
    cp -R "${pair%:*}" "$dir"
    (
        cd "$dir/server"
        for file in engine/{bot,deliver,engine,owner,types}.go store/{bot,enginetx,owner_relay,channel_reply}.go; do
            cp "../../relay/server/internal/$file" "internal/$file"
        done
        python3 - "${pair%:*}" <<'PY'
import sys
from pathlib import Path
bot = Path("internal/store/bot.go")
original = (Path("../..") / sys.argv[1] / "server" / bot).read_text()
head = bot.read_text().split("// ListChannelEvents")[0]
head = head.replace("COALESCE(json_extract(e.payload, '$.projectId'), t.project_id)", "json_extract(e.payload, '$.projectId')")
bot.write_text(head + original[original.index("// ListChannelEvents"):])
PY
        sed -i '' 's/?_pragma=busy/?_txlock=immediate\&_pragma=busy/' internal/db/db.go
        sed -i '' 's/a.linkPullRequests(r, taskID, req.Body)/if taskID != "" { a.linkPullRequests(r, taskID, req.Body) }/' internal/httpapi/room_handlers.go
        if [[ $dir == recovery ]]; then
            go build -o "$CHECK/compatible-api" ./cmd/cotask-server
            cp ../../relay/server/migrations/003[23]* migrations/
            sed -i '' '/case <-t.C:/a\
                if err := a.store.RelayOwners(ctx, "", func(id string){ a.engine.OnBotChange(id,false) }); err != nil { slog.Error("relay", "err", err) }
            ' internal/httpapi/room_handlers.go
            sed -i '' 's/RunSweeper(sweepCtx, 30\*time.Second)/RunSweeper(sweepCtx, 100*time.Millisecond)/' cmd/cotask-server/main.go
        fi
        go build -o "$CHECK/$dir-api" ./cmd/cotask-server
    )
done
cp "$src/worker.go.txt" bridge/server/worker.go
(cd bridge/server && go build -o "$CHECK/worker" worker.go)
shasum -a 256 *-api tick worker
python3 -u "$src/online.py"
for api in candidate compatible compatible-copy; do
    python3 -B -u "$src/traffic.py" "$api"
done
