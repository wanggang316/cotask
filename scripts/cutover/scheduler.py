"""Race actual schedule and wakeup handlers against a new authority."""

import os
import shutil
import sqlite3
import subprocess
from pathlib import Path

assert __debug__ and Path.cwd() == Path(os.environ["CHECK"]).resolve()
_, team, project, _, _, task = Path("fixture").read_text().splitlines()
due = "2026-01-01T00:00:00.000000000Z"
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
    c.commit()


def tick(epoch, action="", wait=True):
    proc = subprocess.Popen(
        ["./tick", "-test.run=^TestTickLab$"],
        env={"DB": db, "EPOCH": str(epoch), "ACTION": action},
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        text=True,
    )
    if not wait:
        line = proc.stdout.readline()
        print(line.strip())
        assert "loaded 2 2" in line, line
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


def transfer(c):
    with c:
        c.execute("update authority set epoch=2")
        # A finished wakeup can skip its UPDATE and still emit an event.
        for table, action, condition in [
            ("task_wakeups", "update of last_fired_at", "1"),
            ("schedule_triggers", "update of last_fired_at", "1"),
            ("room_events", "insert", "new.type='wakeup'"),
            ("project_events", "insert", "new.type='schedule'"),
        ]:
            c.execute(f"""create trigger guard_{table} before {action} on {table}
              when ({condition}) and (select active from authority)=0
              begin select raise(abort,'retired scheduler'); end""")
    print("authority transferred", c.execute("select * from authority").fetchall())


def release_legacy(proc):
    out, _ = proc.communicate("resume\n", timeout=10)
    print(out)
    assert proc.returncode == 0 and out.count("blocked") == 4


for mode in ("race", "loss", "protected"):
    db = mode + ".db"
    shutil.copyfile("backup.db", db)
    c = sqlite3.connect(db)
    seed(c)
    protected = mode == "protected"
    if mode != "loss":
        old = tick(1 if protected else 0, "hold", False)
        if protected:
            before = tick(0, "legacy", False)
            after = tick(0, "legacy", False)
            transfer(c)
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
    for _ in range(2):
        tick(2 if protected else 0)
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
    c.close()
    print("PASS", mode)
