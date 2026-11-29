#!/bin/bash
# Start cotask for local development: the server, the web app, and the agent
# daemon. Each process runs in the background. Stop them with scripts/stop.sh.
#
#   scripts/start.sh
#
# PID files, logs and the development JWT secret are in .cotask/run/.
#
# Environment:
#   API_PORT     port of the server (default: 8080)
#   WEB_PORT     port of the web app (default: 5173)
#   COTASK_DB    database file (default: the default of the server)
#   NO_DAEMON=1  do not start the agent daemon
#   S3_ENV       file with AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY,
#                AWS_DEFAULT_REGION and S3_BUCKET (default:
#                ~/.config/aws/s3.env). When it exists, the files of tasks go
#                to that bucket under S3_PREFIX (default: cotask-dev/).
#                Without it, or with NO_S3=1, they go to the local disk.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
RUN="$ROOT/.cotask/run"
API_PORT=${API_PORT:-8080}
WEB_PORT=${WEB_PORT:-5173}
API="http://localhost:$API_PORT/api"
mkdir -p "$RUN"

running() { [ -f "$RUN/$1.pid" ] && kill -0 "$(cat "$RUN/$1.pid")" 2>/dev/null; }

# wait_for <name> <url>: wait until the URL answers, or the process stops.
wait_for() {
  for _ in $(seq 1 100); do
    curl -sf -o /dev/null "$2" && return 0
    running "$1" || break
    sleep 0.2
  done
  echo "$1 did not start; see $RUN/$1.log" >&2
  tail -n 20 "$RUN/$1.log" >&2 || true
  return 1
}

echo "building the server and the CLI"
(cd "$ROOT/server" && go build -o bin/cotask-server ./cmd/cotask-server && go build -o bin/cotask ./cmd/cotask)

# A constant secret keeps the logins valid when the server starts again.
if [ -z "${COTASK_JWT_SECRET:-}" ]; then
  [ -f "$RUN/jwt-secret" ] || (umask 077 && openssl rand -hex 32 >"$RUN/jwt-secret")
  COTASK_JWT_SECRET=$(cat "$RUN/jwt-secret")
fi
# A constant key encrypts the secrets of the database, such as the
# environment of an agent; without it they cannot be read after a restart.
if [ -z "${COTASK_SECRETS_KEY:-}" ]; then
  [ -f "$RUN/secrets-key" ] || (umask 077 && openssl rand -base64 32 >"$RUN/secrets-key")
  COTASK_SECRETS_KEY=$(cat "$RUN/secrets-key")
fi

# File storage of the server: S3 when the configuration file exists.
S3_ENV=${S3_ENV:-$HOME/.config/aws/s3.env}
if [ "${NO_S3:-}" != 1 ] && [ -f "$S3_ENV" ]; then
  set -a
  # shellcheck disable=SC1090
  . "$S3_ENV"
  set +a
  export S3_PREFIX=${S3_PREFIX:-cotask-dev/}
fi

if running server; then
  echo "server: already running (pid $(cat "$RUN/server.pid"))"
else
  COTASK_ADDR=":$API_PORT" COTASK_JWT_SECRET="$COTASK_JWT_SECRET" COTASK_SECRETS_KEY="$COTASK_SECRETS_KEY" \
    COTASK_CORS_ORIGIN="http://localhost:$WEB_PORT" \
    nohup "$ROOT/server/bin/cotask-server" >"$RUN/server.log" 2>&1 &
  echo $! >"$RUN/server.pid"
  wait_for server "$API/health"
  echo "server: $API (pid $(cat "$RUN/server.pid"))"
fi

if running web; then
  echo "web: already running (pid $(cat "$RUN/web.pid"))"
else
  [ -x "$ROOT/apps/web/node_modules/.bin/vite" ] || (cd "$ROOT" && pnpm install)
  (cd "$ROOT/apps/web" && VITE_API_URL="$API" \
    exec nohup ./node_modules/.bin/vite --port "$WEB_PORT" --strictPort >"$RUN/web.log" 2>&1) &
  echo $! >"$RUN/web.pid"
  wait_for web "http://localhost:$WEB_PORT/"
  echo "web: http://localhost:$WEB_PORT (pid $(cat "$RUN/web.pid"))"
fi

if [ "${NO_DAEMON:-}" != 1 ]; then
  if out=$(COTASK_API="$API" "$ROOT/server/bin/cotask" daemon start 2>&1); then
    echo "daemon: $out"
    # stop.sh stops the daemon only if this script started it.
    case "$out" in *"already running"*) ;; *) touch "$RUN/daemon.started" ;; esac
  else
    echo "daemon: not started: $out"
    echo "  log in, then run this script again:"
    echo "  COTASK_API=$API server/bin/cotask login --email <your email>"
  fi
fi

echo "logs: $RUN/*.log"
