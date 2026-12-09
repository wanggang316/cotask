#!/bin/bash
# seed2.sh <dir>: reviewer agent, the activity (owner turn, agent comments, two pull requests
# with linked / checks_failed / checks_passed / merged), the PR rows, field changes by PATCH.
set -euo pipefail
D=$1; API=http://localhost:18190/api; DB=$D/cotask.db
source $D/ids.env
jqp() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
api() { curl -s -X "$1" "$API$2" -H "Authorization: Bearer $TOKEN" -H "X-Cotask-Team: $TEAM" -H 'Content-Type: application/json' ${3:+-d "$3"}; }
REG=$(api POST /daemon/register '{"daemonId":"dmn-shots","deviceName":"Mac mini","cliVersion":"0.0.1","runtimes":[{"provider":"claude","version":"2.0","name":"claude"},{"provider":"codex","version":"1.0","name":"codex"}]}')
RT=$(echo "$REG" | jqp 'next(r["id"] for r in d["runtimes"] if r["provider"]=="codex")')
CX=$(api GET /agents | jqp 'next((a["id"] for a in d if a["name"]=="Codex"), "")')
[ -n "$CX" ] || CX=$(api POST /agents "{\"name\":\"Codex\",\"runtimeId\":\"$RT\",\"visibility\":\"team\"}" | jqp 'd["id"]')
state() { api GET "/projects/$P/states" | jqp "[s['id'] for s in d if s['name']=='$1'][0]"; }
api PATCH "/states/$(state 'In Review')" "{\"agentId\":\"$CX\"}" >/dev/null
INPROG=$(state 'In Progress' 2>/dev/null || state Todo)
LABEL=$(api POST /labels '{"name":"iOS","color":"#3B82F6"}' | jqp 'd["id"]')
DUE=$(date -v+7d +%Y-%m-%d)
api PATCH /tasks/$T '{"priority":2}' >/dev/null
api PATCH /tasks/$T "{\"assigneeId\":\"$USERID\"}" >/dev/null
api PATCH /tasks/$T "{\"labelIds\":[\"$LABEL\"]}" >/dev/null
api PATCH /tasks/$T "{\"dueDate\":\"$DUE\"}" >/dev/null
python3 - "$DB" "$T" "$USERID" "$AG" "$CX" "$INPROG" <<'PY'
import sqlite3, json, sys, datetime
db, T, U, AG, CX, ST = sys.argv[1:]
c = sqlite3.connect(db)
base = datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(hours=4)
fmt = lambda d: d.strftime('%Y-%m-%dT%H:%M:%S.%fZ')
c.execute("UPDATE tasks SET created_at=? WHERE id=?", (fmt(base), T))
# Keep the field changes the PATCH calls made, and put them early.
fc = c.execute("SELECT payload FROM room_events WHERE task_id=? AND type='field_changed' ORDER BY seq", (T,)).fetchall()
c.execute("DELETE FROM room_events WHERE task_id=?", (T,))
rev = "agent_" + CX
pr110 = {"number": 110, "url": "https://github.com/wanggang316/cotask/pull/110", "title": "Polish the issue detail page", "repo": "wanggang316/cotask"}
pr112 = {"number": 112, "url": "https://github.com/wanggang316/cotask/pull/112", "title": "Agent icons, GitHub-style pull requests, and a frosted message box", "repo": "wanggang316/cotask"}
events = [(4, "message", {"by": "user", "userId": U, "text": "The activity still has three styles for the same kind of row. See `RoomTimeline.swift`."})]
for i, (p,) in enumerate(fc):
    events.append((6 + i, "field_changed", json.loads(p)))
events += [
 (12, "turn_started", {"role": "owner", "agentId": AG, "jobId": "job-owner-1", "stepId": "owner", "attempt": 1}),
 (18, "message", {"by": "owner", "text": "Plan for the polish:\n\n- One line style for property changes\n- Cards for pull requests with GitHub's state pill\n- One frosted capsule for the message box"}),
 (30, "pull_request", dict(pr110, action="linked", failedChecks=[])),
 (38, "pull_request", dict(pr110, action="checks_failed", failedChecks=["test", "ios-build"])),
 (44, "message", {"by": "owner", "text": "The `test` check failed on a flaky snapshot. I fixed it and pushed again."}),
 (52, "pull_request", dict(pr110, action="checks_passed", failedChecks=[])),
 (60, "turn_started", {"role": rev, "agentId": CX, "jobId": "job-review-1", "stepId": "review", "attempt": 1}),
 (70, "pull_request", dict(pr110, action="merged", failedChecks=[])),
 (90, "turn_started", {"role": "owner", "agentId": AG, "jobId": "job-owner-2", "stepId": "owner", "attempt": 1}),
 (100, "message", {"by": "owner", "text": "Next part: agent icons in the activity. I opened a new pull request for it."}),
 (110, "pull_request", dict(pr112, action="linked", failedChecks=[])),
 (125, "pull_request", dict(pr112, action="checks_passed", failedChecks=[])),
 (140, "message", {"by": "user", "userId": U, "text": "Looks good. I will check the screenshots on the simulator first."}),
]
for i, (mins, typ, payload) in enumerate(events, start=1):
    c.execute("INSERT INTO room_events (task_id, seq, type, run_id, payload, created_at) VALUES (?,?,?,?,?,?)", (T, i, typ, None, json.dumps(payload), fmt(base + datetime.timedelta(minutes=mins))))
t = fmt(base + datetime.timedelta(minutes=70))
c.execute("INSERT INTO pull_requests (id, task_id, repo, number, url, title, state, head_ref, base_ref, additions, deletions, live, created_at, updated_at) VALUES ('pr-110',?,?,?,?,?,'merged','issue-detail-polish','main',1362,464,1,?,?)", (T, pr110["repo"], 110, pr110["url"], pr110["title"], t, t))
t = fmt(base + datetime.timedelta(minutes=125))
c.execute("INSERT INTO pull_requests (id, task_id, repo, number, url, title, state, head_ref, base_ref, additions, deletions, live, created_at, updated_at) VALUES ('pr-112',?,?,?,?,?,'open','agent-icons-activity','main',635,373,1,?,?)", (T, pr112["repo"], 112, pr112["url"], pr112["title"], t, t))
c.execute("UPDATE tasks SET state_id=?, status='in_progress' WHERE id=?", (ST, T))
c.commit()
PY
sqlite3 $DB "select seq,type,substr(payload,1,80) from room_events where task_id='$T' order by seq"
