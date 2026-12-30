-- Schedule optimistic concurrency revisions, precheck execution deadlines,
-- and bounded webhook delivery leases for atomic recovery.

ALTER TABLE schedules ADD COLUMN revision INTEGER NOT NULL DEFAULT 1;
ALTER TABLE agent_tasks ADD COLUMN deadline_at TEXT;
ALTER TABLE github_deliveries ADD COLUMN claim_token TEXT;
ALTER TABLE github_deliveries ADD COLUMN lease_until TEXT;

CREATE INDEX IF NOT EXISTS idx_agent_tasks_deadline
    ON agent_tasks(deadline_at) WHERE deadline_at IS NOT NULL;
