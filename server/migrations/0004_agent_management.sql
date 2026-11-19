-- cotask: agent management. An agent is archived, not deleted, so that its
-- jobs and the rooms that show them stay readable.
ALTER TABLE agents ADD COLUMN archived_at TEXT;
-- Environment variables for the processes of the agent. JSON: name -> value.
-- The API returns only the names, except on the dedicated env endpoint.
ALTER TABLE agents ADD COLUMN custom_env TEXT NOT NULL DEFAULT '{}';

CREATE INDEX IF NOT EXISTS idx_agent_tasks_agent ON agent_tasks(agent_id, created_at);
