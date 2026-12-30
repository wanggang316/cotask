-- Bind shell precheck approvals to immutable runtime, daemon, owner, and
-- working-directory policy; make schedule run side effects idempotent by run
-- ID; track GitHub webhook delivery completion state; allow binding a Lark
-- integration to one project for deterministic thread mute isolation.

ALTER TABLE schedules ADD COLUMN precheck_runtime_id TEXT NOT NULL DEFAULT '';
ALTER TABLE schedules ADD COLUMN precheck_daemon_id TEXT NOT NULL DEFAULT '';
ALTER TABLE schedules ADD COLUMN precheck_owner_id TEXT NOT NULL DEFAULT '';
ALTER TABLE schedules ADD COLUMN precheck_workdir_policy TEXT NOT NULL DEFAULT '';

ALTER TABLE schedule_runs ADD COLUMN precheck_snapshot TEXT NOT NULL DEFAULT '';

ALTER TABLE tasks ADD COLUMN schedule_run_id TEXT;
CREATE UNIQUE INDEX uq_tasks_schedule_run
    ON tasks(schedule_run_id) WHERE schedule_run_id IS NOT NULL;

ALTER TABLE project_events ADD COLUMN schedule_run_id TEXT;
CREATE UNIQUE INDEX uq_project_events_schedule_run
    ON project_events(schedule_run_id) WHERE schedule_run_id IS NOT NULL;

ALTER TABLE github_deliveries ADD COLUMN status TEXT NOT NULL DEFAULT 'processed';

ALTER TABLE lark_bindings ADD COLUMN project_id TEXT REFERENCES projects(id) ON DELETE SET NULL;
