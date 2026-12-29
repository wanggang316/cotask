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
type taskPayloadJSON struct {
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

// validatePrecheckDeadlines parses both job and run deadlines strictly in Go
// (avoiding SQLite lexical text comparison pitfalls on malformed strings or
// non-UTC offsets) and verifies they represent the same unexpired instant on a
// pending schedule run.
func validatePrecheckDeadlines(now time.Time, jobDeadlineRaw, runStatus, runDeadlineRaw string) bool {
	if runStatus != models.RunPending {
		return false
	}
	jobDL, err1 := parseStrictTime(jobDeadlineRaw)
	runDL, err2 := parseStrictTime(runDeadlineRaw)
	if err1 != nil || err2 != nil {
		return false
	}
	return jobDL.Equal(runDL) && jobDL.After(now)
}

// QuarantinedTask records an otherwise-eligible queued job that was failed in
// place during claim because its stored payload JSON could not be decoded.
type QuarantinedTask struct {
	TaskID        string
	ChatSessionID string
	MessageID     string
	RoomTaskID    string
	BotProjectID  string
	BotChatID     string
	Error         string
	FailureReason string
}

// ClaimTask atomically dequeues the oldest eligible queued job that a runtime
// can start, quarantining any eligible queued rows with malformed JSON
// payloads so they never block valid work behind them.
func (s *Store) ClaimTask(ctx context.Context, userID, runtimeID string) (*models.ClaimedTask, error) {
	ct, _, err := s.ClaimTaskWithQuarantine(ctx, userID, runtimeID)
	return ct, err
}

// ClaimTaskWithQuarantine streams queued candidates with O(1) memory inside a
// single write transaction, skips ineligible linked or past-deadline rows
// before decoding payload JSON, quarantines eligible rows whose payload JSON
// is malformed in the committed transaction, and samples time.Now().UTC()
// immediately before each guarded state transition.
func (s *Store) ClaimTaskWithQuarantine(ctx context.Context, userID, runtimeID string) (*models.ClaimedTask, []QuarantinedTask, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	type claimCandidate struct {
		id, sortKey, agentID, prompt, kind, payload string
		prior, workDir, role, deadlineAt            sql.NullString
		chatSessionID, roomTaskID, projectID        sql.NullString
		botChatID                                   sql.NullString
		runID, runStatus, runDeadline               sql.NullString
	}
	type scanAction int
	const (
		actionNone scanAction = iota
		actionQuarantine
		actionClaim
	)

	var (
		picked         *claimCandidate
		pickedPayload  taskPayloadJSON
		pickedPrecheck bool
		quarantined    []QuarantinedTask
		afterSortKey   string
		afterID        string
	)

	for {
		rows, qerr := tx.QueryContext(ctx,
			`SELECT t.id, rtrim(t.created_at, 'Z'), t.agent_id, t.prompt, t.prior_session_id, t.work_dir,
			        t.kind, t.payload, t.role, t.deadline_at,
			        t.chat_session_id, t.room_task_id, t.project_id, t.bot_chat_id,
			        sr.id, sr.status, sr.precheck_deadline_at
			   FROM agent_tasks t
			   JOIN agents a ON a.id = t.agent_id
			   LEFT JOIN schedule_runs sr ON sr.precheck_job_id = t.id
			  WHERE t.runtime_id = ? AND t.user_id = ? AND t.status = 'queued'
			    AND (? = '' OR rtrim(t.created_at, 'Z') > ? OR (rtrim(t.created_at, 'Z') = ? AND t.id > ?))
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
			  ORDER BY rtrim(t.created_at, 'Z'), t.id`,
			runtimeID, userID,
			afterID, afterSortKey, afterSortKey, afterID,
			projectOwnerLimit, runtimeExecLimit)
		if qerr != nil {
			return nil, nil, qerr
		}

		action := actionNone
		var target claimCandidate
		var targetPayload taskPayloadJSON
		var targetPrecheck bool
		var quarantineErr error
		lastID := ""

		for rows.Next() {
			var c claimCandidate
			if serr := rows.Scan(
				&c.id, &c.sortKey, &c.agentID, &c.prompt, &c.prior, &c.workDir,
				&c.kind, &c.payload, &c.role, &c.deadlineAt,
				&c.chatSessionID, &c.roomTaskID, &c.projectID, &c.botChatID,
				&c.runID, &c.runStatus, &c.runDeadline,
			); serr != nil {
				rows.Close()
				return nil, nil, serr
			}
			if c.id == lastID {
				continue
			}
			lastID = c.id
			afterSortKey, afterID = c.sortKey, c.id

			// Check linked precheck and explicit deadline eligibility before
			// decoding payload JSON so expired or ineligible rows are skipped
			// without failing the claim transaction.
			checkNow := time.Now().UTC()
			if c.runID.Valid {
				if !validatePrecheckDeadlines(checkNow, c.deadlineAt.String, c.runStatus.String, c.runDeadline.String) {
					continue
				}
			} else if c.deadlineAt.Valid && strings.TrimSpace(c.deadlineAt.String) != "" {
				dl, perr := parseStrictTime(c.deadlineAt.String)
				if perr != nil || !dl.After(checkNow) {
					continue
				}
			}

			// Decode payload into a fresh zeroed struct so no partial decode
			// can leak across candidates.
			var p taskPayloadJSON
			if c.payload != "" {
				if uerr := json.Unmarshal([]byte(c.payload), &p); uerr != nil {
					action = actionQuarantine
					target = c
					quarantineErr = uerr
					break
				}
			}
			// Skip unlinked precheck payloads that lack a live pending run.
			if !c.runID.Valid && p.IsPrecheck {
				continue
			}

			action = actionClaim
			target = c
			targetPayload = p
			targetPrecheck = c.runID.Valid
			break
		}
		rowsErr := rows.Err()
		rows.Close()
		if rowsErr != nil {
			return nil, nil, rowsErr
		}

		switch action {
		case actionNone:
			goto doneScan
		case actionQuarantine:
			nowStrVal := time.Now().UTC().Format(rfc3339)
			reason := fmt.Sprintf("malformed job payload: %v", quarantineErr)
			res, uerr := tx.ExecContext(ctx,
				`UPDATE agent_tasks SET status = 'failed', error = ?, failure_reason = ?, completed_at = ?
				  WHERE id = ? AND status = 'queued'`,
				reason, reason, nowStrVal, target.id)
			if uerr != nil {
				return nil, nil, uerr
			}
			if n, _ := res.RowsAffected(); n == 1 {
				q := QuarantinedTask{
					TaskID:        target.id,
					ChatSessionID: target.chatSessionID.String,
					RoomTaskID:    target.roomTaskID.String,
					Error:         reason,
					FailureReason: reason,
				}
				if target.projectID.Valid && target.role.String == engine.BotRole {
					q.BotProjectID = target.projectID.String
					q.BotChatID = target.botChatID.String
				}
				if target.chatSessionID.Valid {
					msgID := newID()
					if _, ierr := tx.ExecContext(ctx,
						`INSERT INTO chat_messages (id, chat_session_id, role, content, task_id, failure_reason, elapsed_ms, created_at)
						 VALUES (?, ?, 'assistant', '', ?, ?, 0, ?)`,
						msgID, target.chatSessionID.String, target.id, reason, nowStrVal); ierr != nil {
						return nil, nil, ierr
					}
					if _, serr := tx.ExecContext(ctx,
						`UPDATE chat_sessions SET unread_since = COALESCE(unread_since, ?), updated_at = ? WHERE id = ?`,
						nowStrVal, nowStrVal, target.chatSessionID.String); serr != nil {
						return nil, nil, serr
					}
					q.MessageID = msgID
				}
				quarantined = append(quarantined, q)
			}
			continue
		case actionClaim:
			// Re-sample the clock after closing the cursor and immediately
			// before the guarded transition so pool waits or long scans cannot
			// admit a deadline that expired in flight.
			dispatchNow := time.Now().UTC()
			if targetPrecheck {
				if !validatePrecheckDeadlines(dispatchNow, target.deadlineAt.String, target.runStatus.String, target.runDeadline.String) {
					continue
				}
			} else if target.deadlineAt.Valid && strings.TrimSpace(target.deadlineAt.String) != "" {
				dl, perr := parseStrictTime(target.deadlineAt.String)
				if perr != nil || !dl.After(dispatchNow) {
					continue
				}
			}
			res, uerr := tx.ExecContext(ctx,
				`UPDATE agent_tasks SET status = 'dispatched', dispatched_at = ?
				  WHERE id = ? AND status = 'queued'`,
				dispatchNow.Format(rfc3339), target.id)
			if uerr != nil {
				return nil, nil, uerr
			}
			if n, _ := res.RowsAffected(); n == 1 {
				cCopy := target
				picked = &cCopy
				pickedPayload = targetPayload
				pickedPrecheck = targetPrecheck
				goto doneScan
			}
		}
	}

doneScan:
	if picked == nil && len(quarantined) == 0 {
		return nil, nil, nil
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	if picked == nil {
		return nil, quarantined, nil
	}

	taskID, agentID, kind, role := picked.id, picked.agentID, picked.kind, picked.role
	ct := &models.ClaimedTask{
		ID:             taskID,
		AgentID:        agentID,
		Prompt:         picked.prompt,
		PriorSessionID: picked.prior.String,
		WorkDir:        picked.workDir.String,
		Kind:           kind,
		DeadlineAt:     picked.deadlineAt.String,
		Env:            pickedPayload.Env,
		Script:         pickedPayload.Script,
		TimeoutSec:     pickedPayload.TimeoutSec,
		IsPrecheck:     pickedPrecheck,
		Scratch:        pickedPayload.Scratch,
		ReadOnly:       pickedPayload.ReadOnly,
		ScanMode:       pickedPayload.ScanMode,
		Workspace:      pickedPayload.Workspace,
	}
	if ct.DeadlineAt == "" && pickedPayload.DeadlineAt != "" {
		ct.DeadlineAt = pickedPayload.DeadlineAt
	}
	if pickedPayload.Model != "" {
		ct.Model = pickedPayload.Model
	}
	if pickedPayload.ThinkingLevel != "" {
		ct.ThinkingLevel = pickedPayload.ThinkingLevel
	}
	var customArgs, customEnv, agentModel, agentThinking string
	err = s.db.QueryRowContext(ctx,
		`SELECT a.instructions, a.model, a.thinking_level, a.custom_args, a.custom_env, r.provider
		   FROM agents a JOIN runtimes r ON r.id = a.runtime_id
		  WHERE a.id = ?`, agentID).
		Scan(&ct.Instructions, &agentModel, &agentThinking, &customArgs, &customEnv, &ct.Provider)
	if err != nil {
		return nil, quarantined, err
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
			return nil, quarantined, s.failClaimed(ctx, taskID, "the environment of the agent cannot be read: "+err.Error())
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
		return nil, quarantined, err
	}
	if team.Valid {
		if ct.Env == nil {
			ct.Env = map[string]string{}
		}
		ct.Env["COTASK_TEAM"] = team.String
	}
	ct.CustomArgs = []string{}
	if !ct.ReadOnly && customArgs != "" {
		_ = json.Unmarshal([]byte(customArgs), &ct.CustomArgs)
		if ct.CustomArgs == nil {
			ct.CustomArgs = []string{}
		}
	}
	return ct, quarantined, nil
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

// StartTask transitions a claimed task to running inside a write transaction.
// It samples time.Now().UTC() after checking out the DB connection and reading
// the candidate row, immediately before checking deadlines and persisting
// started_at. Precheck jobs require strictly parsed, matching, unexpired job
// and pending-run deadlines; on expiry no rows are modified.
func (s *Store) StartTask(ctx context.Context, userID, taskID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var status, payload string
	var deadline, runID, runStatus, runDeadline sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT t.status, t.payload, t.deadline_at, sr.id, sr.status, sr.precheck_deadline_at
		   FROM agent_tasks t
		   LEFT JOIN schedule_runs sr ON sr.precheck_job_id = t.id
		  WHERE t.id = ? AND t.user_id = ?`,
		taskID, userID).Scan(&status, &payload, &deadline, &runID, &runStatus, &runDeadline)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if status != "dispatched" && status != "running" {
		return ErrNotFound
	}

	isPrecheck := runID.Valid
	if !isPrecheck && payload != "" {
		var p taskPayloadJSON
		if json.Unmarshal([]byte(payload), &p) == nil && p.IsPrecheck {
			isPrecheck = true
		}
	}

	// Sample the clock after acquiring the transaction and reading the row,
	// immediately before checking expiry and writing started_at.
	nowUTC := time.Now().UTC()
	if isPrecheck {
		if !runID.Valid || !validatePrecheckDeadlines(nowUTC, deadline.String, runStatus.String, runDeadline.String) {
			return ErrConflict
		}
	} else if deadline.Valid && strings.TrimSpace(deadline.String) != "" {
		dl, perr := parseStrictTime(deadline.String)
		if perr != nil || !dl.After(nowUTC) {
			return ErrConflict
		}
	}

	res, err := tx.ExecContext(ctx,
		`UPDATE agent_tasks SET status = 'running', started_at = COALESCE(started_at, ?)
		  WHERE id = ? AND user_id = ? AND status IN ('dispatched', 'running')`,
		nowUTC.Format(rfc3339), taskID, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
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
