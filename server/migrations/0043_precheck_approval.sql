-- Bind approved shell prechecks to an explicit runtime agent and repository path.

ALTER TABLE schedules ADD COLUMN precheck_agent_id TEXT NOT NULL DEFAULT '';
ALTER TABLE schedules ADD COLUMN precheck_repo TEXT NOT NULL DEFAULT '';
