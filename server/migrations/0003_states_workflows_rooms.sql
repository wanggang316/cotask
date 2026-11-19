-- cotask: project states, workflows, runs, task contexts, room events, and
-- the job columns that let the daemon execute engine work.

-- ── Project states ──────────────────────────────────────────────────────────
-- Each project owns an ordered list of states. A state belongs to one of the
-- five fixed categories, which are the values of tasks.status.
CREATE TABLE IF NOT EXISTS project_states (
    id         TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    name       TEXT NOT NULL COLLATE NOCASE,
    category   TEXT NOT NULL,              -- backlog|todo|in_progress|done|canceled
    position   REAL NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    UNIQUE(project_id, name)
);
CREATE INDEX IF NOT EXISTS idx_project_states_project ON project_states(project_id, position);

-- Every existing project gets the five default states.
INSERT INTO project_states (id, project_id, name, category, position, created_at)
SELECT lower(hex(randomblob(16))), p.id, d.name, d.category, d.position, strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
  FROM projects p
 CROSS JOIN (
        SELECT 'Backlog' AS name, 'backlog' AS category, 1 AS position
  UNION ALL SELECT 'Todo', 'todo', 2
  UNION ALL SELECT 'In Progress', 'in_progress', 3
  UNION ALL SELECT 'Done', 'done', 4
  UNION ALL SELECT 'Canceled', 'canceled', 5
 ) d;

-- tasks.status stays and carries the category. state_id points to the state
-- of the task's project; it is null for a task without a project.
ALTER TABLE tasks ADD COLUMN state_id TEXT REFERENCES project_states(id) ON DELETE SET NULL;
UPDATE tasks
   SET state_id = (SELECT s.id FROM project_states s
                    WHERE s.project_id = tasks.project_id AND s.category = tasks.status
                    ORDER BY s.position LIMIT 1)
 WHERE project_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_tasks_state ON tasks(state_id);

-- ── Workflows ───────────────────────────────────────────────────────────────
-- A workflow is a library entry. Its content lives in immutable versions; a
-- run keeps the version it started with.
CREATE TABLE IF NOT EXISTS workflows (
    id                 TEXT PRIMARY KEY,
    slug               TEXT NOT NULL UNIQUE COLLATE NOCASE,
    name               TEXT NOT NULL,
    description        TEXT NOT NULL DEFAULT '',
    current_version_id TEXT,
    created_at         TEXT NOT NULL,
    updated_at         TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS workflow_versions (
    id          TEXT PRIMARY KEY,
    workflow_id TEXT NOT NULL REFERENCES workflows(id) ON DELETE CASCADE,
    version     INTEGER NOT NULL,
    definition  TEXT NOT NULL,             -- JSON, see package workflow
    created_at  TEXT NOT NULL,
    UNIQUE(workflow_id, version)
);

-- A project enables workflows, binds each role to an agent and sets inputs.
CREATE TABLE IF NOT EXISTS project_workflows (
    project_id  TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    workflow_id TEXT NOT NULL REFERENCES workflows(id) ON DELETE CASCADE,
    position    REAL NOT NULL DEFAULT 0,
    role_agents TEXT NOT NULL DEFAULT '{}', -- JSON: role -> agent id
    inputs      TEXT NOT NULL DEFAULT '{}', -- JSON: input name -> value
    PRIMARY KEY (project_id, workflow_id)
);

-- Where the repository of a project is on the machine of one daemon.
CREATE TABLE IF NOT EXISTS project_repos (
    project_id  TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    daemon_id   TEXT NOT NULL,
    root        TEXT NOT NULL,
    base_branch TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (project_id, daemon_id)
);

-- ── Runs and task contexts ──────────────────────────────────────────────────
CREATE TABLE IF NOT EXISTS runs (
    id          TEXT PRIMARY KEY,
    task_id     TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    workflow_id TEXT NOT NULL,
    version_id  TEXT NOT NULL,
    workflow    TEXT NOT NULL DEFAULT '',  -- slug at start, for display
    status      TEXT NOT NULL,             -- running|attention|completed|failed|cancelled
    state       TEXT NOT NULL,             -- JSON: cursors, vars, step results
    started_at  TEXT NOT NULL,
    finished_at TEXT
);
CREATE INDEX IF NOT EXISTS idx_runs_task ON runs(task_id, status);

CREATE TABLE IF NOT EXISTS task_contexts (
    task_id       TEXT PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
    state         TEXT NOT NULL,           -- JSON: workspace, role sessions, deliveries
    status        TEXT NOT NULL DEFAULT 'idle', -- room status
    status_detail TEXT NOT NULL DEFAULT '',
    created_at    TEXT NOT NULL,
    updated_at    TEXT NOT NULL
);

-- ── Room timeline ───────────────────────────────────────────────────────────
-- Append-only. seq is dense for each task and orders the timeline.
CREATE TABLE IF NOT EXISTS room_events (
    task_id    TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    seq        INTEGER NOT NULL,
    type       TEXT NOT NULL,
    run_id     TEXT,
    payload    TEXT NOT NULL DEFAULT '{}', -- JSON
    created_at TEXT NOT NULL,
    PRIMARY KEY (task_id, seq)
);

-- ── Jobs ────────────────────────────────────────────────────────────────────
-- agent_tasks is the job queue. A chat turn has kind 'turn' and no run. The
-- engine adds turns of a run, shell steps (exec) and workspace operations.
ALTER TABLE agent_tasks ADD COLUMN kind TEXT NOT NULL DEFAULT 'turn'; -- turn|exec|workspace
ALTER TABLE agent_tasks ADD COLUMN room_task_id TEXT REFERENCES tasks(id) ON DELETE CASCADE;
ALTER TABLE agent_tasks ADD COLUMN run_id TEXT;
ALTER TABLE agent_tasks ADD COLUMN step_id TEXT;
ALTER TABLE agent_tasks ADD COLUMN role TEXT;
ALTER TABLE agent_tasks ADD COLUMN token TEXT;                        -- authorizes a delivery
ALTER TABLE agent_tasks ADD COLUMN payload TEXT NOT NULL DEFAULT '{}'; -- JSON: env, script, workspace op
ALTER TABLE agent_tasks ADD COLUMN session_id TEXT;                   -- agent session the turn used
CREATE INDEX IF NOT EXISTS idx_agent_tasks_token ON agent_tasks(token);
CREATE INDEX IF NOT EXISTS idx_agent_tasks_room ON agent_tasks(room_task_id, created_at);
