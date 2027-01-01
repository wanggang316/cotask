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
