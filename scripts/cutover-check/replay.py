"""Check exact HTTP replays across a stock switch and a stock sweep."""

import json
import os
import subprocess
import time

import online as lab
from online import halt, launch, mark, project, query, request, task


def owner(job, stamp, phase):
    rows = query(
        """select json_extract(c.state,'$.owner.projectId'),j.status,j.agent_id,
        p.owner_generation,t.transfer_generation,t.project_id
        from task_contexts c join tasks t on t.id=c.task_id
        join projects p on t.project_id=p.id join agent_tasks j on j.room_task_id=t.id
        where t.id=? and j.id=?""",
        (task, job),
    )
    mark("owner", phase, job, rows)
    assert rows == [(stamp, "running", lab.agent, 0, 0, project)], rows


def scan(wait):
    lab.reset("sweep" if wait else "immediate")
    lab.install()
    old, addr = launch("bridge")
    job, send = lab.split(addr)
    owner(job, project, "grant")
    lab.migrate(lambda _: lab.lock)
    assert send() == 200
    halt(old)
    output = subprocess.check_output(
        ["./worker", lab.db, lab.runtime], input="relay\n", text=True
    )
    assert "published " + project in output
    lab.audit(job, True, 0, 1)
    stock, _ = launch("candidate")
    owner(job, project, "before-sweep")
    if wait:
        deadline = time.monotonic() + 45
        while not query("select seq from project_events where type='notice'"):
            assert time.monotonic() < deadline
            time.sleep(0.05)
        mark(
            "stock-notice", query("select seq from project_events where type='notice'")
        )
    halt(stock)
    stamp = None if wait else project
    owner(job, stamp, "after-stock")
    lab.promote()
    proc, addr = launch("recovery")
    owner(job, stamp, "before-replay")
    assert send(addr) == (409 if wait else 200)
    owner(job, stamp, "after-replay")
    lab.audit(job, True, 0, 1, notices=int(wait))
    halt(proc)
    mark("PASS scan", wait)


def collision(move):
    lab.reset("transfer" if move else "distinct")
    old, port = launch("base")
    other = request(port, "/projects", {"key": "OPS", "name": "Operations"}, 201)["id"]
    prefix = f"/projects/{other}"
    for path in ["/workflows/install-templates", "/table/install"]:
        request(port, prefix + path, {"agentId": lab.agent})
    state = request(
        port, prefix + "/states", {"name": "Draft", "category": "backlog"}, 201
    )["id"]
    source = (
        request(
            port,
            "/tasks",
            {"title": "Follow up", "projectId": project, "status": "backlog"},
            201,
        )["id"]
        if move
        else task
    )
    dest = (
        source
        if move
        else request(
            port,
            "/tasks",
            {"title": "Export", "projectId": other, "stateId": state},
            201,
        )["id"]
    )
    targets = {project: source, other: dest}
    keys = {project: "ENG-2" if move else "ENG-1", other: "ENG-2" if move else "OPS-1"}
    query(
        """insert into project_events select ?,seq,'message',json_object('by','bot','text','history'),created_at
    from project_events where project_id=?""",
        (other, project),
    )
    text = "Use the CSV format."
    posts = {
        p: lab.partial(port, f"/projects/{p}/channel/messages/shared", {"text": text})
        for p in targets
    }
    lab.migrate(lambda _: lab.lock)
    first, addr = launch("candidate")
    routes = {}
    for p, post in posts.items():
        assert post() == 200
        source_sql = "select seq,payload from project_events where project_id=? and json_extract(payload,'$.clientId')='shared'"
        [(seq, raw)] = query(source_sql, (p,))
        assert seq == 5 and json.loads(raw)["text"] == text
        mark("initial", p, seq, raw)
        assert post(addr) == 200
        assert query(source_sql, (p,)) == [(seq, raw)]
        job = request(addr, f"/daemon/runtimes/{lab.runtime}/tasks/claim", {})["task"]
        assert job["env"]["COTASK_ROLE"] == "bot"
        request(addr, "/daemon/tasks/" + job["id"] + "/start", {}, 204)
        routes[p] = lab.partial(
            addr,
            f"/projects/{p}/channel/routes",
            {"sourceSeq": 5, "candidates": [keys[p]]},
            turn=job["env"]["COTASK_TURN_TOKEN"],
        )
    halt(old)
    second, target = launch("candidate")
    assert routes[project]() == 200
    if move:
        request(target, "/tasks/" + source, {"projectId": other}, method="PATCH")
    assert routes[other]() == 200
    halt(first)

    def snapshot():
        assert os.stat(lab.db).st_ino == lab.inode
        originals = query("""select json_extract(payload,'$.sourceProject'),task_id,seq,payload
        from room_events where json_extract(payload,'$.clientId')='shared' order by seq,task_id""")
        mark("originals", originals)
        assert len(originals) == 2 and {p: t for p, t, _, _ in originals} == targets
        effects = []
        for p, t, _, raw in originals:
            msg = json.loads(raw)
            assert [
                msg.get(k)
                for k in ("by", "text", "sourceSeq", "part", "quote", "replyTo")
            ] == ["user", text, 5, 1, None, None]
            assert query(
                """select seq,json_extract(payload,'$.text'),json_extract(payload,'$.userId') from project_events
            where project_id=? and json_extract(payload,'$.clientId')='shared'""",
                (p,),
            ) == [(5, text, msg["userId"])]
            assert query(
                "select task_id,part,handling,source_text from channel_parts where project_id=? and source_seq=5",
                (p,),
            ) == [(t, 1, "forwarded", text)]
            [(seq, key, part)] = query(
                """select seq,json_extract(payload,'$.identifier'),json_extract(payload,'$.part')
             from project_events where project_id=? and json_extract(payload,'$.action')='route'
             and json_extract(payload,'$.sourceSeq')=5""",
                (p,),
            )
            assert (key, part) == (keys[p], 1)
            effects.append((p, seq, key, part))
        mark("actions", effects)
        return originals, effects

    original = snapshot()
    for i in range(2):
        if i:
            lab.migrate(lambda _: lab.lock)
            second, target = launch("candidate")
        for p in reversed(targets):
            assert posts[p](target) == 200 and routes[p](target) == 200
            assert snapshot() == original
        halt(second)
    assert query("pragma integrity_check") == [("ok",)] and not query(
        "pragma foreign_key_check"
    )
    mark("PASS collision", move)


def missing():
    lab.reset("unstamped")
    old, port = launch("base")
    job, send = lab.split(port)
    assert query(
        "select json_extract(state,'$.owner.projectId') from task_contexts where task_id=?",
        (task,),
    ) == [(None,)]
    lab.install()
    owner(job, None, "originally-missing")
    lab.migrate(lambda _: lab.lock)
    assert send() == 200
    halt(old)
    lab.audit(job, False, 0, 0)
    lab.promote()
    proc, port = launch("recovery")
    owner(job, None, "before-replay")
    assert send(port) == 409
    lab.audit(job, False, 0, 0)
    halt(proc)
    mark("PASS missing")


if __name__ == "__main__":
    collision(False)
    collision(True)
    missing()
    scan(False)
    scan(True)
