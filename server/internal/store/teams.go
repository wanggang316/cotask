package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/gump/cotask/server/internal/models"
)

// teamSlugPattern is the form of a team slug: lower-case words of letters
// and digits, joined by a hyphen. A slug is at most maxTeamSlug long, which
// keeps it apart from a team id.
var teamSlugPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

const maxTeamSlug = 24

// ValidTeamSlug reports whether s can be the slug of a team.
func ValidTeamSlug(s string) bool {
	return len(s) >= 2 && len(s) <= maxTeamSlug && teamSlugPattern.MatchString(s)
}

// TeamSlugOf makes a slug from the name of a team. It can be shorter than a
// valid slug; the caller checks it.
func TeamSlugOf(name string) string {
	slug := slugOf(name)
	if len(slug) > maxTeamSlug {
		slug = strings.TrimRight(slug[:maxTeamSlug], "-")
	}
	return slug
}

const teamSelect = `SELECT t.id, t.name, t.slug, t.created_at, t.updated_at FROM teams t`

func scanTeam(scan func(...any) error, extra ...any) (*models.Team, error) {
	var t models.Team
	var created, updated string
	if err := scan(append([]any{&t.ID, &t.Name, &t.Slug, &created, &updated}, extra...)...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	t.CreatedAt, t.UpdatedAt = parseTime(created), parseTime(updated)
	return &t, nil
}

// CreateTeam makes a team with the user as its owner. The team gets the
// skills that ship with cotask. An empty slug is made from the name, with a
// number when another team has it; a slug that another team has is a
// conflict.
func (s *Store) CreateTeam(ctx context.Context, ownerID, name, slug string) (*models.Team, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	id, err := createTeam(ctx, tx, ownerID, name, slug)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return s.MemberTeam(ctx, ownerID, id)
}

// RegisterUser makes a user, a team and the owner membership in one
// transaction, so that a failure leaves no user without a team.
func (s *Store) RegisterUser(ctx context.Context, email, name, passwordHash, teamName string) (*models.User, *models.Team, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	userID, now := newID(), nowStr()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO users (id, email, name, password_hash, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		userID, email, name, passwordHash, now, now); err != nil {
		return nil, nil, err
	}
	teamID, err := createTeam(ctx, tx, userID, teamName, "")
	if err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	user, err := s.GetUser(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	team, err := s.MemberTeam(ctx, userID, teamID)
	return user, team, err
}

// createTeam adds a team, its owner and its built-in skills in the
// transaction, and returns the id of the team.
func createTeam(ctx context.Context, tx *sql.Tx, ownerID, name, slug string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("%w: a team needs a name", ErrInvalid)
	}
	var err error
	if slug == "" {
		if slug, err = freeTeamSlug(ctx, tx, TeamSlugOf(name)); err != nil {
			return "", err
		}
	}
	if !ValidTeamSlug(slug) {
		return "", fmt.Errorf("%w: a slug has 2 to %d lower-case letters, digits and hyphens", ErrInvalid, maxTeamSlug)
	}
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM teams WHERE slug = ?`, slug).Scan(&n); err != nil {
		return "", err
	}
	if n > 0 {
		return "", fmt.Errorf("%w: a team with the slug %q exists", ErrConflict, slug)
	}
	id, now := newID(), nowStr()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO teams (id, name, slug, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		id, name, slug, now, now); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO members (team_id, user_id, role, created_at) VALUES (?, ?, ?, ?)`,
		id, ownerID, string(models.RoleOwner), now); err != nil {
		return "", err
	}
	if err := ensureBuiltinSkills(ctx, tx, id); err != nil {
		return "", err
	}
	return id, nil
}

// SoleTeam returns the id of the team of an instance that has exactly one
// team, else "".
func (s *Store) SoleTeam(ctx context.Context) (string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM teams LIMIT 2`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return "", err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil || len(ids) != 1 {
		return "", err
	}
	return ids[0], nil
}

// OnlyTeam returns the id of the team of a user who is a member of exactly
// one team, else "".
func (s *Store) OnlyTeam(ctx context.Context, userID string) (string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT team_id FROM members WHERE user_id = ? LIMIT 2`, userID)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return "", err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil || len(ids) != 1 {
		return "", err
	}
	return ids[0], nil
}

// freeTeamSlug returns base, or base with a number, that no team has.
func freeTeamSlug(ctx context.Context, q dbtx, base string) (string, error) {
	if len(base) < 2 {
		base = "team"
	}
	for i := 1; ; i++ {
		slug := base
		if i > 1 {
			suffix := "-" + strconv.Itoa(i)
			slug = strings.TrimRight(base[:min(len(base), maxTeamSlug-len(suffix))], "-") + suffix
		}
		var n int
		if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM teams WHERE slug = ?`, slug).Scan(&n); err != nil {
			return "", err
		}
		if n == 0 {
			return slug, nil
		}
	}
}

// ListTeams returns the teams of a user, with the role of the user.
func (s *Store) ListTeams(ctx context.Context, userID string) ([]models.Team, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT t.id, t.name, t.slug, t.created_at, t.updated_at, m.role
		   FROM teams t JOIN members m ON m.team_id = t.id
		  WHERE m.user_id = ? ORDER BY t.created_at, t.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Team{}
	for rows.Next() {
		var role string
		t, err := scanTeam(rows.Scan, &role)
		if err != nil {
			return nil, err
		}
		t.Role = models.Role(role)
		out = append(out, *t)
	}
	return out, rows.Err()
}

// MemberTeam finds a team of the user by id or slug, with the role of the
// user. A team that does not exist and a team that the user is not a member
// of are both ErrNotFound.
func (s *Store) MemberTeam(ctx context.Context, userID, idOrSlug string) (*models.Team, error) {
	if idOrSlug == "" {
		return nil, ErrNotFound
	}
	var role string
	t, err := scanTeam(s.db.QueryRowContext(ctx,
		`SELECT t.id, t.name, t.slug, t.created_at, t.updated_at, m.role
		   FROM teams t JOIN members m ON m.team_id = t.id AND m.user_id = ?
		  WHERE t.id = ? OR t.slug = ?
		  ORDER BY t.id = ? DESC LIMIT 1`, userID, idOrSlug, idOrSlug, idOrSlug).Scan, &role)
	if err != nil {
		return nil, err
	}
	t.Role = models.Role(role)
	return t, nil
}

// ListMembers returns the members of a team, oldest first.
func (s *Store) ListMembers(ctx context.Context, teamID string) ([]models.Member, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT m.team_id, m.user_id, u.email, u.name, m.role, m.created_at
		   FROM members m JOIN users u ON u.id = m.user_id
		  WHERE m.team_id = ? ORDER BY m.created_at, u.created_at, u.id`, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Member{}
	for rows.Next() {
		var m models.Member
		var role, created string
		if err := rows.Scan(&m.TeamID, &m.UserID, &m.Email, &m.Name, &role, &created); err != nil {
			return nil, err
		}
		m.Role, m.CreatedAt = models.Role(role), parseTime(created)
		out = append(out, m)
	}
	return out, rows.Err()
}

// TeamOfTask returns the team of a task.
func (s *Store) TeamOfTask(ctx context.Context, taskID string) (string, error) {
	var team string
	err := s.db.QueryRowContext(ctx, `SELECT team_id FROM tasks WHERE id = ?`, taskID).Scan(&team)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return team, err
}

// projectTeam returns the team of a project.
func projectTeam(ctx context.Context, q dbtx, projectID string) (string, error) {
	var team string
	err := q.QueryRowContext(ctx, `SELECT team_id FROM projects WHERE id = ?`, projectID).Scan(&team)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return team, err
}

// The kinds of resources that belong to a team through a route id.
const (
	KindProject     = "project"
	KindState       = "state"
	KindAttachment  = "attachment"
	KindPullRequest = "pull request"
)

// teamOfQueries find the team of a resource by its id.
var teamOfQueries = map[string]string{
	KindProject:     `SELECT team_id FROM projects WHERE id = ?`,
	KindState:       `SELECT p.team_id FROM project_states s JOIN projects p ON p.id = s.project_id WHERE s.id = ?`,
	KindAttachment:  `SELECT t.team_id FROM attachments a JOIN tasks t ON t.id = a.task_id WHERE a.id = ?`,
	KindPullRequest: `SELECT t.team_id FROM pull_requests pr JOIN tasks t ON t.id = pr.task_id WHERE pr.id = ?`,
}

// InTeam returns ErrNotFound unless the resource of the kind with the id
// belongs to the team.
func (s *Store) InTeam(ctx context.Context, kind, teamID, id string) error {
	q, ok := teamOfQueries[kind]
	if !ok {
		return fmt.Errorf("unknown kind %q", kind)
	}
	var team string
	err := s.db.QueryRowContext(ctx, q, id).Scan(&team)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && team != teamID) {
		return ErrNotFound
	}
	return err
}
