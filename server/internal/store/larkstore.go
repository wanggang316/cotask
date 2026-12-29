package store

import (
	"context"
	"database/sql"
	"errors"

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

// CreateLarkBinding inserts an active binding of the team. userID is the
// user whose agent answers the inbound messages.
func (s *Store) CreateLarkBinding(ctx context.Context, userID, teamID string, in LarkBindingInput) (*models.LarkBinding, error) {
	region := in.Region
	if region == "" {
		region = "feishu"
	}
	id := newID()
	now := nowStr()
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO lark_bindings
		   (id, user_id, team_id, name, app_id, app_secret_encrypted, verification_token, encrypt_key, bot_open_id, default_chat_id, region, agent_id, project_id, status, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'active', ?, ?)`,
		id, userID, teamID, in.Name, in.AppID, in.AppSecretEncrypted, in.VerificationToken, in.EncryptKey,
		in.BotOpenID, in.DefaultChatID, region, nullStr(in.AgentID), nullStr(in.ProjectID), now, now)
	if err != nil {
		return nil, err
	}
	return s.GetLarkBinding(ctx, teamID, id)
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

// UpdateLarkBinding updates mutable fields (name, agentId, projectId) of a
// team's Lark binding.
func (s *Store) UpdateLarkBinding(ctx context.Context, teamID, id string, name *string, agentID **string, projectID **string) (*models.LarkBinding, error) {
	cur, err := s.GetLarkBinding(ctx, teamID, id)
	if err != nil {
		return nil, err
	}
	nextName := cur.Name
	if name != nil {
		nextName = *name
	}
	nextAgent := cur.AgentID
	if agentID != nil {
		nextAgent = *agentID
	}
	nextProject := cur.ProjectID
	if projectID != nil {
		nextProject = *projectID
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE lark_bindings SET name = ?, agent_id = ?, project_id = ?, updated_at = ?
		  WHERE id = ? AND team_id = ?`,
		nextName, nullStr(nextAgent), nullStr(nextProject), nowStr(), id, teamID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return s.GetLarkBinding(ctx, teamID, id)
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
