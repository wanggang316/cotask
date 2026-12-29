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

// ErrNoOnlineRuntime reports that no online eligible runtime is available for
// a shell precheck command.
var ErrNoOnlineRuntime = errors.New("no online runtime for shell precheck")

// ErrInvalidScheduleAgent reports that the bound schedule agent is missing or
// archived rather than having an offline runtime.
var ErrInvalidScheduleAgent = errors.New("schedule agent is missing or archived")

// ErrScheduleRunAlreadySettled reports that a concurrent reconciler already
// settled or linked the schedule run, so the caller must preserve the winner.
var ErrScheduleRunAlreadySettled = errors.New("schedule run is already settled")

// PrecheckInvalidatedError reports that a pending run failed fail-closed
// verification inside the effect transaction and must be skipped.
type PrecheckInvalidatedError struct {
	Reason string
}

func (e *PrecheckInvalidatedError) Error() string { return e.Reason }

// VerifiedRunContext carries live run and trigger metadata verified inside the
// effect transaction so callers never build task or bot wake bodies from stale
// reads.
type VerifiedRunContext struct {
	RunID           string
	ScheduleID      string
	Source          string
	TriggerID       string
	TriggerTimezone string
	PlannedAt       *time.Time
	Actor           string
	Manual          bool
}

// PrecheckSnapshot freezes every schedule, trigger, and runtime approval field
// that determines what a run will execute when its async precheck finishes.
type PrecheckSnapshot struct {
	ScheduleID       string `json:"scheduleId"`
	ScheduleRevision int    `json:"scheduleRevision"`
	Name             string `json:"name"`
	Mode             string `json:"mode"`
	Instructions     string `json:"instructions"`
	TitleTemplate    string `json:"titleTemplate"`
	InitialStateID   string `json:"initialStateId"`
	RunsIn           string `json:"runsIn"`
	ResultsTo        string `json:"resultsTo"`
	TriggerID        string `json:"triggerId"`
	TriggerTimezone  string `json:"triggerTimezone"`
	PlannedAt        string `json:"plannedAt"`
	Source           string `json:"source"`
	HasStarter       bool   `json:"hasStarter"`
	StartedBy        string `json:"startedBy,omitempty"`
	Actor            string `json:"actor"`
	PrecheckCmd      string `json:"precheckCmd"`
	AgentID          string `json:"agentId"`
	RuntimeID        string `json:"runtimeId"`
	DaemonID         string `json:"daemonId"`
	OwnerID          string `json:"ownerId"`
	Repo             string `json:"repo"`
	WorkdirPolicy    string `json:"workdirPolicy"`
	DeadlineAt       string `json:"deadlineAt"`
}

func isShellPrecheckCmd(cmd string) bool {
	c := strings.TrimSpace(cmd)
	return c != "" && !strings.HasPrefix(c, "builtin:")
}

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
	ExpectedRevision      *int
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

// ScheduleAuthOpts enforces caller authorization against the merged live
// schedule row inside UpdateScheduleWithAuth's write transaction.
type ScheduleAuthOpts struct {
	Enforce      bool
	CallerUserID string
	CallerRole   string
	CanBindAgent func(ownerID, visibility string) bool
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
	title_template, precheck_cmd, precheck_timeout_sec, precheck_agent_id, precheck_runtime_id, precheck_daemon_id, precheck_owner_id, precheck_repo, precheck_workdir_policy, runs_in, results_to, revision, status, paused_reason, failure_streak, created_by, last_run_at, created_at, updated_at FROM schedules`

func scanSchedule(row interface{ Scan(...any) error }) (*models.Schedule, error) {
	var s models.Schedule
	var agentID, stateID, createdBy, lastRun sql.NullString
	var created, updated string
	if err := row.Scan(&s.ID, &s.TeamID, &s.ProjectID, &s.Name, &s.Instructions, &agentID, &s.Mode, &stateID,
		&s.TitleTemplate, &s.PrecheckCmd, &s.PrecheckTimeoutSec, &s.PrecheckAgentID, &s.PrecheckRuntimeID, &s.PrecheckDaemonID, &s.PrecheckOwnerID, &s.PrecheckRepo, &s.PrecheckWorkdirPolicy, &s.RunsIn, &s.ResultsTo, &s.Revision, &s.Status, &s.PausedReason, &s.FailureStreak, &createdBy, &lastRun, &created, &updated); err != nil {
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

// UpdateSchedule changes a schedule of the team (internal scheduler/archive use).
func (s *Store) UpdateSchedule(ctx context.Context, teamID, id string, p SchedulePatch) (*models.Schedule, error) {
	return s.UpdateScheduleWithAuth(ctx, teamID, id, p, ScheduleAuthOpts{})
}

// UpdateScheduleWithAuth reads, merges, authorizes, validates, and updates a
// schedule atomically inside one SQLite write transaction while incrementing
// its revision.
func (s *Store) UpdateScheduleWithAuth(ctx context.Context, teamID, id string, p SchedulePatch, auth ScheduleAuthOpts) (*models.Schedule, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	cur, err := scanSchedule(tx.QueryRowContext(ctx, scheduleSelect+` WHERE id = ? AND team_id = ?`, id, teamID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if p.ExpectedRevision != nil && cur.Revision != *p.ExpectedRevision {
		return nil, fmt.Errorf("%w: schedule revision mismatch (current %d)", ErrConflict, cur.Revision)
	}
	if auth.Enforce && cur.Status == models.ScheduleArchived {
		return nil, fmt.Errorf("%w: the schedule is archived", ErrConflict)
	}

	stateID, agentID := cur.InitialStateID, cur.AgentID
	if p.InitialStateID != nil {
		stateID = *p.InitialStateID
	}
	if p.AgentID != nil {
		agentID = *p.AgentID
	}
	effCmd := strings.TrimSpace(cur.PrecheckCmd)
	if p.PrecheckCmd != nil {
		effCmd = strings.TrimSpace(*p.PrecheckCmd)
	}
	if p.PrecheckCmd != nil && !isShellPrecheckCmd(effCmd) && cur.Mode == models.ScheduleRunOnly && p.AgentID == nil && cur.AgentID != nil {
		var nilAgent *string
		p.AgentID = &nilAgent
		agentID = nil
	}

	if auth.Enforce && (p.AgentID != nil || p.PrecheckCmd != nil) {
		if cur.Mode == models.ScheduleRunOnly && agentID != nil && !isShellPrecheckCmd(effCmd) {
			return nil, fmt.Errorf("%w: a run_only schedule wakes the bot of the project; leave the agent empty", ErrInvalid)
		}
		if isShellPrecheckCmd(effCmd) {
			if auth.CallerRole == engine.BotRole || auth.CallerRole == engine.OwnerRole {
				return nil, fmt.Errorf("%w: only the owner of the target agent runtime can approve a shell precheck", ErrForbidden)
			}
			if agentID == nil || strings.TrimSpace(*agentID) == "" {
				return nil, fmt.Errorf("%w: shell precheckCmd requires an explicit agentId owned by you", ErrInvalid)
			}
			aid := strings.TrimSpace(*agentID)
			rtID, daemonID, ownerID, repoRoot, policy, berr := agentRuntimeBindingTx(ctx, tx, teamID, cur.ProjectID, aid)
			if errors.Is(berr, ErrNotFound) {
				return nil, fmt.Errorf("%w: the agent is not an agent of the team", ErrInvalid)
			}
			if errors.Is(berr, ErrInvalid) {
				return nil, fmt.Errorf("%w: %v", ErrConflict, berr)
			}
			if berr != nil {
				return nil, berr
			}
			if ownerID != auth.CallerUserID {
				return nil, fmt.Errorf("%w: only the owner of the selected agent runtime can configure a shell precheck", ErrForbidden)
			}
			p.PrecheckAgentID = &aid
			p.PrecheckRuntimeID = &rtID
			p.PrecheckDaemonID = &daemonID
			p.PrecheckOwnerID = &ownerID
			p.PrecheckRepo = &repoRoot
			p.PrecheckWorkdirPolicy = &policy
		} else {
			empty := ""
			p.PrecheckAgentID = &empty
			p.PrecheckRuntimeID = &empty
			p.PrecheckDaemonID = &empty
			p.PrecheckOwnerID = &empty
			p.PrecheckRepo = &empty
			p.PrecheckWorkdirPolicy = &empty
		}
		if p.AgentID != nil && agentID != nil && auth.CanBindAgent != nil {
			var ownerID, visibility string
			if err := tx.QueryRowContext(ctx, `SELECT user_id, visibility FROM agents WHERE id = ? AND team_id = ?`, *agentID, teamID).Scan(&ownerID, &visibility); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return nil, fmt.Errorf("%w: the agent is not an agent of the team", ErrInvalid)
				}
				return nil, err
			}
			if !auth.CanBindAgent(ownerID, visibility) {
				return nil, fmt.Errorf("%w: you cannot make this agent work for the team", ErrInvalid)
			}
		}
	}

	if p.InitialStateID != nil || p.AgentID != nil {
		if err := checkScheduleRefs(ctx, tx, teamID, cur.ProjectID, stateID, agentID); err != nil {
			return nil, err
		}
	}
	sets := []string{"updated_at = ?", "revision = revision + 1"}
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
	args = append(args, id, cur.Revision)
	res, err := tx.ExecContext(ctx, `UPDATE schedules SET `+strings.Join(sets, ", ")+` WHERE id = ? AND revision = ?`, args...)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, fmt.Errorf("%w: schedule changed concurrently", ErrConflict)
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
	COALESCE(t.identifier, ''), r.reason, r.started_by, r.expected_revision, r.requires_precheck,
	r.precheck_job_id, r.precheck_deadline_at, r.precheck_snapshot, r.created_at, r.completed_at
	FROM schedule_runs r LEFT JOIN tasks t ON t.id = r.task_id`

func scanRun(row interface{ Scan(...any) error }) (*models.ScheduleRun, error) {
	var r models.ScheduleRun
	var trigger, planned, task, startedBy, precheckJob, precheckDeadline, completed sql.NullString
	var requiresPrecheck int
	var created string
	if err := row.Scan(&r.ID, &r.ScheduleID, &trigger, &r.Source, &planned, &r.Status, &task,
		&r.TaskIdentifier, &r.Reason, &startedBy, &r.ExpectedRevision, &requiresPrecheck,
		&precheckJob, &precheckDeadline, &r.PrecheckSnapshot, &created, &completed); err != nil {
		return nil, err
	}
	r.TriggerID, r.TaskID, r.StartedBy = strPtr(trigger), strPtr(task), strPtr(startedBy)
	r.RequiresPrecheck = requiresPrecheck != 0
	r.PrecheckJobID = strPtr(precheckJob)
	r.PrecheckDeadline = parseTimePtr(precheckDeadline)
	r.PlannedAt, r.CompletedAt = parseTimePtr(planned), parseTimePtr(completed)
	r.CreatedAt = parseTime(created)
	return &r, nil
}

// BeginRun records a pending run at the current UTC wall clock.
func (s *Store) BeginRun(ctx context.Context, scheduleID string, triggerID *string, source string, plannedAt *time.Time, startedBy *string) (*models.ScheduleRun, bool, error) {
	return s.BeginRunAt(ctx, scheduleID, triggerID, source, plannedAt, startedBy, time.Now())
}

// BeginRunAt records a pending run stamped with now, capturing the schedule's
// current revision and shell-precheck gate requirement atomically. A run of a
// trigger is unique by its run time: when the run exists, BeginRunAt returns
// it with created false.
func (s *Store) BeginRunAt(ctx context.Context, scheduleID string, triggerID *string, source string, plannedAt *time.Time, startedBy *string, now time.Time) (*models.ScheduleRun, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()

	var rev int
	var precheckCmd string
	if err := tx.QueryRowContext(ctx, `SELECT revision, precheck_cmd FROM schedules WHERE id = ?`, scheduleID).Scan(&rev, &precheckCmd); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, ErrNotFound
		}
		return nil, false, err
	}
	requiresPrecheck := 0
	if source == "schedule" && isShellPrecheckCmd(precheckCmd) {
		requiresPrecheck = 1
	}

	id := newID()
	res, err := tx.ExecContext(ctx,
		`INSERT INTO schedule_runs (id, schedule_id, trigger_id, source, planned_at, status, started_by, expected_revision, requires_precheck, created_at)
		 VALUES (?, ?, ?, ?, ?, 'pending', ?, ?, ?, ?)
		 ON CONFLICT DO NOTHING`,
		id, scheduleID, nullStr(triggerID), source, nullTime(plannedAt), nullStr(startedBy), rev, requiresPrecheck, linkTime(now))
	if err != nil {
		return nil, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		r, err := scanRun(tx.QueryRowContext(ctx, runSelect+` WHERE r.trigger_id = ? AND r.planned_at = ?`,
			nullStr(triggerID), nullTime(plannedAt)))
		if err != nil {
			return nil, false, err
		}
		return r, false, tx.Commit()
	}
	r, err := scanRun(tx.QueryRowContext(ctx, runSelect+` WHERE r.id = ?`, id))
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	return r, true, nil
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
// skipped or failed with a reason. Already-settled runs are preserved
// untouched so concurrent reconcilers cannot overwrite a winning outcome.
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
	res, err := tx.ExecContext(ctx,
		`UPDATE schedule_runs SET status = ?, task_id = ?, reason = ?, completed_at = ?
		  WHERE id = ? AND status = 'pending'`,
		status, nullStr(taskID), reason, completed, runID)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if err := tx.QueryRowContext(ctx, `SELECT failure_streak FROM schedules WHERE id = ?`, scheduleID).Scan(&streak); err != nil {
			return 0, err
		}
		return streak, tx.Commit()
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

// FinishLinkedPendingRun settles a run only if it is still pending and linked
// to expectedJobID. When another reconciler already settled the run, it leaves
// the winning status, task_id, and schedule streaks untouched and returns
// settled = false.
func (s *Store) FinishLinkedPendingRun(ctx context.Context, runID, expectedJobID, status string, taskID *string, reason string) (settled bool, streak int, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, 0, err
	}
	defer tx.Rollback()
	var scheduleID string
	if err := tx.QueryRowContext(ctx, `SELECT schedule_id FROM schedule_runs WHERE id = ?`, runID).Scan(&scheduleID); err != nil {
		return false, 0, err
	}
	now := linkTime(time.Now())
	var completed any
	if status != models.RunRunning {
		completed = now
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE schedule_runs
		    SET status = ?, task_id = ?, reason = ?, completed_at = ?
		  WHERE id = ? AND status = 'pending' AND precheck_job_id = ?`,
		status, nullStr(taskID), reason, completed, runID, expectedJobID)
	if err != nil {
		return false, 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, 0, tx.Commit()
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
		return false, 0, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT failure_streak FROM schedules WHERE id = ?`, scheduleID).Scan(&streak); err != nil {
		return false, 0, err
	}
	return true, streak, tx.Commit()
}

// TimeoutLinkedPrecheckRun atomically rechecks the live precheck job and run
// inside one write transaction before cancelling and skipping a timed-out run.
// If the run was already settled or the job already completed on or before its
// deadline, nothing is modified and settled = false is returned.
func (s *Store) TimeoutLinkedPrecheckRun(ctx context.Context, runID, expectedJobID, reason string, now time.Time) (settled bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	var scheduleID, runStatus string
	var jobIDNull, deadlineNull sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT schedule_id, status, precheck_job_id, precheck_deadline_at
		   FROM schedule_runs WHERE id = ?`, runID).
		Scan(&scheduleID, &runStatus, &jobIDNull, &deadlineNull)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if runStatus != models.RunPending || strings.TrimSpace(jobIDNull.String) != expectedJobID {
		return false, nil
	}
	runDeadline, derr := parseStrictTime(deadlineNull.String)
	if derr == nil && now.Before(runDeadline) {
		return false, nil
	}

	var jobStatus string
	var completedNull sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT status, completed_at FROM agent_tasks WHERE id = ?`, expectedJobID).
		Scan(&jobStatus, &completedNull)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if jobStatus == "completed" {
		if completedAt, cerr := parseStrictTime(completedNull.String); cerr == nil && derr == nil && !completedAt.After(runDeadline) {
			// The precheck job already completed on time; let completion settle it.
			return false, nil
		}
	}

	nowRFC := nowStr()
	nowTS := linkTime(now)
	if _, err := tx.ExecContext(ctx,
		`UPDATE agent_tasks SET status = 'cancelled', error = ?, failure_reason = 'timed_out', completed_at = ?
		  WHERE id = ? AND status IN ('queued', 'dispatched', 'running')`,
		reason, nowRFC, expectedJobID); err != nil {
		return false, err
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE schedule_runs
		    SET status = ?, task_id = NULL, reason = ?, completed_at = ?
		  WHERE id = ? AND status = 'pending' AND precheck_job_id = ?`,
		models.RunSkipped, reason, nowTS, runID, expectedJobID)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, tx.Commit()
	}
	if _, err := tx.ExecContext(ctx, `UPDATE schedules SET last_run_at = ? WHERE id = ?`, nowTS, scheduleID); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// FinishUnlinkedPendingRun settles a run only if it is still pending and has
// no linked precheck job, preventing a concurrent reconciler that lost a link
// race from overwriting the winner's run or incrementing failure streaks.
func (s *Store) FinishUnlinkedPendingRun(ctx context.Context, runID, status string, taskID *string, reason string) (updated bool, streak int, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, 0, err
	}
	defer tx.Rollback()
	var scheduleID string
	if err := tx.QueryRowContext(ctx, `SELECT schedule_id FROM schedule_runs WHERE id = ?`, runID).Scan(&scheduleID); err != nil {
		return false, 0, err
	}
	now := linkTime(time.Now())
	var completed any
	if status != models.RunRunning {
		completed = now
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE schedule_runs
		    SET status = ?, task_id = ?, reason = ?, completed_at = ?
		  WHERE id = ? AND status = 'pending' AND (precheck_job_id IS NULL OR TRIM(precheck_job_id) = '')`,
		status, nullStr(taskID), reason, completed, runID)
	if err != nil {
		return false, 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, 0, tx.Commit()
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
		return false, 0, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT failure_streak FROM schedules WHERE id = ?`, scheduleID).Scan(&streak); err != nil {
		return false, 0, err
	}
	return true, streak, tx.Commit()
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

// PendingUnlinkedRuns returns recent pending schedule-triggered runs that have
// not yet linked a precheck job (for example after a rolled-back DB fault).
func (s *Store) PendingUnlinkedRuns(ctx context.Context, now time.Time) ([]models.ScheduleRun, error) {
	rows, err := s.db.QueryContext(ctx,
		runSelect+` WHERE r.status = 'pending' AND r.source = 'schedule' AND (r.precheck_job_id IS NULL OR r.precheck_job_id = '') AND r.created_at >= ? ORDER BY r.created_at ASC`,
		linkTime(now.Add(-time.Hour)))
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
	return agentRuntimeBindingTx(ctx, s.db, teamID, projectID, agentID)
}

func agentRuntimeBindingTx(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, teamID, projectID, agentID string) (runtimeID, daemonID, ownerID, repoRoot, workdirPolicy string, err error) {
	err = q.QueryRowContext(ctx,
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
	err = q.QueryRowContext(ctx,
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

// EnqueuePrecheckForRun re-reads the live schedule and run rows inside one
// write transaction, verifies active status, empty job link, optional revision,
// live command/approval/runtime/project/membership authorization, and per-runtime
// concurrency budget, then inserts the exec job with an absolute deadline and
// links it onto schedule_runs atomically.
func (s *Store) EnqueuePrecheckForRun(
	ctx context.Context,
	scheduleID, runID string,
	expectedRevision int,
	triggerID, triggerTZ string,
	plannedAt *time.Time,
	actor string,
	now time.Time,
) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	liveSc, err := scanSchedule(tx.QueryRowContext(ctx, scheduleSelect+` WHERE id = ?`, scheduleID))
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if liveSc.Status != models.ScheduleActive {
		return "", fmt.Errorf("%w: schedule is no longer active", ErrConflict)
	}
	if expectedRevision > 0 && liveSc.Revision != expectedRevision {
		return "", fmt.Errorf("%w: schedule revision changed since read", ErrConflict)
	}

	var runScheduleID, runStatus, runSource string
	var runExpectedRevision, runRequiresPrecheck int
	var runJob, runTriggerID, runPlanned, runStartedBy sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT schedule_id, status, source, expected_revision, requires_precheck,
		        precheck_job_id, trigger_id, planned_at, started_by
		   FROM schedule_runs WHERE id = ?`, runID).
		Scan(&runScheduleID, &runStatus, &runSource, &runExpectedRevision, &runRequiresPrecheck,
			&runJob, &runTriggerID, &runPlanned, &runStartedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	if runScheduleID != liveSc.ID {
		return "", fmt.Errorf("%w: run does not belong to schedule", ErrConflict)
	}
	if runStatus != models.RunPending {
		return "", fmt.Errorf("%w: run is no longer pending", ErrConflict)
	}
	if strings.TrimSpace(runJob.String) != "" {
		return "", fmt.Errorf("%w: run already has a linked precheck job", ErrConflict)
	}
	if runExpectedRevision <= 0 || liveSc.Revision != runExpectedRevision {
		return "", fmt.Errorf("%w: schedule revision changed since run was created", ErrConflict)
	}
	if runSource == "schedule" && runRequiresPrecheck == 0 {
		return "", fmt.Errorf("%w: run was not created with a shell precheck gate", ErrConflict)
	}
	// Enforce trigger provenance and resolve live effective actor from the run and schedule rows.
	hasStarter := runStartedBy.Valid && strings.TrimSpace(runStartedBy.String) != ""
	rawStarter := strings.TrimSpace(runStartedBy.String)
	if runSource == "schedule" && hasStarter {
		return "", fmt.Errorf("%w: scheduled run cannot have a manual starter", ErrForbidden)
	}
	if runSource == "manual" && !hasStarter {
		return "", fmt.Errorf("%w: manual run requires a starter", ErrForbidden)
	}
	liveActor := ""
	if hasStarter {
		liveActor = rawStarter
	} else if liveSc.CreatedBy != nil {
		liveActor = strings.TrimSpace(*liveSc.CreatedBy)
	}
	if liveActor == "" {
		return "", fmt.Errorf("%w: schedule actor no longer exists", ErrForbidden)
	}
	actor = liveActor
	if runTriggerID.Valid && strings.TrimSpace(runTriggerID.String) != "" {
		triggerID = strings.TrimSpace(runTriggerID.String)
		var tz string
		if err := tx.QueryRowContext(ctx,
			`SELECT timezone FROM schedule_triggers WHERE id = ? AND schedule_id = ?`,
			triggerID, liveSc.ID).Scan(&tz); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return "", fmt.Errorf("%w: schedule trigger no longer exists", ErrConflict)
			}
			return "", err
		}
		triggerTZ = tz
	} else {
		triggerID = ""
		if triggerTZ == "" {
			triggerTZ = "UTC"
		}
	}
	livePlannedStr := ""
	if runPlanned.Valid && strings.TrimSpace(runPlanned.String) != "" {
		pt, perr := parseStrictTime(runPlanned.String)
		if perr != nil {
			return "", fmt.Errorf("%w: invalid run planned timestamp", ErrConflict)
		}
		livePlannedStr = linkTime(pt)
	} else if plannedAt != nil && !plannedAt.IsZero() {
		livePlannedStr = linkTime(*plannedAt)
	}

	var projStatus string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM projects WHERE id = ?`, liveSc.ProjectID).Scan(&projStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("%w: project not found", ErrConflict)
		}
		return "", err
	}
	if projStatus == string(models.ProjectArchived) {
		return "", fmt.Errorf("%w: project is archived", ErrConflict)
	}
	var memberRole string
	if err := tx.QueryRowContext(ctx, `SELECT role FROM members WHERE team_id = ? AND user_id = ?`, liveSc.TeamID, actor).Scan(&memberRole); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("%w: actor is no longer a member of the team", ErrForbidden)
		}
		return "", err
	}

	liveCmd := strings.TrimSpace(liveSc.PrecheckCmd)
	if !isShellPrecheckCmd(liveCmd) {
		return "", fmt.Errorf("%w: shell precheck command is cleared or no longer a shell command", ErrForbidden)
	}
	if liveSc.AgentID == nil || strings.TrimSpace(*liveSc.AgentID) == "" {
		return "", fmt.Errorf("%w: shell precheck requires an explicitly bound agent", ErrForbidden)
	}
	approvedAgent := strings.TrimSpace(liveSc.PrecheckAgentID)
	if approvedAgent == "" || approvedAgent != strings.TrimSpace(*liveSc.AgentID) {
		return "", fmt.Errorf("%w: shell precheck agent approval is missing or changed", ErrForbidden)
	}
	if strings.TrimSpace(liveSc.PrecheckRuntimeID) == "" || strings.TrimSpace(liveSc.PrecheckDaemonID) == "" || strings.TrimSpace(liveSc.PrecheckOwnerID) == "" {
		return "", fmt.Errorf("%w: shell precheck runtime approval is missing or invalidated", ErrForbidden)
	}
	policy := strings.TrimSpace(liveSc.PrecheckWorkdirPolicy)
	if policy != PrecheckPolicyRepo && policy != PrecheckPolicyScratch {
		return "", fmt.Errorf("%w: shell precheck working directory policy is invalid", ErrForbidden)
	}

	var agentID, userID string
	var runtimeIDNull, rtStatusNull, daemonIDNull sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT a.id, a.user_id, a.runtime_id, r.status, r.daemon_id
		   FROM agents a LEFT JOIN runtimes r ON r.id = a.runtime_id
		  WHERE a.id = ? AND a.team_id = ? AND a.archived_at IS NULL`, approvedAgent, liveSc.TeamID).
		Scan(&agentID, &userID, &runtimeIDNull, &rtStatusNull, &daemonIDNull)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrInvalidScheduleAgent
	}
	if err != nil {
		return "", err
	}
	runtimeID := strings.TrimSpace(runtimeIDNull.String)
	daemonID := strings.TrimSpace(daemonIDNull.String)
	rtStatus := strings.TrimSpace(rtStatusNull.String)
	if runtimeID == "" || daemonID == "" {
		return "", ErrNoOnlineRuntime
	}
	if runtimeID != strings.TrimSpace(liveSc.PrecheckRuntimeID) || daemonID != strings.TrimSpace(liveSc.PrecheckDaemonID) || userID != strings.TrimSpace(liveSc.PrecheckOwnerID) {
		return "", fmt.Errorf("%w: shell precheck runtime or daemon changed since approval", ErrForbidden)
	}
	if rtStatus != "online" {
		return "", ErrNoOnlineRuntime
	}

	var root sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT root FROM project_repos WHERE project_id = ? AND user_id = ? AND daemon_id = ?`,
		liveSc.ProjectID, userID, daemonID).Scan(&root)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	workDir := strings.TrimSpace(root.String)
	scratch := false
	switch policy {
	case PrecheckPolicyRepo:
		if strings.TrimSpace(liveSc.PrecheckRepo) == "" || workDir != strings.TrimSpace(liveSc.PrecheckRepo) {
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

	timeoutSec := liveSc.PrecheckTimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = 30
	}
	deadline := now.UTC().Add(time.Duration(timeoutSec) * time.Second)
	deadlineStr := linkTime(deadline)

	initState := ""
	if liveSc.InitialStateID != nil {
		initState = strings.TrimSpace(*liveSc.InitialStateID)
	}
	snap := PrecheckSnapshot{
		ScheduleID:       liveSc.ID,
		ScheduleRevision: liveSc.Revision,
		Name:             liveSc.Name,
		Mode:             liveSc.Mode,
		Instructions:     liveSc.Instructions,
		TitleTemplate:    liveSc.TitleTemplate,
		InitialStateID:   initState,
		RunsIn:           liveSc.RunsIn,
		ResultsTo:        liveSc.ResultsTo,
		TriggerID:        triggerID,
		TriggerTimezone:  triggerTZ,
		PlannedAt:        livePlannedStr,
		Source:           runSource,
		HasStarter:       hasStarter,
		StartedBy:        rawStarter,
		Actor:            actor,
		PrecheckCmd:      liveCmd,
		AgentID:          approvedAgent,
		RuntimeID:        runtimeID,
		DaemonID:         daemonID,
		OwnerID:          userID,
		Repo:             workDir,
		WorkdirPolicy:    policy,
		DeadlineAt:       deadlineStr,
	}
	snapBytes, err := json.Marshal(snap)
	if err != nil {
		return "", err
	}

	payloadBytes, err := json.Marshal(jobPayload{
		Script:     liveCmd,
		TimeoutSec: timeoutSec,
		DeadlineAt: deadlineStr,
		IsPrecheck: true,
		Scratch:    scratch,
	})
	if err != nil {
		return "", err
	}
	jobID := newID()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, work_dir, kind, project_id, payload, deadline_at, created_at)
		 VALUES (?, ?, ?, ?, 'queued', '', ?, 'exec', ?, ?, ?, ?)`,
		jobID, userID, agentID, runtimeID, nullIfEmpty(workDir), liveSc.ProjectID, string(payloadBytes), deadlineStr, nowStr()); err != nil {
		return "", err
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE schedule_runs
		    SET precheck_job_id = ?, precheck_deadline_at = ?, precheck_snapshot = ?
		  WHERE id = ? AND schedule_id = ? AND status = 'pending' AND (precheck_job_id IS NULL OR TRIM(precheck_job_id) = '')`,
		jobID, deadlineStr, string(snapBytes), runID, liveSc.ID)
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

// verifyPrecheckInTx performs fail-closed verification of a precheck-gated run
// inside the exact write transaction that commits the schedule body. Any
// missing/malformed snapshot, invalid/zero timestamp, mismatched job/run
// deadline, run context drift, late completion, or live schedule/project/member/
// runtime/trigger drift returns *PrecheckInvalidatedError.
func verifyPrecheckInTx(ctx context.Context, tx *sql.Tx, scheduleID, runID, expectedJobID string) (*models.Schedule, *PrecheckSnapshot, *VerifiedRunContext, error) {
	var runScheduleID, runStatus, runSource, snapRaw string
	var runExpectedRev, runRequiresPrecheck int
	var jobIDNull, deadlineNull, triggerIDNull, plannedNull, startedByNull sql.NullString
	err := tx.QueryRowContext(ctx,
		`SELECT schedule_id, status, source, trigger_id, planned_at, started_by,
		        expected_revision, requires_precheck,
		        precheck_job_id, precheck_deadline_at, precheck_snapshot
		   FROM schedule_runs WHERE id = ?`, runID).
		Scan(&runScheduleID, &runStatus, &runSource, &triggerIDNull, &plannedNull, &startedByNull,
			&runExpectedRev, &runRequiresPrecheck,
			&jobIDNull, &deadlineNull, &snapRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, nil, err
	}
	if runScheduleID != scheduleID {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: run does not belong to schedule"}
	}
	if runStatus != models.RunPending {
		return nil, nil, nil, ErrScheduleRunAlreadySettled
	}
	jobID := strings.TrimSpace(jobIDNull.String)
	if expectedJobID != "" && jobID != expectedJobID {
		return nil, nil, nil, ErrScheduleRunAlreadySettled
	}
	if runExpectedRev <= 0 || (runSource == "schedule" && runRequiresPrecheck == 0) {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: run metadata is incomplete"}
	}
	if jobID == "" {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: missing precheck job"}
	}
	if strings.TrimSpace(snapRaw) == "" {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: missing execution snapshot"}
	}
	var snap PrecheckSnapshot
	if err := json.Unmarshal([]byte(snapRaw), &snap); err != nil {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: invalid execution snapshot"}
	}
	if snap.ScheduleID != scheduleID || snap.ScheduleRevision <= 0 || snap.Actor == "" ||
		snap.Source == "" ||
		snap.PrecheckCmd == "" || snap.AgentID == "" || snap.RuntimeID == "" ||
		snap.DaemonID == "" || snap.OwnerID == "" || snap.WorkdirPolicy == "" || snap.DeadlineAt == "" {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: incomplete execution snapshot"}
	}
	runDeadline, derr := parseStrictTime(deadlineNull.String)
	snapDeadline, sderr := parseStrictTime(snap.DeadlineAt)
	if derr != nil || sderr != nil || !runDeadline.Equal(snapDeadline) {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: missing or invalid deadline"}
	}

	var jobStatus string
	var completedNull, jobDeadlineNull sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT status, completed_at, deadline_at FROM agent_tasks WHERE id = ?`, jobID).
		Scan(&jobStatus, &completedNull, &jobDeadlineNull)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: precheck job not found"}
	}
	if err != nil {
		return nil, nil, nil, err
	}
	if jobStatus != "completed" {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: job is not completed"}
	}
	jobDeadline, jderr := parseStrictTime(jobDeadlineNull.String)
	if jderr != nil || !jobDeadline.Equal(runDeadline) {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: missing or mismatched job deadline"}
	}
	completedAt, cerr := parseStrictTime(completedNull.String)
	if cerr != nil {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: missing or invalid completion timestamp"}
	}
	if completedAt.After(snapDeadline) {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: timed out (completed after deadline)"}
	}

	liveSc, err := scanSchedule(tx.QueryRowContext(ctx, scheduleSelect+` WHERE id = ?`, scheduleID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: schedule not found"}
	}
	if err != nil {
		return nil, nil, nil, err
	}
	if liveSc.Status != models.ScheduleActive {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "schedule is no longer active"}
	}
	var projStatus string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM projects WHERE id = ?`, liveSc.ProjectID).Scan(&projStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, nil, &PrecheckInvalidatedError{Reason: "the project is archived"}
		}
		return nil, nil, nil, err
	}
	if projStatus == string(models.ProjectArchived) {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "the project is archived"}
	}

	// Verify run trigger, planned time, and live actor against the snapshot.
	liveTriggerID := strings.TrimSpace(triggerIDNull.String)
	if liveTriggerID != snap.TriggerID {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: run trigger changed while precheck was running"}
	}
	var verifiedPlanned *time.Time
	hasRunPlanned := plannedNull.Valid && strings.TrimSpace(plannedNull.String) != ""
	hasSnapPlanned := strings.TrimSpace(snap.PlannedAt) != ""
	if runSource == "schedule" && (!hasRunPlanned || !hasSnapPlanned) {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: missing planned time"}
	}
	if hasRunPlanned || hasSnapPlanned {
		rp, rperr := parseStrictTime(plannedNull.String)
		sp, sperr := parseStrictTime(snap.PlannedAt)
		if rperr != nil || sperr != nil || !rp.Equal(sp) {
			return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: run planned time changed while precheck was running"}
		}
		verifiedPlanned = &rp
	}

	liveHasStarter := startedByNull.Valid && strings.TrimSpace(startedByNull.String) != ""
	liveRawStarter := strings.TrimSpace(startedByNull.String)
	if runSource != snap.Source {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: run source changed while precheck was running"}
	}
	if runSource == "schedule" && liveHasStarter {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: scheduled run cannot have a manual starter"}
	}
	if runSource == "manual" && !liveHasStarter {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: manual run missing starter"}
	}
	if liveHasStarter != snap.HasStarter || liveRawStarter != snap.StartedBy {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: run starter changed while precheck was running"}
	}

	liveActor := ""
	manual := runSource == "manual" && liveHasStarter
	if liveHasStarter {
		liveActor = liveRawStarter
	} else if liveSc.CreatedBy != nil {
		liveActor = strings.TrimSpace(*liveSc.CreatedBy)
	}
	if liveActor == "" || liveActor != snap.Actor {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: run actor changed while precheck was running"}
	}
	var role string
	if err := tx.QueryRowContext(ctx, `SELECT role FROM members WHERE team_id = ? AND user_id = ?`, liveSc.TeamID, liveActor).Scan(&role); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, nil, &PrecheckInvalidatedError{Reason: "the creator of the schedule is no longer a member of the team"}
		}
		return nil, nil, nil, err
	}

	curAgent := ""
	if liveSc.AgentID != nil {
		curAgent = strings.TrimSpace(*liveSc.AgentID)
	}
	curInitState := ""
	if liveSc.InitialStateID != nil {
		curInitState = strings.TrimSpace(*liveSc.InitialStateID)
	}
	if liveSc.Revision != runExpectedRev ||
		liveSc.Revision != snap.ScheduleRevision ||
		liveSc.Name != snap.Name ||
		liveSc.Mode != snap.Mode ||
		liveSc.Instructions != snap.Instructions ||
		liveSc.TitleTemplate != snap.TitleTemplate ||
		curInitState != snap.InitialStateID ||
		liveSc.RunsIn != snap.RunsIn ||
		liveSc.ResultsTo != snap.ResultsTo ||
		strings.TrimSpace(liveSc.PrecheckCmd) != snap.PrecheckCmd ||
		curAgent != snap.AgentID ||
		strings.TrimSpace(liveSc.PrecheckAgentID) != snap.AgentID ||
		strings.TrimSpace(liveSc.PrecheckRuntimeID) != snap.RuntimeID ||
		strings.TrimSpace(liveSc.PrecheckDaemonID) != snap.DaemonID ||
		strings.TrimSpace(liveSc.PrecheckOwnerID) != snap.OwnerID ||
		strings.TrimSpace(liveSc.PrecheckRepo) != snap.Repo ||
		strings.TrimSpace(liveSc.PrecheckWorkdirPolicy) != snap.WorkdirPolicy {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: schedule or runtime approval changed while precheck was running"}
	}

	rtID, daemonID, ownerID, repoRoot, policy, berr := agentRuntimeBindingTx(ctx, tx, liveSc.TeamID, liveSc.ProjectID, snap.AgentID)
	if berr != nil {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: approved runtime is no longer available"}
	}
	if rtID != snap.RuntimeID || daemonID != snap.DaemonID || ownerID != snap.OwnerID || repoRoot != snap.Repo || policy != snap.WorkdirPolicy {
		return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: runtime binding changed while precheck was running"}
	}

	tz := snap.TriggerTimezone
	if tz == "" {
		tz = "UTC"
	}
	if snap.TriggerID != "" {
		var liveTZ string
		if err := tx.QueryRowContext(ctx,
			`SELECT timezone FROM schedule_triggers WHERE id = ? AND schedule_id = ?`,
			snap.TriggerID, scheduleID).Scan(&liveTZ); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: trigger changed while precheck was running"}
			}
			return nil, nil, nil, err
		}
		if liveTZ != snap.TriggerTimezone {
			return nil, nil, nil, &PrecheckInvalidatedError{Reason: "precheck: trigger timezone changed while precheck was running"}
		}
		tz = liveTZ
	}
	runCtx := &VerifiedRunContext{
		RunID:           runID,
		ScheduleID:      scheduleID,
		Source:          runSource,
		TriggerID:       liveTriggerID,
		TriggerTimezone: tz,
		PlannedAt:       verifiedPlanned,
		Actor:           liveActor,
		Manual:          manual,
	}
	return liveSc, &snap, runCtx, nil
}

// verifyUnlinkedRunInTx verifies a non-precheck run inside the effect
// transaction, refusing shell-gated runs or schedule-triggered runs whose
// schedule was paused, modified, or linked by a concurrent reconciler.
func verifyUnlinkedRunInTx(ctx context.Context, tx *sql.Tx, scheduleID, runID string) (*models.Schedule, *VerifiedRunContext, error) {
	var runScheduleID, runStatus, runSource string
	var runExpectedRev, runRequiresPrecheck int
	var jobIDNull, triggerIDNull, plannedNull, startedByNull sql.NullString
	err := tx.QueryRowContext(ctx,
		`SELECT schedule_id, status, source, trigger_id, planned_at, started_by,
		        expected_revision, requires_precheck, precheck_job_id
		   FROM schedule_runs WHERE id = ?`, runID).
		Scan(&runScheduleID, &runStatus, &runSource, &triggerIDNull, &plannedNull, &startedByNull,
			&runExpectedRev, &runRequiresPrecheck, &jobIDNull)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	if runScheduleID != scheduleID {
		return nil, nil, &PrecheckInvalidatedError{Reason: "schedule run does not belong to schedule"}
	}
	if runStatus != models.RunPending || strings.TrimSpace(jobIDNull.String) != "" {
		return nil, nil, ErrScheduleRunAlreadySettled
	}
	liveSc, err := scanSchedule(tx.QueryRowContext(ctx, scheduleSelect+` WHERE id = ?`, scheduleID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, &PrecheckInvalidatedError{Reason: "schedule not found"}
	}
	if err != nil {
		return nil, nil, err
	}
	if runSource == "schedule" {
		if startedByNull.Valid && strings.TrimSpace(startedByNull.String) != "" {
			return nil, nil, &PrecheckInvalidatedError{Reason: "scheduled run cannot have a manual starter"}
		}
		if runRequiresPrecheck != 0 || isShellPrecheckCmd(liveSc.PrecheckCmd) {
			return nil, nil, &PrecheckInvalidatedError{Reason: "schedule run requires a shell precheck"}
		}
		if liveSc.Status != models.ScheduleActive {
			return nil, nil, &PrecheckInvalidatedError{Reason: "schedule is no longer active"}
		}
		if runExpectedRev <= 0 || liveSc.Revision != runExpectedRev {
			return nil, nil, &PrecheckInvalidatedError{Reason: "schedule changed before run started"}
		}
	}
	var projStatus string
	if err := tx.QueryRowContext(ctx, `SELECT status FROM projects WHERE id = ?`, liveSc.ProjectID).Scan(&projStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, &PrecheckInvalidatedError{Reason: "the project is archived"}
		}
		return nil, nil, err
	}
	if projStatus == string(models.ProjectArchived) {
		return nil, nil, &PrecheckInvalidatedError{Reason: "the project is archived"}
	}
	liveActor := ""
	manual := false
	if startedByNull.Valid && strings.TrimSpace(startedByNull.String) != "" {
		liveActor = strings.TrimSpace(startedByNull.String)
		manual = true
	} else if liveSc.CreatedBy != nil {
		liveActor = strings.TrimSpace(*liveSc.CreatedBy)
	}
	if liveActor == "" {
		return nil, nil, &PrecheckInvalidatedError{Reason: "the creator of the schedule no longer exists"}
	}
	var role string
	if err := tx.QueryRowContext(ctx, `SELECT role FROM members WHERE team_id = ? AND user_id = ?`, liveSc.TeamID, liveActor).Scan(&role); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, &PrecheckInvalidatedError{Reason: "the creator of the schedule is no longer a member of the team"}
		}
		return nil, nil, err
	}
	tz := "UTC"
	liveTriggerID := strings.TrimSpace(triggerIDNull.String)
	if liveTriggerID != "" {
		var liveTZ string
		if err := tx.QueryRowContext(ctx,
			`SELECT timezone FROM schedule_triggers WHERE id = ? AND schedule_id = ?`,
			liveTriggerID, scheduleID).Scan(&liveTZ); err == nil && liveTZ != "" {
			tz = liveTZ
		}
	} else {
		var firstTZ string
		if err := tx.QueryRowContext(ctx,
			`SELECT timezone FROM schedule_triggers WHERE schedule_id = ? ORDER BY created_at LIMIT 1`,
			scheduleID).Scan(&firstTZ); err == nil && firstTZ != "" {
			tz = firstTZ
		}
	}
	var verifiedPlanned *time.Time
	if plannedNull.Valid && strings.TrimSpace(plannedNull.String) != "" {
		if pt, perr := parseStrictTime(plannedNull.String); perr == nil {
			verifiedPlanned = &pt
		}
	}
	return liveSc, &VerifiedRunContext{
		RunID:           runID,
		ScheduleID:      scheduleID,
		Source:          runSource,
		TriggerID:       liveTriggerID,
		TriggerTimezone: tz,
		PlannedAt:       verifiedPlanned,
		Actor:           liveActor,
		Manual:          manual,
	}, nil
}

// CompleteScheduleRunWithTask creates the run's task (idempotently keyed by
// schedule_run_id) and marks the schedule_runs row running inside a single
// atomic write transaction. Both precheck-gated and unlinked runs are verified
// inside this transaction, and task fields are constructed strictly from the
// verified live rows.
func (s *Store) CompleteScheduleRunWithTask(
	ctx context.Context,
	scheduleID, runID, expectedJobID string,
	verifyPrecheck bool,
	buildInput func(sc *models.Schedule, runCtx *VerifiedRunContext) TaskInput,
) (taskID string, streak int, err error) {
	tx, err := s.beginTaskWrite(ctx)
	if err != nil {
		return "", 0, err
	}
	defer tx.Rollback()

	var sc *models.Schedule
	var runCtx *VerifiedRunContext
	if verifyPrecheck {
		sc, _, runCtx, err = verifyPrecheckInTx(ctx, tx, scheduleID, runID, expectedJobID)
	} else {
		sc, runCtx, err = verifyUnlinkedRunInTx(ctx, tx, scheduleID, runID)
	}
	if err != nil {
		return "", 0, err
	}
	in := buildInput(sc, runCtx)
	in.StateID = sc.InitialStateID
	in.ProjectID = &sc.ProjectID
	in.CreatedBy = runCtx.Actor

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
		var completedAt any
		if stateRefVal.category.Terminal() {
			completedAt = now
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO tasks (id, team_id, number, identifier, title, description, done_means, waiting_note, status, state_id, priority, project_id, position, schedule_run_id, created_at, updated_at, completed_at, created_by)
			 VALUES (?, ?, ?, ?, ?, ?, '', '', ?, ?, 0, ?, ?, ?, ?, ?, ?, ?)`,
			taskID, sc.TeamID, number, fmt.Sprintf("%s-%d", projKey, number), in.Title, in.Description,
			string(stateRefVal.category), stateRefVal.id, sc.ProjectID, pos, runID, now, now, completedAt, nullIfEmpty(in.CreatedBy)); err != nil {
			return "", 0, err
		}
	} else if err != nil {
		return "", 0, err
	}

	nowTS := linkTime(time.Now())
	var res sql.Result
	if verifyPrecheck && expectedJobID != "" {
		res, err = tx.ExecContext(ctx,
			`UPDATE schedule_runs SET status = ?, task_id = ?, reason = '', completed_at = NULL
			  WHERE id = ? AND status = 'pending' AND precheck_job_id = ?`,
			models.RunRunning, taskID, runID, expectedJobID)
	} else {
		res, err = tx.ExecContext(ctx,
			`UPDATE schedule_runs SET status = ?, task_id = ?, reason = '', completed_at = NULL
			  WHERE id = ? AND status = 'pending' AND (precheck_job_id IS NULL OR TRIM(precheck_job_id) = '')`,
			models.RunRunning, taskID, runID)
	}
	if err != nil {
		return "", 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", 0, ErrScheduleRunAlreadySettled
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
// row completed inside a single atomic write transaction. Both precheck-gated
// and unlinked runs are verified inside this transaction, and wake payloads
// are built strictly from the verified live rows.
func (s *Store) CompleteScheduleRunWithBotWake(
	ctx context.Context,
	scheduleID, runID, expectedJobID string,
	verifyPrecheck bool,
	buildWake func(sc *models.Schedule, runCtx *VerifiedRunContext) (topicTitle string, ev engine.Event, createTopicChat bool, chatResultsTo string),
) (chatID string, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	var sc *models.Schedule
	var runCtx *VerifiedRunContext
	if verifyPrecheck {
		sc, _, runCtx, err = verifyPrecheckInTx(ctx, tx, scheduleID, runID, expectedJobID)
	} else {
		sc, runCtx, err = verifyUnlinkedRunInTx(ctx, tx, scheduleID, runID)
	}
	if err != nil {
		return "", err
	}
	var botAgent sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT bot_agent_id FROM projects WHERE id = ?`, sc.ProjectID).Scan(&botAgent); err != nil {
		return "", err
	}
	if !botAgent.Valid || strings.TrimSpace(botAgent.String) == "" {
		return "", fmt.Errorf("%w: the project has no bot", ErrInvalid)
	}
	topicTitle, ev, createTopicChat, chatResultsTo := buildWake(sc, runCtx)
	actor := runCtx.Actor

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
	var res sql.Result
	if verifyPrecheck && expectedJobID != "" {
		res, err = tx.ExecContext(ctx,
			`UPDATE schedule_runs SET status = ?, task_id = NULL, reason = '', completed_at = ?
			  WHERE id = ? AND status = 'pending' AND precheck_job_id = ?`,
			models.RunCompleted, nowTS, runID, expectedJobID)
	} else {
		res, err = tx.ExecContext(ctx,
			`UPDATE schedule_runs SET status = ?, task_id = NULL, reason = '', completed_at = ?
			  WHERE id = ? AND status = 'pending' AND (precheck_job_id IS NULL OR TRIM(precheck_job_id) = '')`,
			models.RunCompleted, nowTS, runID)
	}
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrScheduleRunAlreadySettled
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
