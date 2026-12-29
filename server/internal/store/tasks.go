package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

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
	Status      models.TaskStatus
	StateID     *string // a state of the project; wins over Status
	Priority    models.Priority
	ProjectID   *string
	ParentID    *string // the task that this task is a sub-task of
	AssigneeID  *string
	Estimate    *int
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
	NoProject  bool    // only tasks with no project (mutually exclusive w/ ProjectID)
	AssigneeID *string
	LabelIDs   []string // tasks having ANY of these labels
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
	var completedAt any
	if in.Status.Terminal() {
		completedAt = now
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO tasks (id, team_id, number, identifier, title, description, status, state_id, priority, project_id, assignee_id, estimate, due_date, position, created_at, updated_at, completed_at, parent_id, created_by)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, teamID, number, identifier, in.Title, in.Description, string(in.Status), stateID, int(in.Priority),
		nullStr(in.ProjectID), nullStr(in.AssigneeID), nullInt(in.Estimate), nullStr(in.DueDate),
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

// UpdateTask applies the provided column map. When status transitions into or
// out of a terminal state, completed_at is maintained automatically. The
// state rules keep state_id and status in agreement, see applyStateRules.
// The second result identifies the channel changed by a committed Draft move.
func (s *Store) UpdateTask(ctx context.Context, id, actor string, fields map[string]any, labelIDs *[]string) (*models.Task, string, error) {
	owner, _ := ctx.Value(ownerWriteKey{}).(OwnerScope)
	tx, err := s.beginTaskWrite(ctx)
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback()

	childStart := owner.TaskID != "" && owner.TaskID != id
	if childStart && (labelIDs != nil || len(fields) != 1 || (fields["state_id"] == nil && fields["status"] == nil)) {
		return nil, "", ErrForbidden
	}
	if err := applyStateRules(ctx, tx, id, fields, owner); err != nil {
		return nil, "", err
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
	if newStatus, ok := fields["status"]; ok {
		st := models.TaskStatus(fmt.Sprint(newStatus))
		if st.Terminal() {
			if err := (&engineTx{tx: tx}).retireOwner(ctx, id, false); err != nil {
				return nil, "", err
			}
			fields["completed_at"] = nowStr()
		} else {
			fields["completed_at"] = nil
		}
	}

	if len(fields) > 0 {
		set := ""
		args := []any{}
		for col, val := range fields {
			if set != "" {
				set += ", "
			}
			set += col + " = ?"
			args = append(args, val)
		}
		set += ", updated_at = ?"
		args = append(args, nowStr(), id)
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

func (s *Store) DeleteTask(ctx context.Context, id string) error {
	tx, err := s.beginTaskWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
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

const taskSelect = `SELECT t.id, t.team_id, t.number, t.identifier, t.title, t.description, t.status, t.priority, t.project_id, t.assignee_id, t.estimate, t.due_date, t.position, t.created_at, t.updated_at, t.completed_at,
       t.state_id, COALESCE(ps.name, ''), COALESCE(tc.status, ''), COALESCE(tc.status_detail, ''), t.parent_id, t.created_by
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
func applyStateRules(ctx context.Context, tx *sql.Tx, id string, fields map[string]any, owner OwnerScope) error {
	var curProject, curState sql.NullString
	var team, curStatus, curStateName string
	err := tx.QueryRowContext(ctx,
		`SELECT t.team_id, t.project_id, t.state_id, t.status, COALESCE(ps.name, '')
		   FROM tasks t LEFT JOIN project_states ps ON ps.id = t.state_id WHERE t.id = ?`, id).
		Scan(&team, &curProject, &curState, &curStatus, &curStateName)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}

	project := curProject.String
	projectChanged := false
	if v, ok := fields["project_id"]; ok {
		next, _ := v.(string)
		projectChanged = next != project
		if projectChanged {
			if owner.TaskID != "" {
				return ErrForbidden
			}
			if err := (&engineTx{tx: tx}).retireOwner(ctx, id, true); err != nil {
				return err
			}
		}
		project = next
		if projectChanged && project != "" {
			// A task moves only to a project of its own team.
			if pt, err := projectTeam(ctx, tx, project); err != nil || pt != team {
				if err != nil && !errors.Is(err, ErrNotFound) {
					return err
				}
				return fmt.Errorf("%w: the project does not exist", ErrInvalid)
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
		return nil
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
				return nil
			}
		}
		st, err = firstStateOf(ctx, tx, project, status)
	case !curState.Valid:
		// A task that lost its state, for example after its state was removed.
		st, err = firstStateOf(ctx, tx, project, status)
	default:
		return nil
	}
	if err != nil {
		return err
	}
	fields["state_id"] = st.id
	fields["status"] = string(st.category)
	return nil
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
	var priority int
	var projectID, assigneeID, dueDate, completedAt, stateID, parentID, createdBy sql.NullString
	var estimate sql.NullInt64
	var created, updated string
	if err := scan(&t.ID, &t.TeamID, &t.Number, &t.Identifier, &t.Title, &t.Description, &status, &priority,
		&projectID, &assigneeID, &estimate, &dueDate, &t.Position, &created, &updated, &completedAt,
		&stateID, &t.State, &t.RoomStatus, &t.RoomDetail, &parentID, &createdBy); err != nil {
		return nil, err
	}
	t.StateID = strPtr(stateID)
	t.ParentID = strPtr(parentID)
	t.CreatedBy = strPtr(createdBy)
	// A task without a task context has an idle room, or a done one.
	if t.RoomStatus == "" {
		t.RoomStatus = "idle"
	}
	if status == string(models.StatusDone) {
		t.RoomStatus, t.RoomDetail = "done", ""
	}
	t.Status = models.TaskStatus(status)
	t.Priority = models.Priority(priority)
	t.ProjectID = strPtr(projectID)
	t.AssigneeID = strPtr(assigneeID)
	t.Estimate = intPtr(estimate)
	t.DueDate = strPtr(dueDate)
	t.CreatedAt = parseTime(created)
	t.UpdatedAt = parseTime(updated)
	t.CompletedAt = parseTimePtr(completedAt)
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
