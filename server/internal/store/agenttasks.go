package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/gump/cotask/server/internal/models"
)

// ClaimTask atomically dequeues the oldest queued task for a runtime, marking
// it dispatched, then resolves the agent/runtime fields the daemon needs to
// execute it. Returns nil when nothing is queued.
func (s *Store) ClaimTask(ctx context.Context, userID, runtimeID string) (*models.ClaimedTask, error) {
	now := nowStr()
	var taskID, agentID, prompt string
	var prior, workDir sql.NullString
	err := s.db.QueryRowContext(ctx,
		`UPDATE agent_tasks SET status = 'dispatched', dispatched_at = ?
		   WHERE id = (
		     SELECT id FROM agent_tasks
		      WHERE runtime_id = ? AND user_id = ? AND status = 'queued'
		      ORDER BY created_at LIMIT 1)
		 RETURNING id, agent_id, prompt, prior_session_id, work_dir`,
		now, runtimeID, userID).Scan(&taskID, &agentID, &prompt, &prior, &workDir)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	ct := &models.ClaimedTask{
		ID:             taskID,
		AgentID:        agentID,
		Prompt:         prompt,
		PriorSessionID: prior.String,
		WorkDir:        workDir.String,
	}
	var customArgs string
	err = s.db.QueryRowContext(ctx,
		`SELECT a.instructions, a.model, a.thinking_level, a.custom_args, r.provider
		   FROM agents a JOIN runtimes r ON r.id = a.runtime_id
		  WHERE a.id = ?`, agentID).
		Scan(&ct.Instructions, &ct.Model, &ct.ThinkingLevel, &customArgs, &ct.Provider)
	if err != nil {
		return nil, err
	}
	ct.CustomArgs = []string{}
	if customArgs != "" {
		_ = json.Unmarshal([]byte(customArgs), &ct.CustomArgs)
		if ct.CustomArgs == nil {
			ct.CustomArgs = []string{}
		}
	}
	return ct, nil
}

// TaskStatus returns a task's current status (used for cancel polling and
// ownership checks).
func (s *Store) TaskStatus(ctx context.Context, userID, taskID string) (string, error) {
	var status string
	err := s.db.QueryRowContext(ctx,
		`SELECT status FROM agent_tasks WHERE id = ? AND user_id = ?`, taskID, userID).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return status, err
}

// StartTask transitions a non-terminal task to running.
func (s *Store) StartTask(ctx context.Context, userID, taskID string) error {
	now := nowStr()
	res, err := s.db.ExecContext(ctx,
		`UPDATE agent_tasks SET status = 'running', started_at = COALESCE(started_at, ?)
		   WHERE id = ? AND user_id = ? AND status NOT IN ('completed','failed','cancelled')`,
		now, taskID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SetTaskSession pins the agent runtime resume pointer onto the task's chat
// session, so the next turn resumes the same conversation.
func (s *Store) SetTaskSession(ctx context.Context, userID, taskID, sessionID, workDir string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE chat_sessions SET resume_session_id = ?, resume_work_dir = ?
		   WHERE id = (SELECT chat_session_id FROM agent_tasks WHERE id = ? AND user_id = ?)`,
		sessionID, workDir, taskID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// AddTaskMessages persists a batch of streamed timeline entries (idempotent on
// (task_id, seq)) and returns them with their stored timestamps for fan-out.
func (s *Store) AddTaskMessages(ctx context.Context, userID, taskID string, msgs []models.TaskMessageInput) ([]models.TaskMessage, error) {
	if _, err := s.TaskStatus(ctx, userID, taskID); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	out := make([]models.TaskMessage, 0, len(msgs))
	for _, m := range msgs {
		now := nowStr()
		input := ""
		if len(m.Input) > 0 {
			input = string(m.Input)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO task_messages (task_id, seq, type, tool, content, input, output, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT(task_id, seq) DO UPDATE SET
			   type=excluded.type, tool=excluded.tool, content=excluded.content,
			   input=excluded.input, output=excluded.output`,
			taskID, m.Seq, m.Type, m.Tool, m.Content, input, m.Output, now); err != nil {
			return nil, err
		}
		out = append(out, models.TaskMessage{
			TaskID:    taskID,
			Seq:       m.Seq,
			Type:      m.Type,
			Tool:      m.Tool,
			Content:   m.Content,
			Input:     m.Input,
			Output:    m.Output,
			CreatedAt: parseTime(now),
		})
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// ListTaskMessages returns a task's timeline entries with seq greater than
// sinceSeq, ascending. Pass 0 for the full timeline.
func (s *Store) ListTaskMessages(ctx context.Context, userID, taskID string, sinceSeq int) ([]models.TaskMessage, error) {
	if _, err := s.TaskStatus(ctx, userID, taskID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT task_id, seq, type, tool, content, input, output, created_at
		   FROM task_messages WHERE task_id = ? AND seq > ? ORDER BY seq ASC`, taskID, sinceSeq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.TaskMessage{}
	for rows.Next() {
		var tm models.TaskMessage
		var typ, tool, content, input, output, created string
		if err := rows.Scan(&tm.TaskID, &tm.Seq, &typ, &tool, &content, &input, &output, &created); err != nil {
			return nil, err
		}
		tm.Type = typ
		tm.Tool = tool
		tm.Content = content
		tm.Output = output
		if input != "" {
			tm.Input = json.RawMessage(input)
		}
		tm.CreatedAt = parseTime(created)
		out = append(out, tm)
	}
	return out, rows.Err()
}

// TaskCompletion reports what a CompleteTask/FailTask produced so the caller
// can publish a 'done'/'error' event.
type TaskCompletion struct {
	ChatSessionID string
	MessageID     string
	ElapsedMs     int64
}

// CompleteTask finalizes a task: mark completed, write the assistant
// transcript message (content + elapsed), pin the resume pointer, and set the
// session unread marker if it was clear.
func (s *Store) CompleteTask(ctx context.Context, userID, taskID, output, sessionID, workDir string) (*TaskCompletion, error) {
	return s.finishTask(ctx, userID, taskID, finishInput{
		status:    "completed",
		output:    output,
		content:   output,
		sessionID: sessionID,
		workDir:   workDir,
	})
}

// FailTask finalizes a task as failed: mark failed, write an assistant message
// carrying the failure reason, pin the resume pointer, and set unread.
func (s *Store) FailTask(ctx context.Context, userID, taskID, errMsg, failureReason, sessionID, workDir string) (*TaskCompletion, error) {
	return s.finishTask(ctx, userID, taskID, finishInput{
		status:        "failed",
		errMsg:        errMsg,
		failureReason: failureReason,
		sessionID:     sessionID,
		workDir:       workDir,
		isFailure:     true,
	})
}

type finishInput struct {
	status        string
	output        string
	content       string
	errMsg        string
	failureReason string
	sessionID     string
	workDir       string
	isFailure     bool
}

func (s *Store) finishTask(ctx context.Context, userID, taskID string, in finishInput) (*TaskCompletion, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var chatSessionID sql.NullString
	var createdStr string
	var startedStr sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT chat_session_id, created_at, started_at FROM agent_tasks WHERE id = ? AND user_id = ?`,
		taskID, userID).Scan(&chatSessionID, &createdStr, &startedStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	now := nowStr()
	startStr := createdStr
	if startedStr.Valid && startedStr.String != "" {
		startStr = startedStr.String
	}
	elapsed := parseTime(now).Sub(parseTime(startStr)).Milliseconds()
	if elapsed < 0 {
		elapsed = 0
	}

	if _, err := tx.ExecContext(ctx,
		`UPDATE agent_tasks SET status = ?, output = ?, error = ?, failure_reason = ?, completed_at = ? WHERE id = ?`,
		in.status, in.output, in.errMsg, in.failureReason, now, taskID); err != nil {
		return nil, err
	}

	result := &TaskCompletion{ElapsedMs: elapsed}
	if chatSessionID.Valid {
		result.ChatSessionID = chatSessionID.String
		if in.sessionID != "" {
			if _, err := tx.ExecContext(ctx,
				`UPDATE chat_sessions SET resume_session_id = ?, resume_work_dir = ? WHERE id = ?`,
				in.sessionID, in.workDir, chatSessionID.String); err != nil {
				return nil, err
			}
		}

		msgID := newID()
		var failure any
		if in.isFailure {
			failure = in.failureReason
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO chat_messages (id, chat_session_id, role, content, task_id, failure_reason, elapsed_ms, created_at)
			 VALUES (?, ?, 'assistant', ?, ?, ?, ?, ?)`,
			msgID, chatSessionID.String, in.content, taskID, failure, elapsed, now); err != nil {
			return nil, err
		}
		result.MessageID = msgID

		if _, err := tx.ExecContext(ctx,
			`UPDATE chat_sessions SET unread_since = COALESCE(unread_since, ?), updated_at = ? WHERE id = ?`,
			now, now, chatSessionID.String); err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return result, nil
}

// CancelTask marks a non-terminal task cancelled. It is a no-op (nil error) for
// already-terminal tasks and ErrNotFound when the task does not exist.
func (s *Store) CancelTask(ctx context.Context, userID, taskID string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE agent_tasks SET status = 'cancelled', completed_at = ?
		   WHERE id = ? AND user_id = ? AND status NOT IN ('completed','failed','cancelled')`,
		nowStr(), taskID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var exists int
		if err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM agent_tasks WHERE id = ? AND user_id = ?`, taskID, userID).Scan(&exists); err != nil {
			return err
		}
		if exists == 0 {
			return ErrNotFound
		}
	}
	return nil
}

// AddTaskUsage records token consumption rows for a task.
func (s *Store) AddTaskUsage(ctx context.Context, userID, taskID string, usage []models.TaskUsage) error {
	if len(usage) == 0 {
		return nil
	}
	if _, err := s.TaskStatus(ctx, userID, taskID); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, u := range usage {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO task_usage (task_id, provider, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens)
			 VALUES (?, ?, ?, ?, ?, ?, ?)`,
			taskID, u.Provider, u.Model, u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens); err != nil {
			return err
		}
	}
	return tx.Commit()
}
