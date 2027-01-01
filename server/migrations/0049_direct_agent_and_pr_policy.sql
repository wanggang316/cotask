-- cotask: direct agent assignment on tasks and configurable pull request merge
-- policies on projects and tasks.

ALTER TABLE tasks ADD COLUMN assignee_agent_id TEXT REFERENCES agents(id) ON DELETE SET NULL;
CREATE INDEX IF NOT EXISTS idx_tasks_assignee_agent_id
    ON tasks(assignee_agent_id)
    WHERE assignee_agent_id IS NOT NULL;

ALTER TABLE tasks ADD COLUMN close_on_merge INTEGER CHECK (close_on_merge IN (0, 1));

ALTER TABLE projects ADD COLUMN pr_merge_policy TEXT NOT NULL DEFAULT 'done'
    CHECK (pr_merge_policy IN ('done', 'wake_owner', 'none'));

ALTER TABLE tasks ADD COLUMN direct_agent_armed INTEGER NOT NULL DEFAULT 0
    CHECK (direct_agent_armed IN (0, 1));

CREATE TABLE IF NOT EXISTS workspace_cleanups (
    storage_key    TEXT PRIMARY KEY,
    task_id        TEXT NOT NULL,
    team_id        TEXT NOT NULL DEFAULT '',
    identifier     TEXT NOT NULL DEFAULT '',
    project_id     TEXT NOT NULL DEFAULT '',
    user_id        TEXT NOT NULL DEFAULT '',
    daemon_id      TEXT NOT NULL DEFAULT '',
    workspace_path TEXT NOT NULL DEFAULT '',
    branch         TEXT NOT NULL DEFAULT '',
    repo_root      TEXT NOT NULL DEFAULT '',
    repo_url       TEXT NOT NULL DEFAULT '',
    execution_mode TEXT NOT NULL DEFAULT '',
    resources_json TEXT NOT NULL DEFAULT '[]',
    cleanup_job_id TEXT,
    status         TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'completed')),
    attempts       INTEGER NOT NULL DEFAULT 0,
    last_error     TEXT NOT NULL DEFAULT '',
    created_at     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    updated_at     TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

CREATE INDEX IF NOT EXISTS idx_workspace_cleanups_status
    ON workspace_cleanups(status, updated_at);
