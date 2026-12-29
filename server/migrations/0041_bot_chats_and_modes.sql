-- cotask: multi-chat topic lifecycle for project bots, operating-mode
-- overrides, and muted external threads.

CREATE TABLE project_bot_chats (
    id          TEXT PRIMARY KEY,
    project_id  TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    title       TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'closed')),
    state       TEXT NOT NULL DEFAULT '{}',
    results_to  TEXT NOT NULL DEFAULT 'none' CHECK (results_to IN ('none', 'channel')),
    created_by  TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at  TEXT NOT NULL,
    updated_at  TEXT NOT NULL,
    closed_at   TEXT
);

CREATE INDEX idx_project_bot_chats_project
    ON project_bot_chats(project_id, status, updated_at DESC);

ALTER TABLE project_events ADD COLUMN chat_id TEXT REFERENCES project_bot_chats(id) ON DELETE CASCADE;
CREATE INDEX idx_project_events_chat ON project_events(project_id, chat_id, seq);

ALTER TABLE agent_tasks ADD COLUMN bot_chat_id TEXT REFERENCES project_bot_chats(id) ON DELETE CASCADE;

CREATE TABLE muted_threads (
    id               TEXT PRIMARY KEY,
    team_id          TEXT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    project_id       TEXT REFERENCES projects(id) ON DELETE CASCADE,
    source           TEXT NOT NULL DEFAULT 'lark',
    external_chat_id TEXT NOT NULL,
    thread_id        TEXT NOT NULL DEFAULT '',
    reason           TEXT NOT NULL DEFAULT '',
    muted_by_role    TEXT NOT NULL DEFAULT 'bot',
    created_at       TEXT NOT NULL,
    UNIQUE(team_id, source, external_chat_id, thread_id)
);

CREATE INDEX idx_muted_threads_lookup
    ON muted_threads(team_id, source, external_chat_id, thread_id);
