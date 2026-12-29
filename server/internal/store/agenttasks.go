package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
)

const projectOwnerLimit = 3
const runtimeExecLimit = 2

// ClaimTask atomically dequeues the oldest queued job that a runtime can
// start, marking it dispatched, then resolves the agent/runtime fields the
// daemon needs to execute it. Returns nil when no job can start.
//
// The server decides how much runs at a time: a turn waits while its agent
// already runs max_concurrent_tasks turns. A workspace or exec job needs the
// machine, not the agent, so it never waits for a turn. Owner and bot turns
// bypass that limit. Count only outstanding owner turns in the
// same project. A reply frees capacity before the daemon finishes cleanup.
func (s *Store) ClaimTask(ctx context.Context, userID, runtimeID string) (*models.ClaimedTask, error) {
	now := nowStr()
	nowLink := linkTime(time.Now().UTC())
	var taskID, agentID, prompt, kind, payload string
	var prior, workDir, role, deadlineAt sql.NullString
	err := s.db.QueryRowContext(ctx,
		`UPDATE agent_tasks SET status = 'dispatched', dispatched_at = ?
		   WHERE id = (
		     SELECT t.id FROM agent_tasks t JOIN agents a ON a.id = t.agent_id
		      WHERE t.runtime_id = ? AND t.user_id = ? AND t.status = 'queued'
		        AND (
		          (NOT EXISTS (SELECT 1 FROM schedule_runs sr WHERE sr.precheck_job_id = t.id)
		            AND (t.deadline_at IS NULL OR t.deadline_at > ?))
		          OR (EXISTS (
		                SELECT 1 FROM schedule_runs sr
		                 WHERE sr.precheck_job_id = t.id
		                   AND sr.status = 'pending'
		                   AND sr.precheck_deadline_at IS NOT NULL
		                   AND TRIM(sr.precheck_deadline_at) != ''
		                   AND sr.precheck_deadline_at > ?
		              )
		              AND t.deadline_at IS NOT NULL
		              AND TRIM(t.deadline_at) != ''
		              AND t.deadline_at > ?)
		        )
		        AND (COALESCE(t.role, '') != 'owner' OR (
		          SELECT COUNT(*) FROM agent_tasks r
		          JOIN tasks issue ON issue.id = r.room_task_id
		          JOIN task_contexts c ON c.task_id = issue.id
		          WHERE r.role = 'owner' AND r.status IN ('dispatched','running')
		            AND issue.project_id = (SELECT project_id FROM tasks WHERE id = t.room_task_id)
		            AND json_extract(c.state,'$.owner.jobId') = r.id
		            AND json_extract(c.state,'$.owner.replied') IS NOT TRUE
		        ) < ?)
		        AND (t.kind != 'exec' OR (
		              SELECT COUNT(*) FROM agent_tasks r
		               WHERE r.runtime_id = t.runtime_id AND r.kind = 'exec'
		                 AND r.status IN ('dispatched', 'running')
		            ) < ?)
		        AND (t.kind != 'turn' OR COALESCE(t.role, '') IN ('owner', 'bot') OR (
		              SELECT COUNT(*) FROM agent_tasks r
		               WHERE r.agent_id = t.agent_id AND r.kind = 'turn'
		                 AND COALESCE(r.role, '') NOT IN ('owner', 'bot')
		                 AND r.status IN ('dispatched', 'running')
		            ) < MAX(a.max_concurrent_tasks, 1))
		      -- RFC3339Nano trims trailing zeros. Sort .1 before .101 by removing the UTC suffix.
		      ORDER BY rtrim(t.created_at, 'Z'), t.id LIMIT 1)
		 RETURNING id, agent_id, prompt, prior_session_id, work_dir, kind, payload, role, deadline_at`,
		now, runtimeID, userID, nowLink, nowLink, nowLink, projectOwnerLimit, runtimeExecLimit).Scan(&taskID, &agentID, &prompt, &prior, &workDir, &kind, &payload, &role, &deadlineAt)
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
		Kind:           kind,
		DeadlineAt:     deadlineAt.String,
	}
	if payload != "" {
		var p struct {
			Env           map[string]string   `json:"env"`
			Script        string              `json:"script"`
			TimeoutSec    int                 `json:"timeoutSec"`
			DeadlineAt    string              `json:"deadlineAt"`
			IsPrecheck    bool                `json:"isPrecheck"`
			Scratch       bool                `json:"scratch"`
			ReadOnly      bool                `json:"readOnly"`
			ScanMode      string              `json:"scanMode"`
			Workspace     *models.WorkspaceOp `json:"workspace"`
			Model         string              `json:"model"`
			ThinkingLevel string              `json:"thinkingLevel"`
		}
		if err := json.Unmarshal([]byte(payload), &p); err != nil {
			return nil, err
		}
		ct.Env, ct.Script, ct.TimeoutSec, ct.IsPrecheck, ct.Scratch, ct.ReadOnly, ct.ScanMode, ct.Workspace =
			p.Env, p.Script, p.TimeoutSec, p.IsPrecheck, p.Scratch, p.ReadOnly, p.ScanMode, p.Workspace
		if ct.DeadlineAt == "" && p.DeadlineAt != "" {
			ct.DeadlineAt = p.DeadlineAt
		}
		if p.Model != "" {
			ct.Model = p.Model
		}
		if p.ThinkingLevel != "" {
			ct.ThinkingLevel = p.ThinkingLevel
		}
	}
	var linkedPrecheck int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM schedule_runs WHERE precheck_job_id = ?`, taskID).Scan(&linkedPrecheck); err != nil {
		return nil, err
	}
	if linkedPrecheck > 0 {
		ct.IsPrecheck = true
	}
	if ct.IsPrecheck {
		dl, perr := parseStrictTime(ct.DeadlineAt)
		if perr != nil || !dl.After(time.Now().UTC()) {
			return nil, s.failClaimed(ctx, taskID, "precheck job missing valid unexpired deadline")
		}
	}
	var customArgs, customEnv, agentModel, agentThinking string
	err = s.db.QueryRowContext(ctx,
		`SELECT a.instructions, a.model, a.thinking_level, a.custom_args, a.custom_env, r.provider
		   FROM agents a JOIN runtimes r ON r.id = a.runtime_id
		  WHERE a.id = ?`, agentID).
		Scan(&ct.Instructions, &agentModel, &agentThinking, &customArgs, &customEnv, &ct.Provider)
	if err != nil {
		return nil, err
	}
	if ct.Model == "" {
		ct.Model = agentModel
	}
	if ct.ThinkingLevel == "" {
		ct.ThinkingLevel = agentThinking
	}
	// Streaming turns of bots and workflow handlers accept live mid-turn input
	// when their provider supports it.
	isHandler := kind == "turn" && role.String != "" && role.String != engine.OwnerRole && role.String != engine.BotRole
	ct.AcceptsInput = (role.String == engine.BotRole || isHandler) && ct.Provider == "claude"
	// The agent's own variables go to its turns. A variable of the job wins.
	if kind == "turn" || kind == "" {
		agentEnv, err := s.openEnv(agentID, customEnv)
		if err != nil {
			// The job is dispatched already; left so, it would hold its
			// agent for ever. It fails, so that its run can tell why.
			return nil, s.failClaimed(ctx, taskID, "the environment of the agent cannot be read: "+err.Error())
		}
		if len(agentEnv) > 0 {
			merged := make(map[string]string, len(agentEnv)+len(ct.Env))
			for k, v := range agentEnv {
				merged[k] = v
			}
			for k, v := range ct.Env {
				merged[k] = v
			}
			ct.Env = merged
		}
	}
	// A job of a task runs in the team of the task, and a turn of the bot in
	// the team of its project: a cotask command of the agent acts in that
	// team. It wins over a variable of the agent.
	var team sql.NullString
	err = s.db.QueryRowContext(ctx,
		`SELECT tm.slug FROM agent_tasks j
		   LEFT JOIN tasks t ON t.id = j.room_task_id
		   LEFT JOIN projects p ON p.id = j.project_id
		   JOIN teams tm ON tm.id = COALESCE(t.team_id, p.team_id)
		  WHERE j.id = ?`, taskID).Scan(&team)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if team.Valid {
		if ct.Env == nil {
			ct.Env = map[string]string{}
		}
		ct.Env["COTASK_TEAM"] = team.String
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

// JobFailedError reports a claimed job that cannot run, and that the store
// failed. RoomTaskID is the task whose run waits for the job, or "".
type JobFailedError struct {
	RoomTaskID string
	Reason     string
}

func (e *JobFailedError) Error() string { return "the job failed: " + e.Reason }

// failClaimed fails a dispatched job with the reason.
func (s *Store) failClaimed(ctx context.Context, jobID, reason string) error {
	var room sql.NullString
	err := s.db.QueryRowContext(ctx,
		`UPDATE agent_tasks SET status = 'failed', error = ?, failure_reason = ?, completed_at = ?
		  WHERE id = ? RETURNING room_task_id`, reason, reason, nowStr(), jobID).Scan(&room)
	if err != nil {
		return err
	}
	return &JobFailedError{RoomTaskID: room.String, Reason: reason}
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

// StartTask transitions a claimed non-expired task to running. It rejects
// queued, cancelled, completed, failed, or past-deadline tasks atomically.
// Precheck jobs additionally require a non-empty unexpired deadline and a live
// pending schedule_runs row with an unexpired precheck deadline.
func (s *Store) StartTask(ctx context.Context, userID, taskID string) error {
	now := nowStr()
	nowLink := linkTime(time.Now().UTC())
	res, err := s.db.ExecContext(ctx,
		`UPDATE agent_tasks SET status = 'running', started_at = COALESCE(started_at, ?)
		   WHERE id = ? AND user_id = ?
		     AND status IN ('dispatched', 'running')
		     AND (
		       (NOT EXISTS (SELECT 1 FROM schedule_runs sr WHERE sr.precheck_job_id = agent_tasks.id)
		         AND (deadline_at IS NULL OR deadline_at > ?))
		       OR (EXISTS (
		             SELECT 1 FROM schedule_runs sr
		              WHERE sr.precheck_job_id = agent_tasks.id
		                AND sr.status = 'pending'
		                AND sr.precheck_deadline_at IS NOT NULL
		                AND TRIM(sr.precheck_deadline_at) != ''
		                AND sr.precheck_deadline_at > ?
		           )
		           AND deadline_at IS NOT NULL
		           AND TRIM(deadline_at) != ''
		           AND deadline_at > ?)
		     )`,
		now, taskID, userID, nowLink, nowLink, nowLink)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var status string
		var deadline sql.NullString
		var isPrecheck int
		qerr := s.db.QueryRowContext(ctx,
			`SELECT status, deadline_at,
			        EXISTS (SELECT 1 FROM schedule_runs sr WHERE sr.precheck_job_id = agent_tasks.id)
			   FROM agent_tasks WHERE id = ? AND user_id = ?`,
			taskID, userID).Scan(&status, &deadline, &isPrecheck)
		if errors.Is(qerr, sql.ErrNoRows) {
			return ErrNotFound
		}
		if qerr != nil {
			return qerr
		}
		if status == "dispatched" || status == "running" {
			if isPrecheck != 0 {
				return ErrConflict
			}
			if deadline.Valid && strings.TrimSpace(deadline.String) != "" && deadline.String <= nowLink {
				return ErrConflict
			}
		}
		return ErrNotFound
	}
	return nil
}

// SetTaskSession records the agent session of a job. For a chat turn it also
// pins the resume pointer onto the chat session, so the next turn resumes the
// same conversation. The engine reads the session of a run's turn from the
// job.
func (s *Store) SetTaskSession(ctx context.Context, userID, taskID, sessionID, workDir string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE agent_tasks SET session_id = ?, work_dir = COALESCE(NULLIF(?, ''), work_dir) WHERE id = ? AND user_id = ?`, sessionID, workDir, taskID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	_, err = s.db.ExecContext(ctx,
		`UPDATE chat_sessions SET resume_session_id = ?, resume_work_dir = ?
		   WHERE id = (SELECT chat_session_id FROM agent_tasks WHERE id = ? AND user_id = ?)`,
		sessionID, workDir, taskID, userID)
	return err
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
	return scanTaskMessages(rows)
}

// BotTurnMessages returns the timeline entries of a job of the bot of a
// project, ascending. A job of another project has none.
func (s *Store) BotTurnMessages(ctx context.Context, projectID, jobID string) ([]models.TaskMessage, error) {
	return botTurnMessages(ctx, s.db, projectID, jobID)
}

func botTurnMessages(ctx context.Context, db interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, projectID, jobID string) ([]models.TaskMessage, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT m.task_id, m.seq, m.type, m.tool, m.content, m.input, m.output, m.created_at
		   FROM task_messages m JOIN agent_tasks j ON j.id = m.task_id
		  WHERE m.task_id = ? AND j.project_id = ? ORDER BY m.seq ASC`, jobID, projectID)
	if err != nil {
		return nil, err
	}
	return scanTaskMessages(rows)
}

// JobBotProject returns the project of a job of a bot of the user, or "" for
// another job.
func (s *Store) JobBotProject(ctx context.Context, userID, jobID string) (string, error) {
	var projectID sql.NullString
	err := s.db.QueryRowContext(ctx,
		`SELECT CASE WHEN status IN ('queued', 'running', 'dispatched') THEN project_id END FROM agent_tasks WHERE id = ? AND user_id = ?`, jobID, userID).Scan(&projectID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return projectID.String, err
}

func scanTaskMessages(rows *sql.Rows) ([]models.TaskMessage, error) {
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
	// RoomTaskID is the task whose room the job belongs to, empty for chat.
	RoomTaskID string
	// BotProjectID is the project of a turn of its bot.
	BotProjectID string
	// BotChatID is set when the bot turn belongs to a topic chat.
	BotChatID string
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

	var chatSessionID, roomTaskID, botProjectID, botChatID sql.NullString
	var createdStr, curStatus string
	var startedStr sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT chat_session_id, room_task_id, project_id, bot_chat_id, status, created_at, started_at FROM agent_tasks WHERE id = ? AND user_id = ?`,
		taskID, userID).Scan(&chatSessionID, &roomTaskID, &botProjectID, &botChatID, &curStatus, &createdStr, &startedStr)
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

	result := &TaskCompletion{ElapsedMs: elapsed, RoomTaskID: roomTaskID.String, BotProjectID: botProjectID.String, BotChatID: botChatID.String}
	// A job that the engine already cancelled stays cancelled: the report of
	// its process arrives late and must not look like a result.
	if curStatus == "cancelled" {
		return result, tx.Commit()
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE agent_tasks SET status = ?, output = ?, error = ?, failure_reason = ?, completed_at = ?,
		        session_id = COALESCE(NULLIF(?, ''), session_id), work_dir = COALESCE(NULLIF(?, ''), work_dir)
		  WHERE id = ?`,
		in.status, in.output, in.errMsg, in.failureReason, now, in.sessionID, in.workDir, taskID); err != nil {
		return nil, err
	}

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

// JobRoomTask returns the task whose room a job belongs to, empty for a chat
// turn.
func (s *Store) JobRoomTask(ctx context.Context, userID, jobID string) (string, error) {
	var taskID sql.NullString
	err := s.db.QueryRowContext(ctx,
		`SELECT room_task_id FROM agent_tasks WHERE id = ? AND user_id = ?`, jobID, userID).Scan(&taskID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return taskID.String, err
}
