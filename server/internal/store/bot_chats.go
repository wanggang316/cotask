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

// BotSettingsPatch updates per-project operating mode and model defaults.
type BotSettingsPatch struct {
	CodeWorkMode         *string
	AskMode              *string
	DefaultModel         *string
	DefaultThinkingLevel *string
}

func getBotSettings(ctx context.Context, q dbtx, projectID string) (*models.BotSettings, error) {
	s := &models.BotSettings{
		ProjectID:    projectID,
		CodeWorkMode: "delegate",
		AskMode:      "structured",
	}
	var updatedAt sql.NullString
	err := q.QueryRowContext(ctx,
		`SELECT code_work_mode, ask_mode, default_model, default_thinking_level, updated_at
		   FROM project_bot_settings WHERE project_id = ?`, projectID).
		Scan(&s.CodeWorkMode, &s.AskMode, &s.DefaultModel, &s.DefaultThinkingLevel, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	s.UpdatedAt = parseTimePtr(updatedAt)
	return s, nil
}

// GetBotSettings returns operating mode settings for a project bot.
func (s *Store) GetBotSettings(ctx context.Context, projectID string) (*models.BotSettings, error) {
	return getBotSettings(ctx, s.db, projectID)
}

// UpdateBotSettings persists operating mode and model/thinking defaults.
func (s *Store) UpdateBotSettings(ctx context.Context, projectID string, patch BotSettingsPatch) (*models.BotSettings, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := ensureBotSettings(ctx, tx, projectID); err != nil {
		return nil, err
	}
	cur, err := getBotSettings(ctx, tx, projectID)
	if err != nil {
		return nil, err
	}
	codeMode, askMode := cur.CodeWorkMode, cur.AskMode
	model, thinking := cur.DefaultModel, cur.DefaultThinkingLevel
	if patch.CodeWorkMode != nil {
		v := strings.TrimSpace(*patch.CodeWorkMode)
		if v != "delegate" && v != "direct" {
			return nil, fmt.Errorf("%w: codeWorkMode must be delegate or direct", ErrInvalid)
		}
		codeMode = v
	}
	if patch.AskMode != nil {
		v := strings.TrimSpace(*patch.AskMode)
		if v != "structured" && v != "chat" {
			return nil, fmt.Errorf("%w: askMode must be structured or chat", ErrInvalid)
		}
		askMode = v
	}
	if patch.DefaultModel != nil {
		model = strings.TrimSpace(*patch.DefaultModel)
	}
	if patch.DefaultThinkingLevel != nil {
		thinking = strings.TrimSpace(*patch.DefaultThinkingLevel)
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE project_bot_settings
		    SET code_work_mode = ?, ask_mode = ?, default_model = ?, default_thinking_level = ?, updated_at = ?
		  WHERE project_id = ?`,
		codeMode, askMode, model, thinking, nowStr(), projectID); err != nil {
		return nil, err
	}
	out, err := getBotSettings(ctx, tx, projectID)
	if err != nil {
		return nil, err
	}
	return out, tx.Commit()
}

func (e *engineTx) BotSettings(ctx context.Context, projectID string) (*engine.BotSettingsData, error) {
	s, err := getBotSettings(ctx, e.tx, projectID)
	if err != nil {
		return nil, err
	}
	return &engine.BotSettingsData{
		CodeWorkMode:         s.CodeWorkMode,
		AskMode:              s.AskMode,
		DefaultModel:         s.DefaultModel,
		DefaultThinkingLevel: s.DefaultThinkingLevel,
	}, nil
}

// ProjectRepoRoot resolves the local repository path configured for the
// machine of agentID on projectID (used when codeWorkMode == "direct").
func (e *engineTx) ProjectRepoRoot(ctx context.Context, projectID, agentID string) (string, error) {
	var root string
	err := e.tx.QueryRowContext(ctx, `
		SELECT pr.root
		  FROM agents a
		  JOIN runtimes r ON r.id = a.runtime_id
		  JOIN project_repos pr ON pr.project_id = ? AND pr.user_id = a.user_id AND pr.daemon_id = r.daemon_id
		 WHERE a.id = ? LIMIT 1`, projectID, agentID).Scan(&root)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return root, err
}

// ListBotWork returns active and recent (7 days, or all when includeAll is true)
// task dispatches in projectID along with active job, branch, and PR state.
func (s *Store) ListBotWork(ctx context.Context, projectID string, includeAll bool) ([]models.BotWorkItem, error) {
	cutoff := linkTime(time.Now().UTC().Add(-7 * 24 * time.Hour))
	where := `t.project_id = ?`
	args := []any{projectID}
	if !includeAll {
		where += ` AND (t.status NOT IN ('done', 'canceled') OR t.updated_at >= ?)`
		args = append(args, cutoff)
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT t.id, t.identifier, t.title, COALESCE(ps.name, t.status), t.status,
		       COALESCE(tc.status, 'idle'), COALESCE(tc.state, '{}'), t.updated_at
		  FROM tasks t
		  LEFT JOIN project_states ps ON ps.id = t.state_id
		  LEFT JOIN task_contexts tc ON tc.task_id = t.id
		 WHERE `+where+`
		 ORDER BY (t.status IN ('done', 'canceled')) ASC, t.updated_at DESC
		 LIMIT 100`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []models.BotWorkItem{}
	for rows.Next() {
		var it models.BotWorkItem
		var tcState, updated string
		if err := rows.Scan(&it.TaskID, &it.Identifier, &it.Title, &it.State, &it.Status, &it.RoomStatus, &tcState, &updated); err != nil {
			return nil, err
		}
		it.UpdatedAt = parseTime(updated)
		if tcState != "" && tcState != "{}" {
			var parsed struct {
				Workspace *struct {
					Branch string `json:"branch"`
				} `json:"workspace"`
			}
			if json.Unmarshal([]byte(tcState), &parsed) == nil && parsed.Workspace != nil {
				it.Branch = parsed.Workspace.Branch
			}
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range items {
		var role, jobID, jobStatus, agentID, agentName sql.NullString
		_ = s.db.QueryRowContext(ctx, `
			SELECT j.role, j.id, j.status, j.agent_id, a.name
			  FROM agent_tasks j LEFT JOIN agents a ON a.id = j.agent_id
			 WHERE j.room_task_id = ?
			 ORDER BY (j.status IN ('queued', 'dispatched', 'running')) DESC, j.created_at DESC
			 LIMIT 1`, items[i].TaskID).Scan(&role, &jobID, &jobStatus, &agentID, &agentName)
		items[i].Role = role.String
		items[i].JobID = jobID.String
		items[i].JobStatus = jobStatus.String
		items[i].AgentID = agentID.String
		items[i].AgentName = agentName.String

		var prNum int
		var prURL, prState string
		if err := s.db.QueryRowContext(ctx, `
			SELECT number, url, state FROM pull_requests
			 WHERE task_id = ? ORDER BY (state = 'open') DESC, updated_at DESC LIMIT 1`, items[i].TaskID).
			Scan(&prNum, &prURL, &prState); err == nil {
			items[i].PRNumber = prNum
			items[i].PRURL = prURL
			items[i].PRState = prState
		}
	}
	return items, nil
}

// --- Topic chats (project_bot_chats) ---

func scanBotChat(scan func(...any) error) (*models.BotChat, error) {
	var c models.BotChat
	var stateStr string
	var createdBy, closedAt sql.NullString
	var created, updated string
	if err := scan(&c.ID, &c.ProjectID, &c.Title, &c.Status, &stateStr, &c.ResultsTo, &createdBy, &created, &updated, &closedAt); err != nil {
		return nil, err
	}
	c.CreatedBy = strPtr(createdBy)
	c.CreatedAt = parseTime(created)
	c.UpdatedAt = parseTime(updated)
	c.ClosedAt = parseTimePtr(closedAt)
	var st engine.BotState
	if stateStr != "" && stateStr != "{}" {
		_ = json.Unmarshal([]byte(stateStr), &st)
	}
	c.Working = st.Working()
	c.BotStatus = st.Status()
	return &c, nil
}

// CreateBotChat creates a new open topic chat under projectID.
func (s *Store) CreateBotChat(ctx context.Context, projectID, title, resultsTo, createdBy string) (*models.BotChat, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		title = "Topic chat"
	}
	if resultsTo == "" || resultsTo == "quiet" {
		resultsTo = "none"
	}
	if resultsTo != "none" && resultsTo != "channel" {
		return nil, fmt.Errorf("%w: resultsTo must be none or channel", ErrInvalid)
	}
	id, now := newID(), nowStr()
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO project_bot_chats (id, project_id, title, status, state, results_to, created_by, created_at, updated_at)
		VALUES (?, ?, ?, 'open', '{}', ?, ?, ?, ?)`,
		id, projectID, title, resultsTo, nullIfEmpty(createdBy), now, now); err != nil {
		return nil, err
	}
	return s.GetBotChat(ctx, projectID, id)
}

func (s *Store) GetBotChat(ctx context.Context, projectID, chatID string) (*models.BotChat, error) {
	c, err := scanBotChat(s.db.QueryRowContext(ctx, `
		SELECT id, project_id, title, status, state, results_to, created_by, created_at, updated_at, closed_at
		  FROM project_bot_chats WHERE id = ? AND project_id = ?`, chatID, projectID).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	s.fillChatPreviews(ctx, []*models.BotChat{c})
	return c, nil
}

func (s *Store) ListBotChats(ctx context.Context, projectID, statusFilter string) ([]models.BotChat, error) {
	where := "project_id = ?"
	args := []any{projectID}
	switch statusFilter {
	case "", "open":
		where += " AND status = 'open'"
	case "closed":
		where += " AND status = 'closed'"
	case "all":
	default:
		return nil, fmt.Errorf("%w: status must be open, closed, or all", ErrInvalid)
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, project_id, title, status, state, results_to, created_by, created_at, updated_at, closed_at
		  FROM project_bot_chats WHERE `+where+` ORDER BY updated_at DESC, id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ptrs := []*models.BotChat{}
	for rows.Next() {
		c, err := scanBotChat(rows.Scan)
		if err != nil {
			return nil, err
		}
		ptrs = append(ptrs, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.fillChatPreviews(ctx, ptrs)
	out := make([]models.BotChat, len(ptrs))
	for i, p := range ptrs {
		out[i] = *p
	}
	return out, nil
}

func (s *Store) fillChatPreviews(ctx context.Context, chats []*models.BotChat) {
	for _, c := range chats {
		var askText, botText sql.NullString
		_ = s.db.QueryRowContext(ctx, `
			SELECT json_extract(payload, '$.text') FROM project_events
			 WHERE project_id = ? AND chat_id = ? AND type = 'message' AND json_extract(payload, '$.by') = 'user'
			 ORDER BY seq DESC LIMIT 1`, c.ProjectID, c.ID).Scan(&askText)
		_ = s.db.QueryRowContext(ctx, `
			SELECT json_extract(payload, '$.text') FROM project_events
			 WHERE project_id = ? AND chat_id = ? AND type = 'message' AND json_extract(payload, '$.by') = 'bot'
			 ORDER BY seq DESC LIMIT 1`, c.ProjectID, c.ID).Scan(&botText)
		c.LastAsk = firstLineOf(strings.TrimSpace(askText.String))
		c.LastSaid = firstLineOf(strings.TrimSpace(botText.String))
	}
}

func (s *Store) SetBotChatStatus(ctx context.Context, projectID, chatID, status string) (*models.BotChat, error) {
	var closedAt any
	if status == "closed" {
		closedAt = nowStr()
	}
	res, err := s.db.ExecContext(ctx, `
		UPDATE project_bot_chats SET status = ?, closed_at = ?, updated_at = ?
		 WHERE id = ? AND project_id = ?`, status, closedAt, nowStr(), chatID, projectID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return s.GetBotChat(ctx, projectID, chatID)
}

// --- Muted external threads ---

func (s *Store) MuteThread(ctx context.Context, teamID string, projectID *string, source, externalChatID, threadID, reason, role string) (*models.MutedThread, error) {
	source = strings.TrimSpace(source)
	if source == "" {
		source = "lark"
	}
	externalChatID = strings.TrimSpace(externalChatID)
	if externalChatID == "" {
		return nil, fmt.Errorf("%w: externalChatId is required", ErrInvalid)
	}
	threadID = strings.TrimSpace(threadID)
	if role == "" {
		role = "bot"
	}
	var projKey string
	if projectID != nil {
		projKey = strings.TrimSpace(*projectID)
	}
	id, now := newID(), nowStr()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO muted_threads (id, team_id, project_id, source, external_chat_id, thread_id, reason, muted_by_role, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(team_id, COALESCE(project_id, ''), source, external_chat_id, thread_id)
		DO UPDATE SET reason = excluded.reason, muted_by_role = excluded.muted_by_role`,
		id, teamID, nullIfEmpty(projKey), source, externalChatID, threadID, strings.TrimSpace(reason), role, now)
	if err != nil {
		return nil, err
	}
	var m models.MutedThread
	var pid sql.NullString
	var created string
	err = s.db.QueryRowContext(ctx, `
		SELECT id, team_id, project_id, source, external_chat_id, thread_id, reason, muted_by_role, created_at
		  FROM muted_threads
		 WHERE team_id = ? AND COALESCE(project_id, '') = ? AND source = ? AND external_chat_id = ? AND thread_id = ?`,
		teamID, projKey, source, externalChatID, threadID).
		Scan(&m.ID, &m.TeamID, &pid, &m.Source, &m.ExternalChatID, &m.ThreadID, &m.Reason, &m.MutedByRole, &created)
	if err != nil {
		return nil, err
	}
	m.ProjectID = strPtr(pid)
	m.CreatedAt = parseTime(created)
	return &m, nil
}

func (s *Store) UnmuteThread(ctx context.Context, teamID, projectID, source, externalChatID, threadID string) error {
	if projectID != "" {
		_, err := s.db.ExecContext(ctx, `
			DELETE FROM muted_threads
			 WHERE team_id = ? AND project_id = ? AND source = ? AND external_chat_id = ? AND (thread_id = ? OR thread_id = '')`,
			teamID, projectID, source, externalChatID, threadID)
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		DELETE FROM muted_threads
		 WHERE team_id = ? AND source = ? AND external_chat_id = ? AND (thread_id = ? OR thread_id = '')`,
		teamID, source, externalChatID, threadID)
	return err
}

// ResolveLarkProject resolves a single deterministic project for an inbound
// Lark event. When the binding pins a project_id, it verifies the project is
// still active and still served by agentID (returning stalePin = true on drift
// so callers fail closed). Otherwise, if exactly one active project in teamID
// uses agentID as its bot, that project is returned; if multiple projects share
// agentID, ambiguous is true so callers fail closed without clearing mutes.
func (s *Store) ResolveLarkProject(ctx context.Context, teamID, agentID string, boundProjectID *string) (projectID string, ambiguous bool, stalePin bool, err error) {
	if boundProjectID != nil && strings.TrimSpace(*boundProjectID) != "" {
		pid := strings.TrimSpace(*boundProjectID)
		var count int
		err := s.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM projects
			  WHERE id = ? AND team_id = ? AND status = 'active' AND bot_agent_id = ?`,
			pid, teamID, agentID).Scan(&count)
		if err != nil {
			return "", false, false, err
		}
		if count == 0 {
			return "", false, true, nil
		}
		return pid, false, false, nil
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT id FROM projects WHERE team_id = ? AND status = 'active' AND bot_agent_id = ? ORDER BY id ASC LIMIT 2`,
		teamID, agentID)
	if err != nil {
		return "", false, false, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return "", false, false, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return "", false, false, err
	}
	if len(ids) == 1 {
		return ids[0], false, false, nil
	}
	if len(ids) > 1 {
		return "", true, false, nil
	}
	return "", false, false, nil
}

// IsLarkThreadMutedForProject reports whether a Lark thread is muted for one
// resolved project (or a team-wide NULL-project mute when projectID is empty).
func (s *Store) IsLarkThreadMutedForProject(ctx context.Context, teamID, projectID, externalChatID, threadID string) (bool, error) {
	var n int
	if projectID != "" {
		err := s.db.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM muted_threads
			 WHERE team_id = ? AND project_id = ? AND source = 'lark' AND external_chat_id = ?
			   AND (thread_id = ? OR thread_id = '')`,
			teamID, projectID, externalChatID, threadID).Scan(&n)
		return n > 0, err
	}
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM muted_threads
		 WHERE team_id = ? AND project_id IS NULL AND source = 'lark' AND external_chat_id = ?
		   AND (thread_id = ? OR thread_id = '')`,
		teamID, externalChatID, threadID).Scan(&n)
	return n > 0, err
}

// UnmuteLarkThreadForProject deletes the mute strictly for one resolved project
// (never touching mutes belonging to any other project).
func (s *Store) UnmuteLarkThreadForProject(ctx context.Context, teamID, projectID, externalChatID, threadID string) error {
	if projectID == "" {
		_, err := s.db.ExecContext(ctx, `
			DELETE FROM muted_threads
			 WHERE team_id = ? AND project_id IS NULL AND source = 'lark' AND external_chat_id = ?
			   AND (thread_id = ? OR thread_id = '')`,
			teamID, externalChatID, threadID)
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		DELETE FROM muted_threads
		 WHERE team_id = ? AND project_id = ? AND source = 'lark' AND external_chat_id = ?
		   AND (thread_id = ? OR thread_id = '')`,
		teamID, projectID, externalChatID, threadID)
	return err
}

// ConsumeLarkInboundMute atomically validates the live Lark binding, stored
// owner/agent accessibility, live project-bot assignment, and thread mute state
// inside one write transaction. When muted and mentionedBot is true for an
// unambiguous, active, non-stale target, it removes the matching mute in the
// same transaction. Ambiguous shared-agent bindings never mutate mute rows.
func (s *Store) ConsumeLarkInboundMute(
	ctx context.Context,
	bindingID, externalChatID, threadID string,
	mentionedBot bool,
) (ownerUserID, agentID string, allowed bool, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", "", false, err
	}
	defer tx.Rollback()

	var status, teamID string
	var agentNull, projectNull sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT status, COALESCE(team_id, ''), user_id, agent_id, project_id
		   FROM lark_bindings WHERE id = ?`, bindingID).
		Scan(&status, &teamID, &ownerUserID, &agentNull, &projectNull)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	agentID = strings.TrimSpace(agentNull.String)
	if status != "active" || teamID == "" || agentID == "" {
		return "", "", false, nil
	}

	// Verify the bound agent is active in teamID and owned by the binding's
	// stored user_id (matching store/chat.go session creation rules).
	var agentCount int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM agents
		  WHERE id = ? AND team_id = ? AND user_id = ? AND archived_at IS NULL`,
		agentID, teamID, ownerUserID).Scan(&agentCount); err != nil {
		return "", "", false, err
	}
	if agentCount == 0 {
		return "", "", false, fmt.Errorf("%w: bound agent is not accessible to binding owner", ErrForbidden)
	}

	externalChatID = strings.TrimSpace(externalChatID)
	if externalChatID == "" {
		return "", "", false, fmt.Errorf("%w: lark message missing chat_id", ErrInvalid)
	}

	// Resolve live project inside the same transaction.
	var resolvedProjectID string
	boundProjectID := strings.TrimSpace(projectNull.String)
	if boundProjectID != "" {
		var count int
		if err := tx.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM projects
			  WHERE id = ? AND team_id = ? AND status = 'active' AND bot_agent_id = ?`,
			boundProjectID, teamID, agentID).Scan(&count); err != nil {
			return "", "", false, err
		}
		if count == 0 {
			// Pinned project is archived or reassigned to another bot; fail closed.
			return "", "", false, nil
		}
		resolvedProjectID = boundProjectID
	} else {
		rows, err := tx.QueryContext(ctx,
			`SELECT id FROM projects WHERE team_id = ? AND status = 'active' AND bot_agent_id = ? ORDER BY id ASC LIMIT 2`,
			teamID, agentID)
		if err != nil {
			return "", "", false, err
		}
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return "", "", false, err
			}
			ids = append(ids, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return "", "", false, err
		}
		if len(ids) > 1 {
			// Ambiguous shared agent: check whether any sharing project muted
			// this thread and never mutate mute rows.
			var mutedCount int
			if err := tx.QueryRowContext(ctx, `
				SELECT COUNT(*) FROM muted_threads mt
				 WHERE mt.team_id = ? AND mt.source = 'lark' AND mt.external_chat_id = ?
				   AND (mt.thread_id = ? OR mt.thread_id = '')
				   AND (mt.project_id IS NULL OR mt.project_id IN (
				       SELECT id FROM projects WHERE team_id = ? AND status = 'active' AND bot_agent_id = ?
				   ))`,
				teamID, externalChatID, threadID, teamID, agentID).Scan(&mutedCount); err != nil {
				return "", "", false, err
			}
			if mutedCount > 0 {
				return "", "", false, nil
			}
			if err := tx.Commit(); err != nil {
				return "", "", false, err
			}
			return ownerUserID, agentID, true, nil
		}
		if len(ids) == 1 {
			resolvedProjectID = ids[0]
		}
	}

	var mutedCount int
	if resolvedProjectID != "" {
		err = tx.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM muted_threads
			 WHERE team_id = ? AND project_id = ? AND source = 'lark' AND external_chat_id = ?
			   AND (thread_id = ? OR thread_id = '')`,
			teamID, resolvedProjectID, externalChatID, threadID).Scan(&mutedCount)
	} else {
		err = tx.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM muted_threads
			 WHERE team_id = ? AND project_id IS NULL AND source = 'lark' AND external_chat_id = ?
			   AND (thread_id = ? OR thread_id = '')`,
			teamID, externalChatID, threadID).Scan(&mutedCount)
	}
	if err != nil {
		return "", "", false, err
	}
	if mutedCount > 0 {
		if !mentionedBot {
			return "", "", false, nil
		}
		if resolvedProjectID != "" {
			_, err = tx.ExecContext(ctx, `
				DELETE FROM muted_threads
				 WHERE team_id = ? AND project_id = ? AND source = 'lark' AND external_chat_id = ?
				   AND (thread_id = ? OR thread_id = '')
				   AND EXISTS (
				     SELECT 1 FROM lark_bindings lb
				      JOIN projects p ON p.id = ? AND p.team_id = lb.team_id
				      WHERE lb.id = ? AND lb.status = 'active' AND lb.agent_id = ?
				        AND p.status = 'active' AND p.bot_agent_id = lb.agent_id
				   )`,
				teamID, resolvedProjectID, externalChatID, threadID,
				resolvedProjectID, bindingID, agentID)
		} else {
			_, err = tx.ExecContext(ctx, `
				DELETE FROM muted_threads
				 WHERE team_id = ? AND project_id IS NULL AND source = 'lark' AND external_chat_id = ?
				   AND (thread_id = ? OR thread_id = '')
				   AND EXISTS (
				     SELECT 1 FROM lark_bindings lb
				      WHERE lb.id = ? AND lb.status = 'active' AND lb.agent_id = ?
				   )`,
				teamID, externalChatID, threadID, bindingID, agentID)
		}
		if err != nil {
			return "", "", false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return "", "", false, err
	}
	return ownerUserID, agentID, true, nil
}

// AnySharedAgentProjectMuted reports whether any project sharing agentID has
// muted this Lark thread (used to fail closed without destructive cross-project
// unmuting when a shared agent has no pinned project_id).
func (s *Store) AnySharedAgentProjectMuted(ctx context.Context, teamID, agentID, externalChatID, threadID string) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM muted_threads mt
		 WHERE mt.team_id = ? AND mt.source = 'lark' AND mt.external_chat_id = ?
		   AND (mt.thread_id = ? OR mt.thread_id = '')
		   AND (mt.project_id IS NULL OR mt.project_id IN (
		       SELECT id FROM projects WHERE team_id = ? AND status = 'active' AND bot_agent_id = ?
		   ))`,
		teamID, externalChatID, threadID, teamID, agentID).Scan(&n)
	return n > 0, err
}

func (s *Store) DeleteMutedThread(ctx context.Context, teamID, projectID, id string) error {
	var res sql.Result
	var err error
	if projectID != "" {
		res, err = s.db.ExecContext(ctx, `DELETE FROM muted_threads WHERE id = ? AND team_id = ? AND project_id = ?`, id, teamID, projectID)
	} else {
		res, err = s.db.ExecContext(ctx, `DELETE FROM muted_threads WHERE id = ? AND team_id = ?`, id, teamID)
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) IsThreadMuted(ctx context.Context, teamID, projectID, source, externalChatID, threadID string) (bool, error) {
	var n int
	if projectID != "" {
		err := s.db.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM muted_threads
			 WHERE team_id = ? AND project_id = ? AND source = ? AND external_chat_id = ? AND (thread_id = ? OR thread_id = '')`,
			teamID, projectID, source, externalChatID, threadID).Scan(&n)
		return n > 0, err
	}
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM muted_threads
		 WHERE team_id = ? AND source = ? AND external_chat_id = ? AND (thread_id = ? OR thread_id = '')`,
		teamID, source, externalChatID, threadID).Scan(&n)
	return n > 0, err
}

func (s *Store) ListMutedThreads(ctx context.Context, teamID, projectID string) ([]models.MutedThread, error) {
	where := "team_id = ?"
	args := []any{teamID}
	if projectID != "" {
		where += " AND project_id = ?"
		args = append(args, projectID)
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, team_id, project_id, source, external_chat_id, thread_id, reason, muted_by_role, created_at
		  FROM muted_threads WHERE `+where+` ORDER BY created_at DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.MutedThread{}
	for rows.Next() {
		var m models.MutedThread
		var pid sql.NullString
		var created string
		if err := rows.Scan(&m.ID, &m.TeamID, &pid, &m.Source, &m.ExternalChatID, &m.ThreadID, &m.Reason, &m.MutedByRole, &created); err != nil {
			return nil, err
		}
		m.ProjectID = strPtr(pid)
		m.CreatedAt = parseTime(created)
		out = append(out, m)
	}
	return out, rows.Err()
}
