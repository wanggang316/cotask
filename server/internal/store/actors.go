package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
)

// TurnActor returns the role and the room task of the turn that a token
// belongs to. ok is false for an unknown token.
func (s *Store) TurnActor(ctx context.Context, token string) (role, taskID string, ok bool) {
	if token == "" {
		return "", "", false
	}
	var r, t sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT role, room_task_id FROM agent_tasks WHERE token = ?`, token).Scan(&r, &t)
	if err != nil {
		return "", "", false
	}
	return r.String, t.String, true
}

// TurnJobID returns the agent_tasks.id associated with a turn token, or "".
func (s *Store) TurnJobID(ctx context.Context, token string) string {
	if token == "" {
		return ""
	}
	var id string
	if err := s.db.QueryRowContext(ctx, `SELECT id FROM agent_tasks WHERE token = ?`, token).Scan(&id); err != nil {
		return ""
	}
	return id
}

// subtaskEvent is the event that the room of a parent gets when a sub-task
// reaches a terminal state.
func subtaskEvent(identifier, title, state string) engine.Event {
	return engine.Event{Type: engine.EventSubtask, Payload: map[string]any{
		"identifier": identifier, "title": title, "state": state,
	}}
}

// noteParent tells the room of the parent that a sub-task reached a terminal
// state. It returns the id of the parent, or "" when there is nothing to tell.
func noteParent(ctx context.Context, q dbtx, taskID string) (string, error) {
	var parent sql.NullString
	var identifier, title, status, state string
	err := q.QueryRowContext(ctx,
		`SELECT t.parent_id, t.identifier, t.title, t.status, COALESCE(ps.name, t.status)
		   FROM tasks t LEFT JOIN project_states ps ON ps.id = t.state_id WHERE t.id = ?`, taskID).
		Scan(&parent, &identifier, &title, &status, &state)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !parent.Valid) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !models.TaskStatus(status).Terminal() {
		return "", nil
	}
	return parent.String, appendRoomEvent(ctx, q, parent.String, subtaskEvent(identifier, title, state))
}

// NoteParent is noteParent outside the engine, for a move by a person.
func (s *Store) NoteParent(ctx context.Context, taskID string) (string, error) {
	return noteParent(ctx, s.db, taskID)
}

type OwnerScope struct {
	JobID     string
	TaskID    string
	ProjectID string
}

const ownerTurnSelect = `SELECT j.id, COALESCE(j.room_task_id, ''), COALESCE(t.project_id, ''),
               j.status IN ('running', 'dispatched') AND json_extract(c.state, '$.owner.jobId') IS j.id
               AND json_extract(c.state, '$.owner.replied') IS NOT TRUE
          FROM agent_tasks j LEFT JOIN task_contexts c ON c.task_id = j.room_task_id
         LEFT JOIN tasks t ON t.id = j.room_task_id
         WHERE j.role = 'owner' AND `

// OwnerTurn returns the room of an owner token and whether it can still act.
// A daemon can remain dispatched after the owner has delivered its reply.
func (s *Store) OwnerTurn(ctx context.Context, token string) (*OwnerScope, error) {
	if token == "" {
		return nil, nil
	}
	return scanOwnerTurn(s.db.QueryRowContext(ctx, ownerTurnSelect+"j.token = ?", token))
}

func scanOwnerTurn(row *sql.Row) (*OwnerScope, error) {
	var scope OwnerScope
	var active bool
	err := row.Scan(&scope.JobID, &scope.TaskID, &scope.ProjectID, &active)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err == nil && !active {
		return nil, ErrForbidden
	}
	return &scope, err
}

type ownerWriteKey struct{}

// WithOwnerWrite binds an agent mutation to the turn authorized by the router.
// Server reconciliation after the mutation uses the original context.
func WithOwnerWrite(ctx context.Context, scope OwnerScope) context.Context {
	if scope.TaskID == "" {
		return ctx
	}
	return context.WithValue(ctx, ownerWriteKey{}, scope)
}

// A turn can end while the HTTP handler reads the request body. Validate it
// again under the same transaction as the write, including its original project.
func (s *Store) beginTaskWrite(ctx context.Context) (*sql.Tx, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	if scope, ok := ctx.Value(ownerWriteKey{}).(OwnerScope); ok {
		current, err := scanOwnerTurn(tx.QueryRowContext(ctx, ownerTurnSelect+"j.id = ?", scope.JobID))
		if err != nil || current == nil || *current != scope {
			tx.Rollback()
			if err != nil {
				return nil, err
			}
			return nil, ErrForbidden
		}
	}
	return tx, nil
}

// execTaskWrite protects single-statement mutations of the room.
func (s *Store) execTaskWrite(ctx context.Context, query string, args ...any) error {
	if ctx.Value(ownerWriteKey{}) == nil {
		_, err := s.db.ExecContext(ctx, query, args...)
		return err
	}
	tx, err := s.beginTaskWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return err
	}
	return tx.Commit()
}
