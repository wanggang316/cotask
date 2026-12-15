"""Compare live migration with activation on a previously migrated file."""

import sqlite3
import subprocess
import threading
import time
from concurrent.futures import ThreadPoolExecutor
from contextlib import closing, contextmanager

import online as lab
from online import mark, project, query, request, task


def trial(live):
    lab.reset("live" if live else "prepared")
    old, original = lab.launch("base")
    route = original
    filler = request(route, "/projects", {"name": "Archive", "key": "ARC"}, 201)["id"]
    query(
        """with recursive n(i) as (values(1) union all select i+1 from n where i<80000)
    insert into project_events select ?,i,'message',json_object('by','user','text','Archived'),datetime('now') from n""",
        (filler,),
    )
    query(
        "insert into channel_parts select project_id,seq,1,'deleted-'||seq,'started' from project_events where project_id=?",
        (filler,),
    )
    if not live:
        lab.migrate(lambda _: lab.lock)
        mark("prepared-before-load")
    lab.script("""create table evidence(id integer primary key, kind text, value text, statement_utc text);
    create trigger foreground after update of description on projects begin
      insert into evidence values(null,'front',new.description,strftime('%Y-%m-%dT%H:%M:%fZ','now')); end;
    create trigger background after update of last_seen_at on runtimes begin
      insert into evidence values(null,'back',new.last_seen_at,strftime('%Y-%m-%dT%H:%M:%fZ','now')); end;""")
    stop = threading.Event()
    gate = threading.Lock()

    @contextmanager
    def step(kind):
        mark("block", kind)
        with gate:
            if kind == "swap":
                mark("phase", "swap")
            mark("drained", kind)
            yield
            mark("release", kind)
            if kind == "swap":
                mark("phase", "resume")
        time.sleep(0.006)

    def load(kind):
        count = 0
        with closing(sqlite3.connect(lab.db)) as observer:
            while not stop.is_set():
                count += 1
                mark("accepted", kind, count)
                if kind == "read":
                    addr = route
                    assert request(addr, "/tasks/" + task)["id"] == task
                else:
                    with gate:
                        addr = route if kind == "front" else worker.pid
                        mark("admitted", kind, count, addr)
                        if kind == "front":
                            assert request(
                                addr,
                                "/projects/" + project,
                                {"description": str(count)},
                                method="PATCH",
                            )["description"] == str(count)
                        else:
                            worker.stdin.write("heartbeat\n")
                            worker.stdin.flush()
                            result = worker.stdout.readline().split()
                            assert result[0] == "commit"
                            mark("worker-return", count, result[1])
                        row = observer.execute(
                            "select * from evidence order by id desc limit 1"
                        ).fetchone()
                        assert row[1] == kind and (
                            kind != "front" or row[2] == str(count)
                        ), row
                        mark("visible", kind, count, *row)
                mark("complete", kind, count, addr)
                time.sleep(0.003)
        return count

    mark("trial", "live" if live else "prepared", original)
    with (
        subprocess.Popen(
            ["./worker", lab.db, lab.runtime],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            text=True,
        ) as worker,
        ThreadPoolExecutor(3) as pool,
    ):
        mark("phase", "baseline")
        jobs = {k: pool.submit(load, k) for k in ("front", "back", "read")}
        try:
            time.sleep(0.1)
            lab.launch("candidate", fail=True)
            mark("phase", "fallback")
            assert request(original, "/tasks/" + task)["id"] == task
            time.sleep(0.1)
            if live:
                mark("phase", "copy")
                lab.migrate(step)
                time.sleep(0.1)
            mark("phase", "activation")
            new, target = lab.launch("candidate")
            mark("phase", "ready")
            finish = lab.partial(
                original, lab.feed + "/messages/drain", {"text": "old connection"}
            )
            mark("held", original)
            time.sleep(0.1)
            with gate:
                route = target
                mark("phase", "routing", target)
            time.sleep(0.1)
            mark("phase", "drain")
            time.sleep(0.1)
            assert old.poll() is None
            with gate:
                assert finish() == 200
                [(seq,)] = query(
                    "select seq from project_events where project_id=? and json_extract(payload,'$.clientId')='drain'",
                    (project,),
                )
                mark("flushed", original, seq)
            lab.halt(old)
            mark("phase", "after")
            assert finish(target) == 200
            assert query(
                "select seq from project_events where project_id=? and json_extract(payload,'$.clientId')='drain'",
                (project,),
            ) == [(seq,)]
            time.sleep(0.1)
        finally:
            stop.set()
        for kind, job in jobs.items():
            n = job.result()
            if kind != "read":
                assert query("select count(*) from evidence where kind=?", (kind,)) == [
                    (n,)
                ]
            mark("total", kind, n)
        worker.stdin.close()
        assert worker.wait(5) == 0
    lab.halt(new)
    assert query("select count(*) from channel_parts") == [(80001,)]
    mark("end")


if __name__ == "__main__":
    trial(True)
    trial(False)
