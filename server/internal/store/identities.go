package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/gump/cotask/server/internal/models"
)

// ProviderGoogle is the provider of a Google account.
const ProviderGoogle = "google"

// Identity is the account of a person at a sign-in provider, as the
// provider tells it.
type Identity struct {
	Provider  string
	Subject   string // the stable id of the account at the provider
	Email     string // verified by the provider
	Name      string
	AvatarURL string
}

// ErrIdentityTaken refuses an identity that is linked to another user.
var ErrIdentityTaken = fmt.Errorf("%w: the identity is linked to a user", ErrConflict)

// SignInWithIdentity returns the user of the identity. When no user has the
// identity, it links the identity to the user with the email of the
// identity (case-insensitive). It returns ErrNotFound when there is no such
// user. It sets the avatar of the user, and the name of a user without one.
func (s *Store) SignInWithIdentity(ctx context.Context, id Identity) (*models.User, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var userID string
	err = tx.QueryRowContext(ctx,
		`SELECT user_id FROM user_identities WHERE provider = ? AND subject = ?`, id.Provider, id.Subject).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		err = tx.QueryRowContext(ctx,
			`SELECT id FROM users WHERE lower(email) = lower(?) ORDER BY created_at, id LIMIT 1`,
			strings.TrimSpace(id.Email)).Scan(&userID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		err = insertIdentity(ctx, tx, userID, id)
	}
	if err != nil {
		return nil, err
	}
	if err := updateProfile(ctx, tx, userID, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetUser(ctx, userID)
}

// RegisterWithIdentity makes a user without a password who has the
// identity, in one transaction. With a team name the user owns a new team
// of that name; with a join code the user is a member of the team of the
// link; else the user is a member of no team.
func (s *Store) RegisterWithIdentity(ctx context.Context, id Identity, teamName, joinCode string) (*models.User, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	userID, err := insertUser(ctx, tx, strings.ToLower(strings.TrimSpace(id.Email)), strings.TrimSpace(id.Name), "")
	if err != nil {
		return nil, err
	}
	if err := insertIdentity(ctx, tx, userID, id); err != nil {
		return nil, err
	}
	if err := updateProfile(ctx, tx, userID, id); err != nil {
		return nil, err
	}
	switch {
	case teamName != "":
		_, err = createTeam(ctx, tx, userID, teamName, "")
	case joinCode != "":
		_, err = useJoinLink(ctx, tx, joinCode, userID)
	}
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.GetUser(ctx, userID)
}

func insertIdentity(ctx context.Context, tx *sql.Tx, userID string, id Identity) error {
	_, err := tx.ExecContext(ctx,
		`INSERT INTO user_identities (provider, subject, user_id, email, created_at) VALUES (?, ?, ?, ?, ?)`,
		id.Provider, id.Subject, userID, strings.ToLower(strings.TrimSpace(id.Email)), nowStr())
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return ErrIdentityTaken
	}
	return err
}

// updateProfile sets the avatar from the identity, and the name when the
// user has none.
func updateProfile(ctx context.Context, tx *sql.Tx, userID string, id Identity) error {
	_, err := tx.ExecContext(ctx,
		`UPDATE users
		    SET avatar_url = CASE WHEN ? <> '' THEN ? ELSE avatar_url END,
		        name = CASE WHEN name = '' THEN ? ELSE name END,
		        updated_at = ?
		  WHERE id = ?`,
		id.AvatarURL, id.AvatarURL, strings.TrimSpace(id.Name), nowStr(), userID)
	return err
}
