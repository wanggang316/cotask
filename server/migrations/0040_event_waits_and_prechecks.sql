-- cotask: event-driven one-shot waits, watch-pr bounded auto-remediation,
-- schedule prechecks, and trusted GitHub requesters.

CREATE TABLE event_waits (
    id                 TEXT PRIMARY KEY,
    project_id         TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    task_id            TEXT REFERENCES tasks(id) ON DELETE CASCADE,
    kind               TEXT NOT NULL DEFAULT 'event' CHECK (kind IN ('event', 'watch_pr')),
    event_pattern      TEXT NOT NULL,
    filter_json        TEXT NOT NULL DEFAULT '{}',
    instruction        TEXT NOT NULL DEFAULT '',
    deadline_at        TEXT,
    status             TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active', 'fired', 'expired', 'canceled')),
    max_attempts       INTEGER NOT NULL DEFAULT 1,
    attempt_count      INTEGER NOT NULL DEFAULT 0,
    last_event_summary TEXT NOT NULL DEFAULT '',
    created_role       TEXT NOT NULL DEFAULT 'user',
    created_by         TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at         TEXT NOT NULL,
    updated_at         TEXT NOT NULL
);

CREATE INDEX idx_event_waits_active ON event_waits(project_id, status) WHERE status = 'active';
CREATE INDEX idx_event_waits_task ON event_waits(task_id, status);
CREATE INDEX idx_event_waits_deadline ON event_waits(deadline_at) WHERE status = 'active' AND deadline_at IS NOT NULL;

ALTER TABLE schedules ADD COLUMN precheck_cmd TEXT NOT NULL DEFAULT '';
ALTER TABLE schedules ADD COLUMN precheck_timeout_sec INTEGER NOT NULL DEFAULT 30;
ALTER TABLE schedules ADD COLUMN runs_in TEXT NOT NULL DEFAULT 'channel';
ALTER TABLE schedules ADD COLUMN results_to TEXT NOT NULL DEFAULT 'channel';

ALTER TABLE project_bot_settings ADD COLUMN trusted_github_logins TEXT NOT NULL DEFAULT '[]';
