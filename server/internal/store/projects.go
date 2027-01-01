package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
)

// ProjectInput carries the mutable fields for create/update. Pointer fields on
// update mean "leave unchanged when nil".
type ProjectInput struct {
	Key         string
	Name        string
	Description string
	Color       string
	Icon        string
	RepoURL       string // normalized by the caller
	RepoBranch    string
	PRMergePolicy string
	CreatedBy     string // the user who creates the project
}

func (s *Store) CreateProject(ctx context.Context, teamID string, in ProjectInput) (*models.Project, error) {
	id := newID()
	now := nowStr()
	color := in.Color
	if color == "" {
		color = "#3b6fe0"
	}
	// Append to the end of the project ordering.
	var maxPos sql.NullFloat64
	_ = s.db.QueryRowContext(ctx, `SELECT MAX(position) FROM projects WHERE team_id = ?`, teamID).Scan(&maxPos)
	pos := 1.0
	if maxPos.Valid {
		pos = maxPos.Float64 + 1
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	policy := in.PRMergePolicy
	if !models.ValidPRMergePolicy(policy) {
		policy = models.PRMergePolicyDone
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO projects (id, team_id, key, name, description, color, icon, status, task_counter, position, created_at, updated_at, created_by, repo_url, repo_branch, pr_merge_policy)
		 VALUES (?, ?, ?, ?, ?, ?, ?, 'active', 0, ?, ?, ?, ?, ?, ?, ?)`,
		id, teamID, in.Key, in.Name, in.Description, color, in.Icon, pos, now, now, nullIfEmpty(in.CreatedBy), in.RepoURL, in.RepoBranch, policy); err != nil {
		return nil, err
	}
	if err := ensureStates(ctx, tx, id, defaultStates); err != nil {
		return nil, err
	}
	if in.RepoURL != "" {
		if err := syncPrimaryGitFromLegacyTx(ctx, tx, id, in.RepoURL, in.RepoBranch, now); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetProject(ctx, teamID, id)
}

// GetProject returns a project of the team.
func (s *Store) GetProject(ctx context.Context, teamID, id string) (*models.Project, error) {
	return s.scanProject(s.db.QueryRowContext(ctx, projectSelect+` WHERE id = ? AND team_id = ?`, id, teamID))
}

// GetProjectByKey resolves a project of the team by its short key
// (case-insensitive).
func (s *Store) GetProjectByKey(ctx context.Context, teamID, key string) (*models.Project, error) {
	return s.scanProject(s.db.QueryRowContext(ctx, projectSelect+` WHERE key = ? COLLATE NOCASE AND team_id = ?`, key, teamID))
}

func (s *Store) ListProjects(ctx context.Context, teamID string, includeArchived bool) ([]models.Project, error) {
	q := projectSelect + ` WHERE team_id = ?`
	if !includeArchived {
		q += ` AND status = 'active'`
	}
	q += ` ORDER BY position, created_at`
	rows, err := s.db.QueryContext(ctx, q, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Project{}
	for rows.Next() {
		p, err := s.scanProjectRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// UpdateProject applies non-nil fields. status, name etc. are addressed via
// the typed setters to keep the call sites explicit.
func (s *Store) UpdateProject(ctx context.Context, teamID, id string, fields map[string]any) (*models.Project, error) {
	if len(fields) == 0 {
		return s.GetProject(ctx, teamID, id)
	}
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
	args = append(args, nowStr(), id, teamID)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// End live turns with the grant. Reassigning the same agent later
	// must never make its old tokens valid again.
	if next, ok := fields["owner_agent_id"]; ok {
		_, err = endJobsTx(ctx, tx, engine.JobCancelled, engine.OwnerRevoked,
			`role='owner' AND room_task_id IN (
				SELECT t.id FROM tasks t JOIN projects p ON p.id=t.project_id
				WHERE p.id=? AND p.team_id=? AND p.owner_agent_id IS NOT NULL AND p.owner_agent_id IS NOT ?
			)`, id, teamID, next)
		if err != nil {
			return nil, err
		}
	}
	res, err := tx.ExecContext(ctx, `UPDATE projects SET `+set+` WHERE id = ? AND team_id = ?`, args...)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	_, touchedURL := fields["repo_url"]
	_, touchedBranch := fields["repo_branch"]
	if touchedURL || touchedBranch {
		var curURL, curBranch string
		if err := tx.QueryRowContext(ctx, `SELECT repo_url, repo_branch FROM projects WHERE id = ? AND team_id = ?`, id, teamID).
			Scan(&curURL, &curBranch); err != nil {
			return nil, err
		}
		if err := syncPrimaryGitFromLegacyTx(ctx, tx, id, curURL, curBranch, nowStr()); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetProject(ctx, teamID, id)
}

func (s *Store) DeleteProject(ctx context.Context, teamID, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM projects WHERE id = ? AND team_id = ?`, id, teamID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// nextTaskNumber atomically bumps and returns the per-project task counter.
// Pass an empty projectID to use the global "inbox" counter stored on a
// synthetic row is not needed — inbox numbering is handled by the caller.
func (s *Store) nextTaskNumber(ctx context.Context, tx *sql.Tx, projectID string) (int, error) {
	if _, err := tx.ExecContext(ctx,
		`UPDATE projects SET task_counter = task_counter + 1 WHERE id = ?`, projectID); err != nil {
		return 0, err
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT task_counter FROM projects WHERE id = ?`, projectID).Scan(&n); err != nil {
		return 0, err
	}
	return n, nil
}

const projectSelect = `SELECT id, team_id, key, name, description, color, icon, status, task_counter, position, created_at, updated_at, owner_agent_id, owner_may_merge, created_by, bot_agent_id, repo_url, repo_branch, pr_merge_policy,
	(SELECT MAX(t.updated_at) FROM tasks t WHERE t.project_id = projects.id),
	(SELECT e.created_at FROM project_events e WHERE e.project_id = projects.id ORDER BY e.seq DESC LIMIT 1),
	(SELECT b.state FROM project_bots b WHERE b.project_id = projects.id)
	FROM projects`

func (s *Store) scanProject(row *sql.Row) (*models.Project, error) {
	var p models.Project
	var created, updated string
	var owner, createdBy, bot, lastTask, lastEvent, botState sql.NullString
	err := row.Scan(&p.ID, &p.TeamID, &p.Key, &p.Name, &p.Description, &p.Color, &p.Icon, &p.Status, &p.TaskCounter, &p.Position, &created, &updated, &owner, &p.OwnerMayMerge, &createdBy, &bot, &p.RepoURL, &p.RepoBranch, &p.PRMergePolicy, &lastTask, &lastEvent, &botState)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.OwnerAgentID, p.CreatedBy, p.BotAgentID = strPtr(owner), strPtr(createdBy), strPtr(bot)
	p.CreatedAt = parseTime(created)
	p.UpdatedAt = parseTime(updated)
	p.LastActivityAt = lastActivity(p.UpdatedAt, lastTask, lastEvent)
	p.BotStatus = botStatus(bot.Valid, botState)
	return &p, nil
}

func (s *Store) scanProjectRows(rows *sql.Rows) (*models.Project, error) {
	var p models.Project
	var created, updated string
	var owner, createdBy, bot, lastTask, lastEvent, botState sql.NullString
	if err := rows.Scan(&p.ID, &p.TeamID, &p.Key, &p.Name, &p.Description, &p.Color, &p.Icon, &p.Status, &p.TaskCounter, &p.Position, &created, &updated, &owner, &p.OwnerMayMerge, &createdBy, &bot, &p.RepoURL, &p.RepoBranch, &p.PRMergePolicy, &lastTask, &lastEvent, &botState); err != nil {
		return nil, err
	}
	p.OwnerAgentID, p.CreatedBy, p.BotAgentID = strPtr(owner), strPtr(createdBy), strPtr(bot)
	p.CreatedAt = parseTime(created)
	p.UpdatedAt = parseTime(updated)
	p.LastActivityAt = lastActivity(p.UpdatedAt, lastTask, lastEvent)
	p.BotStatus = botStatus(bot.Valid, botState)
	return &p, nil
}

// lastActivity is the latest of the update of a project, of the update of
// one of its tasks and of an event of its channel.
func lastActivity(updated time.Time, more ...sql.NullString) time.Time {
	latest := updated
	for _, ns := range more {
		if t := parseTimePtr(ns); t != nil && t.After(latest) {
			latest = *t
		}
	}
	return latest
}
