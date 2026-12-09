#!/bin/bash
# seed1.sh <dir>: user, agent, project, workflow, task. Writes ids to <dir>/ids.env
set -euo pipefail
D=$1; API=http://localhost:18190/api
jqp() { python3 -c "import sys,json;d=json.load(sys.stdin);print($1)"; }
TOKEN=$(curl -s -X POST $API/auth/register -H 'Content-Type: application/json' -d '{"email":"alex@example.com","password":"secret123","name":"Alex Kim"}' | jqp 'd["token"]')
api() { curl -s -X "$1" "$API$2" -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' ${3:+-d "$3"}; }
TEAM=$(api GET /teams | jqp 'd[0]["id"]')
api() { curl -s -X "$1" "$API$2" -H "Authorization: Bearer $TOKEN" -H "X-Cotask-Team: $TEAM" -H 'Content-Type: application/json' ${3:+-d "$3"}; }
REG=$(api POST /daemon/register '{"daemonId":"dmn-shots","deviceName":"Mac mini","cliVersion":"0.0.1","runtimes":[{"provider":"claude","version":"2.0","name":"claude"}]}')
RT=$(echo "$REG" | jqp 'd["runtimes"][0]["id"]')
AG=$(api GET /agents | jqp 'next((a["id"] for a in d if a["name"]=="Claude"), "")')
[ -n "$AG" ] || AG=$(api POST /agents "{\"name\":\"Claude\",\"runtimeId\":\"$RT\",\"visibility\":\"team\"}" | jqp 'd["id"]')
P=$(api POST /projects '{"name":"Cotask","key":"COT"}' | jqp 'd["id"]')
api POST /projects/$P/table/install "{\"agentId\":\"$AG\"}" >/dev/null
UID_=$(api GET /auth/me | jqp 'd.get("id") or d["user"]["id"]')
cat > $D/ids.env <<E
TOKEN=$TOKEN
TEAM=$TEAM
AG=$AG
P=$P
USERID=$UID_
E
api GET /agents | jqp '[(a["name"],a["id"]) for a in d]'
api GET /projects/$P/states | jqp '[s["name"] for s in d]'
T=$(api POST /tasks "$(sed "s/PID/$P/" $(dirname $0)/task.json)" | jqp 'd["id"]')
echo T=$T >> $D/ids.env
sleep 1
api GET /tasks/$T/room
