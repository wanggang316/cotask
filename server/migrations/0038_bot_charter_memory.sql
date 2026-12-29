-- cotask: per-project bot charter, onboarding state, operating mode defaults,
-- look-around configuration, and durable bot memory (facts and topic notes).

CREATE TABLE project_bot_settings (
    project_id               TEXT PRIMARY KEY REFERENCES projects(id) ON DELETE CASCADE,
    purpose                  TEXT NOT NULL DEFAULT '',
    how_i_work               TEXT NOT NULL DEFAULT '',
    never_rules              TEXT NOT NULL DEFAULT '',
    charter_version          INTEGER NOT NULL DEFAULT 1,
    charter_updated_at       TEXT,
    charter_updated_by       TEXT REFERENCES users(id) ON DELETE SET NULL,
    onboarding_state         TEXT NOT NULL DEFAULT 'pending'
                             CHECK (onboarding_state IN ('pending', 'greeted', 'done')),
    memory_version           INTEGER NOT NULL DEFAULT 0,
    code_work_mode           TEXT NOT NULL DEFAULT 'delegate'
                             CHECK (code_work_mode IN ('delegate', 'direct')),
    ask_mode                 TEXT NOT NULL DEFAULT 'structured'
                             CHECK (ask_mode IN ('structured', 'chat')),
    default_model            TEXT NOT NULL DEFAULT '',
    default_thinking_level   TEXT NOT NULL DEFAULT '',
    look_around_enabled      INTEGER NOT NULL DEFAULT 0,
    look_around_interval_min INTEGER NOT NULL DEFAULT 360,
    look_around_focus        TEXT NOT NULL DEFAULT '',
    look_around_last_at      TEXT,
    look_around_next_at      TEXT,
    created_at               TEXT NOT NULL,
    updated_at               TEXT NOT NULL
);

CREATE TABLE project_bot_memories (
    id              TEXT PRIMARY KEY,
    project_id      TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    kind            TEXT NOT NULL CHECK (kind IN ('fact', 'topic')),
    topic_slug      TEXT NOT NULL DEFAULT '',
    title           TEXT NOT NULL DEFAULT '',
    content         TEXT NOT NULL,
    source_ref      TEXT NOT NULL DEFAULT '',
    created_by_role TEXT NOT NULL DEFAULT 'user',
    created_by_id   TEXT REFERENCES users(id) ON DELETE SET NULL,
    created_at      TEXT NOT NULL,
    updated_at      TEXT NOT NULL,
    forgotten_at    TEXT,
    forgotten_by    TEXT
);

CREATE INDEX idx_bot_memories_project_active
    ON project_bot_memories(project_id, kind, created_at DESC)
    WHERE forgotten_at IS NULL;

CREATE UNIQUE INDEX uq_bot_memories_topic
    ON project_bot_memories(project_id, topic_slug)
    WHERE kind = 'topic' AND forgotten_at IS NULL;
