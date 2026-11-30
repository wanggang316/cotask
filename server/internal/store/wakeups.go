package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/gump/cotask/server/internal/models"
)

// MaxActiveWakeups bounds the active wakeups of one task.
const MaxActiveWakeups = 10

// WakeupInput is a new wakeup. The caller has validated the cron and computed
// the first time.
type WakeupInput struct {
	TaskID      string
	Instruction string
	Cron        string
	Timezone    string
	Until       *time.Time
	NextRunAt   time.Time
	CreatedRole string
	CreatedBy   string
}

// DueWakeup is a wakeup whose time has come.
type DueWakeup struct {
	models.Wakeup
	TeamID     string
	TaskStatus string
}

const wakeupSelect = `SELECT w.id, w.task_id, w.instruction, w.cron, w.timezone, w.until_at, w.status, w.next_run_at,
	w.last_fired_at, w.fire_count, w.created_role, w.created_by, w.created_at, w.updated_at FROM task_wakeups w`

func scanWakeup(row interface{ Scan(...any) error }, extra ...any) (*models.Wakeup, error) {
	var w models.Wakeup
	var until, next, fired, by sql.NullString
	var created, updated string
	dest := []any{&w.ID, &w.TaskID, &w.Instruction, &w.Cron, &w.Timezone, &until, &w.Status, &next,
		&fired, &w.FireCount, &w.CreatedRole, &by, &created, &updated}
	if err := row.Scan(append(dest, extra...)...); err != nil {
		return nil, err
	}
	w.Until, w.NextRunAt, w.LastFiredAt = parseTimePtr(until), parseTimePtr(next), parseTimePtr(fired)
	w.CreatedBy = strPtr(by)
	w.CreatedAt, w.UpdatedAt = parseTime(created), parseTime(updated)
	return &w, nil
}

// CreateWakeup adds a wakeup to a task. A task has at most MaxActiveWakeups
// active wakeups.
func (s *Store) CreateWakeup(ctx context.Context, in WakeupInput) (*models.Wakeup, error) {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM task_wakeups WHERE task_id = ? AND status = 'active'`, in.TaskID).Scan(&n); err != nil {
		return nil, err
	}
	if n >= MaxActiveWakeups {
		return nil, fmt.Errorf("%w: a task has at most %d active wakeups", ErrInvalid, MaxActiveWakeups)
	}
	if in.Timezone == "" {
		in.Timezone = "UTC"
	}
	if in.CreatedRole == "" {
		in.CreatedRole = "user"
	}
	id, now := newID(), nowStr()
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO task_wakeups (id, task_id, instruction, cron, timezone, until_at, status, next_run_at, created_role, created_by, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, 'active', ?, ?, ?, ?, ?)`,
		id, in.TaskID, in.Instruction, in.Cron, in.Timezone, nullTime(in.Until), linkTime(in.NextRunAt),
		in.CreatedRole, nullIfEmpty(in.CreatedBy), now, now); err != nil {
		return nil, err
	}
	return s.GetWakeup(ctx, in.TaskID, id)
}

// GetWakeup returns a wakeup of the task.
func (s *Store) GetWakeup(ctx context.Context, taskID, id string) (*models.Wakeup, error) {
	w, err := scanWakeup(s.db.QueryRowContext(ctx, wakeupSelect+` WHERE w.id = ? AND w.task_id = ?`, id, taskID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return w, err
}

// ListWakeups returns the wakeups of a task: the active ones by next time,
// then, with all, the others, newest first.
func (s *Store) ListWakeups(ctx context.Context, taskID string, all bool) ([]models.Wakeup, error) {
	q := wakeupSelect + ` WHERE w.task_id = ? AND w.status = 'active' ORDER BY w.next_run_at, w.id`
	if all {
		q = wakeupSelect + ` WHERE w.task_id = ?
			ORDER BY CASE w.status WHEN 'active' THEN 0 ELSE 1 END, w.next_run_at, w.updated_at DESC LIMIT 100`
	}
	rows, err := s.db.QueryContext(ctx, q, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Wakeup{}
	for rows.Next() {
		w, err := scanWakeup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *w)
	}
	return out, rows.Err()
}

// CancelWakeup cancels an active wakeup of the task. A wakeup that is no
// longer active stays as it is.
func (s *Store) CancelWakeup(ctx context.Context, taskID, id string) (*models.Wakeup, error) {
	if _, err := s.db.ExecContext(ctx, `UPDATE task_wakeups SET status = 'canceled', next_run_at = NULL, updated_at = ?
		WHERE id = ? AND task_id = ? AND status = 'active'`, nowStr(), id, taskID); err != nil {
		return nil, err
	}
	return s.GetWakeup(ctx, taskID, id)
}

// DueWakeups returns the active wakeups whose time has come, with the status
// of their task.
func (s *Store) DueWakeups(ctx context.Context, now time.Time) ([]DueWakeup, error) {
	q := `SELECT w.id, w.task_id, w.instruction, w.cron, w.timezone, w.until_at, w.status, w.next_run_at,
	w.last_fired_at, w.fire_count, w.created_role, w.created_by, w.created_at, w.updated_at, t.team_id, t.status
		FROM task_wakeups w JOIN tasks t ON t.id = w.task_id
		WHERE w.status = 'active' AND w.next_run_at IS NOT NULL AND w.next_run_at <= ?
		ORDER BY w.next_run_at`
	rows, err := s.db.QueryContext(ctx, q, linkTime(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DueWakeup
	for rows.Next() {
		var d DueWakeup
		w, err := scanWakeup(rows, &d.TeamID, &d.TaskStatus)
		if err != nil {
			return nil, err
		}
		d.Wakeup = *w
		out = append(out, d)
	}
	return out, rows.Err()
}

// AdvanceWakeup records that a wakeup fired at fired (nil: it did not) and
// sets its next time. A wakeup with no next time is done.
func (s *Store) AdvanceWakeup(ctx context.Context, id string, next, fired *time.Time) error {
	status := models.WakeupActive
	if next == nil {
		status = models.WakeupDone
	}
	count := 0
	if fired != nil {
		count = 1
	}
	_, err := s.db.ExecContext(ctx, `UPDATE task_wakeups SET status = ?, next_run_at = ?,
			last_fired_at = COALESCE(?, last_fired_at), fire_count = fire_count + ?, updated_at = ?
		WHERE id = ? AND status = 'active'`, status, nullTime(next), nullTime(fired), count, nowStr(), id)
	return err
}

// CancelEndedWakeups cancels the active wakeups of the tasks that are done or
// canceled.
func (s *Store) CancelEndedWakeups(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE task_wakeups SET status = 'canceled', next_run_at = NULL, updated_at = ?
		WHERE status = 'active' AND (SELECT status FROM tasks WHERE id = task_wakeups.task_id) IN ('done', 'canceled')`, nowStr())
	return err
}
