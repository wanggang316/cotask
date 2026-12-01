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

// IdentitySignIn is the result of a sign-in with an identity.
type IdentitySignIn struct {
	User *models.User
	// SessionEpoch is the epoch that the session token of the sign-in
	// carries.
	SessionEpoch int64
	// PasswordRemoved tells that the link of the identity removed the
	// password of the user.
	PasswordRemoved bool
}

// SignInWithIdentity returns the user of the identity. When no user has the
// identity, it links the identity to the user with the email of the
// identity (case-insensitive). It returns ErrNotFound when there is no such
// user. It sets the avatar and the name of a user who has none.
//
// Password sign-up does not verify the email, so a person who signed up
// with the email of another person could own the account before its real
// owner signs in with the provider. Thus the first link to a user who has a
// password and no identity removes the password and ends the sessions and
// the machine tokens of the user, in the same transaction.
func (s *Store) SignInWithIdentity(ctx context.Context, id Identity) (*IdentitySignIn, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var userID string
	removed := false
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
		if removed, err = removeUnclaimedPassword(ctx, tx, userID); err != nil {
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
	var epoch int64
	if err := tx.QueryRowContext(ctx, `SELECT session_epoch FROM users WHERE id = ?`, userID).Scan(&epoch); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	user, err := s.GetUser(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &IdentitySignIn{User: user, SessionEpoch: epoch, PasswordRemoved: removed}, nil
}

// removeUnclaimedPassword removes the password of a user who has never
// signed in with an identity, and ends the sessions, the machine tokens and
// the connect codes of the user. The runtimes of the user show offline at
// once, as after a disconnect. It tells if the user had such a password.
func removeUnclaimedPassword(ctx context.Context, tx *sql.Tx, userID string) (bool, error) {
	now := nowStr()
	res, err := tx.ExecContext(ctx,
		`UPDATE users SET password_hash = NULL, session_epoch = session_epoch + 1, updated_at = ?
		  WHERE id = ? AND password_hash IS NOT NULL
		    AND NOT EXISTS (SELECT 1 FROM user_identities WHERE user_id = users.id)`,
		now, userID)
	if err != nil {
		return false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE machine_tokens SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL`, now, userID); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE runtimes SET last_seen_at = NULL WHERE user_id = ?`, userID); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM connect_codes WHERE user_id = ? AND used_at IS NULL`, userID); err != nil {
		return false, err
	}
	return true, nil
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

// updateProfile sets the avatar and the name from the identity when the
// user has none. An avatar that the user set in the settings stays, and a
// user without an avatar gets the one of the provider at the next sign-in.
func updateProfile(ctx context.Context, tx *sql.Tx, userID string, id Identity) error {
	_, err := tx.ExecContext(ctx,
		`UPDATE users
		    SET avatar_url = CASE WHEN avatar_url = '' THEN ? ELSE avatar_url END,
		        name = CASE WHEN name = '' THEN ? ELSE name END,
		        updated_at = ?
		  WHERE id = ?`,
		strings.TrimSpace(id.AvatarURL), strings.TrimSpace(id.Name), nowStr(), userID)
	return err
}
