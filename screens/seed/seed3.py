import sqlite3, json, sys, datetime
db, U, AG, P = sys.argv[1:]
c = sqlite3.connect(db)
base = datetime.datetime.now(datetime.timezone.utc) - datetime.timedelta(hours=5)
ts = lambda m: (base + datetime.timedelta(minutes=m)).strftime('%Y-%m-%dT%H:%M:%S.%fZ')
c.execute("INSERT INTO chat_sessions (id,user_id,agent_id,title,status,created_at,updated_at) VALUES ('chat-long',?,?,'Plan the issue page','active',?,?)", (U, AG, ts(0), ts(200)))
for i in range(40):
    role = 'user' if i % 2 == 0 else 'assistant'
    text = (f"Question {i//2+1}: how should row {i//2+1} of the activity look?" if role == 'user'
            else f"Answer {i//2+1}:\n\n- Keep one line for a field change\n- Use a card for a delivery\n\n`RoomTimeline.swift` has the rows." + ("\n\nA longer paragraph to vary the height of the rows, so that the lazy stack has to estimate them." if i % 4 == 1 else ""))
    c.execute("INSERT INTO chat_messages (id,chat_session_id,role,content,elapsed_ms,created_at) VALUES (?,?,?,?,?,?)", (f"cm-{i:03d}", 'chat-long', role, text, 4200 if role=='assistant' else None, ts(i*5)))
kinds = []
for i in range(40):
    k = i % 5
    if k == 0: t, p = 'message', {"by": "user", "userId": U, "text": f"Status of COT-{i//5+1}?"}
    elif k == 1: t, p = 'message', {"by": "bot", "text": f"COT-{i//5+1} is in review.\n\n- Owner: Claude\n- Reviewer: Codex"}
    elif k == 2: t, p = 'action', {"text": f"moved COT-{i//5+1} to Reviewed"}
    elif k == 3: t, p = 'turn_started', {}
    else: t, p = 'notice', {"text": f"The pull request of COT-{i//5+1} merged."}
    c.execute("INSERT INTO project_events (project_id,seq,type,payload,created_at) VALUES (?,?,?,?,?)", (P, i+1, t, json.dumps(p), ts(i*6)))
c.commit()
