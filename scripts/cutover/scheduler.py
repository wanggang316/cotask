"""Race actual schedule and wakeup handlers against a new authority."""

import os
import shutil
import sqlite3
import subprocess
from pathlib import Path

import daemon
import online as lab

assert __debug__ and Path.cwd() == Path(os.environ["CHECK"]).resolve()
_, team, project, _, _, task = Path("fixture").read_text().splitlines()
due, second, third = [f"2026-01-0{day}T00:00:00.000000000Z" for day in (1, 2, 3)]
items = ("s1", "s2", "w1", "w2")


def seed(c):
    c.executescript(
        "create table authority(epoch integer,active integer); insert into authority values(1,0);"
    )
    for key in items:
        if key.startswith("s"):
            c.execute(
                """insert into schedules(id,team_id,project_id,name,mode,created_by,created_at,updated_at)
            select ?,?,?,?,'run_only',id,?,? from users limit 1""",
                (key, team, project, key, due, due),
            )
            c.execute(
                """insert into schedule_triggers(id,schedule_id,cron,next_run_at,created_at)
            values(?,?,'0 0 * * *',?,?)""",
                (key, key, due, due),
            )
        else:
            c.execute(
                """insert into task_wakeups(id,task_id,instruction,next_run_at,created_at,updated_at)
            values(?,?,?,?,?,?)""",
                (key, task, key, due, due, due),
            )
    if mode == "protected":
        c.execute("update task_wakeups set cron='0 0 * * *' where id='w2'")
    c.commit()


def tick(epoch, action="", wait=True, at=due):
    proc = subprocess.Popen(
        ["./tick", "-test.run=^TestTickLab$"],
        env={"DB": db, "EPOCH": str(epoch), "ACTION": action, "NOW": at},
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        text=True,
    )
    if not wait:
        line = proc.stdout.readline()
        print(line.strip())
        assert line.strip() == ("loaded 2 1" if at == second else "loaded 2 2"), line
        return proc
    out, _ = proc.communicate(timeout=10)
    print(action, epoch, proc.returncode, out.strip())
    assert proc.returncode == (65 if action else 0)


def audit(c, expected):
    for key in items:
        if key.startswith("s"):
            (advance,) = c.execute(
                "select last_fired_at from schedule_triggers where id=?", (key,)
            ).fetchone()
            (runs,) = c.execute(
                "select count(*) from schedule_runs where trigger_id=? and planned_at=? and status='completed'",
                (key, due),
            ).fetchone()
            (events,) = c.execute(
                """select count(*) from project_events where type='schedule'
              and project_id=? and json_extract(payload,'$.scheduleId')=?""",
                (project, key),
            ).fetchone()
            assert runs == min(events, 1)
        else:
            advance, count = c.execute(
                "select last_fired_at,fire_count from task_wakeups where id=?", (key,)
            ).fetchone()
            (events,) = c.execute(
                """select count(*) from room_events where type='wakeup'
              and task_id=? and json_extract(payload,'$.wakeupId')=?""",
                (task, key),
            ).fetchone()
            assert count == int(bool(advance))
        print(
            key,
            advance,
            events,
            "pending"
            if not advance
            else "missing"
            if not events
            else "duplicate"
            if events > 1
            else "once",
        )
        assert (advance, events) == expected.get(key, (due, 1)), key


def incomplete(c):
    # Limit the check to the fixture's latest run_only and wakeup occurrences.
    return c.execute("""
        select t.id from schedule_triggers t where t.last_fired_at is not null and
        1 <> (select count(*) from schedule_runs r join project_events e
            on e.type='schedule' and json_extract(e.payload,'$.runId')=r.id
            where r.trigger_id=t.id and r.planned_at=t.last_fired_at and r.status='completed')
        union all
        select w.id from task_wakeups w where w.last_fired_at is not null and
        1 <> (select count(*) from room_events e where e.task_id=w.task_id and e.type='wakeup'
            and json_extract(e.payload,'$.wakeupId')=w.id
            and json_extract(e.payload,'$.plannedAt')=strftime('%Y-%m-%dT%H:%M:%SZ',w.last_fired_at))
        order by 1""").fetchall()


def transfer(c, *, unsafe_control=False):
    with c:
        c.execute("begin immediate")
        missing = incomplete(c)
        if missing and not unsafe_control:
            print("handoff refused", missing)
            return False
        c.execute("update authority set epoch=2")
        # A finished wakeup can skip its UPDATE and still emit an event.
        for table, action, condition in [
            ("task_wakeups", "update of last_fired_at", "1"),
            ("schedule_triggers", "update of last_fired_at", "1"),
            ("room_events", "insert", "new.type='wakeup'"),
            (
                "project_events",
                "insert",
                """new.type='schedule' and not exists(
                select 1 from schedule_runs r join schedules s on s.id=r.schedule_id
                where r.id=json_extract(new.payload,'$.runId')
                and s.id=json_extract(new.payload,'$.scheduleId') and s.project_id=new.project_id
                and r.source='manual' and r.status='pending' and r.trigger_id is null)""",
            ),
        ]:
            c.execute(f"""create trigger guard_{table} before {action} on {table}
              when ({condition}) and (select active from authority)=0
              begin select raise(abort,'retired scheduler'); end""")
    print("authority transferred", c.execute("select * from authority").fetchall())

    return True


def check_cycles(c, points):
    assert not incomplete(c)
    for key in items:
        expected = points[:1] if key == "w1" else points
        following = None if key == "w1" else (second if len(points) == 1 else third)
        if key.startswith("s"):
            state = c.execute(
                "select last_fired_at,next_run_at from schedule_triggers where id=?",
                (key,),
            ).fetchone()
            assert state == (expected[-1], following), state
            rows = c.execute(
                """select r.planned_at,r.id,e.seq,r.status from schedule_runs r
                left join project_events e on e.type='schedule' and e.project_id=?
                and json_extract(e.payload,'$.runId')=r.id and json_extract(e.payload,'$.scheduleId')=r.schedule_id
                where r.trigger_id=? order by r.planned_at""",
                (project, key),
            ).fetchall()
            assert [row[0] for row in rows] == expected and all(
                seq and status == "completed" for _, _, seq, status in rows
            ), rows
            assert c.execute(
                "select count(*) from project_events where type='schedule' and json_extract(payload,'$.scheduleId')=?",
                (key,),
            ).fetchone() == (len(expected),)
        else:
            state = c.execute(
                "select last_fired_at,next_run_at,fire_count,status from task_wakeups where id=?",
                (key,),
            ).fetchone()
            assert state == (
                expected[-1],
                following,
                len(expected),
                "done" if not following else "active",
            ), state
            rows = c.execute(
                """select json_extract(payload,'$.plannedAt'),seq,json_extract(payload,'$.last')
                from room_events where type='wakeup' and task_id=? and json_extract(payload,'$.wakeupId')=?
                order by seq""",
                (task, key),
            ).fetchall()
            assert [(when, last) for when, _, last in rows] == [
                (point.replace(".000000000", ""), key == "w1") for point in expected
            ], rows
        print("occurrences", key, state, rows)


def drain(point, keys, ledger):
    proc, port = lab.launch("passive")
    try:
        return daemon.consume(
            port,
            point,
            {
                key: ("bot", f"A schedule woke you: Run the schedule {key}.")
                if key.startswith("s")
                else ("owner", f"A wakeup of the task fired: {key}")
                for key in keys
            },
            ledger=ledger,
        )
    finally:
        lab.halt(proc)


def second_cycle(c, ledger):
    # Leave the first transaction committed. Fail the next BEGIN with a live writer.
    p = tick(2, "conflict", False, second)
    assert p.stdout.readline().strip() == "waiting s2"
    with c:
        c.execute("begin immediate")
        out, _ = p.communicate("resume\n", timeout=10)
        print("conflict", out)
        assert p.returncode == 66 and "busy s2" in out
    rows = c.execute(
        """select r.trigger_id,r.id,e.seq from schedule_runs r join project_events e
        on json_extract(e.payload,'$.runId')=r.id where e.type='schedule' and r.planned_at=?""",
        (second,),
    ).fetchall()
    assert len(rows) == 1 and rows[0][0] == "s1", rows
    print("before retry", rows)
    assert c.execute(
        "select next_run_at from task_wakeups where id='w2'"
    ).fetchone() == (second,)
    receipts = drain(second, ["s1"], ledger)
    tick(2, at=second)
    tick(2, at=second)
    check_cycles(c, [due, second])
    receipts += drain(second, ["s2", "w2"], ledger)
    return receipts


def manual(c):
    proc, port = lab.launch("passive")
    try:
        run = lab.request(port, "/schedules/s1/run", {}, 201)
        assert (run["source"], run["status"]) == ("manual", "completed"), run
        assert c.execute(
            "select count(*) from project_events where type='schedule' and json_extract(payload,'$.runId')=?",
            (run["id"],),
        ).fetchone() == (1,)
        print("PASS manual", run["id"])
    finally:
        lab.halt(proc)


def release_legacy(proc):
    out, _ = proc.communicate("resume\n", timeout=10)
    print(out)
    assert proc.returncode == 0 and out.count("blocked") == 4


for mode in ("race", "loss", "protected"):
    db = lab.db = mode + ".db"
    shutil.copyfile("backup.db", db)
    c = sqlite3.connect(db)
    seed(c)
    protected = mode == "protected"
    if mode != "loss":
        old = tick(1 if protected else 0, "hold", False)
        if protected:
            before = tick(0, "legacy", False)
            after = tick(0, "legacy", False)
            assert transfer(c)
            release_legacy(before)
            audit(c, {item: (None, 0) for item in items})
        else:
            with c:
                c.execute("update authority set epoch=2")
    if mode != "race":
        for key in ("s1", "w1"):
            tick(2 if protected else 0, key)
            if protected and key == "s1":
                audit(c, {item: (None, 0) for item in items})
        if protected:
            audit(c, {"w1": (None, 0), "w2": (None, 0)})
    if mode == "loss":
        assert incomplete(c) == [("s1",), ("w1",)]
        assert not transfer(c)
        assert c.execute("select epoch from authority").fetchone() == (1,)
        # Replay the unsafe handoff only in a separate negative control.
        db = "unsafe.db"
        with sqlite3.connect(db) as copy:
            c.backup(copy)
        c.close()
        c = copy
        assert transfer(c, unsafe_control=True)
    for _ in range(2):
        tick(0 if mode == "race" else 2)
    if mode != "loss":
        out, _ = old.communicate("resume\n", timeout=10)
        print("late", out)
        assert old.returncode == 0 and out.count("fenced") == 4 * protected
    if protected:
        release_legacy(after)
        assert c.execute("select * from authority").fetchall() == [(2, 0)]
    audit(
        c,
        {
            "race": {"w1": (due, 2), "w2": (due, 2)},
            "loss": {"s1": (due, 0), "w1": (due, 0)},
            "protected": {},
        }[mode],
    )
    if protected:
        check_cycles(c, [due])
        ledger = {}
        replies = drain(due, items, ledger)
        replies += second_cycle(c, ledger)
        assert set(ledger) == {(due, key) for key in items} | {
            (second, key) for key in ("s1", "s2", "w2")
        }
        print("verified inputs", sorted(ledger.items()))
        daemon.check_replies(replies)
        manual(c)
    c.close()
    print("PASS", mode)
