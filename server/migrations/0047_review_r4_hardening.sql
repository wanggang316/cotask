-- Persist schedule run revision and precheck gate expectations, and cancel
-- unverifiable legacy prechecks and unlinked runs during upgrade.

ALTER TABLE schedule_runs ADD COLUMN expected_revision INTEGER NOT NULL DEFAULT 0;
ALTER TABLE schedule_runs ADD COLUMN requires_precheck INTEGER NOT NULL DEFAULT 0;

UPDATE agent_tasks
   SET status = 'cancelled',
       error = 'cancelled legacy precheck job without deadline during upgrade',
       failure_reason = 'upgrade_missing_deadline',
       completed_at = COALESCE(completed_at, strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
 WHERE status IN ('queued', 'dispatched')
   AND (deadline_at IS NULL OR TRIM(deadline_at) = '')
   AND EXISTS (
     SELECT 1 FROM schedule_runs sr WHERE sr.precheck_job_id = agent_tasks.id
   );

UPDATE schedule_runs
   SET status = 'skipped',
       reason = 'precheck: cancelled legacy precheck job without deadline during upgrade',
       completed_at = COALESCE(completed_at, strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
 WHERE status = 'pending'
   AND precheck_job_id IS NOT NULL
   AND TRIM(precheck_job_id) != ''
   AND (
     precheck_deadline_at IS NULL OR TRIM(precheck_deadline_at) = ''
     OR EXISTS (
       SELECT 1 FROM agent_tasks t
        WHERE t.id = schedule_runs.precheck_job_id
          AND (t.deadline_at IS NULL OR TRIM(t.deadline_at) = '' OR t.status = 'cancelled')
     )
   );

UPDATE schedule_runs
   SET status = 'skipped',
       reason = 'schedule run invalidated during upgrade (missing expected revision)',
       completed_at = COALESCE(completed_at, strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
 WHERE status = 'pending'
   AND source = 'schedule'
   AND (precheck_job_id IS NULL OR TRIM(precheck_job_id) = '')
   AND expected_revision = 0;
