package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/gump/cotask/server/internal/models"
)

// LarkBindingInput carries the fields for creating a binding. The app secret is
// stored already-encrypted; raw secrets never reach the store.
type LarkBindingInput struct {
	Name               string
	AppID              string
	AppSecretEncrypted []byte
	VerificationToken  string
	EncryptKey         string
	BotOpenID          string
	DefaultChatID      string
	Region             string
	AgentID            *string
	ProjectID          *string
}

// LarkBindingRow is the full on-disk binding including secret material, used
// only by the public webhook path to decrypt and reply. It never leaves the
// server as JSON.
type LarkBindingRow struct {
	models.LarkBinding
	UserID             string
	TeamID             string
	AppSecretEncrypted []byte
	EncryptKey         string
	VerificationToken  string
}

// validateLarkBindingTargetsTx validates inside tx that any bound agent is
// active in teamID and owned by ownerUserID (matching store/chat.go session
// ownership rules), and that any pinned project is active in teamID with
// bot_agent_id equal to agentID.
func validateLarkBindingTargetsTx(ctx context.Context, tx *sql.Tx, teamID, ownerUserID string, agentID, projectID *string) error {
	trimmedAgent := ""
	if agentID != nil {
		trimmedAgent = strings.TrimSpace(*agentID)
	}
	trimmedProject := ""
	if projectID != nil {
		trimmedProject = strings.TrimSpace(*projectID)
	}
	if trimmedAgent != "" {
		var agentOwner string
		var archivedAt sql.NullString
		err := tx.QueryRowContext(ctx,
			`SELECT user_id, archived_at FROM agents WHERE id = ? AND team_id = ?`,
			trimmedAgent, teamID).Scan(&agentOwner, &archivedAt)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: the agent does not exist in this team", ErrNotFound)
		}
		if err != nil {
			return err
		}
		if archivedAt.Valid {
			return fmt.Errorf("%w: the agent is archived", ErrConflict)
		}
		if agentOwner != ownerUserID {
			return fmt.Errorf("%w: a Lark binding can use only its owner's agent", ErrForbidden)
		}
	}
	if trimmedProject != "" {
		if trimmedAgent == "" {
			return fmt.Errorf("%w: a pinned project requires an agentId", ErrInvalid)
		}
		var status string
		var botAgentID sql.NullString
		err := tx.QueryRowContext(ctx,
			`SELECT status, bot_agent_id FROM projects WHERE id = ? AND team_id = ?`,
			trimmedProject, teamID).Scan(&status, &botAgentID)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: the project does not exist in this team", ErrInvalid)
		}
		if err != nil {
			return err
		}
		if status != string(models.ProjectActive) {
			return fmt.Errorf("%w: the project is archived", ErrInvalid)
		}
		if !botAgentID.Valid || botAgentID.String != trimmedAgent {
			return fmt.Errorf("%w: the selected agent is not the bot of this project", ErrInvalid)
		}
	}
	return nil
}

// CreateLarkBinding validates owner-scoped agent/project targets and inserts an
// active binding of the team inside one atomic write transaction.
func (s *Store) CreateLarkBinding(ctx context.Context, userID, teamID string, in LarkBindingInput) (*models.LarkBinding, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := validateLarkBindingTargetsTx(ctx, tx, teamID, userID, in.AgentID, in.ProjectID); err != nil {
		return nil, err
	}
	region := in.Region
	if region == "" {
		region = "feishu"
	}
	id := newID()
	now := nowStr()
	_, err = tx.ExecContext(ctx,
		`INSERT INTO lark_bindings
		   (id, user_id, team_id, name, app_id, app_secret_encrypted, verification_token, encrypt_key, bot_open_id, default_chat_id, region, agent_id, project_id, status, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'active', ?, ?)`,
		id, userID, teamID, in.Name, in.AppID, in.AppSecretEncrypted, in.VerificationToken, in.EncryptKey,
		in.BotOpenID, in.DefaultChatID, region, nullStr(in.AgentID), nullStr(in.ProjectID), now, now)
	if err != nil {
		return nil, err
	}
	b, err := scanLarkBinding(tx.QueryRowContext(ctx, larkBindingSelect+` WHERE team_id = ? AND id = ?`, teamID, id).Scan)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &b, nil
}

const larkBindingSelect = `SELECT id, name, app_id, bot_open_id, default_chat_id, region, agent_id, project_id, status, created_at, updated_at FROM lark_bindings`

func scanLarkBinding(scan func(...any) error) (models.LarkBinding, error) {
	var b models.LarkBinding
	var agentID, projectID sql.NullString
	var created, updated string
	if err := scan(&b.ID, &b.Name, &b.AppID, &b.BotOpenID, &b.DefaultChatID, &b.Region, &agentID, &projectID, &b.Status, &created, &updated); err != nil {
		return models.LarkBinding{}, err
	}
	b.AgentID = strPtr(agentID)
	b.ProjectID = strPtr(projectID)
	b.CreatedAt = parseTime(created)
	b.UpdatedAt = parseTime(updated)
	return b, nil
}

// GetLarkBinding returns a binding of the team (API view, no secret).
func (s *Store) GetLarkBinding(ctx context.Context, teamID, id string) (*models.LarkBinding, error) {
	b, err := scanLarkBinding(s.db.QueryRowContext(ctx,
		larkBindingSelect+` WHERE team_id = ? AND id = ?`, teamID, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &b, nil
}

// ListLarkBindings returns the bindings of the team (API view).
func (s *Store) ListLarkBindings(ctx context.Context, teamID string) ([]models.LarkBinding, error) {
	rows, err := s.db.QueryContext(ctx, larkBindingSelect+` WHERE team_id = ? ORDER BY created_at`, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.LarkBinding{}
	for rows.Next() {
		b, err := scanLarkBinding(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

const larkBindingFullSelect = `SELECT id, user_id, COALESCE(team_id, ''), name, app_id, app_secret_encrypted, verification_token, encrypt_key, bot_open_id, default_chat_id, region, agent_id, project_id, status, created_at, updated_at FROM lark_bindings`

func scanLarkBindingRow(scan func(...any) error) (LarkBindingRow, error) {
	var r LarkBindingRow
	var agentID, projectID sql.NullString
	var created, updated string
	if err := scan(&r.ID, &r.UserID, &r.TeamID, &r.Name, &r.AppID, &r.AppSecretEncrypted, &r.VerificationToken,
		&r.EncryptKey, &r.BotOpenID, &r.DefaultChatID, &r.Region, &agentID, &projectID, &r.Status, &created, &updated); err != nil {
		return LarkBindingRow{}, err
	}
	r.AgentID = strPtr(agentID)
	r.ProjectID = strPtr(projectID)
	r.CreatedAt = parseTime(created)
	r.UpdatedAt = parseTime(updated)
	return r, nil
}

// GetLarkBindingByAppID resolves a binding (with secret material) by app_id for
// the public webhook. Not user-scoped: routing happens before auth.
func (s *Store) GetLarkBindingByAppID(ctx context.Context, appID string) (*LarkBindingRow, error) {
	r, err := scanLarkBindingRow(s.db.QueryRowContext(ctx,
		larkBindingFullSelect+` WHERE app_id = ?`, appID).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// GetLarkBindingByToken resolves a binding by its verification token (used for
// schema 1.0 events that omit app_id).
func (s *Store) GetLarkBindingByToken(ctx context.Context, token string) (*LarkBindingRow, error) {
	if token == "" {
		return nil, ErrNotFound
	}
	r, err := scanLarkBindingRow(s.db.QueryRowContext(ctx,
		larkBindingFullSelect+` WHERE verification_token = ?`, token).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &r, nil
}

// ListLarkBindingRows returns all active bindings with secret material. Used by
// the webhook to attempt envelope decryption when the app_id is encrypted.
func (s *Store) ListLarkBindingRows(ctx context.Context) ([]LarkBindingRow, error) {
	rows, err := s.db.QueryContext(ctx, larkBindingFullSelect+` WHERE status = 'active'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LarkBindingRow{}
	for rows.Next() {
		r, err := scanLarkBindingRow(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteLarkBinding removes a binding of the team.
func (s *Store) DeleteLarkBinding(ctx context.Context, teamID, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM lark_bindings WHERE id = ? AND team_id = ?`, id, teamID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateLarkBinding validates and updates mutable fields (name, agentId,
// projectId) of a team's Lark binding inside one atomic write transaction.
// Validation always runs against the binding's stored owner (user_id) and live
// project state so another admin cannot point a binding at an incompatible
// agent that would fail inbound chat-session creation.
func (s *Store) UpdateLarkBinding(ctx context.Context, teamID, id string, name *string, agentID **string, projectID **string) (*models.LarkBinding, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var ownerUserID, curName string
	var curAgentNull, curProjectNull sql.NullString
	err = tx.QueryRowContext(ctx,
		`SELECT user_id, name, agent_id, project_id FROM lark_bindings WHERE id = ? AND team_id = ?`,
		id, teamID).Scan(&ownerUserID, &curName, &curAgentNull, &curProjectNull)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	nextName := curName
	if name != nil {
		nextName = *name
	}
	nextAgent := strPtr(curAgentNull)
	if agentID != nil {
		nextAgent = *agentID
	}
	nextProject := strPtr(curProjectNull)
	if projectID != nil {
		nextProject = *projectID
	}
	if err := validateLarkBindingTargetsTx(ctx, tx, teamID, ownerUserID, nextAgent, nextProject); err != nil {
		return nil, err
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE lark_bindings SET name = ?, agent_id = ?, project_id = ?, updated_at = ?
		  WHERE id = ? AND team_id = ?`,
		nextName, nullStr(nextAgent), nullStr(nextProject), nowStr(), id, teamID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	b, err := scanLarkBinding(tx.QueryRowContext(ctx, larkBindingSelect+` WHERE team_id = ? AND id = ?`, teamID, id).Scan)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &b, nil
}

// DedupLarkInbound records an inbound event id, reporting whether it is new.
// Duplicates (already seen) report false so callers can ack-and-skip.
func (s *Store) DedupLarkInbound(ctx context.Context, appID, eventID string) (bool, error) {
	if eventID == "" {
		return true, nil
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO lark_inbound_dedup (app_id, event_id, received_at) VALUES (?, ?, ?)`,
		appID, eventID, nowStr())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}
