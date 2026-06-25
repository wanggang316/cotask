-- cotask initial schema (SQLite)

CREATE TABLE IF NOT EXISTS users (
    id            TEXT PRIMARY KEY,
    email         TEXT NOT NULL UNIQUE,
    name          TEXT NOT NULL DEFAULT '',
    password_hash TEXT NOT NULL,
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS projects (
    id           TEXT PRIMARY KEY,
    key          TEXT NOT NULL UNIQUE,          -- short slug, e.g. "ENG"
    name         TEXT NOT NULL,
    description  TEXT NOT NULL DEFAULT '',
    color        TEXT NOT NULL DEFAULT '#6e6ad8',
    icon         TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL DEFAULT 'active', -- active | archived
    task_counter INTEGER NOT NULL DEFAULT 0,     -- per-project task number sequence
    position     REAL NOT NULL DEFAULT 0,
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS labels (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL UNIQUE,
    color      TEXT NOT NULL DEFAULT '#8a8f98',
    created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS tasks (
    id           TEXT PRIMARY KEY,
    number       INTEGER NOT NULL,               -- sequence within project (or global inbox)
    identifier   TEXT NOT NULL UNIQUE,           -- e.g. "ENG-12" or "TASK-3"
    title        TEXT NOT NULL,
    description  TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL DEFAULT 'backlog', -- backlog|todo|in_progress|done|canceled
    priority     INTEGER NOT NULL DEFAULT 0,      -- 0 none,1 low,2 medium,3 high,4 urgent
    project_id   TEXT REFERENCES projects(id) ON DELETE SET NULL,
    assignee_id  TEXT REFERENCES users(id) ON DELETE SET NULL,
    estimate     INTEGER,                          -- story points, nullable
    due_date     TEXT,                             -- ISO date, nullable
    position     REAL NOT NULL DEFAULT 0,          -- ordering within a status column
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL,
    completed_at TEXT
);

CREATE INDEX IF NOT EXISTS idx_tasks_project   ON tasks(project_id);
CREATE INDEX IF NOT EXISTS idx_tasks_status    ON tasks(status);
CREATE INDEX IF NOT EXISTS idx_tasks_assignee  ON tasks(assignee_id);

CREATE TABLE IF NOT EXISTS task_labels (
    task_id  TEXT NOT NULL REFERENCES tasks(id)  ON DELETE CASCADE,
    label_id TEXT NOT NULL REFERENCES labels(id) ON DELETE CASCADE,
    PRIMARY KEY (task_id, label_id)
);
