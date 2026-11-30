-- cotask: schedules. A schedule of a project starts work at the times of its
-- cron triggers: each run creates a task in the project, and the state table
-- of the project takes it from there. See docs/adrs/0016-schedules.md.



CREATE TABLE schedules (
    id               TEXT PRIMARY KEY,
    team_id          TEXT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    project_id       TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name             TEXT NOT NULL,
    instructions     TEXT NOT NULL DEFAULT '',
    -- The agent of a run_only schedule. Empty: the bot of the project.
    agent_id         TEXT REFERENCES agents(id) ON DELETE SET NULL,
    mode             TEXT NOT NULL DEFAULT 'create_task' CHECK (mode IN ('create_task', 'run_only')),
    -- The state of a created task. Empty: the first todo state of the project.
    initial_state_id TEXT REFERENCES project_states(id) ON DELETE SET NULL,
    title_template   TEXT NOT NULL DEFAULT '',
    status           TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'paused', 'archived')),
    -- Why the server paused the schedule; empty when a person paused it.
    paused_reason    TEXT NOT NULL DEFAULT '',
    failure_streak   INTEGER NOT NULL DEFAULT 0,
    created_by       TEXT REFERENCES users(id) ON DELETE SET NULL,
    last_run_at      TEXT,
    created_at       TEXT NOT NULL,
    updated_at       TEXT NOT NULL
);
CREATE INDEX idx_schedules_team ON schedules(team_id, project_id);

CREATE TABLE schedule_triggers (
    id            TEXT PRIMARY KEY,
    schedule_id   TEXT NOT NULL REFERENCES schedules(id) ON DELETE CASCADE,
    kind          TEXT NOT NULL DEFAULT 'cron' CHECK (kind IN ('cron')),
    cron          TEXT NOT NULL,
    timezone      TEXT NOT NULL DEFAULT 'UTC',
    enabled       INTEGER NOT NULL DEFAULT 1,
    -- In the fixed-width form of the store (as join_links.expires_at), so that
    -- the server can compare it with the time as text.
    next_run_at   TEXT,
    last_fired_at TEXT,
    position      INTEGER NOT NULL DEFAULT 0,
    created_at    TEXT NOT NULL
);
CREATE INDEX idx_schedule_triggers_schedule ON schedule_triggers(schedule_id);
CREATE INDEX idx_schedule_triggers_due ON schedule_triggers(next_run_at) WHERE enabled = 1;

CREATE TABLE schedule_runs (
    id           TEXT PRIMARY KEY,
    schedule_id  TEXT NOT NULL REFERENCES schedules(id) ON DELETE CASCADE,
    trigger_id   TEXT REFERENCES schedule_triggers(id) ON DELETE SET NULL,
    source       TEXT NOT NULL CHECK (source IN ('schedule', 'manual')),
    -- The run time of the trigger; empty for a manual run.
    planned_at   TEXT,
    status       TEXT NOT NULL CHECK (status IN ('pending', 'running', 'completed', 'canceled', 'skipped', 'failed')),
    task_id      TEXT REFERENCES tasks(id) ON DELETE SET NULL,
    reason       TEXT NOT NULL DEFAULT '',
    -- The user who started a manual run.
    started_by   TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at   TEXT NOT NULL,
    completed_at TEXT
);
CREATE INDEX idx_schedule_runs_schedule ON schedule_runs(schedule_id, created_at);
CREATE INDEX idx_schedule_runs_task ON schedule_runs(task_id) WHERE task_id IS NOT NULL;
-- One run for each run time of a trigger, even when two ticks race.
CREATE UNIQUE INDEX uq_schedule_runs_planned ON schedule_runs(trigger_id, planned_at)
    WHERE trigger_id IS NOT NULL AND planned_at IS NOT NULL;


