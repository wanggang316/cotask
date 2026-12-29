-- Round 1 Batch B hardening:
-- - agent_mail.from_chat_id for topic-chat reply routing (#16)
-- - append-only agent_mail_replies table for race-free concurrent replies (#17)
-- - github_deliveries table for webhook delivery deduplication (#18)
-- - async precheck tracking columns on schedule_runs (#19)
-- - project-scoped unique key on muted_threads (#21)

ALTER TABLE agent_mail ADD COLUMN from_chat_id TEXT;

CREATE TABLE agent_mail_replies (
    id         TEXT PRIMARY KEY,
    mail_id    TEXT NOT NULL REFERENCES agent_mail(id) ON DELETE CASCADE,
    body       TEXT NOT NULL,
    by_role    TEXT NOT NULL,
    by_user_id TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at TEXT NOT NULL
);
CREATE INDEX idx_agent_mail_replies_mail ON agent_mail_replies(mail_id, created_at, id);

CREATE TABLE github_deliveries (
    delivery_id TEXT PRIMARY KEY,
    event       TEXT NOT NULL DEFAULT '',
    received_at TEXT NOT NULL
);
CREATE INDEX idx_github_deliveries_received ON github_deliveries(received_at);

ALTER TABLE schedule_runs ADD COLUMN precheck_job_id TEXT;
ALTER TABLE schedule_runs ADD COLUMN precheck_deadline_at TEXT;
CREATE INDEX idx_schedule_runs_precheck ON schedule_runs(precheck_job_id) WHERE precheck_job_id IS NOT NULL;

CREATE TABLE muted_threads_new (
    id               TEXT PRIMARY KEY,
    team_id          TEXT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    project_id       TEXT REFERENCES projects(id) ON DELETE CASCADE,
    source           TEXT NOT NULL DEFAULT 'lark',
    external_chat_id TEXT NOT NULL,
    thread_id        TEXT NOT NULL DEFAULT '',
    reason           TEXT NOT NULL DEFAULT '',
    muted_by_role    TEXT NOT NULL DEFAULT 'bot',
    created_at       TEXT NOT NULL
);
INSERT INTO muted_threads_new (id, team_id, project_id, source, external_chat_id, thread_id, reason, muted_by_role, created_at)
SELECT id, team_id, project_id, source, external_chat_id, thread_id, reason, muted_by_role, created_at
  FROM muted_threads;
DROP TABLE muted_threads;
ALTER TABLE muted_threads_new RENAME TO muted_threads;
CREATE UNIQUE INDEX uq_muted_threads_scope
    ON muted_threads(team_id, COALESCE(project_id, ''), source, external_chat_id, thread_id);
CREATE INDEX idx_muted_threads_team ON muted_threads(team_id, project_id);
