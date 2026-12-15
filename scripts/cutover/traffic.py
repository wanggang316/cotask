"""Run a continuous read, project writer and independent Go background writer."""

import http.client
import itertools
import os
import sqlite3
import subprocess
import sys
import threading
import time
from concurrent.futures import ThreadPoolExecutor
from contextlib import closing, contextmanager

import daemon
import online as lab
from online import mark, project, query, request, task

name = sys.argv[1].split("-")[0]
during_copy = sys.argv[1] == "compatible-copy"
path = lab.feed + "/messages/post-switch"
body = {"text": "after cutover"}


def bots():
    return dict(query("select id,prompt from agent_tasks where role='bot'"))


def check_input(before, notice):
    jobs = bots()
    new = jobs.keys() - before.keys()
    assert len(new) == 1, new
    key = new.pop()
    prompt = jobs[key]
    why = prompt.split("## Why you are woken\n", 1)[1].split("\n## ", 1)[0]
    assert body["text"] in prompt and why.count("wrote in the channel.") == 1
    assert why.count("late-help") == notice, why
    assert query("select count(*) from project_events where type='notice'") == [
        (notice,)
    ]
    assert query(
        """select count(*) from project_events where type='turn_started'
        and json_extract(payload,'$.jobId')=?""",
        (key,),
    ) == [(1,)]
    mark(
        "bot-input",
        name,
        key,
        "new-input-jobs",
        1,
        "additional-jobs",
        len(jobs) - len(before) - 1,
        "help-notices",
        notice,
    )
    return key


def input_only():
    lab.reset("input-only-" + sys.argv[1])
    lab.install()
    lab.migrate(lambda phase: gate)
    proc, port = lab.launch(name)
    before = bots()
    request(port, path, body)
    check_input(before, 0)
    lab.halt(proc)


gate = threading.Lock()
input_only()
lab.reset("traffic-" + sys.argv[1])
baseline = bots()
old, route = lab.launch("base")
filler = request(route, "/projects", {"name": "Archive", "key": "ARC"}, 201)["id"]
size = 80000
query(
    """with recursive nums(i) as (values(1) union all select i+1 from nums where i<?)
    insert into project_events select ?,i,'message',json_object('by','user','text','Archived'),datetime('now') from nums""",
    (size, filler),
)
query(
    "insert into channel_parts select project_id,seq,1,'deleted-'||seq,'started' from project_events where project_id=?",
    (filler,),
)
lab.script("""create table evidence(id integer primary key, kind text, value text, statement_utc text);
create trigger foreground after update of description on projects begin
 insert into evidence values(null,'front',new.description,strftime('%Y-%m-%dT%H:%M:%fZ','now')); end;
create trigger background after update of last_seen_at on runtimes begin
 insert into evidence values(null,'back',new.last_seen_at,strftime('%Y-%m-%dT%H:%M:%fZ','now')); end;""")
stop = threading.Event()
worker = subprocess.Popen(
    ["./worker", lab.db, lab.runtime],
    stdin=subprocess.PIPE,
    stdout=subprocess.PIPE,
    text=True,
)


def command(action):
    worker.stdin.write(action + "\n")
    worker.stdin.flush()
    if action == "relay":
        published = worker.stdout.readline().split()
        assert published[:2] == ["published", project], published
        mark("relay", *published)
    line = worker.stdout.readline().split()
    assert line[0] == "commit"
    return int(line[1])


def load(kind):
    with closing(sqlite3.connect(lab.db)) as conn:
        i = 0
        while not stop.is_set():
            i += 1
            mark("accepted", kind, i)
            if kind == "read":
                addr = route
                assert request(addr, "/tasks/" + task)["id"] == task
            else:
                with gate:
                    addr = route if kind == "front" else worker.pid
                    mark("admitted", kind, i, addr)
                    if kind == "front":
                        assert request(
                            addr,
                            "/projects/" + project,
                            {"description": str(i)},
                            method="PATCH",
                        )["description"] == str(i)
                    else:
                        mark("worker-return", i, command("heartbeat"))
                    row = conn.execute(
                        "select * from evidence order by id desc limit 1"
                    ).fetchone()
                    assert row[1] == kind and (kind != "front" or row[2] == str(i)), row
                    mark("visible", kind, i, *row)
            mark("complete", kind, i, addr)
            time.sleep(0.003)
        return i


def publish():
    assert send() == 200
    lab.audit(job, True, 1, 0)
    command("relay")
    lab.audit(job, True, 0, 1)


@contextmanager
def step(phase):
    mark("block", phase)
    with gate:
        mark("drained", phase)
        yield
        mark("release", phase)
    if during_copy and phase == "check":
        with gate:
            before = query("select cursor,ceiling from route_copy")
            assert 0 < before[0][0] < before[0][1]
            mark("relay-during-copy", before)
            publish()
            assert query("select cursor,ceiling from route_copy") == before
    time.sleep(0.006)


def report(kind, n):
    rows = lab.timeline
    start = [t for t, k, *a in rows if k == "accepted" and a[0] == kind]
    done = [t for t, k, *a in rows if k == "complete" and a[0] == kind]
    visible = (
        done
        if kind == "read"
        else [t for t, k, *a in rows if k == "visible" and a[0] == kind]
    )
    assert n == len(start) == len(done) == len(visible)
    if kind != "read":
        assert query("select count(*) from evidence where kind=?", (kind,)) == [(n,)]
    gap, left, right = max((b - a, a, b) for a, b in itertools.pairwise(visible))
    pending = 0
    peak = 0
    for t, k, *a in rows:
        if t >= right:
            break
        if k in ("accepted", "visible") and a[0] != "read":
            pending += 1 if k == "accepted" else -1
        if t >= left:
            peak = max(peak, pending)
    marks = {k: t for t, k, *_ in rows}
    periods = [
        "start",
        "readiness-failed",
        "migration",
        "migrated",
        "switch",
        "old-drained",
        "stop",
    ]
    counts = [
        sum(marks[a] < t < marks[b] for t in visible)
        for a, b in itertools.pairwise(periods)
    ]
    assert all(counts), counts
    mark(
        "summary",
        kind,
        n,
        "failures",
        0,
        "max_latency_us",
        max(b - a for a, b in zip(start, done)),
        "max_gap_us",
        gap,
        left,
        right,
        "peak_pending_in_gap",
        peak,
        "counts",
        counts,
    )


def stalls():
    pending = 0
    peak = 0
    last = None
    gaps = []
    for t, event, *fields in list(lab.timeline):
        if event == "accepted" and fields[0] != "read":
            pending += 1
            peak = max(peak, pending)
        elif event == "visible":
            if last is not None:
                gaps.append((t - last, last, t, peak, pending))
            pending -= 1
            peak = pending
            last = t
        elif event == "drained":
            begin = t
        elif event == "release":
            mark("gate-us", fields[0], begin, t, t - begin, pending)
    assert pending == 0
    mark("longest-combined-gap-us", *max(gaps))


mark("start")
with ThreadPoolExecutor(3) as pool:
    jobs = {k: pool.submit(load, k) for k in ["front", "back", "read"]}
    try:
        for _ in range(500):
            if all(any(r[1:3] == ("complete", k) for r in lab.timeline) for k in jobs):
                break
            time.sleep(0.01)
        else:
            raise TimeoutError("writer startup")
        lab.launch("candidate", fail=True)
        assert old.poll() is None and request(route, "/tasks/" + task)["id"] == task
        with step("install"):
            lab.install()
        bridge, producer = lab.launch("bridge")
        with gate:
            job, send = lab.split(producer)
        mark("migration")
        lab.migrate(step)
        mark("migrated")
        new, target = lab.launch(name)
        time.sleep(0.06)
        with gate:
            route = target
            mark("switch", target)
        time.sleep(0.04)
        with gate:
            if during_copy:
                assert send(target) == 200
                lab.audit(job, True, 0, 1)
            else:
                publish()
        lab.halt(bridge)
        lab.halt(old)
        mark("old-drained")
        time.sleep(0.1)
    finally:
        stop.set()
mark("stop")
worker.stdin.close()
assert worker.wait(5) == 0
for k, future in jobs.items():
    report(k, future.result())
stalls()


def probe(first):
    # Keep probing the same address before, during and after replacement.
    failures = []
    last_ok = None
    deadline = time.monotonic() + 12
    while time.monotonic() < deadline:
        try:
            assert request(target, "/tasks/" + task)["id"] == task
        except (OSError, http.client.HTTPException) as exc:
            failures.append(time.time_ns() // 1000)
            mark("probe-failure", failures[-1], type(exc).__name__)
        else:
            now = time.time_ns() // 1000
            if failures:
                assert last_ok is not None
                mark(
                    "probe-gap-us",
                    last_ok,
                    failures[0],
                    failures[-1],
                    now,
                    "failed",
                    len(failures),
                    "success-spacing",
                    now - last_ok,
                )
                return
            last_ok = now
            first.set()
        time.sleep(0.005)
    raise TimeoutError("no recovery after failed probe")


def restart():
    first = threading.Event()
    with ThreadPoolExecutor(1) as pool:
        observed = pool.submit(probe, first)
        assert first.wait(3)
        new.kill()
        assert new.wait(5) == -9
        mark("crash", new.pid, receipt["seq"])
        lab.promote()
        query(
            """insert into task_wakeups(id,task_id,instruction,next_run_at,created_at,updated_at)
            values('recover',?,'recovery-check',strftime('%Y-%m-%dT%H:%M:%f000000Z','now','-1 second'),datetime('now'),datetime('now'))""",
            (task,),
        )
        proc, port = lab.launch("recovery", port=target)
        observed.result()
        return proc, port


assert bots() == baseline
mark("before-input", name, "help-only-jobs", 0)
receipt = request(target, path, body)["event"]
assert receipt["payload"]["text"] == body["text"]
notice = int(name == "candidate")
input_job = check_input(baseline, notice)
lab.audit(job, True, 0, 1, notices=notice)
for attempt_no in range(2):
    proc, port = restart() if not attempt_no else lab.launch("recovery")
    assert request(port, path, body)["event"]["seq"] == receipt["seq"]
    assert query(
        "select project_id,seq from project_events where json_extract(payload,'$.clientId')='post-switch'"
    ) == [(project, receipt["seq"])]
    for attempt in range(100):
        if query("select seq from room_events where type='wakeup'"):
            break
        time.sleep(0.01)
    assert query("select fire_count,status from task_wakeups where id='recover'") == [
        (1, "done")
    ]
    assert query(
        "select task_id,json_extract(payload,'$.wakeupId') from room_events where type='wakeup'"
    ) == [(task, "recover")]
    assert query("select count(*) from channel_parts") == [(size + 1,)]
    assert query("pragma integrity_check") == [("ok",)] and not query(
        "pragma foreign_key_check"
    )
    assert os.stat(lab.db).st_ino == lab.inode
    lab.audit(job, True, 0, 1, notices=int(name == "candidate"))
    if not attempt_no:
        assert query("select status from agent_tasks where id=?", (job,)) == [
            ("running",)
        ]
        daemon.complete(port, job)
        replies = daemon.consume(
            port,
            "recovery",
            {
                "input": ("bot", "wrote in the channel."),
                "recover": ("owner", "A wakeup of the task fired: recovery-check"),
            },
        )
    for _ in range(150):
        if not query("select * from owner_relays"):
            break
        time.sleep(0.01)
    daemon.check_replies(replies)
    assert bots().keys() == baseline.keys() | {input_job}
    assert not query("select id from agent_tasks where status in ('queued','running')")
    lab.audit(job, True, 0, 1, notices=notice)
    mark("recovered", proc.pid, lab.inode, receipt["seq"], "recover", 1, 1)
    lab.halt(proc)
mark("PASS traffic and forward recovery")
