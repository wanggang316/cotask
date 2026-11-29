package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/gump/cotask/server/internal/models"
)

var ErrNotFound = errors.New("not found")

// userRow is the on-disk shape including the password hash, which never leaves
// the store except via authentication checks.
type userRow struct {
	models.User
	PasswordHash string
	SessionEpoch int64 // the epoch that a new session token of the user carries
}

// CountUsers returns how many users exist (used to gate single-user bootstrap).
func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

// ErrEmailTaken refuses a user with the email of another user.
var ErrEmailTaken = fmt.Errorf("%w: a user with this email exists", ErrConflict)

// CreateUser inserts a new user with an already-hashed password. The user is
// a member of no team.
func (s *Store) CreateUser(ctx context.Context, email, name, passwordHash string) (*models.User, error) {
	id, err := insertUser(ctx, s.db, email, name, passwordHash)
	if err != nil {
		return nil, err
	}
	return s.GetUser(ctx, id)
}

// insertUser adds a user. An empty password hash makes a user without a
// password, who signs in only with a linked identity.
func insertUser(ctx context.Context, q dbtx, email, name, passwordHash string) (string, error) {
	id, now := newID(), nowStr()
	_, err := q.ExecContext(ctx,
		`INSERT INTO users (id, email, name, password_hash, created_at, updated_at)
		 VALUES (?, ?, ?, NULLIF(?, ''), ?, ?)`,
		id, email, name, passwordHash, now, now)
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return "", ErrEmailTaken
	}
	return id, err
}

func (s *Store) GetUser(ctx context.Context, id string) (*models.User, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, email, name, avatar_url, created_at, updated_at FROM users WHERE id = ?`, id)
	var u models.User
	var created, updated string
	if err := row.Scan(&u.ID, &u.Email, &u.Name, &u.AvatarURL, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	u.CreatedAt = parseTime(created)
	u.UpdatedAt = parseTime(updated)
	return &u, nil
}

// GetUserByEmailWithHash fetches a user plus password hash for login. The
// hash of a user without a password is empty.
func (s *Store) GetUserByEmailWithHash(ctx context.Context, email string) (*userRow, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, email, name, avatar_url, COALESCE(password_hash, ''), session_epoch, created_at, updated_at
		   FROM users WHERE email = ?`, email)
	var u userRow
	var created, updated string
	if err := row.Scan(&u.ID, &u.Email, &u.Name, &u.AvatarURL, &u.PasswordHash, &u.SessionEpoch, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	u.CreatedAt = parseTime(created)
	u.UpdatedAt = parseTime(updated)
	return &u, nil
}

// SessionEpoch returns the epoch of the sessions of the user. A session
// token of another epoch is not valid. ErrNotFound means that there is no
// such user.
func (s *Store) SessionEpoch(ctx context.Context, userID string) (int64, error) {
	var epoch int64
	err := s.db.QueryRowContext(ctx, `SELECT session_epoch FROM users WHERE id = ?`, userID).Scan(&epoch)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNotFound
	}
	return epoch, err
}

// ListUsers returns the users that are members of the team (clients use
// them to resolve assignees).
func (s *Store) ListUsers(ctx context.Context, teamID string) ([]models.User, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT u.id, u.email, u.name, u.avatar_url, u.created_at, u.updated_at
		   FROM users u JOIN members m ON m.user_id = u.id AND m.team_id = ?
		  ORDER BY u.created_at`, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.User{}
	for rows.Next() {
		var u models.User
		var created, updated string
		if err := rows.Scan(&u.ID, &u.Email, &u.Name, &u.AvatarURL, &created, &updated); err != nil {
			return nil, err
		}
		u.CreatedAt = parseTime(created)
		u.UpdatedAt = parseTime(updated)
		out = append(out, u)
	}
	return out, rows.Err()
}
