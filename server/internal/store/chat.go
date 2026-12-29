package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gump/cotask/server/internal/models"
)

// nsArg adapts a sql.NullString into an INSERT/UPDATE argument (nil -> NULL).
func nsArg(ns sql.NullString) any {
	if !ns.Valid {
		return nil
	}
	return ns.String
}

const chatSessionSelect = `SELECT id, agent_id, title, status, (unread_since IS NOT NULL), created_at, updated_at FROM chat_sessions`

func scanChatSession(scan func(...any) error) (models.ChatSession, error) {
	var cs models.ChatSession
	var hasUnread int
	var created, updated string
	if err := scan(&cs.ID, &cs.AgentID, &cs.Title, &cs.Status, &hasUnread, &created, &updated); err != nil {
		return models.ChatSession{}, err
	}
	cs.HasUnread = hasUnread != 0
	cs.CreatedAt = parseTime(created)
	cs.UpdatedAt = parseTime(updated)
	return cs, nil
}

// CreateChatSession opens a session bound to an agent the user owns.
func (s *Store) CreateChatSession(ctx context.Context, userID, agentID, title string) (*models.ChatSession, error) {
	var n int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM agents WHERE id = ? AND user_id = ?`, agentID, userID).Scan(&n); err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, ErrNotFound
	}
	id := newID()
	now := nowStr()
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO chat_sessions (id, user_id, agent_id, title, status, created_at, updated_at)
		 VALUES (?, ?, ?, ?, 'active', ?, ?)`,
		id, userID, agentID, title, now, now); err != nil {
		return nil, err
	}
	return s.GetChatSession(ctx, userID, id)
}

// ListChatSessions returns the user's sessions, most-recently-active first.
func (s *Store) ListChatSessions(ctx context.Context, userID string) ([]models.ChatSession, error) {
	rows, err := s.db.QueryContext(ctx,
		chatSessionSelect+` WHERE user_id = ? ORDER BY updated_at DESC, id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.ChatSession{}
	for rows.Next() {
		cs, err := scanChatSession(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, cs)
	}
	return out, rows.Err()
}

// GetChatSession returns a session owned by the user.
func (s *Store) GetChatSession(ctx context.Context, userID, id string) (*models.ChatSession, error) {
	cs, err := scanChatSession(s.db.QueryRowContext(ctx,
		chatSessionSelect+` WHERE user_id = ? AND id = ?`, userID, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &cs, nil
}

// UpdateChatSession renames a session.
func (s *Store) UpdateChatSession(ctx context.Context, userID, id, title string) (*models.ChatSession, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE chat_sessions SET title = ?, updated_at = ? WHERE id = ? AND user_id = ?`,
		title, nowStr(), id, userID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return s.GetChatSession(ctx, userID, id)
}

// DeleteChatSession removes a session (and, via FKs, its messages and tasks).
func (s *Store) DeleteChatSession(ctx context.Context, userID, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM chat_sessions WHERE id = ? AND user_id = ?`, id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func scanChatMessage(scan func(...any) error) (models.ChatMessage, error) {
	var m models.ChatMessage
	var taskID, failure sql.NullString
	var elapsed sql.NullInt64
	var created string
	if err := scan(&m.ID, &m.ChatSessionID, &m.Role, &m.Content, &taskID, &failure, &elapsed, &created); err != nil {
		return models.ChatMessage{}, err
	}
	m.TaskID = strPtr(taskID)
	m.FailureReason = strPtr(failure)
	if elapsed.Valid {
		v := elapsed.Int64
		m.ElapsedMs = &v
	}
	m.CreatedAt = parseTime(created)
	return m, nil
}

const chatMessageSelect = `SELECT id, chat_session_id, role, content, task_id, failure_reason, elapsed_ms, created_at FROM chat_messages`

// ListChatMessages returns a session's transcript in ascending order.
func (s *Store) ListChatMessages(ctx context.Context, userID, sessionID string) ([]models.ChatMessage, error) {
	if _, err := s.GetChatSession(ctx, userID, sessionID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		chatMessageSelect+` WHERE chat_session_id = ? ORDER BY created_at ASC, id ASC`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.ChatMessage{}
	for rows.Next() {
		m, err := scanChatMessage(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// SendResult reports the ids produced by SendChatMessage.
type SendResult struct {
	MessageID string
	TaskID    string
	CreatedAt time.Time
	// Replayed is set when the message was there already.
	Replayed bool
}

// SendChatMessage atomically records a user turn and enqueues the agent task
// that will produce the assistant reply: insert chat_message(role=user),
// enqueue agent_task(status=queued) on the session's agent runtime, link the
// message to the task, and touch the session.
func (s *Store) SendChatMessage(ctx context.Context, userID, sessionID, content string) (*SendResult, error) {
	return s.SendChatMessageOnce(ctx, userID, sessionID, content, "")
}

// SendChatMessageOnce sends a message whose id the client chose (ADR 0017).
// The first message with the id wins: a repeat returns it, with Replayed
// set, and starts no second turn. An id of another session is a conflict.
func (s *Store) SendChatMessageOnce(ctx context.Context, userID, sessionID, content, clientID string) (*SendResult, error) {
	if clientID != "" {
		if prior, err := s.ChatReceipt(ctx, userID, sessionID, clientID); err != nil || prior != nil {
			return prior, err
		}
	}
	res, err := s.sendChatMessage(ctx, userID, sessionID, content, clientID)
	if err != nil && clientID != "" && strings.Contains(err.Error(), "UNIQUE") {
		// A concurrent repeat won the insert.
		prior, rerr := s.ChatReceipt(ctx, userID, sessionID, clientID)
		if rerr != nil {
			return nil, rerr
		}
		if prior != nil {
			return prior, nil
		}
		return nil, fmt.Errorf("%w: the message id is taken", ErrConflict)
	}
	return res, err
}

// ChatReceipt returns the message with a client id in a session of the
// user, or nil when there is none. An id of another session is a conflict.
func (s *Store) ChatReceipt(ctx context.Context, userID, sessionID, clientID string) (*SendResult, error) {
	if _, err := s.GetChatSession(ctx, userID, sessionID); err != nil {
		return nil, err
	}
	var session, created string
	var taskID sql.NullString
	err := s.db.QueryRowContext(ctx,
		`SELECT chat_session_id, task_id, created_at FROM chat_messages WHERE id = ? AND role = 'user'`, clientID,
	).Scan(&session, &taskID, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if session != sessionID {
		return nil, fmt.Errorf("%w: the message id is taken", ErrConflict)
	}
	return &SendResult{MessageID: clientID, TaskID: taskID.String, CreatedAt: parseTime(created), Replayed: true}, nil
}

func (s *Store) sendChatMessage(ctx context.Context, userID, sessionID, content, clientID string) (*SendResult, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var agentID string
	var resumeSession, resumeWorkDir sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT agent_id, resume_session_id, resume_work_dir FROM chat_sessions WHERE id = ? AND user_id = ?`,
		sessionID, userID).Scan(&agentID, &resumeSession, &resumeWorkDir)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	var runtimeID string
	err = tx.QueryRowContext(ctx,
		`SELECT runtime_id FROM agents WHERE id = ? AND user_id = ? AND archived_at IS NULL`, agentID, userID).Scan(&runtimeID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: the agent of this chat is archived", ErrConflict)
	}
	if err != nil {
		return nil, err
	}

	now := nowStr()
	msgID := newID()
	if clientID != "" {
		msgID = clientID
	}
	taskID := newID()

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO chat_messages (id, chat_session_id, role, content, task_id, created_at)
		 VALUES (?, ?, 'user', ?, ?, ?)`,
		msgID, sessionID, content, taskID, now); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, chat_session_id, status, prompt, prior_session_id, work_dir, created_at)
		 VALUES (?, ?, ?, ?, ?, 'queued', ?, ?, ?, ?)`,
		taskID, userID, agentID, runtimeID, sessionID, content, nsArg(resumeSession), nsArg(resumeWorkDir), now); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE chat_sessions SET updated_at = ? WHERE id = ?`, now, sessionID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &SendResult{MessageID: msgID, TaskID: taskID, CreatedAt: parseTime(now)}, nil
}

// MarkChatRead clears the unread marker without reordering the session.
func (s *Store) MarkChatRead(ctx context.Context, userID, sessionID string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE chat_sessions SET unread_since = NULL WHERE id = ? AND user_id = ?`, sessionID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// PendingTaskForSession returns the latest non-terminal task for a session, or
// nil when there is none.
func (s *Store) PendingTaskForSession(ctx context.Context, userID, sessionID string) (*models.AgentTask, error) {
	return s.latestTask(ctx, userID, sessionID, true)
}

// LatestTaskForSession returns the most recent task for a session regardless of
// status, or nil when there is none.
func (s *Store) LatestTaskForSession(ctx context.Context, userID, sessionID string) (*models.AgentTask, error) {
	return s.latestTask(ctx, userID, sessionID, false)
}

func (s *Store) latestTask(ctx context.Context, userID, sessionID string, nonTerminalOnly bool) (*models.AgentTask, error) {
	q := `SELECT id, status, created_at FROM agent_tasks WHERE chat_session_id = ? AND user_id = ?`
	if nonTerminalOnly {
		q += ` AND status IN ('queued','dispatched','running')`
	}
	q += ` ORDER BY created_at DESC LIMIT 1`
	var t models.AgentTask
	var created string
	err := s.db.QueryRowContext(ctx, q, sessionID, userID).Scan(&t.ID, &t.Status, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t.CreatedAt = parseTime(created)
	return &t, nil
}

// FindOrCreateAgentSession returns the user's most-recent active session for an
// agent, creating one with the given title when none exists. Used to land
// inbound integration messages (e.g. Lark) on a stable conversation.
func (s *Store) FindOrCreateAgentSession(ctx context.Context, userID, agentID, title string) (string, error) {
	var id string
	err := s.db.QueryRowContext(ctx,
		`SELECT id FROM chat_sessions WHERE user_id = ? AND agent_id = ? AND status = 'active' ORDER BY updated_at DESC LIMIT 1`,
		userID, agentID).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	cs, err := s.CreateChatSession(ctx, userID, agentID, title)
	if err != nil {
		return "", err
	}
	return cs.ID, nil
}
