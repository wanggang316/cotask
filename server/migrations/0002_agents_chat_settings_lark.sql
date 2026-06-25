-- cotask: agents + local daemon, chat, user settings, and Lark/Feishu binding.

-- ── User settings ────────────────────────────────────────────────────────────
-- One row per user. Stable scalars are columns; evolving flags live in the
-- `preferences` JSON blob so new toggles never need a migration.
CREATE TABLE IF NOT EXISTS user_settings (
    user_id             TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    theme               TEXT NOT NULL DEFAULT 'system',  -- light | dark | system
    language            TEXT,                            -- null = follow client
    timezone            TEXT,                            -- null = browser tz
    display_name        TEXT NOT NULL DEFAULT '',
    avatar_url          TEXT,
    profile_description TEXT NOT NULL DEFAULT '',         -- <= 2000 runes
    preferences         TEXT NOT NULL DEFAULT '{}',       -- JSON
    updated_at          TEXT NOT NULL
);

-- ── Local-agent runtimes (registered by the daemon) ─────────────────────────
-- One row per (daemon machine, agent kind). The daemon dials out and keeps
-- last_seen_at fresh via heartbeats; presence is derived from it.
CREATE TABLE IF NOT EXISTS runtimes (
    id           TEXT PRIMARY KEY,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    daemon_id    TEXT NOT NULL,                  -- stable machine id
    name         TEXT NOT NULL DEFAULT '',       -- device name
    provider     TEXT NOT NULL,                  -- claude | codex | cursor | opencode
    version      TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL DEFAULT 'offline',-- online | offline
    last_seen_at TEXT,
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL,
    UNIQUE(daemon_id, provider)
);

-- ── Agents (a configured persona bound to a runtime) ────────────────────────
CREATE TABLE IF NOT EXISTS agents (
    id                   TEXT PRIMARY KEY,
    user_id              TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    runtime_id           TEXT NOT NULL REFERENCES runtimes(id) ON DELETE CASCADE,
    name                 TEXT NOT NULL,
    description          TEXT NOT NULL DEFAULT '',
    instructions         TEXT NOT NULL DEFAULT '',
    model                TEXT NOT NULL DEFAULT '',
    thinking_level       TEXT NOT NULL DEFAULT '',
    custom_args          TEXT NOT NULL DEFAULT '[]',  -- JSON array
    max_concurrent_tasks INTEGER NOT NULL DEFAULT 1,
    created_at           TEXT NOT NULL,
    updated_at           TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_agents_runtime ON agents(runtime_id);

-- ── Chat sessions / messages ────────────────────────────────────────────────
-- A session is 1:1 with an agent (immutable). Messages are the durable
-- transcript: one user row per send, one assistant row per completed turn.
CREATE TABLE IF NOT EXISTS chat_sessions (
    id                TEXT PRIMARY KEY,
    user_id           TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    agent_id          TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    title             TEXT NOT NULL DEFAULT '',
    resume_session_id TEXT,                      -- agent runtime resume pointer
    resume_work_dir   TEXT,
    unread_since      TEXT,                       -- null = read
    status            TEXT NOT NULL DEFAULT 'active', -- active | archived
    created_at        TEXT NOT NULL,
    updated_at        TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_chat_sessions_user ON chat_sessions(user_id, updated_at);

CREATE TABLE IF NOT EXISTS chat_messages (
    id              TEXT PRIMARY KEY,
    chat_session_id TEXT NOT NULL REFERENCES chat_sessions(id) ON DELETE CASCADE,
    role            TEXT NOT NULL,               -- user | assistant
    content         TEXT NOT NULL DEFAULT '',
    task_id         TEXT,                         -- links the turn to its agent_task
    failure_reason  TEXT,
    elapsed_ms      INTEGER,
    created_at      TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_chat_messages_session ON chat_messages(chat_session_id, created_at, id);

-- ── Agent task queue + streamed execution timeline ──────────────────────────
CREATE TABLE IF NOT EXISTS agent_tasks (
    id                TEXT PRIMARY KEY,
    user_id           TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    agent_id          TEXT NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
    runtime_id        TEXT NOT NULL REFERENCES runtimes(id) ON DELETE CASCADE,
    chat_session_id   TEXT REFERENCES chat_sessions(id) ON DELETE CASCADE,
    status            TEXT NOT NULL DEFAULT 'queued', -- queued|dispatched|running|completed|failed|cancelled
    prompt            TEXT NOT NULL DEFAULT '',
    prior_session_id  TEXT,
    work_dir          TEXT,
    output            TEXT NOT NULL DEFAULT '',
    error             TEXT NOT NULL DEFAULT '',
    failure_reason    TEXT NOT NULL DEFAULT '',
    dispatched_at     TEXT,
    started_at        TEXT,
    completed_at      TEXT,
    created_at        TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_agent_tasks_claim ON agent_tasks(runtime_id, status, created_at);
CREATE INDEX IF NOT EXISTS idx_agent_tasks_session ON agent_tasks(chat_session_id, status);

CREATE TABLE IF NOT EXISTS task_messages (
    task_id    TEXT NOT NULL REFERENCES agent_tasks(id) ON DELETE CASCADE,
    seq        INTEGER NOT NULL,
    type       TEXT NOT NULL,                    -- text|thinking|tool_use|tool_result|error
    tool       TEXT NOT NULL DEFAULT '',
    content    TEXT NOT NULL DEFAULT '',
    input      TEXT NOT NULL DEFAULT '',         -- JSON
    output     TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    PRIMARY KEY (task_id, seq)
);

CREATE TABLE IF NOT EXISTS task_usage (
    task_id            TEXT NOT NULL REFERENCES agent_tasks(id) ON DELETE CASCADE,
    provider           TEXT NOT NULL DEFAULT '',
    model              TEXT NOT NULL DEFAULT '',
    input_tokens       INTEGER NOT NULL DEFAULT 0,
    output_tokens      INTEGER NOT NULL DEFAULT 0,
    cache_read_tokens  INTEGER NOT NULL DEFAULT 0,
    cache_write_tokens INTEGER NOT NULL DEFAULT 0
);

-- ── Lark / Feishu binding ───────────────────────────────────────────────────
-- A custom bot/app bound to the workspace. app_secret is stored encrypted
-- (NaCl secretbox); the webhook routes inbound events by app_id.
CREATE TABLE IF NOT EXISTS lark_bindings (
    id                   TEXT PRIMARY KEY,
    user_id              TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name                 TEXT NOT NULL DEFAULT '',
    app_id               TEXT NOT NULL UNIQUE,
    app_secret_encrypted BLOB NOT NULL,
    verification_token   TEXT NOT NULL DEFAULT '',
    encrypt_key          TEXT NOT NULL DEFAULT '',
    bot_open_id          TEXT NOT NULL DEFAULT '',
    default_chat_id      TEXT NOT NULL DEFAULT '',
    region               TEXT NOT NULL DEFAULT 'feishu', -- feishu | lark
    agent_id             TEXT REFERENCES agents(id) ON DELETE SET NULL, -- agent for inbound chat
    status               TEXT NOT NULL DEFAULT 'active', -- active | revoked
    created_at           TEXT NOT NULL,
    updated_at           TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS lark_inbound_dedup (
    app_id      TEXT NOT NULL,
    event_id    TEXT NOT NULL,
    received_at TEXT NOT NULL,
    PRIMARY KEY (app_id, event_id)
);
