#!/bin/bash
# Stop the processes that scripts/start.sh started.
#
#   scripts/stop.sh
set -uo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
RUN="$ROOT/.cotask/run"

# stop <name> <text in the command line>: the text makes sure that the PID
# still belongs to our process, and not to a new process with the same PID.
stop() {
  local file="$RUN/$1.pid" pid
  [ -f "$file" ] || { echo "$1: not running"; return; }
  pid=$(cat "$file")
  if kill -0 "$pid" 2>/dev/null && ps -p "$pid" -o command= | grep -q "$2"; then
    kill "$pid"
    for _ in $(seq 1 150); do
      kill -0 "$pid" 2>/dev/null || break
      sleep 0.1
    done
    if kill -0 "$pid" 2>/dev/null; then
      echo "$1: pid $pid did not stop" >&2
      return
    fi
    echo "$1: stopped"
  else
    echo "$1: not running"
  fi
  rm -f "$file"
}

if [ -f "$RUN/daemon.started" ]; then
  if out=$("$ROOT/server/bin/cotask" daemon stop 2>&1); then
    echo "daemon: $out"
  else
    echo "daemon: $out" >&2
  fi
  rm -f "$RUN/daemon.started"
fi

stop web vite
stop server cotask-server
