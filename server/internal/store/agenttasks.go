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
	projectOwnerLimit      = 3
	runtimeExecLimit       = 2
	claimPageSize          = 64
	maxQuarantinesPerClaim = 64
	claimCommitReserve     = 50 * time.Millisecond
)

// taskPayloadJSON is the JSON object stored in agent_tasks.payload.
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

// decodeTaskPayload strictly decodes a JSON object payload into a fresh
// taskPayloadJSON value. Empty strings, JSON null, arrays, and primitives are
// rejected because agent_tasks.payload always stores a JSON object.
func decodeTaskPayload(raw string) (taskPayloadJSON, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || trimmed[0] != '{' {
		return taskPayloadJSON{}, fmt.Errorf("payload must be a JSON object")
	}
	var p taskPayloadJSON
	if err := json.Unmarshal([]byte(trimmed), &p); err != nil {
		return taskPayloadJSON{}, err
	}
	return p, nil
}

// validateBotScanInvariants enforces kind, read-only isolation, directory
// policy, and non-precheck separation for proactive look-around scans
// (role == "bot_scan"), and rejects contradictory scan/precheck markers.
func validateBotScanInvariants(role, kind string, p taskPayloadJSON, workDir string, hasLinkedRun bool) error {
	if role == engine.BotScanRole {
		if kind != "turn" {
			return fmt.Errorf("bot_scan job requires kind=turn, got %q", kind)
		}
		if p.IsPrecheck || hasLinkedRun {
			return fmt.Errorf("bot_scan job must not carry precheck markers")
		}
		if !p.ReadOnly {
			return fmt.Errorf("bot_scan job requires readOnly=true")
		}
		wd := strings.TrimSpace(workDir)
		switch p.ScanMode {
		case "direct":
			if wd == "" {
				return fmt.Errorf("bot_scan direct mode requires a non-empty workDir")
			}
		case "delegate":
			if wd != "" {
				return fmt.Errorf("bot_scan delegate mode requires an empty workDir")
			}
		default:
			return fmt.Errorf("bot_scan job requires scanMode direct or delegate, got %q", p.ScanMode)
		}
		return nil
	}
	if (p.ReadOnly || strings.TrimSpace(p.ScanMode) != "") && (p.IsPrecheck || hasLinkedRun) {
		return fmt.Errorf("job must not combine scan and precheck markers")
	}
	return nil
}

// claimBudgetTight reports whether ctx is canceled or too close to its
// deadline to safely stage additional quarantine writes before committing.
func claimBudgetTight(ctx context.Context) bool {
	if ctx.Err() != nil {
		return true
	}
	if dl, ok := ctx.Deadline(); ok && time.Until(dl) < claimCommitReserve {
		return true
	}
	return false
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
// place during claim because its stored payload JSON or scan invariants were
// invalid.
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
// can start, quarantining eligible queued rows with invalid payloads so they
// never block valid work behind them.
func (s *Store) ClaimTask(ctx context.Context, userID, runtimeID string) (*models.ClaimedTask, error) {
	ct, _, err := s.ClaimTaskWithQuarantine(ctx, userID, runtimeID)
	return ct, err
}

// ClaimTaskWithQuarantine fetches bounded candidate pages (claimPageSize)
// inside a single write transaction, skips ineligible linked or past-deadline
// rows before decoding payload JSON, quarantines up to maxQuarantinesPerClaim
// invalid rows per transaction so each poll bounds candidate memory,
// notification count, and SQLite write-lock duration, and samples
// time.Now().UTC() immediately before each guarded state transition. The 50ms
// deadline reserve makes a best-effort attempt to commit partial quarantine
// progress before deadline expiry, whereas explicit context cancellation still
// rolls back uncommitted work.
func (s *Store) ClaimTaskWithQuarantine(ctx context.Context, userID, runtimeID string) (*models.ClaimedTask, []QuarantinedTask, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	var activeExecs int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM agent_tasks
		  WHERE runtime_id = ? AND kind = 'exec' AND status IN ('dispatched', 'running')`,
		runtimeID).Scan(&activeExecs); err != nil {
		return nil, nil, err
	}

	type claimCandidate struct {
		id, sortKey, agentID, prompt, kind, payload string
		prior, workDir, role, deadlineAt            sql.NullString
		chatSessionID, roomTaskID, projectID        sql.NullString
		botChatID                                   sql.NullString
		runID, runStatus, runDeadline               sql.NullString
	}

	var (
		picked         *claimCandidate
		pickedPayload  taskPayloadJSON
		pickedPrecheck bool
		quarantined    []QuarantinedTask
		afterSortKey   string
		afterID        string
	)

	page := make([]claimCandidate, 0, claimPageSize)

	for {
		if len(quarantined) >= maxQuarantinesPerClaim {
			break
		}
		if len(quarantined) > 0 && claimBudgetTight(ctx) {
			break
		}

		rows, qerr := tx.QueryContext(ctx,
			`SELECT t.id, rtrim(t.created_at, 'Z'), t.agent_id, t.prompt, t.prior_session_id, t.work_dir,
			        t.kind, t.payload, t.role, t.deadline_at,
			        t.chat_session_id, t.room_task_id, t.project_id, t.bot_chat_id,
			        sr.id, sr.status, sr.precheck_deadline_at
			   FROM agent_tasks t
			   JOIN agents a ON a.id = t.agent_id
			   LEFT JOIN tasks rt ON rt.id = t.room_task_id
			   LEFT JOIN (
			     SELECT issue.project_id, COUNT(*) AS active_owners
			       FROM agent_tasks r
			       JOIN tasks issue ON issue.id = r.room_task_id
			       JOIN task_contexts c ON c.task_id = issue.id
			      WHERE r.role = 'owner'
			        AND r.status IN ('dispatched', 'running')
			        AND CASE
			              WHEN json_valid(c.state) THEN
			                CASE
			                  WHEN json_extract(c.state, '$.owner.jobId') = r.id
			                   AND json_extract(c.state, '$.owner.replied') IS NOT TRUE
			                  THEN 1
			                  ELSE 0
			                END
			              ELSE 1
			            END = 1
			      GROUP BY issue.project_id
			   ) aoc ON aoc.project_id = rt.project_id
			   LEFT JOIN (
			     SELECT agent_id, COUNT(*) AS active_turns
			       FROM agent_tasks
			      WHERE kind = 'turn'
			        AND COALESCE(role, '') NOT IN ('owner', 'bot')
			        AND status IN ('dispatched', 'running')
			      GROUP BY agent_id
			   ) atc ON atc.agent_id = t.agent_id
			   LEFT JOIN schedule_runs sr ON sr.precheck_job_id = t.id
			  WHERE t.runtime_id = ? AND t.user_id = ? AND t.status = 'queued'
			    AND (? = '' OR rtrim(t.created_at, 'Z') > ? OR (rtrim(t.created_at, 'Z') = ? AND t.id > ?))
			    AND (COALESCE(t.role, '') != 'owner' OR COALESCE(aoc.active_owners, 0) < ?)
			    AND (t.kind != 'exec' OR ? < ?)
			    AND (t.kind != 'turn' OR COALESCE(t.role, '') IN ('owner', 'bot')
			         OR COALESCE(atc.active_turns, 0) < MAX(a.max_concurrent_tasks, 1))
			  -- RFC3339Nano trims trailing zeros. Sort .1 before .101 by removing the UTC suffix.
			  ORDER BY rtrim(t.created_at, 'Z'), t.id
			  LIMIT ?`,
			runtimeID, userID,
			afterID, afterSortKey, afterSortKey, afterID,
			projectOwnerLimit, activeExecs, runtimeExecLimit,
			claimPageSize)
		if qerr != nil {
			if len(quarantined) > 0 && ctx.Err() != nil {
				break
			}
			return nil, nil, qerr
		}

		page = page[:0]
		rawRowCount := 0
		lastID := ""
		for rows.Next() {
			rawRowCount++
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
			afterSortKey, afterID = c.sortKey, c.id
			if c.id == lastID {
				continue
			}
			lastID = c.id
			page = append(page, c)
		}
		rowsErr := rows.Err()
		rows.Close()
		if rowsErr != nil {
			if len(quarantined) > 0 && ctx.Err() != nil {
				break
			}
			return nil, nil, rowsErr
		}
		if len(page) == 0 {
			break
		}

		budgetStopped := false
		for i := range page {
			c := page[i]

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

			// Strictly decode payload into a fresh JSON object struct so empty
			// strings, JSON null, non-objects, and partial decodes are rejected.
			// Validate scan and precheck marker invariants before skipping
			// unlinked prechecks so damaged scan rows are quarantined instead
			// of staying queued.
			var quarantineReason string
			p, uerr := decodeTaskPayload(c.payload)
			if uerr != nil {
				quarantineReason = fmt.Sprintf("malformed job payload: %v", uerr)
			} else if verr := validateBotScanInvariants(c.role.String, c.kind, p, c.workDir.String, c.runID.Valid); verr != nil {
				quarantineReason = fmt.Sprintf("invalid scan job payload: %v", verr)
			} else if !c.runID.Valid && p.IsPrecheck {
				// Skip ordinary unlinked valid-JSON precheck payloads that lack a live pending run.
				continue
			}

			if quarantineReason != "" {
				if len(quarantined) >= maxQuarantinesPerClaim {
					budgetStopped = true
					break
				}
				if len(quarantined) > 0 && claimBudgetTight(ctx) {
					budgetStopped = true
					break
				}
				nowStrVal := time.Now().UTC().Format(rfc3339)
				res, uerr := tx.ExecContext(ctx,
					`UPDATE agent_tasks SET status = 'failed', error = ?, failure_reason = ?, completed_at = ?
					  WHERE id = ? AND status = 'queued'`,
					quarantineReason, quarantineReason, nowStrVal, c.id)
				if uerr != nil {
					return nil, nil, uerr
				}
				if n, _ := res.RowsAffected(); n == 1 {
					q := QuarantinedTask{
						TaskID:        c.id,
						ChatSessionID: c.chatSessionID.String,
						RoomTaskID:    c.roomTaskID.String,
						Error:         quarantineReason,
						FailureReason: quarantineReason,
					}
					if c.projectID.Valid && c.role.String == engine.BotRole {
						q.BotProjectID = c.projectID.String
						q.BotChatID = c.botChatID.String
					}
					if c.chatSessionID.Valid {
						msgID := newID()
						if _, ierr := tx.ExecContext(ctx,
							`INSERT INTO chat_messages (id, chat_session_id, role, content, task_id, failure_reason, elapsed_ms, created_at)
							 VALUES (?, ?, 'assistant', '', ?, ?, 0, ?)`,
							msgID, c.chatSessionID.String, c.id, quarantineReason, nowStrVal); ierr != nil {
							return nil, nil, ierr
						}
						if _, serr := tx.ExecContext(ctx,
							`UPDATE chat_sessions SET unread_since = COALESCE(unread_since, ?), updated_at = ? WHERE id = ?`,
							nowStrVal, nowStrVal, c.chatSessionID.String); serr != nil {
							return nil, nil, serr
						}
						q.MessageID = msgID
					}
					quarantined = append(quarantined, q)
				}
				if len(quarantined) >= maxQuarantinesPerClaim {
					budgetStopped = true
					break
				}
				continue
			}

			// Re-sample the clock immediately before the guarded transition so
			// pool waits or earlier page scans cannot admit an expired deadline.
			dispatchNow := time.Now().UTC()
			if c.runID.Valid {
				if !validatePrecheckDeadlines(dispatchNow, c.deadlineAt.String, c.runStatus.String, c.runDeadline.String) {
					continue
				}
			} else if c.deadlineAt.Valid && strings.TrimSpace(c.deadlineAt.String) != "" {
				dl, perr := parseStrictTime(c.deadlineAt.String)
				if perr != nil || !dl.After(dispatchNow) {
					continue
				}
			}
			res, uerr := tx.ExecContext(ctx,
				`UPDATE agent_tasks SET status = 'dispatched', dispatched_at = ?
				  WHERE id = ? AND status = 'queued'`,
				dispatchNow.Format(rfc3339), c.id)
			if uerr != nil {
				return nil, nil, uerr
			}
			if n, _ := res.RowsAffected(); n == 1 {
				cCopy := c
				picked = &cCopy
				pickedPayload = p
				pickedPrecheck = c.runID.Valid
				break
			}
		}

		if picked != nil || budgetStopped || rawRowCount < claimPageSize {
			break
		}
	}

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
		Role:           role.String,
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
	var team, jobProjectID, jobDaemonID, jobUserID sql.NullString
	err = s.db.QueryRowContext(ctx,
		`SELECT tm.slug, COALESCE(t.project_id, j.project_id), r.daemon_id, r.user_id
		   FROM agent_tasks j
		   LEFT JOIN tasks t ON t.id = j.room_task_id
		   LEFT JOIN projects p ON p.id = COALESCE(t.project_id, j.project_id)
		   LEFT JOIN teams tm ON tm.id = COALESCE(t.team_id, p.team_id)
		   LEFT JOIN runtimes r ON r.id = j.runtime_id
		  WHERE j.id = ?`, taskID).Scan(&team, &jobProjectID, &jobDaemonID, &jobUserID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, quarantined, err
	}
	if team.Valid {
		if ct.Env == nil {
			ct.Env = map[string]string{}
		}
		ct.Env["COTASK_TEAM"] = team.String
	}
	if jobProjectID.Valid && jobProjectID.String != "" {
		// Bot, scan, owner, and read-only jobs never receive private local_directory
		// paths in generic task claims.
		includeLocal := !ct.ReadOnly && ct.Role != engine.BotRole && ct.Role != engine.BotScanRole && ct.Role != engine.OwnerRole
		res, rerr := projectResourcesForDaemonTx(ctx, s.db, jobProjectID.String, jobUserID.String, jobDaemonID.String, includeLocal)
		if rerr != nil {
			return nil, quarantined, rerr
		}
		ct.ProjectResources = modelWorkspaceResources(res)
	}
	ct.CustomArgs = []string{}
	if !ct.ReadOnly && ct.Role != engine.BotScanRole && customArgs != "" {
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
// It strictly validates the JSON object payload and bot_scan invariants, then
// samples time.Now().UTC() after checking out the DB connection and reading
// the candidate row, immediately before checking deadlines and persisting
// started_at. Any decode error, invalid scan invariant, unlinked precheck, or
// expired deadline fails closed with ErrConflict without modifying the row.
func (s *Store) StartTask(ctx context.Context, userID, taskID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var status, kind, payload string
	var role, workDir, deadline, runID, runStatus, runDeadline sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT t.status, t.kind, t.payload, t.role, t.work_dir, t.deadline_at, sr.id, sr.status, sr.precheck_deadline_at
		   FROM agent_tasks t
		   LEFT JOIN schedule_runs sr ON sr.precheck_job_id = t.id
		  WHERE t.id = ? AND t.user_id = ?`,
		taskID, userID).Scan(&status, &kind, &payload, &role, &workDir, &deadline, &runID, &runStatus, &runDeadline)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if status != "dispatched" && status != "running" {
		return ErrNotFound
	}

	p, derr := decodeTaskPayload(payload)
	if derr != nil {
		return ErrConflict
	}
	if verr := validateBotScanInvariants(role.String, kind, p, workDir.String, runID.Valid); verr != nil {
		return ErrConflict
	}
	isPrecheck := runID.Valid || p.IsPrecheck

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

// JobBotProject returns the project and topic chat of an active interactive bot
// job (role = 'bot') of the user, or ("", "") for other jobs or inactive rows.
func (s *Store) JobBotProject(ctx context.Context, userID, jobID string) (projectID, chatID string, err error) {
	var pid sql.NullString
	var cid string
	err = s.db.QueryRowContext(ctx,
		`SELECT CASE WHEN role = ? AND status IN ('queued', 'dispatched', 'running') THEN project_id END,
		        CASE WHEN role = ? AND status IN ('queued', 'dispatched', 'running') THEN COALESCE(bot_chat_id, '') ELSE '' END
		   FROM agent_tasks
		  WHERE id = ? AND user_id = ?`,
		engine.BotRole, engine.BotRole, jobID, userID).Scan(&pid, &cid)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil || pid.String == "" {
		return "", "", err
	}
	return pid.String, cid, nil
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
	var createdStr, curStatus, agentID, runtimeID, kind, payloadRaw string
	var startedStr sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT chat_session_id, room_task_id, project_id, bot_chat_id, status, created_at, started_at, agent_id, runtime_id, kind, payload FROM agent_tasks WHERE id = ? AND user_id = ?`,
		taskID, userID).Scan(&chatSessionID, &roomTaskID, &botProjectID, &botChatID, &curStatus, &createdStr, &startedStr, &agentID, &runtimeID, &kind, &payloadRaw)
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
	// its process arrives late and must not look like a result. However, if a
	// cancelled workspace provision job finished creating artifacts on the
	// daemon, durably record and enqueue a detached cleanup immediately and
	// propagate any SQL failure so cleanup intent is never dropped.
	if curStatus == "cancelled" {
		if in.status == "completed" && kind == string(engine.JobWorkspace) {
			if p, derr := decodeTaskPayload(payloadRaw); derr == nil && p.Workspace != nil && p.Workspace.Op == "provision" && p.Workspace.StorageKey != "" {
				var ws engine.Workspace
				_ = json.Unmarshal([]byte(in.output), &ws)
				execMode := p.Workspace.ExecutionMode
				if ws.ExecutionMode != "" {
					execMode = ws.ExecutionMode
				}
				var resources []engine.WorkspaceResource
				if len(p.Workspace.Resources) > 0 {
					resources = make([]engine.WorkspaceResource, len(p.Workspace.Resources))
					for i, r := range p.Workspace.Resources {
						resources[i] = engine.WorkspaceResource{
							ID: r.ID, Kind: r.Kind, Name: r.Name, RepoURL: r.RepoURL,
							BaseBranch: r.BaseBranch, SparsePaths: r.SparsePaths,
							LocalPath: r.LocalPath, ExecutionMode: r.ExecutionMode, IsPrimary: r.IsPrimary,
						}
					}
				}
				var daemonID, teamID string
				_ = tx.QueryRowContext(ctx, `SELECT daemon_id FROM runtimes WHERE id = ?`, runtimeID).Scan(&daemonID)
				_ = tx.QueryRowContext(ctx, `SELECT team_id FROM agents WHERE id = ?`, agentID).Scan(&teamID)
				wsTaskID := p.Workspace.TaskID
				if wsTaskID == "" {
					wsTaskID = roomTaskID.String
				}
				rec := engine.WorkspaceCleanupRecord{
					StorageKey:    p.Workspace.StorageKey,
					TaskID:        wsTaskID,
					TeamID:        teamID,
					Identifier:    p.Workspace.Name,
					UserID:        userID,
					DaemonID:      daemonID,
					WorkspacePath: ws.Path,
					Branch:        ws.Branch,
					RepoRoot:      p.Workspace.Root,
					RepoURL:       p.Workspace.URL,
					ExecutionMode: execMode,
					Resources:     resources,
				}
				if _, _, err := enqueueOrReuseWorkspaceCleanupTx(ctx, tx, rec, "late-provision-cleanup"); err != nil && !errors.Is(err, engine.ErrNoAgent) {
					return nil, err
				}
			}
		}
		return result, tx.Commit()
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE agent_tasks SET status = ?, output = ?, error = ?, failure_reason = ?, completed_at = ?,
		        session_id = COALESCE(NULLIF(?, ''), session_id), work_dir = COALESCE(NULLIF(?, ''), work_dir)
		  WHERE id = ?`,
		in.status, in.output, in.errMsg, in.failureReason, now, in.sessionID, in.workDir, taskID); err != nil {
		return nil, err
	}
	if kind == string(engine.JobWorkspace) {
		if in.status == "completed" {
			if _, err := tx.ExecContext(ctx,
				`UPDATE workspace_cleanups SET status = 'completed', last_error = '', updated_at = ? WHERE cleanup_job_id = ?`,
				now, taskID); err != nil {
				return nil, err
			}
			if result.RoomTaskID == "" {
				var linkedTaskID string
				if err := tx.QueryRowContext(ctx,
					`SELECT wc.task_id FROM workspace_cleanups wc JOIN tasks t ON t.id = wc.task_id WHERE wc.cleanup_job_id = ? LIMIT 1`,
					taskID).Scan(&linkedTaskID); err == nil && linkedTaskID != "" {
					result.RoomTaskID = linkedTaskID
				}
			}
		} else {
			if _, err := tx.ExecContext(ctx,
				`UPDATE workspace_cleanups SET cleanup_job_id = NULL, last_error = ?, updated_at = ? WHERE cleanup_job_id = ? AND status = 'pending'`,
				in.errMsg, now, taskID); err != nil {
				return nil, err
			}
		}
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
