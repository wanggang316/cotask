#!/bin/bash
# seed2.sh <dir> <fields:0|1>: reviewer agent, the timeline, the PR row; with 1, field changes by PATCH.
set -euo pipefail
D=$1; FIELDS=$2; API=http://localhost:8080/api; DB=$D/cotask.db
source $D/ids.env
jqp() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
api() { curl -s -X "$1" "$API$2" -H "Authorization: Bearer $TOKEN" -H "X-Cotask-Team: $TEAM" -H 'Content-Type: application/json' ${3:+-d "$3"}; }
REG=$(api POST /daemon/register '{"daemonId":"dmn-shots","deviceName":"Mac mini","cliVersion":"0.0.1","runtimes":[{"provider":"claude","version":"2.0","name":"claude"},{"provider":"codex","version":"1.0","name":"codex"}]}')
RT=$(echo "$REG" | jqp 'next(r["id"] for r in d["runtimes"] if r["provider"]=="codex")')
CX=$(api GET /agents | jqp 'next((a["id"] for a in d if a["name"]=="Codex"), "")')
[ -n "$CX" ] || CX=$(api POST /agents "{\"name\":\"Codex\",\"runtimeId\":\"$RT\",\"visibility\":\"team\"}" | jqp 'd["id"]')
state() { api GET "/projects/$P/states" | jqp "[s['id'] for s in d if s['name']=='$1'][0]"; }
api PATCH "/states/$(state 'In Review')" "{\"agentId\":\"$CX\"}" >/dev/null
REVIEWED=$(state Reviewed)
LABEL=$(api POST /labels '{"name":"iOS","color":"#3B82F6"}' | jqp 'd["id"]')
python3 - "$DB" "$T" "$USERID" "$AG" "$CX" "$REVIEWED" <<'PY'
import sqlite3, json, sys, datetime
db, T, U, AG, CX, REVIEWED = sys.argv[1:]
c = sqlite3.connect(db)
base = datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(hours=3)
c.execute("UPDATE tasks SET created_at=? WHERE id=?", (base.strftime('%Y-%m-%dT%H:%M:%S.%fZ'), T))
rev = "agent_" + CX
pr = {"number": 110, "url": "https://github.com/wanggang316/cotask/pull/110",
      "title": "Polish the issue detail page", "repo": "wanggang316/cotask"}
events = [
 (4, "message", {"by": "user", "userId": U, "text": "The activity still has three styles for the same kind of row. See `RoomTimeline.swift` and https://github.com/wanggang316/cotask/pull/110"}),
 (9, "state_changed", {"by": "workflow", "from": "In Review", "to": "Reviewed"}),
 (12, "turn_started", {"role": "owner", "agentId": AG, "jobId": "job-owner-1", "stepId": "owner", "attempt": 1}),
 (14, "turn_started", {"role": rev, "agentId": CX, "jobId": "job-review-1", "stepId": "review", "attempt": 1}),
 (18, "message", {"by": "owner", "text": "Plan for the polish:\n\n- One line style for property changes\n- Cards for deliveries and pull requests\n- Coloured icons in the property menus"}),
 (41, "delivery", {"role": rev, "name": "review", "verdict": "done", "stepId": "review", "incomplete": False, "problems": [],
   "body": "The change is good. **No blocking issues.**\n\n- Timeline rows use one style\n- Menus show coloured icons"}),
 (55, "pull_request", dict(pr, action="linked", failedChecks=[])),
 (63, "pull_request", dict(pr, action="checks_failed", failedChecks=["test"])),
 (80, "pull_request", dict(pr, action="merged", failedChecks=[])),
 (95, "attention", {"kind": "owner", "reason": "The pull request merged, but the check `test` failed on it. Run the tests on main again?", "stepId": ""}),
]
for i, (mins, typ, payload) in enumerate(events, start=1):
    at = (base + datetime.timedelta(minutes=mins)).strftime('%Y-%m-%dT%H:%M:%S.%fZ')
    c.execute("INSERT INTO room_events (task_id, seq, type, run_id, payload, created_at) VALUES (?,?,?,?,?,?)", (T, i, typ, None, json.dumps(payload), at))
now = (base + datetime.timedelta(minutes=80)).strftime('%Y-%m-%dT%H:%M:%S.%fZ')
c.execute("INSERT INTO pull_requests (id, task_id, repo, number, url, title, state, head_ref, base_ref, additions, deletions, live, created_at, updated_at) VALUES ('pr-110',?,?,?,?,?,'merged','issue-detail-polish','main',1362,464,1,?,?)",
          (T, pr["repo"], 110, pr["url"], pr["title"], now, now))
c.execute("UPDATE tasks SET state_id=?, status='in_progress' WHERE id=?", (REVIEWED, T))
c.commit()
PY
if [ "$FIELDS" = 1 ]; then
  DUE=$(date -v+7d +%Y-%m-%d)
  api PATCH /tasks/$T '{"priority":3}' >/dev/null
  api PATCH /tasks/$T "{\"assigneeId\":\"$USERID\"}" >/dev/null
  api PATCH /tasks/$T "{\"labelIds\":[\"$LABEL\"]}" >/dev/null
  api PATCH /tasks/$T "{\"dueDate\":\"$DUE\"}" >/dev/null
  # Put the field changes right after the comment of the person (seq 1), with times between.
  python3 - "$DB" "$T" <<'PY'
import sqlite3, sys, datetime
c = sqlite3.connect(sys.argv[1]); T = sys.argv[2]
rows = c.execute("SELECT seq FROM room_events WHERE task_id=? AND type='field_changed' ORDER BY seq", (T,)).fetchall()
n = len(rows)
first = c.execute("SELECT created_at FROM room_events WHERE task_id=? AND seq=1", (T,)).fetchone()[0]
c.execute("UPDATE room_events SET seq = seq + 1000 WHERE task_id=?", (T,))
c.execute("UPDATE room_events SET seq = seq - 1000 + ? WHERE task_id=? AND seq > 1001 AND type <> 'field_changed'", (n, T))
c.execute("UPDATE room_events SET seq = 1 WHERE task_id=? AND seq = 1001", (T,))
t0 = datetime.datetime.strptime(first, '%Y-%m-%dT%H:%M:%S.%fZ')
for i, (s,) in enumerate(rows):
    at = (t0 + datetime.timedelta(minutes=1 + i)).strftime('%Y-%m-%dT%H:%M:%S.%fZ')
    c.execute("UPDATE room_events SET seq=?, created_at=? WHERE task_id=? AND seq=?", (2 + i, at, T, s + 1000))
c.commit()
PY
fi
sqlite3 $DB "select seq,type,substr(payload,1,90),created_at from room_events where task_id='$T' order by seq"
