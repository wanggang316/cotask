package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
)

const (
	minLookAroundIntervalMin     = 30
	defaultLookAroundIntervalMin = 1440
	dismissedSuppressionWindow   = 14 * 24 * time.Hour
)

var reDedupeNonAlnum = regexp.MustCompile(`[^a-z0-9]+`)

// NormalizeSuggestionKey derives a stable lowercase dedupe key.
func NormalizeSuggestionKey(raw, fallbackTitle string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		s = strings.ToLower(strings.TrimSpace(fallbackTitle))
	}
	s = reDedupeNonAlnum.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 80 {
		s = strings.TrimRight(s[:80], "-")
	}
	if s == "" {
		return "suggestion"
	}
	return s
}

// LookAroundPatch updates look-around settings on project_bot_settings.
type LookAroundPatch struct {
	Enabled     *bool
	IntervalMin *int
	Focus       *string
}

// GetLookAround returns the look-around settings for a project.
func (s *Store) GetLookAround(ctx context.Context, projectID string) (*models.LookAroundSettings, error) {
	if err := ensureBotSettings(ctx, s.db, projectID); err != nil {
		return nil, err
	}
	var out models.LookAroundSettings
	var enabled int
	var lastAt, nextAt sql.NullString
	err := s.db.QueryRowContext(ctx,
		`SELECT project_id, look_around_enabled, look_around_interval_min, look_around_focus,
		        look_around_last_at, look_around_next_at
		   FROM project_bot_settings
		  WHERE project_id = ?`, projectID).
		Scan(&out.ProjectID, &enabled, &out.IntervalMin, &out.Focus, &lastAt, &nextAt)
	if err != nil {
		return nil, err
	}
	out.Enabled = enabled != 0
	if out.IntervalMin < minLookAroundIntervalMin {
		out.IntervalMin = defaultLookAroundIntervalMin
	}
	if lastAt.Valid && lastAt.String != "" {
		v := lastAt.String
		out.LastAt = &v
	}
	if nextAt.Valid && nextAt.String != "" {
		v := nextAt.String
		out.NextAt = &v
	}
	return &out, nil
}

// UpdateLookAround updates proactive look-around configuration for a project.
func (s *Store) UpdateLookAround(ctx context.Context, projectID string, patch LookAroundPatch) (*models.LookAroundSettings, error) {
	cur, err := s.GetLookAround(ctx, projectID)
	if err != nil {
		return nil, err
	}
	enabled := cur.Enabled
	if patch.Enabled != nil {
		enabled = *patch.Enabled
	}
	interval := cur.IntervalMin
	if patch.IntervalMin != nil {
		if *patch.IntervalMin < minLookAroundIntervalMin {
			return nil, fmt.Errorf("%w: intervalMin must be at least %d minutes", ErrInvalid, minLookAroundIntervalMin)
		}
		interval = *patch.IntervalMin
	}
	focus := cur.Focus
	if patch.Focus != nil {
		focus = strings.TrimSpace(*patch.Focus)
	}
	var nextAt any
	if cur.NextAt != nil {
		nextAt = *cur.NextAt
	}
	now := time.Now().UTC()
	if enabled {
		if !cur.Enabled || cur.NextAt == nil || (patch.IntervalMin != nil && *patch.IntervalMin != cur.IntervalMin) {
			nextAt = now.Add(time.Duration(interval) * time.Minute).Format(time.RFC3339Nano)
		}
	} else {
		nextAt = nil
	}
	enabledInt := 0
	if enabled {
		enabledInt = 1
	}
	_, err = s.db.ExecContext(ctx,
		`UPDATE project_bot_settings
		    SET look_around_enabled = ?,
		        look_around_interval_min = ?,
		        look_around_focus = ?,
		        look_around_next_at = ?,
		        updated_at = ?
		  WHERE project_id = ?`,
		enabledInt, interval, focus, nextAt, nowStr(), projectID)
	if err != nil {
		return nil, err
	}
	return s.GetLookAround(ctx, projectID)
}

// DueLookAroundProject describes a project whose proactive scan is due.
type DueLookAroundProject struct {
	ProjectID   string
	IntervalMin int
	Focus       string
}

// DueLookAroundProjects returns active projects with a bot whose look-around
// scan is enabled and due at or before now.
func (s *Store) DueLookAroundProjects(ctx context.Context, now time.Time) ([]DueLookAroundProject, error) {
	nowS := now.UTC().Format(time.RFC3339Nano)
	rows, err := s.db.QueryContext(ctx,
		`SELECT s.project_id, s.look_around_interval_min, s.look_around_focus
		   FROM project_bot_settings s
		   JOIN projects p ON p.id = s.project_id
		  WHERE p.status = 'active'
		    AND p.bot_agent_id IS NOT NULL AND p.bot_agent_id != ''
		    AND s.look_around_enabled = 1
		    AND s.look_around_next_at IS NOT NULL
		    AND s.look_around_next_at <= ?`, nowS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DueLookAroundProject
	for rows.Next() {
		var d DueLookAroundProject
		if err := rows.Scan(&d.ProjectID, &d.IntervalMin, &d.Focus); err != nil {
			return nil, err
		}
		if d.IntervalMin < minLookAroundIntervalMin {
			d.IntervalMin = defaultLookAroundIntervalMin
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// AdvanceLookAround stamps look_around_last_at and schedules the next scan.
func (s *Store) AdvanceLookAround(ctx context.Context, projectID string, now time.Time, intervalMin int) error {
	if intervalMin < minLookAroundIntervalMin {
		intervalMin = defaultLookAroundIntervalMin
	}
	nowS := now.UTC().Format(time.RFC3339Nano)
	nextS := now.UTC().Add(time.Duration(intervalMin) * time.Minute).Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx,
		`UPDATE project_bot_settings
		    SET look_around_last_at = ?,
		        look_around_next_at = CASE WHEN look_around_enabled = 1 THEN ? ELSE look_around_next_at END,
		        updated_at = ?
		  WHERE project_id = ?`, nowS, nextS, nowS, projectID)
	return err
}

// SuggestionInput creates a new proactive bot suggestion.
type SuggestionInput struct {
	DedupeKey    string
	Title        string
	Rationale    string
	ProposedTask models.ProposedTask
}

// AddBotSuggestionResult reports whether a suggestion was created, deduped, or
// suppressed by a recent dismissal.
type AddBotSuggestionResult struct {
	Suggestion *models.BotSuggestion `json:"suggestion,omitempty"`
	Created    bool                  `json:"created"`
	Deduped    bool                  `json:"deduped,omitempty"`
	Suppressed bool                  `json:"suppressed,omitempty"`
}

func scanBotSuggestion(row interface{ Scan(...any) error }) (*models.BotSuggestion, error) {
	var out models.BotSuggestion
	var proposedJSON string
	var taskID, snoozedUntil, decidedBy, decidedAt sql.NullString
	if err := row.Scan(
		&out.ID, &out.ProjectID, &out.DedupeKey, &out.Title, &out.Rationale,
		&proposedJSON, &out.Status, &taskID, &snoozedUntil, &decidedBy, &decidedAt, &out.CreatedAt,
	); err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(proposedJSON), &out.ProposedTask)
	if taskID.Valid && taskID.String != "" {
		v := taskID.String
		out.TaskID = &v
	}
	if snoozedUntil.Valid && snoozedUntil.String != "" {
		v := snoozedUntil.String
		out.SnoozedUntil = &v
	}
	if decidedBy.Valid && decidedBy.String != "" {
		v := decidedBy.String
		out.DecidedBy = &v
	}
	if decidedAt.Valid && decidedAt.String != "" {
		v := decidedAt.String
		out.DecidedAt = &v
	}
	return &out, nil
}

// AddBotSuggestion inserts an open suggestion unless an open suggestion with the
// same dedupe_key already exists or the same key was dismissed within 14 days.
func (s *Store) AddBotSuggestion(ctx context.Context, projectID string, in SuggestionInput) (*AddBotSuggestionResult, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, fmt.Errorf("%w: title is required", ErrInvalid)
	}
	key := NormalizeSuggestionKey(in.DedupeKey, title)
	rationale := strings.TrimSpace(in.Rationale)
	if strings.TrimSpace(in.ProposedTask.Title) == "" {
		in.ProposedTask.Title = title
	}
	if strings.TrimSpace(in.ProposedTask.Description) == "" {
		in.ProposedTask.Description = rationale
	}
	proposedBytes, err := json.Marshal(in.ProposedTask)
	if err != nil {
		return nil, err
	}

	// 1. Existing open suggestion with same dedupe_key -> return existing cleanly.
	existing, err := scanBotSuggestion(s.db.QueryRowContext(ctx,
		`SELECT id, project_id, dedupe_key, title, rationale, proposed_task, status,
		        task_id, snoozed_until, decided_by, decided_at, created_at
		   FROM bot_suggestions
		  WHERE project_id = ? AND dedupe_key = ? AND status = 'open'`, projectID, key))
	if err == nil {
		return &AddBotSuggestionResult{Suggestion: existing, Created: false, Deduped: true}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	// 2. Dismissed within the last 14 days -> suppress silently.
	cutoff := time.Now().UTC().Add(-dismissedSuppressionWindow).Format(time.RFC3339Nano)
	var dismissedCount int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM bot_suggestions
		  WHERE project_id = ? AND dedupe_key = ? AND status = 'dismissed'
		    AND decided_at IS NOT NULL AND decided_at >= ?`,
		projectID, key, cutoff).Scan(&dismissedCount); err != nil {
		return nil, err
	}
	if dismissedCount > 0 {
		return &AddBotSuggestionResult{Created: false, Suppressed: true}, nil
	}

	// 3. Currently snoozed into the future -> suppress until snooze expires.
	nowS := nowStr()
	var snoozedCount int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM bot_suggestions
		  WHERE project_id = ? AND dedupe_key = ? AND status = 'snoozed'
		    AND snoozed_until IS NOT NULL AND snoozed_until > ?`,
		projectID, key, nowS).Scan(&snoozedCount); err != nil {
		return nil, err
	}
	if snoozedCount > 0 {
		return &AddBotSuggestionResult{Created: false, Suppressed: true}, nil
	}

	id := newID()
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO bot_suggestions (id, project_id, dedupe_key, title, rationale, proposed_task, status, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, 'open', ?)`,
		id, projectID, key, title, rationale, string(proposedBytes), nowS)
	if err != nil {
		// Handle concurrent race on uq_bot_suggestions_open.
		if strings.Contains(err.Error(), "UNIQUE") {
			if raceExisting, rerr := scanBotSuggestion(s.db.QueryRowContext(ctx,
				`SELECT id, project_id, dedupe_key, title, rationale, proposed_task, status,
				        task_id, snoozed_until, decided_by, decided_at, created_at
				   FROM bot_suggestions
				  WHERE project_id = ? AND dedupe_key = ? AND status = 'open'`, projectID, key)); rerr == nil {
				return &AddBotSuggestionResult{Suggestion: raceExisting, Created: false, Deduped: true}, nil
			}
		}
		return nil, err
	}
	created, err := s.GetBotSuggestion(ctx, projectID, id)
	if err != nil {
		return nil, err
	}
	return &AddBotSuggestionResult{Suggestion: created, Created: true}, nil
}

// GetBotSuggestion returns a single suggestion of a project.
func (s *Store) GetBotSuggestion(ctx context.Context, projectID, suggestionID string) (*models.BotSuggestion, error) {
	out, err := scanBotSuggestion(s.db.QueryRowContext(ctx,
		`SELECT id, project_id, dedupe_key, title, rationale, proposed_task, status,
		        task_id, snoozed_until, decided_by, decided_at, created_at
		   FROM bot_suggestions
		  WHERE project_id = ? AND id = ?`, projectID, suggestionID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return out, err
}

// ListBotSuggestions returns suggestions for a project, waking any expired snoozes first.
func (s *Store) ListBotSuggestions(ctx context.Context, projectID, status string) ([]models.BotSuggestion, error) {
	nowS := nowStr()
	// Unsnooze expired items unless an open suggestion with the same dedupe_key already exists.
	_, _ = s.db.ExecContext(ctx,
		`UPDATE bot_suggestions
		    SET status = 'open', snoozed_until = NULL
		  WHERE project_id = ? AND status = 'snoozed'
		    AND snoozed_until IS NOT NULL AND snoozed_until <= ?
		    AND NOT EXISTS (
		        SELECT 1 FROM bot_suggestions o
		         WHERE o.project_id = bot_suggestions.project_id
		           AND o.dedupe_key = bot_suggestions.dedupe_key
		           AND o.status = 'open'
		    )`, projectID, nowS)

	q := `SELECT id, project_id, dedupe_key, title, rationale, proposed_task, status,
	             task_id, snoozed_until, decided_by, decided_at, created_at
	        FROM bot_suggestions
	       WHERE project_id = ?`
	args := []any{projectID}
	if status != "" && status != "all" {
		q += ` AND status = ?`
		args = append(args, status)
	}
	q += ` ORDER BY created_at DESC LIMIT 100`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.BotSuggestion{}
	for rows.Next() {
		item, err := scanBotSuggestion(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *item)
	}
	return out, rows.Err()
}

// AcceptBotSuggestion atomically creates a task from proposed_task and marks
// the suggestion accepted with task_id linked.
func (s *Store) AcceptBotSuggestion(ctx context.Context, teamID, projectID, suggestionID, userID string) (*models.BotSuggestion, *models.Task, error) {
	tx, err := s.beginTaskWrite(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	sug, err := scanBotSuggestion(tx.QueryRowContext(ctx,
		`SELECT id, project_id, dedupe_key, title, rationale, proposed_task, status,
		        task_id, snoozed_until, decided_by, decided_at, created_at
		   FROM bot_suggestions
		  WHERE project_id = ? AND id = ?`, projectID, suggestionID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	if sug.Status != "open" && sug.Status != "snoozed" {
		return nil, nil, fmt.Errorf("%w: suggestion is already %s", ErrConflict, sug.Status)
	}

	var key string
	if err := tx.QueryRowContext(ctx, `SELECT key FROM projects WHERE id = ? AND team_id = ?`, projectID, teamID).Scan(&key); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, err
	}
	number, err := s.nextTaskNumber(ctx, tx, projectID)
	if err != nil {
		return nil, nil, err
	}
	identifier := fmt.Sprintf("%s-%d", key, number)

	// Pick requested state name if present, else first backlog state.
	var st *stateRef
	if name := strings.TrimSpace(sug.ProposedTask.StateName); name != "" {
		var sid, cat string
		if err := tx.QueryRowContext(ctx,
			`SELECT id, category FROM project_states WHERE project_id = ? AND LOWER(name) = LOWER(?) LIMIT 1`,
			projectID, name).Scan(&sid, &cat); err == nil {
			st = &stateRef{id: sid, category: models.TaskStatus(cat)}
		}
	}
	if st == nil {
		st, err = firstStateOf(ctx, tx, projectID, models.StatusBacklog)
		if err != nil {
			return nil, nil, err
		}
	}

	title := strings.TrimSpace(sug.ProposedTask.Title)
	if title == "" {
		title = sug.Title
	}
	desc := strings.TrimSpace(sug.ProposedTask.Description)
	if desc == "" {
		desc = sug.Rationale
	}
	prio := sug.ProposedTask.Priority
	if prio < 0 || prio > 4 {
		prio = 0
	}
	doneMeans := strings.TrimSpace(sug.ProposedTask.DoneMeans)
	taskID := newID()
	now := nowStr()
	pos := nowPosition()
	_, err = tx.ExecContext(ctx,
		`INSERT INTO tasks (id, team_id, number, identifier, title, description, done_means, waiting_note, status, state_id, priority, project_id, position, created_at, updated_at, created_by)
		 VALUES (?, ?, ?, ?, ?, ?, ?, '', ?, ?, ?, ?, ?, ?, ?, ?)`,
		taskID, teamID, number, identifier, title, desc, doneMeans, string(st.category), st.id, prio, projectID, pos, now, now, nullIfEmpty(userID))
	if err != nil {
		return nil, nil, err
	}
	_, err = tx.ExecContext(ctx,
		`UPDATE bot_suggestions
		    SET status = 'accepted', task_id = ?, snoozed_until = NULL, decided_by = ?, decided_at = ?
		  WHERE id = ? AND project_id = ?`,
		taskID, nullIfEmpty(userID), now, suggestionID, projectID)
	if err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	updatedSug, err := s.GetBotSuggestion(ctx, projectID, suggestionID)
	if err != nil {
		return nil, nil, err
	}
	task, err := s.GetTask(ctx, taskID)
	if err != nil {
		return nil, nil, err
	}
	return updatedSug, task, nil
}

// DismissBotSuggestion dismisses a suggestion, suppressing the same dedupe_key for 14 days.
func (s *Store) DismissBotSuggestion(ctx context.Context, projectID, suggestionID, userID string) (*models.BotSuggestion, error) {
	now := nowStr()
	res, err := s.db.ExecContext(ctx,
		`UPDATE bot_suggestions
		    SET status = 'dismissed', snoozed_until = NULL, decided_by = ?, decided_at = ?
		  WHERE project_id = ? AND id = ? AND status IN ('open', 'snoozed')`,
		nullIfEmpty(userID), now, projectID, suggestionID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.GetBotSuggestion(ctx, projectID, suggestionID); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("%w: suggestion cannot be dismissed in its current state", ErrConflict)
	}
	return s.GetBotSuggestion(ctx, projectID, suggestionID)
}

// SnoozeBotSuggestion hides a suggestion until untilTime.
func (s *Store) SnoozeBotSuggestion(ctx context.Context, projectID, suggestionID string, until time.Time, userID string) (*models.BotSuggestion, error) {
	now := nowStr()
	untilS := until.UTC().Format(time.RFC3339Nano)
	res, err := s.db.ExecContext(ctx,
		`UPDATE bot_suggestions
		    SET status = 'snoozed', snoozed_until = ?, decided_by = ?, decided_at = ?
		  WHERE project_id = ? AND id = ? AND status IN ('open', 'snoozed')`,
		untilS, nullIfEmpty(userID), now, projectID, suggestionID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.GetBotSuggestion(ctx, projectID, suggestionID); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("%w: suggestion cannot be snoozed in its current state", ErrConflict)
	}
	return s.GetBotSuggestion(ctx, projectID, suggestionID)
}

// ── Cross-Bot Discovery & Typed Mail ────────────────────────────────────────

// ListTeamBots lists active projects in a team that have a configured bot.
func (s *Store) ListTeamBots(ctx context.Context, teamID string) ([]models.TeamBot, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT p.id, p.key, p.name, p.bot_agent_id, COALESCE(a.name, ''),
		        COALESCE(s.purpose, ''), COALESCE(b.state, '')
		   FROM projects p
		   LEFT JOIN agents a ON a.id = p.bot_agent_id
		   LEFT JOIN project_bot_settings s ON s.project_id = p.id
		   LEFT JOIN project_bots b ON b.project_id = p.id
		  WHERE p.team_id = ?
		    AND p.status = 'active'
		    AND p.bot_agent_id IS NOT NULL AND p.bot_agent_id != ''
		  ORDER BY p.name ASC`, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.TeamBot{}
	for rows.Next() {
		var item models.TeamBot
		var stateJSON string
		if err := rows.Scan(
			&item.ProjectID, &item.ProjectKey, &item.ProjectName,
			&item.AgentID, &item.AgentName, &item.Purpose, &stateJSON,
		); err != nil {
			return nil, err
		}
		item.Status = botStatus(true, sql.NullString{String: stateJSON, Valid: stateJSON != ""})
		out = append(out, item)
	}
	return out, rows.Err()
}

// MailInput specifies a new typed agent mail record.
type MailInput struct {
	TeamID        string
	Kind          string
	FromRole      string
	FromProjectID string
	FromTaskID    string
	FromUserID    string
	ToProjectID   string
	ToChatID      string
	ToTaskID      string
	Subject       string
	Body          string
	Status        string
}

func scanAgentMail(row interface{ Scan(...any) error }) (*models.AgentMail, error) {
	var out models.AgentMail
	var fromProj, fromTask, fromUser, toProj, toChat, toTask, repliedAt sql.NullString
	var repliesJSON string
	if err := row.Scan(
		&out.ID, &out.TeamID, &out.Kind, &out.FromRole,
		&fromProj, &fromTask, &fromUser, &toProj, &toChat, &toTask,
		&out.Subject, &out.Body, &out.Status, &repliesJSON, &out.CreatedAt, &repliedAt,
	); err != nil {
		return nil, err
	}
	if fromProj.Valid && fromProj.String != "" {
		v := fromProj.String
		out.FromProjectID = &v
	}
	if fromTask.Valid && fromTask.String != "" {
		v := fromTask.String
		out.FromTaskID = &v
	}
	if fromUser.Valid && fromUser.String != "" {
		v := fromUser.String
		out.FromUserID = &v
	}
	if toProj.Valid && toProj.String != "" {
		v := toProj.String
		out.ToProjectID = &v
	}
	if toChat.Valid && toChat.String != "" {
		v := toChat.String
		out.ToChatID = &v
	}
	if toTask.Valid && toTask.String != "" {
		v := toTask.String
		out.ToTaskID = &v
	}
	if repliedAt.Valid && repliedAt.String != "" {
		v := repliedAt.String
		out.RepliedAt = &v
	}
	out.Replies = []models.MailReply{}
	_ = json.Unmarshal([]byte(repliesJSON), &out.Replies)
	return &out, nil
}

// CreateAgentMail inserts a typed mail record.
func (s *Store) CreateAgentMail(ctx context.Context, in MailInput) (*models.AgentMail, error) {
	if in.Status == "" {
		if in.Kind == "status" {
			in.Status = "closed"
		} else {
			in.Status = "open"
		}
	}
	id := newID()
	now := nowStr()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO agent_mail (
		     id, team_id, kind, from_role, from_project_id, from_task_id, from_user_id,
		     to_project_id, to_chat_id, to_task_id, subject, body, status, replies_json, created_at
		 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '[]', ?)`,
		id, in.TeamID, in.Kind, in.FromRole,
		nullIfEmpty(in.FromProjectID), nullIfEmpty(in.FromTaskID), nullIfEmpty(in.FromUserID),
		nullIfEmpty(in.ToProjectID), nullIfEmpty(in.ToChatID), nullIfEmpty(in.ToTaskID),
		strings.TrimSpace(in.Subject), strings.TrimSpace(in.Body), in.Status, now)
	if err != nil {
		return nil, err
	}
	return s.GetAgentMail(ctx, in.TeamID, id)
}

// GetAgentMail returns one mail record within a team.
func (s *Store) GetAgentMail(ctx context.Context, teamID, id string) (*models.AgentMail, error) {
	out, err := scanAgentMail(s.db.QueryRowContext(ctx,
		`SELECT id, team_id, kind, from_role, from_project_id, from_task_id, from_user_id,
		        to_project_id, to_chat_id, to_task_id, subject, body, status, replies_json, created_at, replied_at
		   FROM agent_mail
		  WHERE team_id = ? AND id = ?`, teamID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return out, err
}

// MailFilter filters team mail queries, intersecting with authenticated
// participant scope (ScopeProjectID / ScopeTaskID) when set.
type MailFilter struct {
	ScopeProjectID string
	ScopeTaskID    string
	ProjectID      string
	TaskID         string
	Kind           string
	Status         string
	Limit          int
}

// ListAgentMail lists mail visible to a team, intersected with caller scope and
// optional query filters.
func (s *Store) ListAgentMail(ctx context.Context, teamID string, f MailFilter) ([]models.AgentMail, error) {
	where := []string{"team_id = ?"}
	args := []any{teamID}
	if f.ScopeTaskID != "" {
		where = append(where, "(to_task_id = ? OR from_task_id = ?)")
		args = append(args, f.ScopeTaskID, f.ScopeTaskID)
	} else if f.ScopeProjectID != "" {
		where = append(where, "(to_project_id = ? OR from_project_id = ?)")
		args = append(args, f.ScopeProjectID, f.ScopeProjectID)
	}
	if f.ProjectID != "" {
		where = append(where, "(to_project_id = ? OR from_project_id = ?)")
		args = append(args, f.ProjectID, f.ProjectID)
	}
	if f.TaskID != "" {
		where = append(where, "(to_task_id = ? OR from_task_id = ?)")
		args = append(args, f.TaskID, f.TaskID)
	}
	if f.Kind != "" {
		where = append(where, "kind = ?")
		args = append(args, f.Kind)
	}
	if f.Status != "" {
		where = append(where, "status = ?")
		args = append(args, f.Status)
	}
	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	q := `SELECT id, team_id, kind, from_role, from_project_id, from_task_id, from_user_id,
	             to_project_id, to_chat_id, to_task_id, subject, body, status, replies_json, created_at, replied_at
	        FROM agent_mail
	       WHERE ` + strings.Join(where, " AND ") + `
	       ORDER BY created_at DESC
	       LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.AgentMail{}
	for rows.Next() {
		item, err := scanAgentMail(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *item)
	}
	return out, rows.Err()
}

// MailCallerScope identifies the authenticated sender/responder of a mail call.
type MailCallerScope struct {
	Role      string
	ProjectID string
	TaskID    string
	UserID    string
}

// AppendMailReply verifies recipient authorization inside the write transaction
// and appends a reply to an existing question or handoff mail (repeatable on
// the same mail ID).
func (s *Store) AppendMailReply(ctx context.Context, teamID, id string, caller MailCallerScope, reply models.MailReply) (*models.AgentMail, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	mail, err := scanAgentMail(tx.QueryRowContext(ctx,
		`SELECT id, team_id, kind, from_role, from_project_id, from_task_id, from_user_id,
		        to_project_id, to_chat_id, to_task_id, subject, body, status, replies_json, created_at, replied_at
		   FROM agent_mail
		  WHERE team_id = ? AND id = ?`, teamID, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if mail.Kind == "status" {
		return nil, fmt.Errorf("%w: cannot reply to a passive status mail", ErrInvalid)
	}
	if !mailRecipientMatches(mail, caller) {
		return nil, fmt.Errorf("%w: only the addressed recipient can reply to this mail", ErrForbidden)
	}
	if reply.CreatedAt == "" {
		reply.CreatedAt = nowStr()
	}
	mail.Replies = append(mail.Replies, reply)
	b, err := json.Marshal(mail.Replies)
	if err != nil {
		return nil, err
	}
	_, err = tx.ExecContext(ctx,
		`UPDATE agent_mail
		    SET replies_json = ?, status = 'replied', replied_at = ?
		  WHERE team_id = ? AND id = ?`,
		string(b), reply.CreatedAt, teamID, id)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetAgentMail(ctx, teamID, id)
}

func mailRecipientMatches(mail *models.AgentMail, caller MailCallerScope) bool {
	if caller.Role == "user" {
		return true
	}
	if mail.ToTaskID != nil && *mail.ToTaskID != "" {
		if caller.Role != engine.OwnerRole || caller.TaskID != *mail.ToTaskID {
			return false
		}
		if mail.ToProjectID != nil && *mail.ToProjectID != "" && caller.ProjectID != *mail.ToProjectID {
			return false
		}
		return true
	}
	if mail.ToProjectID != nil && *mail.ToProjectID != "" {
		return caller.Role == engine.BotRole && caller.ProjectID == *mail.ToProjectID
	}
	return false
}

// HasUnrepliedInboundMail reports whether the sender currently owes a reply to
// an open question or handoff sent by the target.
func (s *Store) HasUnrepliedInboundMail(ctx context.Context, teamID, senderProjectID, senderTaskID, targetProjectID, targetTaskID string) (bool, error) {
	// Match open inbound question/handoff where:
	//   inbound.to matches sender (task or project) AND
	//   inbound.from matches target (task or project).
	var toCond []string
	var fromCond []string
	var args []any
	args = append(args, teamID)

	if senderTaskID != "" {
		toCond = append(toCond, "to_task_id = ?")
		args = append(args, senderTaskID)
	}
	if senderProjectID != "" && senderTaskID == "" {
		toCond = append(toCond, "to_project_id = ?")
		args = append(args, senderProjectID)
	}
	if len(toCond) == 0 {
		return false, nil
	}

	if targetTaskID != "" {
		fromCond = append(fromCond, "from_task_id = ?")
		args = append(args, targetTaskID)
	}
	if targetProjectID != "" {
		fromCond = append(fromCond, "from_project_id = ?")
		args = append(args, targetProjectID)
	}
	if len(fromCond) == 0 {
		return false, nil
	}

	q := `SELECT COUNT(*) FROM agent_mail
	       WHERE team_id = ?
	         AND status = 'open'
	         AND kind IN ('question', 'handoff')
	         AND (` + strings.Join(toCond, " OR ") + `)
	         AND (` + strings.Join(fromCond, " OR ") + `)`
	var n int
	if err := s.db.QueryRowContext(ctx, q, args...).Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// AppendPassiveRoomEvent writes a passive event (such as EventMailStatus) into
// a task room without triggering engine reconciliation or waking the owner.
func (s *Store) AppendPassiveRoomEvent(ctx context.Context, taskID string, ev engine.Event) error {
	return appendRoomEvent(ctx, s.db, taskID, ev)
}
