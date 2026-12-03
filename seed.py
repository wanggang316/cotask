import json, sqlite3, sys, urllib.request, datetime, uuid
import os
B=os.environ.get("COTASK_API","http://localhost:18300/api")
DB=sys.argv[1]
def call(m, p, body=None, tok=None, team=None):
    req=urllib.request.Request(B+p, method=m, data=json.dumps(body).encode() if body is not None else None)
    req.add_header("Content-Type","application/json")
    if tok: req.add_header("Authorization","Bearer "+tok)
    if team: req.add_header("X-Cotask-Team",team)
    try:
        r0=urllib.request.urlopen(req)
    except urllib.error.HTTPError as e:
        print(m,p,e.code,e.read()); raise
    with r0 as r:
        d=r.read()
        return json.loads(d) if d else None
def reg(email,name):
    return call("POST","/auth/register",{"email":email,"password":"secret123","name":name})
g=reg("gang@example.com","gang"); a=reg("alice@example.com","Alice Chen"); b=reg("bob@example.com","Bob Li")
G=g["token"]; gid=g["user"]["id"]
team=call("GET","/teams",tok=G)[0]["id"]
db=sqlite3.connect(DB)
now=datetime.datetime.utcnow().strftime("%Y-%m-%dT%H:%M:%S.000Z")
for u in (a,b):
    db.execute("INSERT INTO members (team_id,user_id,role,created_at) VALUES (?,?,?,?)",(team,u["user"]["id"],"member",now))
db.commit()
A=a["token"]; Bt=b["token"]
proj=call("POST","/projects",{"name":"Cotask","key":"COT","color":"#2f62f0"},G,team)
def task(title, tok=G, **kw):
    body={"title":title,"projectId":proj["id"]}; body.update(kw)
    return call("POST","/tasks",body,tok,team)
# daemon with agents
call("POST","/daemon/register",{"daemonId":"mac","deviceName":"Mac","cliVersion":"0.0.1","runtimes":[{"provider":"claude","version":"1","name":"claude"},{"provider":"codex","version":"1","name":"codex"}]},G)
agents=call("GET","/agents",tok=G,team=team)
ag={x["name"].lower():x for x in agents}
print(list(ag))
claude=[x for x in agents if "claude" in x["name"].lower()][0]; codex=[x for x in agents if "codex" in x["name"].lower()][0]

titles=[
 ("Inbox: rebuild it on Linear's notification model","needs_input","agent",claude,"Should snoozed rows come back on new activity, or only at the snooze time?",12),
 ("iOS: keep the message bar above the keyboard in rooms","comment","user",a,"Tested on iPhone 15, the bar no longer jumps. Ready for review.",29),
 ("feat(ios): answer and stop an agent from the room","pull_request","system",None,"opened pull request #86: feat(ios): answer and stop an agent from the room",65),
 ("Schedules: pause a schedule after three failed runs","assigned","user",b,"",130),
 ("Web: settings as a modal with iOS style lists","completed","agent",codex,"Done",190),
 ("Bot: summarize the week's merged work every Friday","comment","agent",claude,"I drafted the summary prompt and a schedule for Friday 17:00. Want me to turn it on?",60*13),
 ("Fix: the room timeline skips events after a reconnect","needs_input","agent",codex,"The fix needs a migration of room_events. May I run it on staging?",60*17),
 ("Logo: export the app icon at every size","canceled","user",a,"Canceled",60*24*3),
 ("Docs: describe the skill methods and the bot flow","subtask","system",None,"COT-41 Write the bot flow → Done",60*24*15),
]
rows=[]
for i,(title,typ,kind,actor,text,mins) in enumerate(titles):
    t=task(title)
    at=(datetime.datetime.utcnow()-datetime.timedelta(minutes=mins)).strftime("%Y-%m-%dT%H:%M:%S.000Z")
    if kind=="user": aid,aname=actor["user"]["id"],actor["user"]["name"]
    elif kind=="agent": aid,aname=actor["id"],actor["name"]
    else: aid,aname="", "GitHub" if typ=="pull_request" else "Workflow"
    read = at if i>=6 or i==3 else None
    db.execute("""INSERT INTO notifications (id,team_id,user_id,task_id,type,actor_kind,actor_id,actor_name,text,created_at,sort_at,read_at)
      VALUES (?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(user_id,task_id) DO UPDATE SET type=excluded.type""",
      (uuid.uuid4().hex,team,gid,t["id"],typ,kind,aid,aname,text,at,at,read))
    db.commit()
# a real comment flow through the API, too
t=task("Release 1.0.0 (8) to TestFlight")
call("POST",f"/tasks/{t['id']}/room/messages",{"text":"Build 8 is processing in App Store Connect."},A,team)
db.execute("UPDATE notifications SET created_at=?, sort_at=? WHERE task_id=?",((datetime.datetime.utcnow()-datetime.timedelta(minutes=3)).strftime("%Y-%m-%dT%H:%M:%S.000Z"),)*2+(t["id"],))
db.commit()
print(json.dumps({"token":G,"team":team}))
