-- Proactive Look-Around suggestions and cross-bot/multi-role typed mail.

CREATE TABLE bot_suggestions (
    id            TEXT PRIMARY KEY,
    project_id    TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    dedupe_key    TEXT NOT NULL,
    title         TEXT NOT NULL,
    rationale     TEXT NOT NULL DEFAULT '',
    proposed_task TEXT NOT NULL DEFAULT '{}',
    status        TEXT NOT NULL DEFAULT 'open'
                  CHECK (status IN ('open', 'accepted', 'dismissed', 'snoozed')),
    task_id       TEXT REFERENCES tasks(id) ON DELETE SET NULL,
    snoozed_until TEXT,
    decided_by    TEXT REFERENCES users(id) ON DELETE SET NULL,
    decided_at    TEXT,
    created_at    TEXT NOT NULL
);

CREATE UNIQUE INDEX uq_bot_suggestions_open
    ON bot_suggestions (project_id, dedupe_key)
    WHERE status = 'open';

CREATE INDEX idx_bot_suggestions_project_status
    ON bot_suggestions (project_id, status, created_at DESC);

CREATE TABLE agent_mail (
    id              TEXT PRIMARY KEY,
    team_id         TEXT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    kind            TEXT NOT NULL CHECK (kind IN ('handoff', 'question', 'status')),
    from_role       TEXT NOT NULL,
    from_project_id TEXT REFERENCES projects(id) ON DELETE SET NULL,
    from_task_id    TEXT REFERENCES tasks(id) ON DELETE SET NULL,
    from_user_id    TEXT REFERENCES users(id) ON DELETE SET NULL,
    to_project_id   TEXT REFERENCES projects(id) ON DELETE CASCADE,
    to_chat_id      TEXT,
    to_task_id      TEXT REFERENCES tasks(id) ON DELETE CASCADE,
    subject         TEXT NOT NULL DEFAULT '',
    body            TEXT NOT NULL,
    status          TEXT NOT NULL DEFAULT 'open'
                    CHECK (status IN ('open', 'replied', 'closed')),
    replies_json    TEXT NOT NULL DEFAULT '[]',
    created_at      TEXT NOT NULL,
    replied_at      TEXT
);

CREATE INDEX idx_agent_mail_team_created
    ON agent_mail (team_id, created_at DESC);

CREATE INDEX idx_agent_mail_target_project
    ON agent_mail (to_project_id, status, created_at DESC);

CREATE INDEX idx_agent_mail_target_task
    ON agent_mail (to_task_id, status, created_at DESC);
