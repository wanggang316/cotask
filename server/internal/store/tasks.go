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
	Title       string
	Description string
	Status      models.TaskStatus
	Priority    models.Priority
	ProjectID   *string
	AssigneeID  *string
	Estimate    *int
	DueDate     *string
	LabelIDs    []string
}

// TaskFilter expresses the list/board query. Empty slices/nil mean "no
// constraint on this dimension".
type TaskFilter struct {
	Statuses   []models.TaskStatus
	Priorities []models.Priority
	ProjectID  *string // filter to a specific project
	NoProject  bool    // only tasks with no project (mutually exclusive w/ ProjectID)
	AssigneeID *string
	LabelIDs   []string // tasks having ANY of these labels
	Search     string   // substring match on title/identifier
	SortBy     string   // position | created | updated | priority | title
	SortDir    string   // asc | desc
	Limit      int
	Offset     int
}

func (s *Store) CreateTask(ctx context.Context, in TaskInput) (*models.Task, error) {
	if in.Status == "" {
		in.Status = models.StatusBacklog
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var number int
	var identifier string
	if in.ProjectID != nil && *in.ProjectID != "" {
		var key string
		if err := tx.QueryRowContext(ctx, `SELECT key FROM projects WHERE id = ?`, *in.ProjectID).Scan(&key); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, fmt.Errorf("%w: project", ErrNotFound)
			}
			return nil, err
		}
		number, err = s.nextTaskNumber(ctx, tx, *in.ProjectID)
		if err != nil {
			return nil, err
		}
		identifier = fmt.Sprintf("%s-%d", key, number)
	} else {
		// Inbox tasks (no project) get a global TASK-N sequence.
		if err := tx.QueryRowContext(ctx,
			`SELECT COALESCE(MAX(number), 0) + 1 FROM tasks WHERE project_id IS NULL`).Scan(&number); err != nil {
			return nil, err
		}
		identifier = fmt.Sprintf("TASK-%d", number)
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
		`INSERT INTO tasks (id, number, identifier, title, description, status, priority, project_id, assignee_id, estimate, due_date, position, created_at, updated_at, completed_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, number, identifier, in.Title, in.Description, string(in.Status), int(in.Priority),
		nullStr(in.ProjectID), nullStr(in.AssigneeID), nullInt(in.Estimate), nullStr(in.DueDate),
		pos, now, now, completedAt)
	if err != nil {
		return nil, err
	}
	if err := setTaskLabelsTx(ctx, tx, id, in.LabelIDs); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetTask(ctx, id)
}

func (s *Store) GetTask(ctx context.Context, id string) (*models.Task, error) {
	t, err := s.scanTask(s.db.QueryRowContext(ctx, taskSelect+` WHERE id = ?`, id))
	if err != nil {
		return nil, err
	}
	if err := s.attachLabels(ctx, []*models.Task{t}); err != nil {
		return nil, err
	}
	return t, nil
}

// GetTaskByIdentifier resolves a task by its human identifier (e.g. "ENG-12").
func (s *Store) GetTaskByIdentifier(ctx context.Context, identifier string) (*models.Task, error) {
	t, err := s.scanTask(s.db.QueryRowContext(ctx, taskSelect+` WHERE identifier = ? COLLATE NOCASE`, identifier))
	if err != nil {
		return nil, err
	}
	if err := s.attachLabels(ctx, []*models.Task{t}); err != nil {
		return nil, err
	}
	return t, nil
}

func (s *Store) ListTasks(ctx context.Context, f TaskFilter) ([]models.Task, error) {
	var where []string
	var args []any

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

	q := taskSelect
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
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
// out of a terminal state, completed_at is maintained automatically.
func (s *Store) UpdateTask(ctx context.Context, id string, fields map[string]any, labelIDs *[]string) (*models.Task, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if newStatus, ok := fields["status"]; ok {
		st := models.TaskStatus(fmt.Sprint(newStatus))
		if st.Terminal() {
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
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return nil, ErrNotFound
		}
	}
	if labelIDs != nil {
		if err := setTaskLabelsTx(ctx, tx, id, *labelIDs); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetTask(ctx, id)
}

func (s *Store) DeleteTask(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- helpers ---

const taskSelect = `SELECT id, number, identifier, title, description, status, priority, project_id, assignee_id, estimate, due_date, position, created_at, updated_at, completed_at FROM tasks t`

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
	var projectID, assigneeID, dueDate, completedAt sql.NullString
	var estimate sql.NullInt64
	var created, updated string
	if err := scan(&t.ID, &t.Number, &t.Identifier, &t.Title, &t.Description, &status, &priority,
		&projectID, &assigneeID, &estimate, &dueDate, &t.Position, &created, &updated, &completedAt); err != nil {
		return nil, err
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
