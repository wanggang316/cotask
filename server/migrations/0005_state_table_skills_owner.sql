-- cotask: the state table of a project, skills, the owner of tasks, and
-- sub-tasks.

-- ── State table ─────────────────────────────────────────────────────────────
-- Each state has one line: who works in it, which skill that handler
-- follows, and where the task goes next or back.
ALTER TABLE project_states ADD COLUMN handler TEXT NOT NULL DEFAULT ''; -- ''|agent|owner
ALTER TABLE project_states ADD COLUMN agent_id TEXT;
ALTER TABLE project_states ADD COLUMN skill_id TEXT;
ALTER TABLE project_states ADD COLUMN next_state_id TEXT;
ALTER TABLE project_states ADD COLUMN back_state_id TEXT;

-- ── Skills ──────────────────────────────────────────────────────────────────
-- Instructions that a handler or the owner follows.
CREATE TABLE IF NOT EXISTS skills (
    id          TEXT PRIMARY KEY,
    slug        TEXT NOT NULL UNIQUE COLLATE NOCASE,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    content     TEXT NOT NULL DEFAULT '',
    builtin     INTEGER NOT NULL DEFAULT 0, -- 1: ships with cotask
    created_at  TEXT NOT NULL,
    updated_at  TEXT NOT NULL
);

-- ── Owner ───────────────────────────────────────────────────────────────────
-- The agent that is responsible for the tasks of a project, and if it can
-- move a task out of a state that it handles (for example approve a merge).
ALTER TABLE projects ADD COLUMN owner_agent_id TEXT;
ALTER TABLE projects ADD COLUMN owner_may_merge INTEGER NOT NULL DEFAULT 1;
-- When the project got its owner. The owner does not look at older events.
ALTER TABLE projects ADD COLUMN owner_since TEXT;

-- ── Sub-tasks ───────────────────────────────────────────────────────────────
ALTER TABLE tasks ADD COLUMN parent_id TEXT REFERENCES tasks(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS idx_tasks_parent ON tasks(parent_id);
