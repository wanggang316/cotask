-- cotask: teams. A team is the tenant: it holds projects (and through them
-- tasks, states, rooms, runs, files and pull requests), labels, skills,
-- workflows, GitHub installations and Lark bindings. A user sees only the
-- data of the teams that the user is a member of.
--
-- The tables whose names were unique for the instance are made again with a
-- name that is unique in a team. SQLite cannot drop a UNIQUE constraint of a
-- column, so this migration copies these tables. Foreign keys are off while
-- the tables are copied, as the SQLite documentation tells for this change.

PRAGMA foreign_keys = OFF;

BEGIN;

CREATE TABLE teams (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    slug       TEXT NOT NULL UNIQUE COLLATE NOCASE,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE members (
    team_id    TEXT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    user_id    TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    role       TEXT NOT NULL CHECK (role IN ('owner', 'admin', 'member')),
    created_at TEXT NOT NULL,
    UNIQUE(team_id, user_id)
);
CREATE INDEX idx_members_user ON members(user_id);

-- ── The team of the existing data ───────────────────────────────────────────
-- An instance with data gets one team. The first user is its owner. An empty
-- database gets no team. The skills that ship with cotask do not count: the
-- server adds them at each start.
INSERT INTO teams (id, name, slug, created_at, updated_at)
SELECT lower(hex(randomblob(16))), 'Default', 'default',
       strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
 WHERE EXISTS (SELECT 1 FROM users)
    OR EXISTS (SELECT 1 FROM projects)
    OR EXISTS (SELECT 1 FROM tasks)
    OR EXISTS (SELECT 1 FROM labels)
    OR EXISTS (SELECT 1 FROM workflows)
    OR EXISTS (SELECT 1 FROM skills WHERE builtin = 0)
    OR EXISTS (SELECT 1 FROM github_installations)
    OR EXISTS (SELECT 1 FROM lark_bindings);

INSERT INTO members (team_id, user_id, role, created_at)
SELECT t.id, u.id,
       CASE WHEN u.id = (SELECT id FROM users ORDER BY created_at, id LIMIT 1) THEN 'owner' ELSE 'member' END,
       strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
  FROM teams t CROSS JOIN users u;

-- ── Projects: the key is unique in a team ───────────────────────────────────
CREATE TABLE projects_new (
    id              TEXT PRIMARY KEY,
    team_id         TEXT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    key             TEXT NOT NULL,
    name            TEXT NOT NULL,
    description     TEXT NOT NULL DEFAULT '',
    color           TEXT NOT NULL DEFAULT '#6e6ad8',
    icon            TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'active',
    task_counter    INTEGER NOT NULL DEFAULT 0,
    position        REAL NOT NULL DEFAULT 0,
    created_at      TEXT NOT NULL,
    updated_at      TEXT NOT NULL,
    owner_agent_id  TEXT,
    owner_may_merge INTEGER NOT NULL DEFAULT 1,
    owner_since     TEXT,
    UNIQUE(team_id, key)
);
INSERT INTO projects_new (id, team_id, key, name, description, color, icon, status, task_counter, position,
                          created_at, updated_at, owner_agent_id, owner_may_merge, owner_since)
SELECT id, (SELECT id FROM teams), key, name, description, color, icon, status, task_counter, position,
       created_at, updated_at, owner_agent_id, owner_may_merge, owner_since
  FROM projects;
DROP TABLE projects;
ALTER TABLE projects_new RENAME TO projects;

-- ── Labels: the name is unique in a team ────────────────────────────────────
CREATE TABLE labels_new (
    id         TEXT PRIMARY KEY,
    team_id    TEXT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    name       TEXT NOT NULL,
    color      TEXT NOT NULL DEFAULT '#8a8f98',
    created_at TEXT NOT NULL,
    UNIQUE(team_id, name)
);
INSERT INTO labels_new (id, team_id, name, color, created_at)
SELECT id, (SELECT id FROM teams), name, color, created_at FROM labels;
DROP TABLE labels;
ALTER TABLE labels_new RENAME TO labels;

-- ── Tasks: the identifier is unique in a team ───────────────────────────────
-- A task has the team of its project. A task without a project (the inbox,
-- or the task of a removed project) has a team too, so the task keeps it.
CREATE TABLE tasks_new (
    id           TEXT PRIMARY KEY,
    team_id      TEXT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    number       INTEGER NOT NULL,
    identifier   TEXT NOT NULL,
    title        TEXT NOT NULL,
    description  TEXT NOT NULL DEFAULT '',
    status       TEXT NOT NULL DEFAULT 'backlog',
    priority     INTEGER NOT NULL DEFAULT 0,
    project_id   TEXT REFERENCES projects(id) ON DELETE SET NULL,
    assignee_id  TEXT REFERENCES users(id) ON DELETE SET NULL,
    estimate     INTEGER,
    due_date     TEXT,
    position     REAL NOT NULL DEFAULT 0,
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL,
    completed_at TEXT,
    state_id     TEXT REFERENCES project_states(id) ON DELETE SET NULL,
    parent_id    TEXT REFERENCES tasks(id) ON DELETE SET NULL,
    UNIQUE(team_id, identifier)
);
INSERT INTO tasks_new (id, team_id, number, identifier, title, description, status, priority, project_id, assignee_id,
                       estimate, due_date, position, created_at, updated_at, completed_at, state_id, parent_id)
SELECT id, (SELECT id FROM teams), number, identifier, title, description, status, priority, project_id, assignee_id,
       estimate, due_date, position, created_at, updated_at, completed_at, state_id, parent_id
  FROM tasks;
DROP TABLE tasks;
ALTER TABLE tasks_new RENAME TO tasks;
CREATE INDEX idx_tasks_team     ON tasks(team_id);
CREATE INDEX idx_tasks_project  ON tasks(project_id);
CREATE INDEX idx_tasks_status   ON tasks(status);
CREATE INDEX idx_tasks_assignee ON tasks(assignee_id);
CREATE INDEX idx_tasks_state    ON tasks(state_id);
CREATE INDEX idx_tasks_parent   ON tasks(parent_id);

-- ── Workflows: the slug is unique in a team ─────────────────────────────────
CREATE TABLE workflows_new (
    id                 TEXT PRIMARY KEY,
    team_id            TEXT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    slug               TEXT NOT NULL COLLATE NOCASE,
    name               TEXT NOT NULL,
    description        TEXT NOT NULL DEFAULT '',
    current_version_id TEXT,
    created_at         TEXT NOT NULL,
    updated_at         TEXT NOT NULL,
    UNIQUE(team_id, slug)
);
INSERT INTO workflows_new (id, team_id, slug, name, description, current_version_id, created_at, updated_at)
SELECT id, (SELECT id FROM teams), slug, name, description, current_version_id, created_at, updated_at FROM workflows;
DROP TABLE workflows;
ALTER TABLE workflows_new RENAME TO workflows;

-- ── Skills: the slug is unique in a team ────────────────────────────────────
-- On an empty database the built-in skills have no team; they are dropped,
-- and each new team gets its own copy.
CREATE TABLE skills_new (
    id          TEXT PRIMARY KEY,
    team_id     TEXT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    slug        TEXT NOT NULL COLLATE NOCASE,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    content     TEXT NOT NULL DEFAULT '',
    builtin     INTEGER NOT NULL DEFAULT 0,
    created_at  TEXT NOT NULL,
    updated_at  TEXT NOT NULL,
    UNIQUE(team_id, slug)
);
INSERT INTO skills_new (id, team_id, slug, name, description, content, builtin, created_at, updated_at)
SELECT id, (SELECT id FROM teams), slug, name, description, content, builtin, created_at, updated_at
  FROM skills
 WHERE EXISTS (SELECT 1 FROM teams);
DROP TABLE skills;
ALTER TABLE skills_new RENAME TO skills;

-- ── Integrations ────────────────────────────────────────────────────────────
-- An installation of the GitHub App that GitHub tells about before a team
-- claims it has no team.
ALTER TABLE github_installations ADD COLUMN team_id TEXT REFERENCES teams(id) ON DELETE SET NULL;
UPDATE github_installations SET team_id = (SELECT id FROM teams);
CREATE INDEX idx_github_installations_team ON github_installations(team_id);

ALTER TABLE lark_bindings ADD COLUMN team_id TEXT REFERENCES teams(id) ON DELETE CASCADE;
UPDATE lark_bindings SET team_id = (SELECT id FROM teams);
CREATE INDEX idx_lark_bindings_team ON lark_bindings(team_id);

COMMIT;

PRAGMA foreign_keys = ON;
