package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
)

// TaskInput carries fields for creating a task.
type TaskInput struct {
	ViaBot      bool
	ChoiceBy    string
	Part        int
	SourceText  string
	SourceSeq   int64
	Title       string
	Description string
	DoneMeans   string
	WaitingNote string
	Status      models.TaskStatus
	StateID     *string // a state of the project; wins over Status
	Priority    models.Priority
	ProjectID       *string
	ParentID        *string // the task that this task is a sub-task of
	AssigneeID       *string
	AssigneeAgentID  *string
	DirectAgentArmed *bool
	CloseOnMerge     *bool
	Estimate        *int
	DueDate     *string
	LabelIDs    []string
	CreatedBy   string // the user who creates the task
}

// TaskFilter expresses the list/board query. Empty slices/nil mean "no
// constraint on this dimension".
type TaskFilter struct {
	Owner      OwnerScope // An owner searches its task and direct children.
	Statuses   []models.TaskStatus
	Priorities []models.Priority
	ProjectID  *string // filter to a specific project
	ParentID   *string // only the sub-tasks of this task
	NoProject       bool // only tasks with no project (mutually exclusive w/ ProjectID)
	AssigneeID      *string
	AssigneeAgentID *string
	LabelIDs        []string // tasks having ANY of these labels
	Search     string   // substring match on title/identifier
	SortBy     string   // position | created | updated | priority | title
	SortDir    string   // asc | desc
	Limit      int
	Offset     int
}

// CreateTask adds a task to the team. The project and the parent of the
// task are of the same team. The bool is false on a replay.
func (s *Store) CreateTask(ctx context.Context, teamID string, in TaskInput) (*models.Task, bool, error) {
	if in.SourceSeq != 0 && (!in.ViaBot || in.ProjectID == nil || *in.ProjectID == "" || in.ParentID != nil) {
		return nil, false, ErrForbidden
	}
	if in.Status == "" {
		in.Status = models.StatusBacklog
	}
	tx, err := s.beginTaskWrite(ctx)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()

	var number int
	var identifier string
	var stateID any
	if in.ProjectID != nil && *in.ProjectID != "" {
		var key string
		if err := tx.QueryRowContext(ctx, `SELECT key FROM projects WHERE id = ? AND team_id = ?`, *in.ProjectID, teamID).Scan(&key); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, false, fmt.Errorf("%w: project", ErrNotFound)
			}
			return nil, false, err
		}
		if in.ViaBot && in.ParentID == nil {
			existing, err := prepareDraft(ctx, tx, &in)
			if err != nil {
				return nil, false, err
			}
			if existing != "" {
				tx.Rollback()
				task, err := s.GetTask(ctx, existing)
				if err == nil && (task.ProjectID == nil || *task.ProjectID != *in.ProjectID) {
					return nil, false, ErrNotFound
				}
				return task, false, err
			}
		}
		if in.SourceSeq != 0 && in.ChoiceBy == "" {
			if _, err := tx.ExecContext(ctx, "SAVEPOINT draft_creation"); err != nil {
				return nil, false, err
			}
		}
		number, err = s.nextTaskNumber(ctx, tx, *in.ProjectID)
		if err != nil {
			return nil, false, err
		}
		identifier = fmt.Sprintf("%s-%d", key, number)

		// A task of a project is always in one of the project's states.
		var st *stateRef
		if in.StateID != nil && *in.StateID != "" {
			st, err = stateByID(ctx, tx, *in.ProjectID, *in.StateID)
		} else {
			st, err = firstStateOf(ctx, tx, *in.ProjectID, in.Status)
		}
		if err != nil {
			return nil, false, err
		}
		stateID, in.Status = st.id, st.category
	} else {
		// Inbox tasks (no project) get a TASK-N sequence of the team.
		if err := tx.QueryRowContext(ctx,
			`SELECT COALESCE(MAX(number), 0) + 1 FROM tasks WHERE project_id IS NULL AND team_id = ?`, teamID).Scan(&number); err != nil {
			return nil, false, err
		}
		identifier = fmt.Sprintf("TASK-%d", number)
	}

	if in.ParentID != nil {
		var n int
		if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE id = ? AND team_id = ?`, *in.ParentID, teamID).Scan(&n); err != nil {
			return nil, false, err
		}
		if n == 0 {
			return nil, false, fmt.Errorf("%w: parent task", ErrNotFound)
		}
	}

	id := newID()
	now := nowStr()
	// New tasks sort to the top of their status column.
	pos := nowPosition()
	var completedAt, waitingSince any
	if in.Status.Terminal() {
		completedAt = now
	}
	in.DoneMeans = strings.TrimSpace(in.DoneMeans)
	in.WaitingNote = strings.TrimSpace(in.WaitingNote)
	if in.WaitingNote != "" && !in.Status.Terminal() {
		waitingSince = now
	}
	directArmed := 0
	isDirectTriggerStatus := in.Status == models.StatusTodo || in.Status == models.StatusInProgress
	if in.AssigneeAgentID != nil && strings.TrimSpace(*in.AssigneeAgentID) != "" && isDirectTriggerStatus {
		if in.DirectAgentArmed != nil {
			if *in.DirectAgentArmed {
				directArmed = 1
			}
		} else {
			pid := ""
			if in.ProjectID != nil {
				pid = *in.ProjectID
			}
			usesDirect, err := projectUsesDirectExecutionTx(ctx, tx, pid)
			if err != nil {
				return nil, false, err
			}
			if usesDirect {
				directArmed = 1
			}
		}
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO tasks (id, team_id, number, identifier, title, description, done_means, waiting_note, waiting_since, status, state_id, priority, project_id, assignee_id, assignee_agent_id, direct_agent_armed, close_on_merge, estimate, due_date, position, created_at, updated_at, completed_at, parent_id, created_by)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, teamID, number, identifier, in.Title, in.Description, in.DoneMeans, in.WaitingNote, waitingSince, string(in.Status), stateID, int(in.Priority),
		nullStr(in.ProjectID), nullStr(in.AssigneeID), nullStr(in.AssigneeAgentID), directArmed, nullBoolInt(in.CloseOnMerge), nullInt(in.Estimate), nullStr(in.DueDate),
		pos, now, now, completedAt, nullStr(in.ParentID), nullIfEmpty(in.CreatedBy))
	if err != nil {
		return nil, false, err
	}
	if err := setTaskLabelsTx(ctx, tx, id, in.LabelIDs); err != nil {
		return nil, false, err
	}
	if in.SourceSeq != 0 {
		if err := recordDraft(ctx, tx, in, id, identifier); err != nil {
			// A failed sender selection must leave its pending choices intact.
			if errors.Is(err, ErrDraftOwnerUnavailable) && in.ChoiceBy == "" {
				if saveErr := saveFailedDraft(ctx, tx, in); saveErr != nil {
					return nil, false, saveErr
				}
			}
			return nil, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	task, err := s.GetTask(ctx, id)
	return task, true, err
}

// GetTask returns a task by id, of any team. A handler finds the task of a
// request with TeamTask.
func (s *Store) GetTask(ctx context.Context, id string) (*models.Task, error) {
	return s.getTask(ctx, taskSelect+` WHERE t.id = ?`, id)
}

// TeamTask returns a task of the team by its id or its identifier (e.g.
// "ENG-12").
func (s *Store) TeamTask(ctx context.Context, teamID, idOrIdentifier string) (*models.Task, error) {
	return s.getTask(ctx, taskSelect+` WHERE t.team_id = ? AND (t.id = ? OR t.identifier = ? COLLATE NOCASE)
		ORDER BY t.id = ? DESC LIMIT 1`, teamID, idOrIdentifier, idOrIdentifier, idOrIdentifier)
}

// GetTaskByIdentifier resolves a task of the team by its human identifier
// (e.g. "ENG-12").
func (s *Store) GetTaskByIdentifier(ctx context.Context, teamID, identifier string) (*models.Task, error) {
	return s.getTask(ctx, taskSelect+` WHERE t.team_id = ? AND t.identifier = ? COLLATE NOCASE`, teamID, identifier)
}

func (s *Store) getTask(ctx context.Context, q string, args ...any) (*models.Task, error) {
	t, err := s.scanTask(s.db.QueryRowContext(ctx, q, args...))
	if err != nil {
		return nil, err
	}
	if err := s.attachLabels(ctx, []*models.Task{t}); err != nil {
		return nil, err
	}
	if err := s.attachPullRequests(ctx, []*models.Task{t}); err != nil {
		return nil, err
	}
	return t, nil
}

// ListTasks returns the tasks of the team that match the filter.
func (s *Store) ListTasks(ctx context.Context, teamID string, f TaskFilter) ([]models.Task, error) {
	where := []string{"t.team_id = ?"}
	args := []any{teamID}

	if f.Owner.TaskID != "" {
		where = append(where, "(t.id = ? OR (t.parent_id = ? AND t.project_id = ?))")
		args = append(args, f.Owner.TaskID, f.Owner.TaskID, f.Owner.ProjectID)
	}
	if len(f.Statuses) > 0 {
		ph := make([]string, len(f.Statuses))
		for i, st := range f.Statuses {
			ph[i] = "?"
			args = append(args, string(st))
		}
		where = append(where, "t.status IN ("+strings.Join(ph, ",")+")")
	}
	if len(f.Priorities) > 0 {
		ph := make([]string, len(f.Priorities))
		for i, p := range f.Priorities {
			ph[i] = "?"
			args = append(args, int(p))
		}
		where = append(where, "t.priority IN ("+strings.Join(ph, ",")+")")
	}
	if f.NoProject {
		where = append(where, "t.project_id IS NULL")
	} else if f.ProjectID != nil && *f.ProjectID != "" {
		where = append(where, "t.project_id = ?")
		args = append(args, *f.ProjectID)
	}
	if f.ParentID != nil && *f.ParentID != "" {
		where = append(where, "t.parent_id = ?")
		args = append(args, *f.ParentID)
	}
	if f.AssigneeID != nil && *f.AssigneeID != "" {
		where = append(where, "t.assignee_id = ?")
		args = append(args, *f.AssigneeID)
	}
	if f.AssigneeAgentID != nil && *f.AssigneeAgentID != "" {
		where = append(where, "t.assignee_agent_id = ?")
		args = append(args, *f.AssigneeAgentID)
	}
	if len(f.LabelIDs) > 0 {
		ph := make([]string, len(f.LabelIDs))
		for i, l := range f.LabelIDs {
			ph[i] = "?"
			args = append(args, l)
		}
		where = append(where, "t.id IN (SELECT task_id FROM task_labels WHERE label_id IN ("+strings.Join(ph, ",")+"))")
	}
	if s := strings.TrimSpace(f.Search); s != "" {
		where = append(where, "(t.title LIKE ? OR t.identifier LIKE ?)")
		like := "%" + s + "%"
		args = append(args, like, like)
	}

	q := taskSelect + " WHERE " + strings.Join(where, " AND ")
	q += " ORDER BY " + orderClause(f.SortBy, f.SortDir)
	if f.Limit > 0 {
		q += " LIMIT ?"
		args = append(args, f.Limit)
		if f.Offset > 0 {
			q += " OFFSET ?"
			args = append(args, f.Offset)
		}
	}

	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ptrs []*models.Task
	for rows.Next() {
		t, err := s.scanTaskRows(rows)
		if err != nil {
			return nil, err
		}
		ptrs = append(ptrs, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := s.attachPullRequests(ctx, ptrs); err != nil {
		return nil, err
	}
	if err := s.attachLabels(ctx, ptrs); err != nil {
		return nil, err
	}
	out := make([]models.Task, len(ptrs))
	for i, p := range ptrs {
		out[i] = *p
	}
	return out, nil
}

// VersionConflictError reports an optimistic-concurrency mismatch on a task update.
type VersionConflictError struct {
	CurrentVersion int64
}

func (e *VersionConflictError) Error() string {
	return fmt.Sprintf("task version conflict (current version is %d)", e.CurrentVersion)
}

// UpdateTaskOpts carries optional preconditions for UpdateTaskWithOpts.
// CloseBlockersError is returned when a terminal transition is attempted while
// open work (PRs, active jobs, active workflow runs, wakeups, or event waits)
// remains and force close was not requested.
type CloseBlockersError struct {
	Blockers []string
}

func (e *CloseBlockersError) Error() string {
	return "cannot close task with open blockers; pass force=true and closeReason to override"
}

type UpdateTaskOpts struct {
	ExpectedVersion    *int64
	CheckCloseBlockers bool
	ForceClose         bool
	CloseReason        string
	ExcludeJobID       string
	// CheckBindAgent, when non-nil, is enforced atomically inside the write
	// transaction against fresh row state whenever the update assigns an agent,
	// changes projectId on an assigned task, or activates a direct-agent task
	// into todo/in_progress.
	CheckBindAgent func(agent *models.Agent) error
}

// UpdateTask applies the provided column map. When status transitions into or
// out of a terminal state, completed_at is maintained automatically. The
// state rules keep state_id and status in agreement, see applyStateRules.
// The second result identifies the channel changed by a committed Draft move.
func (s *Store) UpdateTask(ctx context.Context, id, actor string, fields map[string]any, labelIDs *[]string) (*models.Task, string, error) {
	return s.UpdateTaskWithOpts(ctx, id, actor, fields, labelIDs, UpdateTaskOpts{})
}

// UpdateTaskWithOpts is UpdateTask with optimistic-concurrency checking,
// transactional close-guard evaluation, and wait-state tracking.
func (s *Store) UpdateTaskWithOpts(ctx context.Context, id, actor string, fields map[string]any, labelIDs *[]string, opts UpdateTaskOpts) (*models.Task, string, error) {
	owner, _ := ctx.Value(ownerWriteKey{}).(OwnerScope)
	tx, err := s.beginTaskWrite(ctx)
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback()

	var curVersion int64
	var curTeamID, curStatus, curWaitingNote string
	var curProjectID, curAssigneeAgent sql.NullString
	var curDirectArmedInt int
	if err := tx.QueryRowContext(ctx,
		`SELECT version, team_id, status, waiting_note, project_id, assignee_agent_id, direct_agent_armed FROM tasks WHERE id = ?`, id).
		Scan(&curVersion, &curTeamID, &curStatus, &curWaitingNote, &curProjectID, &curAssigneeAgent, &curDirectArmedInt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, "", ErrNotFound
		}
		return nil, "", err
	}
	if opts.ExpectedVersion != nil && curVersion != *opts.ExpectedVersion {
		return nil, "", &VersionConflictError{CurrentVersion: curVersion}
	}
	curDirectArmed := curDirectArmedInt != 0
	_, hasStatusOrStateInput := fields["status"]
	if !hasStatusOrStateInput {
		_, hasStatusOrStateInput = fields["state_id"]
	}

	childStart := owner.TaskID != "" && owner.TaskID != id
	if childStart && (labelIDs != nil || len(fields) != 1 || (fields["state_id"] == nil && fields["status"] == nil)) {
		return nil, "", ErrForbidden
	}
	rawAgentField, hasAgentField := fields["assignee_agent_id"]
	effectiveAgent := curAssigneeAgent.String
	if hasAgentField {
		if rawAgentField == nil {
			effectiveAgent = ""
		} else {
			effectiveAgent = strings.TrimSpace(fmt.Sprint(rawAgentField))
		}
	}
	projectChanged, oldProjectID, newProjectID, taskIdentifier, err := applyStateRules(ctx, tx, id, fields, owner)
	if err != nil {
		return nil, "", err
	}
	newStatus := models.TaskStatus(curStatus)
	if v, ok := fields["status"]; ok {
		newStatus = models.TaskStatus(fmt.Sprint(v))
	}
	isDirectTrigger := func(st models.TaskStatus) bool {
		return st == models.StatusTodo || st == models.StatusInProgress
	}
	curUsesDirect, err := projectUsesDirectExecutionTx(ctx, tx, curProjectID.String)
	if err != nil {
		return nil, "", err
	}
	newUsesDirect := curUsesDirect
	if projectChanged {
		newUsesDirect, err = projectUsesDirectExecutionTx(ctx, tx, newProjectID)
		if err != nil {
			return nil, "", err
		}
	}
	wasInDirectTrigger := curUsesDirect && isDirectTrigger(models.TaskStatus(curStatus))
	nowInDirectTrigger := newUsesDirect && isDirectTrigger(newStatus)

	if effectiveAgent == "" {
		fields["direct_agent_armed"] = 0
	} else {
		agentChanged := hasAgentField && effectiveAgent != curAssigneeAgent.String
		explicitReArm := hasAgentField && !curDirectArmed && nowInDirectTrigger
		enteringDirectTrigger := nowInDirectTrigger && (!wasInDirectTrigger || !curDirectArmed) && (projectChanged || hasStatusOrStateInput || hasAgentField)

		if agentChanged || projectChanged || enteringDirectTrigger || explicitReArm {
			if opts.CheckBindAgent != nil {
				ag, aerr := scanAgent(tx.QueryRowContext(ctx, agentSelect+` WHERE a.team_id = ? AND a.id = ?`, curTeamID, effectiveAgent).Scan)
				if agentChanged {
					if errors.Is(aerr, sql.ErrNoRows) {
						return nil, "", fmt.Errorf("%w: the assigned agent does not exist in this team", ErrInvalid)
					}
					if aerr != nil {
						return nil, "", aerr
					}
					if ag.ArchivedAt != nil {
						return nil, "", fmt.Errorf("%w: the assigned agent is archived", ErrInvalid)
					}
					if berr := opts.CheckBindAgent(&ag); berr != nil {
						return nil, "", berr
					}
				} else {
					if errors.Is(aerr, sql.ErrNoRows) {
						return nil, "", ErrForbidden
					}
					if aerr != nil {
						return nil, "", aerr
					}
					if berr := opts.CheckBindAgent(&ag); berr != nil {
						return nil, "", berr
					}
					if ag.ArchivedAt != nil {
						return nil, "", fmt.Errorf("%w: the assigned agent is archived", ErrInvalid)
					}
				}
			}
			if nowInDirectTrigger {
				fields["direct_agent_armed"] = 1
			} else {
				fields["direct_agent_armed"] = 0
			}
		} else if !nowInDirectTrigger {
			fields["direct_agent_armed"] = 0
		}
	}
	if childStart {
		var eligible bool
		err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM tasks
            WHERE id=? AND parent_id=? AND project_id=? AND status='backlog')`, id, owner.TaskID, owner.ProjectID).Scan(&eligible)
		if err != nil {
			return nil, "", err
		}
		if !eligible || fields["status"] != string(models.StatusTodo) {
			return nil, "", ErrForbidden
		}
	}
	channel, err := checkDraftMove(ctx, tx, id, actor, fields)
	if err != nil {
		return nil, "", err
	}
	now := nowStr()
	if rawNote, hasWait := fields["waiting_note"]; hasWait {
		note := strings.TrimSpace(fmt.Sprint(rawNote))
		fields["waiting_note"] = note
		if note == "" {
			fields["waiting_since"] = nil
			fields["waiting_checked_at"] = nil
		} else if curWaitingNote == "" {
			fields["waiting_since"] = now
			fields["waiting_checked_at"] = nil
		}
	}
	if newStatus, ok := fields["status"]; ok {
		st := models.TaskStatus(fmt.Sprint(newStatus))
		if st.Terminal() {
			// Enforce close guard atomically inside the write transaction for
			// every open -> terminal transition when CheckCloseBlockers is enabled.
			if opts.CheckCloseBlockers && !models.TaskStatus(curStatus).Terminal() {
				blockers, berr := taskCloseBlockersTx(ctx, tx, id, opts.ExcludeJobID)
				if berr != nil {
					return nil, "", berr
				}
				if len(blockers) > 0 {
					if !opts.ForceClose {
						return nil, "", &CloseBlockersError{Blockers: blockers}
					}
					if strings.TrimSpace(opts.CloseReason) == "" {
						return nil, "", fmt.Errorf("%w: closeReason is required when forcing close with open blockers", ErrInvalid)
					}
				}
			}
			if err := (&engineTx{tx: tx}).retireOwner(ctx, id, false); err != nil {
				return nil, "", err
			}
			if err := cancelTerminalTaskWaitsTx(ctx, tx, id, now); err != nil {
				return nil, "", err
			}
			fields["completed_at"] = now
			fields["waiting_note"] = ""
			fields["waiting_since"] = nil
			fields["waiting_checked_at"] = nil
		} else {
			fields["completed_at"] = nil
		}
	} else if models.TaskStatus(curStatus).Terminal() {
		// Terminal tasks never retain waiting metadata, even if a PATCH supplies waitingNote.
		if _, hasWait := fields["waiting_note"]; hasWait {
			fields["waiting_note"] = ""
			fields["waiting_since"] = nil
			fields["waiting_checked_at"] = nil
		}
	}

	if projectChanged {
		if err := (&engineTx{tx: tx}).detachWorkspaceOnProjectMove(ctx, id, oldProjectID, taskIdentifier); err != nil {
			return nil, "", err
		}
	}

	if len(fields) > 0 || labelIDs != nil {
		set := ""
		args := []any{}
		for col, val := range fields {
			if set != "" {
				set += ", "
			}
			set += col + " = ?"
			args = append(args, val)
		}
		if set != "" {
			set += ", "
		}
		set += "version = version + 1, updated_at = ?"
		args = append(args, now, id)
		res, err := tx.ExecContext(ctx, `UPDATE tasks SET `+set+` WHERE id = ?`, args...)
		if err != nil {
			return nil, "", err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, "", ErrNotFound
		}
	}
	if labelIDs != nil {
		if err := setTaskLabelsTx(ctx, tx, id, *labelIDs); err != nil {
			return nil, "", err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, "", err
	}
	task, err := s.GetTask(ctx, id)
	return task, channel, err
}

// TaskCloseBlockers returns human-readable descriptions of open work that
// blocks closing a task (open PRs, active agent jobs other than excludeJobID,
// active or attention-paused workflow runs, active wakeups, and active event waits).
func (s *Store) TaskCloseBlockers(ctx context.Context, taskID, excludeJobID string) ([]string, error) {
	return taskCloseBlockersTx(ctx, s.db, taskID, excludeJobID)
}

func taskCloseBlockersTx(ctx context.Context, q dbtx, taskID, excludeJobID string) ([]string, error) {
	var blockers []string
	prRows, err := q.QueryContext(ctx, `SELECT repo, number FROM pull_requests WHERE task_id = ? AND state = 'open' ORDER BY number`, taskID)
	if err != nil {
		return nil, err
	}
	for prRows.Next() {
		var repo string
		var num int
		if err := prRows.Scan(&repo, &num); err != nil {
			prRows.Close()
			return nil, err
		}
		blockers = append(blockers, fmt.Sprintf("open PR %s#%d", repo, num))
	}
	prRows.Close()

	jobRows, err := q.QueryContext(ctx,
		`SELECT COALESCE(NULLIF(role, ''), kind), status FROM agent_tasks
		  WHERE room_task_id = ? AND status IN ('queued', 'dispatched', 'running') AND id != ?
		  ORDER BY created_at`, taskID, excludeJobID)
	if err != nil {
		return nil, err
	}
	for jobRows.Next() {
		var role, status string
		if err := jobRows.Scan(&role, &status); err != nil {
			jobRows.Close()
			return nil, err
		}
		blockers = append(blockers, fmt.Sprintf("active %s job (%s)", role, status))
	}
	jobRows.Close()

	runRows, err := q.QueryContext(ctx,
		`SELECT workflow, status FROM runs WHERE task_id = ? AND status IN ('running', 'attention') ORDER BY started_at`, taskID)
	if err != nil {
		return nil, err
	}
	for runRows.Next() {
		var wf, st string
		if err := runRows.Scan(&wf, &st); err != nil {
			runRows.Close()
			return nil, err
		}
		if st == "attention" {
			blockers = append(blockers, fmt.Sprintf("workflow run needs attention (%s)", wf))
		} else {
			blockers = append(blockers, fmt.Sprintf("active workflow run (%s)", wf))
		}
	}
	runRows.Close()

	wRows, err := q.QueryContext(ctx,
		`SELECT instruction FROM task_wakeups WHERE task_id = ? AND status = 'active' ORDER BY created_at`, taskID)
	if err != nil {
		return nil, err
	}
	for wRows.Next() {
		var instr string
		if err := wRows.Scan(&instr); err != nil {
			wRows.Close()
			return nil, err
		}
		instr = strings.TrimSpace(instr)
		if len(instr) > 60 {
			instr = instr[:60] + "..."
		}
		if instr == "" {
			blockers = append(blockers, "active wakeup")
		} else {
			blockers = append(blockers, fmt.Sprintf("active wakeup (%s)", instr))
		}
	}
	wRows.Close()

	ewRows, err := q.QueryContext(ctx,
		`SELECT kind, event_pattern FROM event_waits WHERE task_id = ? AND status = 'active' ORDER BY created_at`, taskID)
	if err != nil {
		return nil, err
	}
	for ewRows.Next() {
		var kind, pat string
		if err := ewRows.Scan(&kind, &pat); err != nil {
			ewRows.Close()
			return nil, err
		}
		if kind == models.WaitKindWatchPR {
			blockers = append(blockers, fmt.Sprintf("active watch-pr (%s)", pat))
		} else {
			blockers = append(blockers, fmt.Sprintf("active event wait (%s)", pat))
		}
	}
	ewRows.Close()
	return blockers, nil
}

// TaskHygieneWarnings reports live state-hygiene warnings for a non-terminal task.
func (s *Store) TaskHygieneWarnings(ctx context.Context, taskID string) ([]string, error) {
	var status, waitingNote string
	if err := s.db.QueryRowContext(ctx, `SELECT status, waiting_note FROM tasks WHERE id = ?`, taskID).Scan(&status, &waitingNote); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	if models.TaskStatus(status).Terminal() {
		return nil, nil
	}
	var activeJobs, activeRuns, activeWakeups, activeWaits int
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM agent_tasks WHERE room_task_id = ? AND status IN ('queued', 'dispatched', 'running')`, taskID).Scan(&activeJobs)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM runs WHERE task_id = ? AND status IN ('running', 'attention')`, taskID).Scan(&activeRuns)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM task_wakeups WHERE task_id = ? AND status = 'active'`, taskID).Scan(&activeWakeups)
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM event_waits WHERE task_id = ? AND status = 'active'`, taskID).Scan(&activeWaits)

	var warnings []string
	if strings.TrimSpace(waitingNote) != "" && activeWakeups == 0 && activeWaits == 0 {
		warnings = append(warnings, "Task is waiting with no linked wakeup or trigger (3-day checkback fallback applies).")
	}
	if status == string(models.StatusInProgress) && strings.TrimSpace(waitingNote) == "" && activeJobs == 0 && activeRuns == 0 && activeWakeups == 0 && activeWaits == 0 {
		warnings = append(warnings, "Task is in progress with no active worker or linked wakeup.")
	}
	return warnings, nil
}

// StaleWaitingTask describes a waiting task eligible for the 3-day checkback.
type StaleWaitingTask struct {
	ID          string
	WaitingNote string
}

// StaleWaitingTasks returns open waiting tasks whose waiting_since (or last
// waiting_checked_at) is at or before cutoff and that have no active wakeup.
func (s *Store) StaleWaitingTasks(ctx context.Context, cutoff string) ([]StaleWaitingTask, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT t.id, t.waiting_note
		  FROM tasks t
		 WHERE t.status NOT IN ('done', 'canceled')
		   AND t.waiting_note != ''
		   AND t.waiting_since IS NOT NULL
		   AND COALESCE(t.waiting_checked_at, t.waiting_since) <= ?
		   AND NOT EXISTS (SELECT 1 FROM task_wakeups w WHERE w.task_id = t.id AND w.status = 'active')
		   AND NOT EXISTS (SELECT 1 FROM event_waits ew WHERE ew.task_id = t.id AND ew.status = 'active')
		 ORDER BY t.waiting_since ASC`, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StaleWaitingTask
	for rows.Next() {
		var item StaleWaitingTask
		if err := rows.Scan(&item.ID, &item.WaitingNote); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// MarkWaitingChecked records when a stale-wait checkback last fired.
func (s *Store) MarkWaitingChecked(ctx context.Context, taskID, checkedAt string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tasks SET waiting_checked_at = ? WHERE id = ?`, checkedAt, taskID)
	return err
}

func (s *Store) DeleteTask(ctx context.Context, id string) error {
	tx, err := s.beginTaskWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var teamID, identifier string
	var projectID sql.NullString
	if err := tx.QueryRowContext(ctx, `SELECT team_id, identifier, project_id FROM tasks WHERE id = ?`, id).
		Scan(&teamID, &identifier, &projectID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return err
	}

	now := nowStr()
	if _, err := tx.ExecContext(ctx,
		`UPDATE agent_tasks SET status = 'cancelled', completed_at = ?
		  WHERE room_task_id = ? AND status IN ('queued', 'dispatched', 'running')`, now, id); err != nil {
		return err
	}

	etx := &engineTx{tx: tx}
	if tc, cerr := etx.Context(ctx, id); cerr != nil {
		return cerr
	} else if tc != nil {
		seen := map[string]bool{}
		var targets []engine.PendingWorkspaceCleanup
		for _, pc := range tc.PendingCleanups {
			if pc.StorageKey == "" || pc.DaemonID == "" || seen[pc.StorageKey] {
				continue
			}
			seen[pc.StorageKey] = true
			if pc.UserID == "" {
				pc.UserID = tc.UserID
			}
			targets = append(targets, pc)
		}
		if ws := tc.Workspace; ws != nil && ws.StorageKey != "" && tc.DaemonID != "" && !seen[ws.StorageKey] {
			targets = append(targets, engine.PendingWorkspaceCleanup{
				StorageKey:    ws.StorageKey,
				DaemonID:      tc.DaemonID,
				UserID:        tc.UserID,
				Path:          ws.Path,
				Branch:        ws.Branch,
				ExecutionMode: ws.ExecutionMode,
			})
		}
		for _, target := range targets {
			if err := etx.enqueueDetachedCleanup(ctx, teamID, id, identifier, projectID.String, target, "delete-cleanup"); err != nil {
				return err
			}
		}
	}

	res, err := tx.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}

// --- helpers ---

const taskSelect = `SELECT t.id, t.team_id, t.number, t.identifier, t.title, t.description, t.status, t.priority, t.project_id, t.assignee_id, t.assignee_agent_id, t.direct_agent_armed, t.close_on_merge, t.estimate, t.due_date, t.position, t.created_at, t.updated_at, t.completed_at,
       t.state_id, COALESCE(ps.name, ''), COALESCE(tc.status, ''), COALESCE(tc.status_detail, ''), t.parent_id, t.created_by,
       t.version, t.done_means, t.waiting_note, t.waiting_since, t.close_reason
  FROM tasks t
  LEFT JOIN project_states ps ON ps.id = t.state_id
  LEFT JOIN task_contexts tc ON tc.task_id = t.id`

// applyStateRules completes an update so that a task of a project is always
// in a state of that project and its status is the category of that state.
//
//   - state_id set: status follows the state.
//   - project changed: the task moves to the state with the same name in the
//     new project, else to the first state of its category.
//   - status set, by a client that does not know states: the task moves to
//     the first state of that category, unless its state already has it.
func applyStateRules(ctx context.Context, tx *sql.Tx, id string, fields map[string]any, owner OwnerScope) (bool, string, string, string, error) {
	var curProject, curState sql.NullString
	var team, curStatus, curStateName, curIdentifier string
	err := tx.QueryRowContext(ctx,
		`SELECT t.team_id, t.project_id, t.state_id, t.status, COALESCE(ps.name, ''), t.identifier
		   FROM tasks t LEFT JOIN project_states ps ON ps.id = t.state_id WHERE t.id = ?`, id).
		Scan(&team, &curProject, &curState, &curStatus, &curStateName, &curIdentifier)
	if errors.Is(err, sql.ErrNoRows) {
		return false, "", "", "", ErrNotFound
	}
	if err != nil {
		return false, "", "", "", err
	}

	project := curProject.String
	projectChanged := false
	if v, ok := fields["project_id"]; ok {
		next, _ := v.(string)
		projectChanged = next != project
		if projectChanged {
			if owner.TaskID != "" {
				return false, "", "", "", ErrForbidden
			}
			if err := (&engineTx{tx: tx}).retireOwner(ctx, id, true); err != nil {
				return false, "", "", "", err
			}
		}
		project = next
		if projectChanged && project != "" {
			// A task moves only to a project of its own team.
			if pt, err := projectTeam(ctx, tx, project); err != nil || pt != team {
				if err != nil && !errors.Is(err, ErrNotFound) {
					return false, "", "", "", err
				}
				return false, "", "", "", fmt.Errorf("%w: the project does not exist", ErrInvalid)
			}
		}
	}
	status := models.TaskStatus(curStatus)
	if v, ok := fields["status"]; ok {
		status = models.TaskStatus(fmt.Sprint(v))
	}

	if project == "" {
		delete(fields, "state_id")
		if projectChanged {
			fields["state_id"] = nil
		}
		return projectChanged, curProject.String, project, curIdentifier, nil
	}

	var st *stateRef
	switch stateID, hasState := fields["state_id"].(string); {
	case hasState && stateID != "":
		st, err = stateByID(ctx, tx, project, stateID)
	case projectChanged:
		if _, hasStatus := fields["status"]; !hasStatus && curStateName != "" {
			st, err = stateByName(ctx, tx, project, curStateName)
		}
		if err == nil && st == nil {
			st, err = firstStateOf(ctx, tx, project, status)
		}
	case fields["status"] != nil:
		if curState.Valid {
			cur, curErr := stateByID(ctx, tx, project, curState.String)
			if curErr == nil && cur.category == status {
				return projectChanged, curProject.String, project, curIdentifier, nil
			}
		}
		st, err = firstStateOf(ctx, tx, project, status)
	case !curState.Valid:
		// A task that lost its state, for example after its state was removed.
		st, err = firstStateOf(ctx, tx, project, status)
	default:
		return projectChanged, curProject.String, project, curIdentifier, nil
	}
	if err != nil {
		return false, "", "", "", err
	}
	fields["state_id"] = st.id
	fields["status"] = string(st.category)
	return projectChanged, curProject.String, project, curIdentifier, nil
}

func (s *Store) scanTask(row *sql.Row) (*models.Task, error) {
	t, err := scanTaskCommon(row.Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return t, err
}

func (s *Store) scanTaskRows(rows *sql.Rows) (*models.Task, error) {
	return scanTaskCommon(rows.Scan)
}

func scanTaskCommon(scan func(...any) error) (*models.Task, error) {
	var t models.Task
	var status string
	var priority, directArmed int
	var projectID, assigneeID, assigneeAgentID, dueDate, completedAt, stateID, parentID, createdBy, waitingSince sql.NullString
	var closeOnMerge, estimate sql.NullInt64
	var created, updated string
	if err := scan(&t.ID, &t.TeamID, &t.Number, &t.Identifier, &t.Title, &t.Description, &status, &priority,
		&projectID, &assigneeID, &assigneeAgentID, &directArmed, &closeOnMerge, &estimate, &dueDate, &t.Position, &created, &updated, &completedAt,
		&stateID, &t.State, &t.RoomStatus, &t.RoomDetail, &parentID, &createdBy,
		&t.Version, &t.DoneMeans, &t.WaitingNote, &waitingSince, &t.CloseReason); err != nil {
		return nil, err
	}
	t.DirectAgentArmed = directArmed != 0
	t.StateID = strPtr(stateID)
	t.ParentID = strPtr(parentID)
	t.CreatedBy = strPtr(createdBy)
	// A task without a task context has an idle room, or a waiting/done one.
	if t.RoomStatus == "" {
		t.RoomStatus = "idle"
	}
	if status == string(models.StatusDone) {
		t.RoomStatus, t.RoomDetail = "done", ""
	} else if t.RoomStatus == "idle" && t.WaitingNote != "" && !models.TaskStatus(status).Terminal() {
		t.RoomStatus, t.RoomDetail = "waiting", t.WaitingNote
	}
	t.Status = models.TaskStatus(status)
	t.Priority = models.Priority(priority)
	t.ProjectID = strPtr(projectID)
	t.AssigneeID = strPtr(assigneeID)
	t.AssigneeAgentID = strPtr(assigneeAgentID)
	t.CloseOnMerge = boolPtr(closeOnMerge)
	t.Estimate = intPtr(estimate)
	t.DueDate = strPtr(dueDate)
	t.CreatedAt = parseTime(created)
	t.UpdatedAt = parseTime(updated)
	t.CompletedAt = parseTimePtr(completedAt)
	t.WaitingSince = parseTimePtr(waitingSince)
	t.Labels = []models.Label{}
	return &t, nil
}

// attachLabels batch-loads labels for the given tasks in a single query.
func (s *Store) attachLabels(ctx context.Context, tasks []*models.Task) error {
	if len(tasks) == 0 {
		return nil
	}
	byID := make(map[string]*models.Task, len(tasks))
	ph := make([]string, len(tasks))
	args := make([]any, len(tasks))
	for i, t := range tasks {
		byID[t.ID] = t
		ph[i] = "?"
		args[i] = t.ID
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT tl.task_id, l.id, l.name, l.color, l.created_at
		   FROM task_labels tl JOIN labels l ON l.id = tl.label_id
		  WHERE tl.task_id IN (`+strings.Join(ph, ",")+`)
		  ORDER BY l.name`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var taskID string
		var l models.Label
		var created string
		if err := rows.Scan(&taskID, &l.ID, &l.Name, &l.Color, &created); err != nil {
			return err
		}
		l.CreatedAt = parseTime(created)
		if t := byID[taskID]; t != nil {
			t.Labels = append(t.Labels, l)
		}
	}
	return rows.Err()
}

func orderClause(sortBy, dir string) string {
	col := "t.position"
	switch sortBy {
	case "created":
		col = "t.created_at"
	case "updated":
		col = "t.updated_at"
	case "priority":
		col = "t.priority"
	case "title":
		col = "t.title"
	case "position", "":
		col = "t.position"
	}
	d := "ASC"
	if strings.EqualFold(dir, "desc") {
		d = "DESC"
	}
	// Stable tiebreak by id keeps pagination deterministic.
	return col + " " + d + ", t.id ASC"
}

func nullStr(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullInt(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func nullBoolInt(p *bool) any {
	if p == nil {
		return nil
	}
	if *p {
		return 1
	}
	return 0
}

func boolPtr(n sql.NullInt64) *bool {
	if !n.Valid {
		return nil
	}
	v := n.Int64 != 0
	return &v
}
