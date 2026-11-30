-- cotask: wakeups of tasks. A wakeup brings the owner of a task back to it at
-- a time, once or on a cron until an end date, with an instruction. It writes
-- a `wakeup` event in the room of the task, which gives the owner a turn. See
-- docs/adrs/0016-schedules.md.

CREATE TABLE task_wakeups (
    id            TEXT PRIMARY KEY,
    task_id       TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    instruction   TEXT NOT NULL DEFAULT '',
    -- Empty: a wakeup that fires once, at next_run_at.
    cron          TEXT NOT NULL DEFAULT '',
    timezone      TEXT NOT NULL DEFAULT 'UTC',
    -- The end of a cron wakeup: it fires no later than this.
    until_at      TEXT,
    status        TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'done', 'canceled')),
    -- In the fixed-width form of the store, compared as text.
    next_run_at   TEXT,
    last_fired_at TEXT,
    fire_count    INTEGER NOT NULL DEFAULT 0,
    -- Who set it: user, owner, agent or bot. created_by is the user of the
    -- request.
    created_role  TEXT NOT NULL DEFAULT 'user',
    created_by    TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL
);
CREATE INDEX idx_task_wakeups_task ON task_wakeups(task_id, status);
CREATE INDEX idx_task_wakeups_due ON task_wakeups(next_run_at) WHERE status = 'active';
