#!/bin/bash
# End-to-end run with real agents: a real server, a real daemon, the agent
# CLIs on this machine, and a pull request in a sandbox repository on GitHub.
# One task goes from a vague request in Backlog to Done: the owner makes the
# request clear and starts the work, an agent builds it and opens a pull
# request, an agent reviews it, the owner accepts it, an agent merges it.
# It costs tokens and takes a few minutes. The scripted suites
# (`go test -tags e2e ./e2e/` and `pnpm --filter @cotask/web e2e`) cover the
# same flows without agents.
#
#   scripts/e2e-real.sh <path to a local clone of a sandbox repository>
#
# The repository needs a GitHub remote that `gh` can open and merge pull
# requests in. The run keeps its files in a temporary directory, on its own
# ports, and does not touch your cotask configuration.
#
# Environment:
#   IMPLEMENTER  provider of the owner, the implementer and the merger
#                (default: claude)
#   REVIEWER     provider of the reviewer (default: codex, else IMPLEMENTER)
#   KEEP=1       leave the server and the daemon running at the end
set -euo pipefail

REPO=${1:?usage: scripts/e2e-real.sh <path to a sandbox repository>}
REPO=$(cd "$REPO" && pwd)
git -C "$REPO" remote get-url origin >/dev/null || { echo "the repository has no origin remote" >&2; exit 1; }
ROOT=$(cd "$(dirname "$0")/.." && pwd)
R=$(mktemp -d "${TMPDIR:-/tmp}/cotask-real.XXXXXX")
echo "files of this run: $R"

(cd "$ROOT/server" && go build -o "$R/bin/cotask-server" ./cmd/cotask-server && go build -o "$R/bin/cotask" ./cmd/cotask)
export PATH="$R/bin:$PATH"
export COTASK_ADDR=127.0.0.1:18090 COTASK_DB="$R/cotask.db" COTASK_JWT_SECRET=real-e2e
export COTASK_API=http://127.0.0.1:18090/api
export COTASK_HOME="$R/home" COTASK_WORKSPACES="$R/ws" COTASK_DAEMON_ADDR=127.0.0.1:19524

api() { curl -s -X "$1" "$COTASK_API$2" -H "Authorization: Bearer ${COTASK_TOKEN:-}" -H 'Content-Type: application/json' ${3:+-d "$3"}; }
jqp() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }

cotask-server >"$R/server.log" 2>&1 &
SERVER=$!
stop() {
  [ "${KEEP:-}" = 1 ] && { echo "left running: server pid $SERVER, files in $R"; return; }
  cotask daemon stop >/dev/null 2>&1 || true
  kill "$SERVER" 2>/dev/null || true
}
trap stop EXIT
for _ in $(seq 1 40); do curl -sf "$COTASK_API/health" >/dev/null && break; sleep 0.5; done

COTASK_TOKEN=$(curl -s -X POST "$COTASK_API/auth/register" -H 'Content-Type: application/json' \
  -d '{"email":"e2e@example.com","password":"secret123","name":"E2E"}' | jqp 'd["token"]')
export COTASK_TOKEN
cotask daemon start --foreground >"$R/daemon.log" 2>&1 &
for _ in $(seq 1 40); do [ "$(api GET /agents | jqp 'len(d)')" != 0 ] && break; sleep 0.5; done

agent() { api GET /agents | jqp "next((a['id'] for a in d if a['provider']=='$1'), '')"; }
IMPL=$(agent "${IMPLEMENTER:-claude}")
[ -n "$IMPL" ] || { echo "no agent for ${IMPLEMENTER:-claude} is on this machine" >&2; exit 1; }
REV=$(agent "${REVIEWER:-codex}"); REV=${REV:-$IMPL}
DAEMON=$(api GET /runtimes | jqp 'd[0]["daemonId"]')

P=$(api POST /projects '{"name":"Sandbox","key":"SBX"}' | jqp 'd["id"]')
api POST "/projects/$P/repos" "{\"daemonId\":\"$DAEMON\",\"root\":\"$REPO\"}" >/dev/null
api POST "/projects/$P/table/install" "{\"agentId\":\"$IMPL\"}" >/dev/null
state() { api GET "/projects/$P/states" | jqp "[s['id'] for s in d if s['name']=='$1'][0]"; }
# The review goes to a second agent, so that the builder does not review itself.
api PATCH "/states/$(state 'In Review')" "{\"agentId\":\"$REV\"}" >/dev/null

STAMP=$(date +%H%M%S)
T=$(api POST /tasks "{\"title\":\"Record run $STAMP\",\"projectId\":\"$P\"}" | jqp 'd["id"]')
say() { api POST "/tasks/$T/room/messages" "{\"text\":\"$1\"}" >/dev/null; }

# wait_for <regex> <seconds>: print each change of the task until one matches.
# When the owner asks a question in Backlog, the script answers it.
wait_for() {
  local last="" start answers=0; start=$(date +%s)
  while :; do
    local s; s=$(api GET "/tasks/$T" | jqp 'd["state"]+" / "+d["roomStatus"]+(" ("+d["roomDetail"]+")" if d["roomDetail"] else "")')
    [ "$s" != "$last" ] && { echo "[$(( $(date +%s) - start ))s] $s"; last=$s; }
    echo "$s" | grep -Eq "$1" && return 0
    if echo "$s" | grep -Eq "^Backlog / needs_input" && [ "$answers" -lt 3 ]; then
      answers=$((answers + 1))
      echo "    the person answers the owner"
      say "Yes, exactly that and nothing more. Write the spec and start the work now."
      last=""
    fi
    [ $(( $(date +%s) - start )) -ge "$2" ] && { echo "time limit; see $R/daemon.log" >&2; return 1; }
    sleep 5
  done
}

echo "the person writes a request; the owner makes it clear and starts the work:"
say "Please record this end-to-end run: the file E2E_RUNS.md gets one new line that contains the text run-$STAMP. No other file changes. That is the full requirement; write the spec and start the work."
wait_for "^Done / done" 1800

echo "timeline:"
api GET "/tasks/$T/room/events" | jqp '"\n".join("  %d %s %s" % (e["seq"], e["type"], " ".join(str(x) for x in [e["payload"].get("role") or e["payload"].get("by") or "", e["payload"].get("verdict") or e["payload"].get("status") or "", e["payload"].get("to") or e["payload"].get("action") or "", (e["payload"].get("url") or "")] if x)) for e in d)'
echo "pull requests:"
api GET "/tasks/$T" | jqp '"\n".join("  %s#%d %s" % (p["repo"], p["number"], p["url"]) for p in d["pullRequests"]) or "  none"'
echo "description that the owner wrote:"
api GET "/tasks/$T" | jqp 'd["description"]' | sed 's/^/  /'
echo "PASS"
