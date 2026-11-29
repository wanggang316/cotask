package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gump/cotask/server/internal/models"
)

// linkTimeLayout is a fixed-width form of a time. SQLite compares the
// expiry of a link with the time as text, which is correct only when both
// have the same width.
const linkTimeLayout = "2006-01-02T15:04:05.000000000Z"

func linkTime(t time.Time) string { return t.UTC().Format(linkTimeLayout) }

// activeLink is the condition of a valid link; its argument is the time now.
const activeLink = `disabled_at IS NULL AND (expires_at IS NULL OR expires_at > ?) AND (max_uses IS NULL OR use_count < max_uses)`

const joinLinkSelect = `SELECT id, team_id, code, role, created_by, expires_at, max_uses, use_count, disabled_at, created_at FROM join_links`

// newJoinCode returns 192 random bits, URL-safe.
func newJoinCode() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func scanJoinLink(scan func(...any) error) (*models.JoinLink, error) {
	var l models.JoinLink
	var role, created string
	var createdBy, expires, disabled sql.NullString
	var maxUses sql.NullInt64
	if err := scan(&l.ID, &l.TeamID, &l.Code, &role, &createdBy, &expires, &maxUses, &l.UseCount, &disabled, &created); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	l.Role = models.Role(role)
	l.CreatedBy, l.MaxUses = strPtr(createdBy), intPtr(maxUses)
	l.ExpiresAt, l.DisabledAt = parseTimePtr(expires), parseTimePtr(disabled)
	l.CreatedAt = parseTime(created)
	return &l, nil
}

// JoinLinkInput is a new join link. A nil ExpiresAt never expires; a nil
// MaxUses has no limit.
type JoinLinkInput struct {
	Role      models.Role
	ExpiresAt *time.Time
	MaxUses   *int
}

// CreateJoinLink makes a join link of the team.
func (s *Store) CreateJoinLink(ctx context.Context, teamID, createdBy string, in JoinLinkInput) (*models.JoinLink, error) {
	if !models.ValidLinkRole(in.Role) {
		return nil, fmt.Errorf("%w: the role of a join link is admin or member", ErrInvalid)
	}
	if in.MaxUses != nil && *in.MaxUses < 1 {
		return nil, fmt.Errorf("%w: the most uses of a join link is 1 or more", ErrInvalid)
	}
	var expires any
	if in.ExpiresAt != nil {
		if !in.ExpiresAt.After(time.Now()) {
			return nil, fmt.Errorf("%w: the expiry of a join link is in the future", ErrInvalid)
		}
		expires = linkTime(*in.ExpiresAt)
	}
	code, err := newJoinCode()
	if err != nil {
		return nil, err
	}
	id := newID()
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO join_links (id, team_id, code, role, created_by, expires_at, max_uses, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		id, teamID, code, string(in.Role), createdBy, expires, in.MaxUses, nowStr()); err != nil {
		return nil, err
	}
	return scanJoinLink(s.db.QueryRowContext(ctx, joinLinkSelect+` WHERE id = ?`, id).Scan)
}

// ListJoinLinks returns the join links of the team, the newest first.
func (s *Store) ListJoinLinks(ctx context.Context, teamID string) ([]models.JoinLink, error) {
	rows, err := s.db.QueryContext(ctx, joinLinkSelect+` WHERE team_id = ? ORDER BY created_at DESC, id DESC`, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.JoinLink{}
	for rows.Next() {
		l, err := scanJoinLink(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *l)
	}
	return out, rows.Err()
}

// DisableJoinLink stops a join link of the team. A disabled link stays
// disabled; a link of another team is not found.
func (s *Store) DisableJoinLink(ctx context.Context, teamID, id string) (*models.JoinLink, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE join_links SET disabled_at = COALESCE(disabled_at, ?) WHERE id = ? AND team_id = ?`,
		nowStr(), id, teamID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return scanJoinLink(s.db.QueryRowContext(ctx, joinLinkSelect+` WHERE id = ?`, id).Scan)
}

// ActiveJoinLink returns the valid join link of the code and the name of its
// team. A link that is unknown, expired, used up or disabled is not found.
func (s *Store) ActiveJoinLink(ctx context.Context, code string) (*models.JoinLink, string, error) {
	return activeJoinLink(ctx, s.db, code)
}

func activeJoinLink(ctx context.Context, q dbtx, code string) (*models.JoinLink, string, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return nil, "", ErrNotFound
	}
	l, err := scanJoinLink(q.QueryRowContext(ctx, joinLinkSelect+` WHERE code = ? AND `+activeLink, code, linkTime(time.Now())).Scan)
	if err != nil {
		return nil, "", err
	}
	var name string
	if err := q.QueryRowContext(ctx, `SELECT name FROM teams WHERE id = ?`, l.TeamID).Scan(&name); err != nil {
		return nil, "", err
	}
	return l, name, nil
}

// JoinTeam makes the user a member of the team of the link, with the role of
// the link, and returns the id of the team. A member of the team stays as
// it is, and the link counts no use.
func (s *Store) JoinTeam(ctx context.Context, code, userID string) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	teamID, err := useJoinLink(ctx, tx, code, userID)
	if err != nil {
		return "", err
	}
	return teamID, tx.Commit()
}

// RegisterUserWithJoinLink makes a user who is a member of the team of the
// link, in one transaction: a link that is not valid makes no user.
func (s *Store) RegisterUserWithJoinLink(ctx context.Context, email, name, passwordHash, code string) (*models.User, string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, "", err
	}
	defer tx.Rollback()
	userID, err := insertUser(ctx, tx, email, name, passwordHash)
	if err != nil {
		return nil, "", err
	}
	teamID, err := useJoinLink(ctx, tx, code, userID)
	if err != nil {
		return nil, "", err
	}
	if err := tx.Commit(); err != nil {
		return nil, "", err
	}
	user, err := s.GetUser(ctx, userID)
	return user, teamID, err
}

// useJoinLink adds the member and counts the use. A member of the team of
// the link stays as it is, also when the link is no longer valid, so that a
// person who signed up with a link of one use can open it again. The update
// of the count checks the link again, so that two requests cannot pass
// max_uses.
func useJoinLink(ctx context.Context, tx *sql.Tx, code, userID string) (string, error) {
	l, err := scanJoinLink(tx.QueryRowContext(ctx, joinLinkSelect+` WHERE code = ?`, strings.TrimSpace(code)).Scan)
	if err != nil {
		return "", err
	}
	if _, err := memberRole(ctx, tx, l.TeamID, userID); err == nil {
		return l.TeamID, nil
	} else if !errors.Is(err, ErrNotFound) {
		return "", err
	}
	res, err := tx.ExecContext(ctx,
		`UPDATE join_links SET use_count = use_count + 1 WHERE id = ? AND `+activeLink, l.ID, linkTime(time.Now()))
	if err != nil {
		return "", err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return "", ErrNotFound
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO members (team_id, user_id, role, created_at) VALUES (?, ?, ?, ?)`,
		l.TeamID, userID, string(l.Role), nowStr()); err != nil {
		return "", err
	}
	// The machines of the user can work for the team at once.
	if err := ensureDefaultAgents(ctx, tx, userID, l.TeamID); err != nil {
		return "", err
	}
	return l.TeamID, nil
}
