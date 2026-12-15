"""Consume synthetic turns through the daemon API and check durable replies."""

import re

import online as lab


def complete(port, job_id):
    lab.request(
        port,
        f"/daemon/tasks/{job_id}/complete",
        {"output": "", "sessionId": "test", "usage": []},
        204,
    )
    assert lab.query("select status from agent_tasks where id=?", (job_id,)) == [
        ("completed",)
    ]


def scheduled_inputs(why, role, point, expected, ledger, job):
    # Parse every reason before checking the subset expected after a retry.
    inputs = []
    for line in why.strip().splitlines():
        match = re.fullmatch(
            r"- (?:A schedule woke you: Run the schedule (s[0-9]+)\.|A wakeup of the task fired: (w[0-9]+))",
            line,
        )
        assert match, ("unexpected reason", line)
        name = match[1] or match[2]
        occurrence = (point, name)
        assert occurrence not in ledger, (
            "duplicate",
            occurrence,
            ledger.get(occurrence),
            job,
        )
        assert expected.get(name) == (role, line[2:]), (
            "unexpected input",
            occurrence,
            role,
        )
        ledger[occurrence] = job
        inputs.append(name)
    return inputs


def consume(port, point, expected, *, ledger=None):
    """Match prompt reasons to this occurrence. Allow one turn to cover multiple inputs."""
    seen = []
    replies = []
    for _ in range(len(expected) + 1):
        job = lab.request(port, f"/daemon/runtimes/{lab.runtime}/tasks/claim", {})[
            "task"
        ]
        if job is None:
            break
        key = job["id"]
        role = job["env"]["COTASK_ROLE"]
        why = job["prompt"].split("## Why you are woken\n", 1)[1].split("\n## ", 1)[0]
        inputs = (
            scheduled_inputs(why, role, point, expected, ledger, key)
            if ledger is not None
            else [
                name
                for name, (actor, reason) in expected.items()
                if actor == role and reason in why
            ]
        )
        assert inputs and all(why.count(expected[name][1]) == 1 for name in inputs), (
            role,
            why,
        )
        seen.extend(inputs)
        lab.request(port, f"/daemon/tasks/{key}/start", {}, 204)
        reply = "ack " + point + " " + ",".join(sorted(inputs))
        result = lab.request(
            port,
            "/deliver",
            {"verdict": "handled", "body": reply},
            auth=job["env"]["COTASK_TURN_TOKEN"],
        )
        assert result == {"status": "accepted"}
        complete(port, key)
        table = "room_events" if role == "owner" else "project_events"
        rows = lab.query(
            f"""select seq from {table} where type='message' and json_extract(payload,'$.by')=?
            and json_extract(payload,'$.text')=?""",
            (role, reply),
        )
        assert len(rows) == 1, rows
        lab.mark("consumed", point, role, key, inputs, "delivery", 200, "receipt", rows)
        replies.append((table, reply))
    assert sorted(seen) == sorted(expected), seen
    assert not lab.query(
        "select id from agent_tasks where status in ('queued','running')"
    )
    return replies


def check_replies(replies):
    for table, reply in replies:
        assert lab.query(
            f"select count(*) from {table} where json_extract(payload,'$.text')=?",
            (reply,),
        ) == [(1,)]
