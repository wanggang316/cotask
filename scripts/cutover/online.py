"""Loopback-only cutover experiments. Each case starts with its own 0030 file."""

import atexit
import http.client
import json
import os
import shutil
import socket
import sqlite3
import subprocess
import threading
import time
from contextlib import closing
from pathlib import Path

assert __debug__ and Path.cwd() == Path(os.environ["CHECK"]).resolve()
token, team, project, runtime, agent, task = Path("fixture").read_text().splitlines()
host = "127.0.0.1"
feed = f"/projects/{project}/channel"
migrations = Path("relay/server/migrations")
queue, grants = [next(migrations.glob(k + "*")).read_text() for k in ("0032", "0033")]
lock = threading.Lock()
timeline = []


def mark(*fields):
    with lock:
        row = (time.time_ns() // 1000, *fields)
        timeline.append(row)
        print(*row)


def query(q, args=()):
    with closing(sqlite3.connect(db)) as c, c:
        return c.execute(q, args).fetchall()


def script(body):
    with closing(sqlite3.connect(db)) as c:
        c.executescript(
            "pragma foreign_keys=on; begin immediate;\n" + body + "\ncommit;"
        )


def request(port, path, body=None, status=200, method=None, auth=token):
    with closing(http.client.HTTPConnection(host, port, timeout=6)) as h:
        h.request(
            method or ("GET" if body is None else "POST"),
            "/api" + path,
            None if body is None else json.dumps(body),
            {
                "Authorization": "Bearer " + auth,
                "X-Cotask-Team": team,
                "Content-Type": "application/json",
            },
        )
        r = h.getresponse()
        data = r.read()
        assert r.status == status, (path, r.status, data[:120])
        return json.loads(data) if data else None


def halt(proc):
    if proc.poll() is None:
        proc.terminate()
        assert proc.wait(12) == 0


def launch(name, fail=False, port=None):
    if port is None:
        with socket.socket() as sock:
            sock.bind((host, 0))
            port = sock.getsockname()[1]
    env = {
        "COTASK_ADDR": f"{host}:{port}",
        "COTASK_DB": str(Path(db).resolve()),
        "COTASK_UPLOAD_DIR": str(Path.cwd() / "files"),
        "COTASK_JWT_SECRET": "test-secret",
    }
    if fail:
        env["COTASK_SECRETS_KEY"] = "invalid"
    with open("servers.log", "ab") as log:
        proc = subprocess.Popen(["./" + name + "-api"], env=env, stdout=log, stderr=log)
    atexit.register(halt, proc)
    if fail:
        assert proc.wait(5) != 0
        mark("readiness-failed", name, port)
        return
    for _ in range(1000):
        assert proc.poll() is None, name
        try:
            request(port, "/tasks/" + task)
            mark("ready", name, port, proc.pid)
            return proc, port
        except ConnectionRefusedError:
            time.sleep(0.005)
    raise TimeoutError(name)


def split(port):
    request(port, f"/tasks/{task}/room/messages", {"text": "before"}, 204)
    job = request(port, f"/daemon/runtimes/{runtime}/tasks/claim", {})["task"]
    assert job["env"]["COTASK_ROLE"] == "owner"
    request(port, "/daemon/tasks/" + job["id"] + "/start", {}, 204)
    return job["id"], partial(
        port,
        "/deliver",
        {"verdict": "escalate", "body": "late-help"},
        auth=job["env"]["COTASK_TURN_TOKEN"],
    )


def partial(port, path, data, auth=token, turn=None):
    body = json.dumps(data).encode()
    head = (
        f"POST /api{path} HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n"
        "Authorization: Bearer "
        + auth
        + (f"\r\nX-Cotask-Turn-Token: {turn}" if turn else "")
        + "\r\nX-Cotask-Team: "
        + team
        + "\r\nContent-Type: application/json\r\nExpect: 100-continue\r\nContent-Length: "
        + str(len(body))
        + "\r\n\r\n"
    ).encode()

    def open_request(target):
        s = socket.create_connection((host, target), timeout=10)
        s.sendall(head + body[:-1])
        data = b""
        while not data.endswith(b"\r\n\r\n"):
            part = s.recv(128)
            assert part
            data += part
        assert data.startswith(b"HTTP/1.1 100 Continue"), data
        mark("continue", target, path)
        return s

    pending = open_request(port)

    def finish(target=None):
        with pending if target is None else open_request(target) as s:
            s.sendall(body[-1:])
            response = http.client.HTTPResponse(s)
            response.begin()
            response.read()
            mark(
                "tail" if target is None else "exact-replay",
                target or port,
                response.status,
            )
            return response.status

    return finish


def audit(job, scoped, queued, sent, copies=1, notices=0):
    assert os.stat(db).st_ino == inode
    rows = query(
        "select task_id,seq,payload from room_events where json_extract(payload,'$.text')='late-help'"
    )
    assert len(rows) == copies and all(
        row[0] == task and row[2] == rows[0][2] for row in rows
    ), rows
    _, seq, payload = rows[0]
    receipt = json.loads(payload)
    target = query(
        "select project_id,source_seq,part,task_id from channel_parts where task_id=?",
        (task,),
    )
    assert target == [(project, 1, 1, task)]
    auth = query(
        """select p.owner_agent_id,p.owner_generation,t.transfer_generation,j.agent_id,j.status
                  from tasks t join projects p on p.id=t.project_id join agent_tasks j on j.room_task_id=t.id
                  where t.id=? and j.id=?""",
        (task, job),
    )
    assert auth[0][:4] == (agent, 0, 0, agent)
    scope = [
        receipt.get(k)
        for k in [
            "jobId",
            "projectId",
            "ownerGeneration",
            "transferGeneration",
            "channelSourceSeq",
            "channelPart",
        ]
    ]
    assert scope == ([job, project, 0, 0, 1, 1] if scoped else [None] * 6), scope
    pending = query("select * from owner_relays")
    assert pending == [(job, project, task, seq)] * queued, pending
    posts = query("""select project_id,json_extract(payload,'$.identifier'),json_extract(payload,'$.sourceSeq'),
       json_extract(payload,'$.part'),json_extract(payload,'$.replyTo'),json_extract(payload,'$.quote')
       from project_events where json_extract(payload,'$.text')='late-help'""")
    assert posts == [(project, "ENG-1", 1, 1, 1, "Existing export")] * sent, posts
    alerts = query(
        "select project_id,json_extract(payload,'$.text') from project_events where type='notice'"
    )
    assert (
        alerts
        == [(project, "The owner of ENG-1 (Fix export) needs a person: late-help")]
        * notices
    ), alerts
    mark("notices", alerts)
    mark(
        "audit",
        inode,
        target,
        auth,
        "room",
        [r[1] for r in rows],
        scope,
        "queue",
        pending,
        "posts",
        posts,
    )


def install():
    script(queue + "\n" + grants)
    mark("temporary-queue")


def promote():
    # Same SQL names let a live bridge finish after replacement. Keep both
    # generation counters and revocation triggers installed throughout.
    script(
        """create temp table carry as select * from owner_relays;
    drop table owner_relays;
    """
        + queue
        + """
    insert into owner_relays select * from carry;
    insert into schema_migrations(name) values('0032_owner_relays.sql'),('0033_revoke_owner_relays.sql');"""
    )
    mark("queue-replaced")


def migrate(step):
    with (
        open("servers.log", "ab") as log,
        subprocess.Popen(
            ["./candidate-api", "migrate-0031", db],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            text=True,
            stderr=log,
        ) as proc,
    ):
        phase = proc.stdout.readline().strip()
        assert phase == "check"
        while phase != "done":
            assert phase in ("check", "copy", "swap"), phase
            with step(phase):
                proc.stdin.write("step\n")
                proc.stdin.flush()
                phase = proc.stdout.readline().strip()
        assert proc.wait(5) == 0
    assert query("select max(name) from schema_migrations") == [
        ("0031_channel_routes.sql",)
    ]


def reset(name):
    global db, inode
    db = name + ".db"
    assert not Path(db).exists()
    shutil.copyfile("backup.db", db)
    inode = os.stat(db).st_ino
    query("update runtimes set last_seen_at=strftime('%Y-%m-%dT%H:%M:%SZ','now')")
    mark(name, inode)


def handover(carry):
    reset("carry" if carry else "handover")
    install()
    old, port = launch("bridge")
    job, send = split(port)
    if carry:
        assert send() == 200
        audit(job, True, 1, 0)
        assert send(port) == 200
        audit(job, True, 1, 0)
    migrate(lambda phase: lock)
    promote()
    if not carry:
        assert send() == 200
    audit(job, True, 1, 0)
    assert send(port) == 200
    audit(job, True, 1, 0)
    halt(old)
    for i in range(2):
        proc, port = launch("recovery")
        time.sleep(0.35)
        audit(job, True, 0, 1)
        assert send(port) == 200
        audit(job, True, 0, 1)
        if i:
            request(
                port,
                "/daemon/tasks/" + job + "/complete",
                {"output": "", "sessionId": "test", "usage": []},
                204,
            )
            assert send(port) == 409
            audit(job, True, 0, 1)
        halt(proc)
    assert query("pragma integrity_check") == [("ok",)] and not query(
        "pragma foreign_key_check"
    )
    mark("PASS", db)


def legacy():
    reset("legacy")
    old, port = launch("base")
    job, send = split(port)
    install()
    migrate(lambda phase: lock)
    new, target = launch("candidate")
    mark("switch", target)
    assert send() == 200
    audit(job, False, 0, 0)
    halt(old)
    assert send(target) == 200
    audit(job, False, 0, 0, 2)
    halt(new)
    new, target = launch("candidate")
    assert send(target) == 200
    audit(job, False, 0, 0, 3)
    halt(new)
    promote()
    proc, port = launch("recovery")
    time.sleep(0.35)
    assert send(port) == 409
    audit(job, False, 0, 0, 3)
    halt(proc)
    mark("PASS legacy negative control")


def forward():
    reset("forward")
    old, port = launch("base")
    text = "For ENG-1 use CSV."
    post = partial(port, feed + "/messages/forward-input", {"text": text})
    migrate(lambda phase: lock)
    first, addr = launch("candidate")
    assert post() == 200
    halt(old)
    assert post(addr) == 200
    source = "select seq from project_events where project_id=? and json_extract(payload,'$.clientId')='forward-input'"
    [(seq,)] = query(source, (project,))
    job = request(addr, f"/daemon/runtimes/{runtime}/tasks/claim", {})["task"]
    assert job["env"]["COTASK_ROLE"] == "bot"
    request(addr, "/daemon/tasks/" + job["id"] + "/start", {}, 204)
    route = partial(
        addr,
        feed + "/routes",
        {"sourceSeq": seq, "candidates": ["ENG-1"]},
        turn=job["env"]["COTASK_TURN_TOKEN"],
    )

    def snapshot():
        assert os.stat(db).st_ino == inode
        assert query(source, (project,)) == [(seq,)]
        assert query(
            "select part,task_id,handling,source_text from channel_parts where project_id=? and source_seq=?",
            (project, seq),
        ) == [(1, task, "forwarded", text)]
        [(dest, room_seq, raw)] = query(
            "select task_id,seq,payload from room_events where json_extract(payload,'$.text')=?",
            (text,),
        )
        msg = json.loads(raw)
        values = [
            msg.get(k)
            for k in (
                "by",
                "sourceProject",
                "sourceSeq",
                "part",
                "clientId",
                "replyTo",
                "quote",
            )
        ]
        mark("forward-original", dest, room_seq, values)
        assert dest == task and values == [
            "user",
            project,
            seq,
            1,
            "forward-input",
            None,
            None,
        ], values
        return room_seq, raw

    second, target = launch("candidate")
    assert route() == 200
    original = snapshot()
    halt(first)
    assert route(target) == 200
    assert snapshot() == original
    halt(second)
    migrate(lambda phase: lock)
    final, restart = launch("candidate")
    assert post(restart) == 200 and route(restart) == 200
    assert snapshot() == original
    halt(final)
    mark("PASS forward")


if __name__ == "__main__":
    forward()
    legacy()
    handover(False)
    handover(True)
