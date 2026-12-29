package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
)

const (
	PrecheckPolicyRepo    = "repo"
	PrecheckPolicyScratch = "scratch"

	maxPrechecksPerRuntime = 2
)

// ErrPrecheckBusy reports that the target runtime already has the maximum
// number of active precheck exec jobs queued or running.
var ErrPrecheckBusy = errors.New("precheck runtime concurrency limit reached")

// ScheduleInput is a new schedule. The caller has validated the triggers and
// computed their next run times.
type ScheduleInput struct {
	ProjectID             string
	Name                  string
	Instructions          string
	AgentID               *string
	Mode                  string
	InitialStateID        *string
	TitleTemplate         string
	PrecheckCmd           string
	PrecheckTimeoutSec    int
	PrecheckAgentID       string
	PrecheckRuntimeID     string
	PrecheckDaemonID      string
	PrecheckOwnerID       string
	PrecheckRepo          string
	PrecheckWorkdirPolicy string
	RunsIn                string
	ResultsTo             string
	CreatedBy             string
}

// TriggerInput is a cron trigger of a schedule.
type TriggerInput struct {
	Cron      string
	Timezone  string
	Enabled   bool
	NextRunAt *time.Time
}

// SchedulePatch changes a schedule; a nil field stays. Triggers replaces all
// the triggers. Next sets the next run time of existing triggers by id, for a
// schedule that resumes.
type SchedulePatch struct {
	Name                  *string
	Instructions          *string
	AgentID               **string
	InitialStateID        **string
	TitleTemplate         *string
	PrecheckCmd           *string
	PrecheckTimeoutSec    *int
	PrecheckAgentID       *string
	PrecheckRuntimeID     *string
	PrecheckDaemonID      *string
	PrecheckOwnerID       *string
	PrecheckRepo          *string
	PrecheckWorkdirPolicy *string
	RunsIn                *string
	ResultsTo             *string
	Status                *string
	PausedReason          *string
	Triggers              *[]TriggerInput
	Next                  map[string]*time.Time
}

// DueTrigger is a trigger whose next run time has come.
type DueTrigger struct {
	models.ScheduleTrigger
	ScheduleID string
	TeamID     string
	Due        time.Time
}

// nullTime stores a time in the fixed-width form, or NULL.
func nullTime(t *time.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return linkTime(*t)
}

const scheduleSelect = `SELECT id, team_id, project_id, name, instructions, agent_id, mode, initial_state_id,
	title_template, precheck_cmd, precheck_timeout_sec, precheck_agent_id, precheck_runtime_id, precheck_daemon_id, precheck_owner_id, precheck_repo, precheck_workdir_policy, runs_in, results_to, status, paused_reason, failure_streak, created_by, last_run_at, created_at, updated_at FROM schedules`

func scanSchedule(row interface{ Scan(...any) error }) (*models.Schedule, error) {
	var s models.Schedule
	var agentID, stateID, createdBy, lastRun sql.NullString
	var created, updated string
	if err := row.Scan(&s.ID, &s.TeamID, &s.ProjectID, &s.Name, &s.Instructions, &agentID, &s.Mode, &stateID,
		&s.TitleTemplate, &s.PrecheckCmd, &s.PrecheckTimeoutSec, &s.PrecheckAgentID, &s.PrecheckRuntimeID, &s.PrecheckDaemonID, &s.PrecheckOwnerID, &s.PrecheckRepo, &s.PrecheckWorkdirPolicy, &s.RunsIn, &s.ResultsTo, &s.Status, &s.PausedReason, &s.FailureStreak, &createdBy, &lastRun, &created, &updated); err != nil {
		return nil, err
	}
	s.AgentID, s.InitialStateID, s.CreatedBy = strPtr(agentID), strPtr(stateID), strPtr(createdBy)
	s.LastRunAt = parseTimePtr(lastRun)
	s.CreatedAt, s.UpdatedAt = parseTime(created), parseTime(updated)
	s.Triggers = []models.ScheduleTrigger{}
	return &s, nil
}

// checkScheduleRefs checks that the project, the state and the agent of a
// schedule belong to the team.
func checkScheduleRefs(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, teamID, projectID string, stateID, agentID *string) error {
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM projects WHERE id = ? AND team_id = ?`, projectID, teamID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: project", ErrNotFound)
	}
	if stateID != nil {
		if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM project_states WHERE id = ? AND project_id = ?`, *stateID, projectID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("%w: the initial state is not a state of the project", ErrInvalid)
		}
	}
	if agentID != nil {
		if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM agents WHERE id = ? AND team_id = ?`, *agentID, teamID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("%w: the agent is not an agent of the team", ErrInvalid)
		}
	}
	return nil
}

func insertTriggers(ctx context.Context, tx *sql.Tx, scheduleID string, triggers []TriggerInput) error {
	now := nowStr()
	for i, tr := range triggers {
		enabled := 0
		if tr.Enabled {
			enabled = 1
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO schedule_triggers (id, schedule_id, kind, cron, timezone, enabled, next_run_at, position, created_at)
			 VALUES (?, ?, 'cron', ?, ?, ?, ?, ?, ?)`,
			newID(), scheduleID, tr.Cron, tr.Timezone, enabled, nullTime(tr.NextRunAt), i, now); err != nil {
			return err
		}
	}
	return nil
}

// CreateSchedule creates a schedule of a project of the team.
func (s *Store) CreateSchedule(ctx context.Context, teamID string, in ScheduleInput, triggers []TriggerInput) (*models.Schedule, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := checkScheduleRefs(ctx, tx, teamID, in.ProjectID, in.InitialStateID, in.AgentID); err != nil {
		return nil, err
	}
	if in.Mode == "" {
		in.Mode = models.ScheduleCreateTask
	}
	if in.PrecheckTimeoutSec <= 0 {
		in.PrecheckTimeoutSec = 30
	}
	if in.RunsIn == "" {
		in.RunsIn = "channel"
	}
	if in.ResultsTo == "" {
		in.ResultsTo = "channel"
	}
	id, now := newID(), nowStr()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO schedules (id, team_id, project_id, name, instructions, agent_id, mode, initial_state_id, title_template, precheck_cmd, precheck_timeout_sec, precheck_agent_id, precheck_runtime_id, precheck_daemon_id, precheck_owner_id, precheck_repo, precheck_workdir_policy, runs_in, results_to, status, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'active', ?, ?, ?)`,
		id, teamID, in.ProjectID, in.Name, in.Instructions, nullStr(in.AgentID), in.Mode, nullStr(in.InitialStateID),
		in.TitleTemplate, strings.TrimSpace(in.PrecheckCmd), in.PrecheckTimeoutSec, in.PrecheckAgentID, in.PrecheckRuntimeID, in.PrecheckDaemonID, in.PrecheckOwnerID, in.PrecheckRepo, in.PrecheckWorkdirPolicy, in.RunsIn, in.ResultsTo, nullIfEmpty(in.CreatedBy), now, now); err != nil {
		return nil, err
	}
	if err := insertTriggers(ctx, tx, id, triggers); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetSchedule(ctx, teamID, id)
}

// UpdateSchedule changes a schedule of the team.
func (s *Store) UpdateSchedule(ctx context.Context, teamID, id string, p SchedulePatch) (*models.Schedule, error) {
	cur, err := s.GetSchedule(ctx, teamID, id)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	stateID, agentID := cur.InitialStateID, cur.AgentID
	if p.InitialStateID != nil {
		stateID = *p.InitialStateID
	}
	if p.AgentID != nil {
		agentID = *p.AgentID
	}
	if p.InitialStateID != nil || p.AgentID != nil {
		if err := checkScheduleRefs(ctx, tx, teamID, cur.ProjectID, stateID, agentID); err != nil {
			return nil, err
		}
	}
	sets := []string{"updated_at = ?"}
	args := []any{nowStr()}
	add := func(col string, v any) {
		sets = append(sets, col+" = ?")
		args = append(args, v)
	}
	if p.InitialStateID != nil {
		add("initial_state_id", nullStr(stateID))
	}
	if p.AgentID != nil {
		add("agent_id", nullStr(agentID))
	}
	if p.Name != nil {
		add("name", *p.Name)
	}
	if p.Instructions != nil {
		add("instructions", *p.Instructions)
	}
	if p.TitleTemplate != nil {
		add("title_template", *p.TitleTemplate)
	}
	if p.PrecheckCmd != nil {
		add("precheck_cmd", strings.TrimSpace(*p.PrecheckCmd))
	}
	if p.PrecheckAgentID != nil {
		add("precheck_agent_id", strings.TrimSpace(*p.PrecheckAgentID))
	}
	if p.PrecheckRuntimeID != nil {
		add("precheck_runtime_id", strings.TrimSpace(*p.PrecheckRuntimeID))
	}
	if p.PrecheckDaemonID != nil {
		add("precheck_daemon_id", strings.TrimSpace(*p.PrecheckDaemonID))
	}
	if p.PrecheckOwnerID != nil {
		add("precheck_owner_id", strings.TrimSpace(*p.PrecheckOwnerID))
	}
	if p.PrecheckRepo != nil {
		add("precheck_repo", strings.TrimSpace(*p.PrecheckRepo))
	}
	if p.PrecheckWorkdirPolicy != nil {
		add("precheck_workdir_policy", strings.TrimSpace(*p.PrecheckWorkdirPolicy))
	}
	if p.PrecheckTimeoutSec != nil {
		timeout := *p.PrecheckTimeoutSec
		if timeout <= 0 {
			timeout = 30
		}
		add("precheck_timeout_sec", timeout)
	}
	if p.RunsIn != nil {
		add("runs_in", *p.RunsIn)
	}
	if p.ResultsTo != nil {
		add("results_to", *p.ResultsTo)
	}
	if p.Status != nil {
		add("status", *p.Status)
		if *p.Status == models.ScheduleActive {
			add("failure_streak", 0)
		}
	}
	if p.PausedReason != nil {
		add("paused_reason", *p.PausedReason)
	}
	args = append(args, id)
	if _, err := tx.ExecContext(ctx, `UPDATE schedules SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...); err != nil {
		return nil, err
	}
	if p.Triggers != nil {
		if _, err := tx.ExecContext(ctx, `DELETE FROM schedule_triggers WHERE schedule_id = ?`, id); err != nil {
			return nil, err
		}
		if err := insertTriggers(ctx, tx, id, *p.Triggers); err != nil {
			return nil, err
		}
	}
	for tid, next := range p.Next {
		if _, err := tx.ExecContext(ctx, `UPDATE schedule_triggers SET next_run_at = ? WHERE id = ? AND schedule_id = ?`,
			nullTime(next), tid, id); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetSchedule(ctx, teamID, id)
}

// GetSchedule returns a schedule of the team with its triggers and its last
// run.
func (s *Store) GetSchedule(ctx context.Context, teamID, id string) (*models.Schedule, error) {
	sc, err := scanSchedule(s.db.QueryRowContext(ctx, scheduleSelect+` WHERE id = ? AND team_id = ?`, id, teamID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := s.fillSchedules(ctx, []*models.Schedule{sc}); err != nil {
		return nil, err
	}
	return sc, nil
}

// ListSchedules returns the schedules of the team, of one project when
// projectID is not empty. Archived schedules are left out unless asked for.
func (s *Store) ListSchedules(ctx context.Context, teamID, projectID string, includeArchived bool) ([]models.Schedule, error) {
	q := scheduleSelect + ` WHERE team_id = ?`
	args := []any{teamID}
	if projectID != "" {
		q += ` AND project_id = ?`
		args = append(args, projectID)
	}
	if !includeArchived {
		q += ` AND status != 'archived'`
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY created_at`, args...)
	if err != nil {
		return nil, err
	}
	var list []*models.Schedule
	for rows.Next() {
		sc, err := scanSchedule(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, sc)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.fillSchedules(ctx, list); err != nil {
		return nil, err
	}
	out := make([]models.Schedule, 0, len(list))
	for _, sc := range list {
		out = append(out, *sc)
	}
	return out, nil
}

// fillSchedules adds the triggers, the next run and the last run.
func (s *Store) fillSchedules(ctx context.Context, list []*models.Schedule) error {
	for _, sc := range list {
		rows, err := s.db.QueryContext(ctx, `SELECT id, kind, cron, timezone, enabled, next_run_at, last_fired_at
			FROM schedule_triggers WHERE schedule_id = ? ORDER BY position, created_at`, sc.ID)
		if err != nil {
			return err
		}
		for rows.Next() {
			var tr models.ScheduleTrigger
			var next, fired sql.NullString
			if err := rows.Scan(&tr.ID, &tr.Kind, &tr.Cron, &tr.Timezone, &tr.Enabled, &next, &fired); err != nil {
				rows.Close()
				return err
			}
			tr.NextRunAt, tr.LastFiredAt = parseTimePtr(next), parseTimePtr(fired)
			if sc.Status == models.ScheduleActive && tr.Enabled && tr.NextRunAt != nil &&
				(sc.NextRunAt == nil || tr.NextRunAt.Before(*sc.NextRunAt)) {
				sc.NextRunAt = tr.NextRunAt
			}
			sc.Triggers = append(sc.Triggers, tr)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		runs, err := s.ListScheduleRuns(ctx, sc.ID, 1)
		if err != nil {
			return err
		}
		if len(runs) > 0 {
			sc.LastRun = &runs[0]
		}
	}
	return nil
}

// DueTriggers returns the enabled triggers of active schedules whose next run
// time is not after now.
func (s *Store) DueTriggers(ctx context.Context, now time.Time) ([]DueTrigger, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.id, t.kind, t.cron, t.timezone, t.next_run_at, t.schedule_id, s.team_id
		FROM schedule_triggers t JOIN schedules s ON s.id = t.schedule_id
		WHERE t.enabled = 1 AND t.next_run_at IS NOT NULL AND t.next_run_at <= ? AND s.status = 'active'
		ORDER BY t.next_run_at`, linkTime(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DueTrigger
	for rows.Next() {
		var d DueTrigger
		var next string
		if err := rows.Scan(&d.ID, &d.Kind, &d.Cron, &d.Timezone, &next, &d.ScheduleID, &d.TeamID); err != nil {
			return nil, err
		}
		d.Enabled = true
		d.Due = parseTime(next)
		out = append(out, d)
	}
	return out, rows.Err()
}

// AdvanceTrigger sets the next run time of a trigger, and its last fire time
// when it fired.
func (s *Store) AdvanceTrigger(ctx context.Context, triggerID string, next, fired *time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE schedule_triggers SET next_run_at = ?, last_fired_at = COALESCE(?, last_fired_at) WHERE id = ?`,
		nullTime(next), nullTime(fired), triggerID)
	return err
}

const runSelect = `SELECT r.id, r.schedule_id, r.trigger_id, r.source, r.planned_at, r.status, r.task_id,
	COALESCE(t.identifier, ''), r.reason, r.started_by, r.precheck_job_id, r.precheck_deadline_at, r.precheck_snapshot, r.created_at, r.completed_at
	FROM schedule_runs r LEFT JOIN tasks t ON t.id = r.task_id`

func scanRun(row interface{ Scan(...any) error }) (*models.ScheduleRun, error) {
	var r models.ScheduleRun
	var trigger, planned, task, startedBy, precheckJob, precheckDeadline, completed sql.NullString
	var created string
	if err := row.Scan(&r.ID, &r.ScheduleID, &trigger, &r.Source, &planned, &r.Status, &task,
		&r.TaskIdentifier, &r.Reason, &startedBy, &precheckJob, &precheckDeadline, &r.PrecheckSnapshot, &created, &completed); err != nil {
		return nil, err
	}
	r.TriggerID, r.TaskID, r.StartedBy = strPtr(trigger), strPtr(task), strPtr(startedBy)
	r.PrecheckJobID = strPtr(precheckJob)
	r.PrecheckDeadline = parseTimePtr(precheckDeadline)
	r.PlannedAt, r.CompletedAt = parseTimePtr(planned), parseTimePtr(completed)
	r.CreatedAt = parseTime(created)
	return &r, nil
}

// BeginRun records a pending run. A run of a trigger is unique by its run
// time: when the run exists, BeginRun returns it with created false.
func (s *Store) BeginRun(ctx context.Context, scheduleID string, triggerID *string, source string, plannedAt *time.Time, startedBy *string) (*models.ScheduleRun, bool, error) {
	id := newID()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO schedule_runs (id, schedule_id, trigger_id, source, planned_at, status, started_by, created_at)
		 VALUES (?, ?, ?, ?, ?, 'pending', ?, ?)
		 ON CONFLICT DO NOTHING`,
		id, scheduleID, nullStr(triggerID), source, nullTime(plannedAt), nullStr(startedBy), linkTime(time.Now()))
	if err != nil {
		return nil, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		r, err := scanRun(s.db.QueryRowContext(ctx, runSelect+` WHERE r.trigger_id = ? AND r.planned_at = ?`,
			nullStr(triggerID), nullTime(plannedAt)))
		return r, false, err
	}
	r, err := s.GetScheduleRun(ctx, id)
	return r, true, err
}

// GetScheduleRun returns a run by id.
func (s *Store) GetScheduleRun(ctx context.Context, id string) (*models.ScheduleRun, error) {
	r, err := scanRun(s.db.QueryRowContext(ctx, runSelect+` WHERE r.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return r, err
}

// FinishRun sets the outcome of a pending run: running with its task,
// skipped or failed with a reason. It keeps the count of the failures in a
// row of the schedule and returns it.
func (s *Store) FinishRun(ctx context.Context, runID, status string, taskID *string, reason string) (streak int, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var scheduleID string
	if err := tx.QueryRowContext(ctx, `SELECT schedule_id FROM schedule_runs WHERE id = ?`, runID).Scan(&scheduleID); err != nil {
		return 0, err
	}
	now := linkTime(time.Now())
	var completed any
	if status != models.RunRunning {
		completed = now
	}
	if _, err := tx.ExecContext(ctx, `UPDATE schedule_runs SET status = ?, task_id = ?, reason = ?, completed_at = ? WHERE id = ?`,
		status, nullStr(taskID), reason, completed, runID); err != nil {
		return 0, err
	}
	switch status {
	case models.RunFailed:
		_, err = tx.ExecContext(ctx, `UPDATE schedules SET failure_streak = failure_streak + 1, last_run_at = ? WHERE id = ?`, now, scheduleID)
	case models.RunRunning:
		_, err = tx.ExecContext(ctx, `UPDATE schedules SET failure_streak = 0, last_run_at = ? WHERE id = ?`, now, scheduleID)
	default:
		_, err = tx.ExecContext(ctx, `UPDATE schedules SET last_run_at = ? WHERE id = ?`, now, scheduleID)
	}
	if err != nil {
		return 0, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT failure_streak FROM schedules WHERE id = ?`, scheduleID).Scan(&streak); err != nil {
		return 0, err
	}
	return streak, tx.Commit()
}

// SetRunPrecheckJob records the async daemon precheck job ID and deadline on a
// pending schedule run so TickSchedules never blocks waiting for shell exit.
func (s *Store) SetRunPrecheckJob(ctx context.Context, runID, jobID string, deadline time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE schedule_runs SET precheck_job_id = ?, precheck_deadline_at = ? WHERE id = ? AND status = 'pending'`,
		jobID, linkTime(deadline), runID)
	return err
}

// PendingPrecheckRuns returns all pending schedule runs awaiting an async shell precheck job.
func (s *Store) PendingPrecheckRuns(ctx context.Context) ([]models.ScheduleRun, error) {
	rows, err := s.db.QueryContext(ctx, runSelect+` WHERE r.status = 'pending' AND r.precheck_job_id IS NOT NULL AND r.precheck_job_id != '' ORDER BY r.created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []models.ScheduleRun
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// GetScheduleByID returns a schedule without team scoping (internal scheduler use).
func (s *Store) GetScheduleByID(ctx context.Context, id string) (*models.Schedule, error) {
	var teamID string
	if err := s.db.QueryRowContext(ctx, `SELECT team_id FROM schedules WHERE id = ?`, id).Scan(&teamID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return s.GetSchedule(ctx, teamID, id)
}

// SettleRuns ends the running runs whose task is done, canceled or deleted,
// and fails the pending runs that the server left when it stopped.
func (s *Store) SettleRuns(ctx context.Context, now time.Time) error {
	ts := linkTime(now)
	if _, err := s.db.ExecContext(ctx, `UPDATE schedule_runs SET
			status = CASE (SELECT status FROM tasks WHERE id = schedule_runs.task_id) WHEN 'done' THEN 'completed' ELSE 'canceled' END,
			completed_at = ?
		WHERE status = 'running' AND (task_id IS NULL
			OR (SELECT status FROM tasks WHERE id = schedule_runs.task_id) IN ('done', 'canceled'))`, ts); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE schedule_runs SET status = 'failed', completed_at = ?,
			reason = 'the server stopped before the run started'
		WHERE status = 'pending' AND (precheck_job_id IS NULL OR precheck_job_id = '') AND created_at < ?`, ts, linkTime(now.Add(-time.Hour)))
	return err
}

// OpenRun returns the run of the schedule that is still pending or running,
// other than the run except, or nil.
func (s *Store) OpenRun(ctx context.Context, scheduleID, except string) (*models.ScheduleRun, error) {
	r, err := scanRun(s.db.QueryRowContext(ctx, runSelect+` WHERE r.schedule_id = ? AND r.id != ? AND r.status IN ('pending', 'running')
		ORDER BY r.created_at DESC LIMIT 1`, scheduleID, except))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return r, err
}

// ListScheduleRuns returns the latest runs of a schedule, newest first.
func (s *Store) ListScheduleRuns(ctx context.Context, scheduleID string, limit int) ([]models.ScheduleRun, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, runSelect+` WHERE r.schedule_id = ? ORDER BY r.created_at DESC, r.id DESC LIMIT ?`, scheduleID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.ScheduleRun{}
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

// ProjectArchived tells if the project is archived.
func (s *Store) ProjectArchived(ctx context.Context, projectID string) (bool, error) {
	var status string
	err := s.db.QueryRowContext(ctx, `SELECT status FROM projects WHERE id = ?`, projectID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	return status == string(models.ProjectArchived), err
}

// EvalBuiltinPrecheck evaluates a built-in SQL precheck gate for a schedule.
// Supported gates: builtin:has_open_tasks, builtin:has_open_prs, builtin:has_stale_tasks.
func (s *Store) EvalBuiltinPrecheck(ctx context.Context, teamID, projectID, cmd string, now time.Time) (bool, string, error) {
	switch strings.TrimSpace(cmd) {
	case "builtin:has_open_tasks":
		var n int
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM tasks WHERE team_id = ? AND project_id = ? AND status NOT IN ('done', 'canceled')`,
			teamID, projectID).Scan(&n); err != nil {
			return false, "", err
		}
		if n == 0 {
			return false, "no open tasks", nil
		}
		return true, "", nil
	case "builtin:has_open_prs":
		var n int
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM pull_requests pr JOIN tasks t ON t.id = pr.task_id
			  WHERE t.team_id = ? AND t.project_id = ? AND pr.state = 'open'`,
			teamID, projectID).Scan(&n); err != nil {
			return false, "", err
		}
		if n == 0 {
			return false, "no open pull requests", nil
		}
		return true, "", nil
	case "builtin:has_stale_tasks":
		cutoff := linkTime(now.Add(-24 * time.Hour))
		var n int
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM tasks
			  WHERE team_id = ? AND project_id = ? AND status NOT IN ('done', 'canceled')
			    AND updated_at <= ?`,
			teamID, projectID, cutoff).Scan(&n); err != nil {
			return false, "", err
		}
		if n == 0 {
			return false, "no stale tasks", nil
		}
		return true, "", nil
	default:
		return false, "unknown builtin precheck " + cmd, nil
	}
}

// AgentRuntimeBinding resolves the immutable runtime, daemon, owner, and
// repository policy of an active agent in teamID for shell precheck approval.
func (s *Store) AgentRuntimeBinding(ctx context.Context, teamID, projectID, agentID string) (runtimeID, daemonID, ownerID, repoRoot, workdirPolicy string, err error) {
	err = s.db.QueryRowContext(ctx,
		`SELECT a.runtime_id, r.daemon_id, a.user_id
		   FROM agents a
		   JOIN runtimes r ON r.id = a.runtime_id
		  WHERE a.id = ? AND a.team_id = ? AND a.archived_at IS NULL`,
		agentID, teamID).Scan(&runtimeID, &daemonID, &ownerID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", "", "", "", ErrNotFound
	}
	if err != nil {
		return "", "", "", "", "", err
	}
	if strings.TrimSpace(runtimeID) == "" || strings.TrimSpace(daemonID) == "" {
		return "", "", "", "", "", fmt.Errorf("%w: agent has no registered runtime", ErrInvalid)
	}
	var root sql.NullString
	err = s.db.QueryRowContext(ctx,
		`SELECT root FROM project_repos WHERE project_id = ? AND user_id = ? AND daemon_id = ?`,
		projectID, ownerID, daemonID).Scan(&root)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", "", "", "", "", err
	}
	repoRoot = strings.TrimSpace(root.String)
	if repoRoot != "" {
		workdirPolicy = PrecheckPolicyRepo
	} else {
		workdirPolicy = PrecheckPolicyScratch
	}
	return runtimeID, daemonID, ownerID, repoRoot, workdirPolicy, nil
}

// CanUserManageTeam reports whether userID is an owner or admin in teamID.
func (s *Store) CanUserManageTeam(ctx context.Context, teamID, userID string) (bool, error) {
	if strings.TrimSpace(teamID) == "" || strings.TrimSpace(userID) == "" {
		return false, nil
	}
	var role string
	err := s.db.QueryRowContext(ctx, `SELECT role FROM members WHERE team_id = ? AND user_id = ?`, teamID, userID).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return models.Role(role).AtLeast(models.RoleAdmin), nil
}

// EnqueuePrecheckForRun atomically verifies the approved agent, runtime,
// daemon, owner, repository policy, and per-runtime concurrency budget, inserts
// the exec job, and links it onto schedule_runs inside one write transaction.
func (s *Store) EnqueuePrecheckForRun(
	ctx context.Context,
	sc *models.Schedule,
	runID, script string,
	timeoutSec int,
	deadline time.Time,
	snapshot string,
) (string, error) {
	if sc == nil || sc.AgentID == nil || strings.TrimSpace(*sc.AgentID) == "" {
		return "", fmt.Errorf("%w: shell precheck requires an explicitly bound agent", ErrForbidden)
	}
	approvedAgent := strings.TrimSpace(sc.PrecheckAgentID)
	if approvedAgent == "" || approvedAgent != strings.TrimSpace(*sc.AgentID) {
		return "", fmt.Errorf("%w: shell precheck agent approval is missing or changed", ErrForbidden)
	}
	if strings.TrimSpace(sc.PrecheckRuntimeID) == "" || strings.TrimSpace(sc.PrecheckDaemonID) == "" || strings.TrimSpace(sc.PrecheckOwnerID) == "" {
		return "", fmt.Errorf("%w: shell precheck runtime approval is missing or invalidated", ErrForbidden)
	}
	policy := strings.TrimSpace(sc.PrecheckWorkdirPolicy)
	if policy != PrecheckPolicyRepo && policy != PrecheckPolicyScratch {
		return "", fmt.Errorf("%w: shell precheck working directory policy is invalid", ErrForbidden)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	var agentID, runtimeID, userID, rtStatus, daemonID string
	err = tx.QueryRowContext(ctx,
		`SELECT a.id, a.runtime_id, a.user_id, r.status, r.daemon_id
		   FROM agents a JOIN runtimes r ON r.id = a.runtime_id
		  WHERE a.id = ? AND a.team_id = ? AND a.archived_at IS NULL`, approvedAgent, sc.TeamID).
		Scan(&agentID, &runtimeID, &userID, &rtStatus, &daemonID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if runtimeID != strings.TrimSpace(sc.PrecheckRuntimeID) || daemonID != strings.TrimSpace(sc.PrecheckDaemonID) || userID != strings.TrimSpace(sc.PrecheckOwnerID) {
		return "", fmt.Errorf("%w: shell precheck runtime or daemon changed since approval", ErrForbidden)
	}
	if rtStatus != "online" {
		return "", ErrNotFound
	}

	var root sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT root FROM project_repos WHERE project_id = ? AND user_id = ? AND daemon_id = ?`,
		sc.ProjectID, userID, daemonID).Scan(&root)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	workDir := strings.TrimSpace(root.String)
	scratch := false
	switch policy {
	case PrecheckPolicyRepo:
		if strings.TrimSpace(sc.PrecheckRepo) == "" || workDir != strings.TrimSpace(sc.PrecheckRepo) {
			return "", fmt.Errorf("%w: shell precheck repository changed since approval", ErrForbidden)
		}
	case PrecheckPolicyScratch:
		if workDir != "" {
			return "", fmt.Errorf("%w: project repository added since scratch precheck approval", ErrForbidden)
		}
		scratch = true
	}

	var activeExecs int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM agent_tasks
		  WHERE runtime_id = ? AND kind = 'exec' AND status IN ('queued', 'dispatched', 'running')`,
		runtimeID).Scan(&activeExecs); err != nil {
		return "", err
	}
	if activeExecs >= maxPrechecksPerRuntime {
		return "", ErrPrecheckBusy
	}

	if timeoutSec <= 0 {
		timeoutSec = 30
	}
	payloadBytes, err := json.Marshal(jobPayload{
		Script:     script,
		TimeoutSec: timeoutSec,
		Scratch:    scratch,
	})
	if err != nil {
		return "", err
	}
	jobID := newID()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, work_dir, kind, project_id, payload, created_at)
		 VALUES (?, ?, ?, ?, 'queued', '', ?, 'exec', ?, ?, ?)`,
		jobID, userID, agentID, runtimeID, nullIfEmpty(workDir), sc.ProjectID, string(payloadBytes), nowStr()); err != nil {
		return "", err
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE schedule_runs
		    SET precheck_job_id = ?, precheck_deadline_at = ?, precheck_snapshot = ?
		  WHERE id = ? AND status = 'pending'`,
		jobID, linkTime(deadline), snapshot, runID)
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrConflict
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return jobID, nil
}

// CompleteScheduleRunWithTask creates the run's task (idempotently keyed by
// schedule_run_id) and marks the schedule_runs row running inside a single
// atomic write transaction so an aborted commit never leaves duplicate tasks.
func (s *Store) CompleteScheduleRunWithTask(ctx context.Context, sc *models.Schedule, runID string, in TaskInput) (taskID string, streak int, err error) {
	tx, err := s.beginTaskWrite(ctx)
	if err != nil {
		return "", 0, err
	}
	defer tx.Rollback()

	// Idempotent check: if this run already created a task before a retry, reuse it.
	err = tx.QueryRowContext(ctx, `SELECT id FROM tasks WHERE schedule_run_id = ?`, runID).Scan(&taskID)
	if errors.Is(err, sql.ErrNoRows) {
		var projKey string
		if err := tx.QueryRowContext(ctx, `SELECT key FROM projects WHERE id = ? AND team_id = ?`, sc.ProjectID, sc.TeamID).Scan(&projKey); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", 0, ErrNotFound
			}
			return "", 0, err
		}
		var stateRefVal *stateRef
		if in.StateID != nil && strings.TrimSpace(*in.StateID) != "" {
			var sid, cat string
			if err := tx.QueryRowContext(ctx, `SELECT id, category FROM project_states WHERE id = ? AND project_id = ?`, *in.StateID, sc.ProjectID).Scan(&sid, &cat); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return "", 0, fmt.Errorf("%w: state %s not found in project", ErrInvalidState, *in.StateID)
				}
				return "", 0, err
			}
			stateRefVal = &stateRef{id: sid, category: models.TaskStatus(cat)}
		}
		if stateRefVal == nil {
			stateRefVal, err = firstStateOf(ctx, tx, sc.ProjectID, models.StatusTodo)
			if err != nil {
				return "", 0, err
			}
		}
		number, err := s.nextTaskNumber(ctx, tx, sc.ProjectID)
		if err != nil {
			return "", 0, err
		}
		taskID = newID()
		now := nowStr()
		pos := nowPosition()
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO tasks (id, team_id, number, identifier, title, description, done_means, waiting_note, status, state_id, priority, project_id, position, schedule_run_id, created_at, updated_at, created_by)
			 VALUES (?, ?, ?, ?, ?, ?, '', '', ?, ?, 0, ?, ?, ?, ?, ?, ?)`,
			taskID, sc.TeamID, number, fmt.Sprintf("%s-%d", projKey, number), in.Title, in.Description,
			string(stateRefVal.category), stateRefVal.id, sc.ProjectID, pos, runID, now, now, nullIfEmpty(in.CreatedBy)); err != nil {
			return "", 0, err
		}
	} else if err != nil {
		return "", 0, err
	}

	nowTS := linkTime(time.Now())
	if _, err := tx.ExecContext(ctx,
		`UPDATE schedule_runs SET status = ?, task_id = ?, reason = '', completed_at = NULL WHERE id = ?`,
		models.RunRunning, taskID, runID); err != nil {
		return "", 0, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE schedules SET failure_streak = 0, last_run_at = ? WHERE id = ?`, nowTS, sc.ID); err != nil {
		return "", 0, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT failure_streak FROM schedules WHERE id = ?`, sc.ID).Scan(&streak); err != nil {
		return "", 0, err
	}
	if err := tx.Commit(); err != nil {
		return "", 0, err
	}
	return taskID, streak, nil
}

// CompleteScheduleRunWithBotWake inserts the schedule event (and optional new
// topic chat) idempotently keyed by schedule_run_id and marks the schedule_runs
// row completed inside a single atomic write transaction.
func (s *Store) CompleteScheduleRunWithBotWake(
	ctx context.Context,
	sc *models.Schedule,
	runID, actor, topicTitle string,
	ev engine.Event,
	createTopicChat bool,
	chatResultsTo string,
) (chatID string, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	// Idempotent check: if this run already emitted its schedule event, skip re-inserting.
	var existingChat sql.NullString
	var exists int
	err = tx.QueryRowContext(ctx, `SELECT 1, chat_id FROM project_events WHERE schedule_run_id = ? LIMIT 1`, runID).Scan(&exists, &existingChat)
	if errors.Is(err, sql.ErrNoRows) {
		now := nowStr()
		if createTopicChat {
			chatID = newID()
			if chatResultsTo != "channel" {
				chatResultsTo = "none"
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO project_bot_chats (id, project_id, title, status, state, results_to, created_by, created_at, updated_at)
				 VALUES (?, ?, ?, 'open', '{}', ?, ?, ?, ?)`,
				chatID, sc.ProjectID, topicTitle, chatResultsTo, nullIfEmpty(actor), now, now); err != nil {
				return "", err
			}
			if ev.Payload == nil {
				ev.Payload = map[string]any{}
			}
			ev.Payload["chatId"] = chatID
		}
		payloadBytes, err := json.Marshal(ev.Payload)
		if err != nil {
			return "", err
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO project_events (project_id, seq, type, payload, chat_id, schedule_run_id, created_at)
			 VALUES (?, (SELECT COALESCE(MAX(seq), 0) + 1 FROM project_events WHERE project_id = ?), ?, ?, ?, ?, ?)`,
			sc.ProjectID, sc.ProjectID, ev.Type, string(payloadBytes), nullIfEmpty(chatID), runID, now); err != nil {
			return "", err
		}
	} else if err != nil {
		return "", err
	} else {
		chatID = existingChat.String
	}

	nowTS := linkTime(time.Now())
	if _, err := tx.ExecContext(ctx,
		`UPDATE schedule_runs SET status = ?, task_id = NULL, reason = '', completed_at = ? WHERE id = ?`,
		models.RunCompleted, nowTS, runID); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE schedules SET last_run_at = ? WHERE id = ?`, nowTS, sc.ID); err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", err
	}
	return chatID, nil
}

// GetAgentTaskOutcome returns the status, output, error, and completion time of an agent_tasks row.
func (s *Store) GetAgentTaskOutcome(ctx context.Context, id string) (status, output, errText string, completedAt *time.Time, err error) {
	var completed sql.NullString
	err = s.db.QueryRowContext(ctx, `SELECT status, output, error, completed_at FROM agent_tasks WHERE id = ?`, id).
		Scan(&status, &output, &errText, &completed)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", "", nil, ErrNotFound
	}
	return status, output, errText, parseTimePtr(completed), err
}

// CancelAgentTask marks an unfinished agent_tasks row as cancelled.
func (s *Store) CancelAgentTask(ctx context.Context, id, reason string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE agent_tasks SET status = 'cancelled', error = ?, completed_at = ?
		  WHERE id = ? AND status IN ('queued', 'dispatched', 'running')`,
		reason, nowStr(), id)
	return err
}
