package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/gump/cotask/server/internal/models"
)

// ErrLastOwner refuses a change that leaves a team without an owner.
var ErrLastOwner = fmt.Errorf("%w: a team needs at least one owner", ErrConflict)

// ErrForbidden refuses a change that the rule of the caller does not allow.
var ErrForbidden = errors.New("forbidden")

// MemberRule tells if the caller may change or remove a member with the role
// current. The store calls it in the transaction of the change, so the role
// it gets is the role at the time of the write. A nil rule allows all.
type MemberRule func(current models.Role) bool

// checkRule returns ErrForbidden when the rule refuses the current role of
// the user.
func checkRule(ctx context.Context, tx *sql.Tx, teamID, userID string, allow MemberRule) error {
	if allow == nil {
		return nil
	}
	role, err := memberRole(ctx, tx, teamID, userID)
	if err != nil {
		return err
	}
	if !allow(role) {
		return ErrForbidden
	}
	return nil
}

// AddMember adds the user to the team with the role.
func (s *Store) AddMember(ctx context.Context, teamID, userID string, role models.Role) error {
	if !role.Valid() {
		return fmt.Errorf("%w: role %q", ErrInvalid, role)
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO members (team_id, user_id, role, created_at) VALUES (?, ?, ?, ?)`,
		teamID, userID, string(role), nowStr())
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return fmt.Errorf("%w: the user is a member of the team", ErrConflict)
	}
	return err
}

// MemberRole returns the role of the user in the team.
func (s *Store) MemberRole(ctx context.Context, teamID, userID string) (models.Role, error) {
	return memberRole(ctx, s.db, teamID, userID)
}

func memberRole(ctx context.Context, q dbtx, teamID, userID string) (models.Role, error) {
	var role string
	err := q.QueryRowContext(ctx, `SELECT role FROM members WHERE team_id = ? AND user_id = ?`, teamID, userID).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return models.Role(role), err
}

// keepAnOwner returns ErrLastOwner when the user is the only owner of the
// team and stops being one.
func keepAnOwner(ctx context.Context, tx *sql.Tx, teamID, userID string) error {
	role, err := memberRole(ctx, tx, teamID, userID)
	if err != nil || role != models.RoleOwner {
		return err
	}
	var owners int
	if err := tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM members WHERE team_id = ? AND role = 'owner'`, teamID).Scan(&owners); err != nil {
		return err
	}
	if owners <= 1 {
		return ErrLastOwner
	}
	return nil
}

// SetMemberRole gives the member the role when allow accepts the current
// role. The last owner keeps the role owner.
func (s *Store) SetMemberRole(ctx context.Context, teamID, userID string, role models.Role, allow MemberRule) (*models.Member, error) {
	if !role.Valid() {
		return nil, fmt.Errorf("%w: role %q", ErrInvalid, role)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := checkRule(ctx, tx, teamID, userID, allow); err != nil {
		return nil, err
	}
	if role != models.RoleOwner {
		if err := keepAnOwner(ctx, tx, teamID, userID); err != nil {
			return nil, err
		}
	}
	res, err := tx.ExecContext(ctx, `UPDATE members SET role = ? WHERE team_id = ? AND user_id = ?`, string(role), teamID, userID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	members, err := s.ListMembers(ctx, teamID)
	if err != nil {
		return nil, err
	}
	for i := range members {
		if members[i].UserID == userID {
			return &members[i], nil
		}
	}
	return nil, ErrNotFound
}

// agentsOfTeamQuery selects the agents of a user (arg 1) that the team
// (args 2 to 6) uses: as the owner of a project, the handler of a state, a
// role of a workflow, the agent of a Lark binding, or with a job of a task
// that has not ended.
const agentsOfTeamQuery = `SELECT a.id FROM agents a WHERE a.user_id = ? AND (
	a.id IN (SELECT owner_agent_id FROM projects WHERE team_id = ?)
	OR a.id IN (SELECT s.agent_id FROM project_states s JOIN projects p ON p.id = s.project_id WHERE p.team_id = ?)
	OR a.id IN (SELECT j.value FROM project_workflows pw JOIN projects p ON p.id = pw.project_id,
	                   json_each(pw.role_agents) j WHERE p.team_id = ?)
	OR a.id IN (SELECT agent_id FROM lark_bindings WHERE team_id = ?)
	OR a.id IN (SELECT at.agent_id FROM agent_tasks at JOIN tasks t ON t.id = at.room_task_id
	             WHERE t.team_id = ? AND at.status NOT IN ('completed', 'failed', 'cancelled')))`

func agentsOfTeam(ctx context.Context, tx *sql.Tx, userID, teamID string) (map[string]bool, error) {
	rows, err := tx.QueryContext(ctx, agentsOfTeamQuery, userID, teamID, teamID, teamID, teamID, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// RemoveMember removes the user from the team, in one transaction:
//
//   - The agents of the user that the team uses lose their place in the
//     team: the owner of a project, the handler of a state, a role of a
//     workflow, the agent of a Lark binding. Their jobs on the tasks of the
//     team are cancelled.
//   - Such an agent that no other team of the user uses is archived. An agent
//     that another team uses stays active for that team.
//   - Assigned tasks stay assigned. Machines and their tokens belong to the
//     user, not to the team, and do not change.
//
// Allow must accept the current role of the user. The last owner cannot
// leave. It returns the tasks whose rooms had a cancelled job.
func (s *Store) RemoveMember(ctx context.Context, teamID, userID string, allow MemberRule) ([]string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := checkRule(ctx, tx, teamID, userID, allow); err != nil {
		return nil, err
	}
	if err := keepAnOwner(ctx, tx, teamID, userID); err != nil {
		return nil, err
	}

	agents, err := agentsOfTeam(ctx, tx, userID, teamID)
	if err != nil {
		return nil, err
	}
	var tasks []string
	if len(agents) > 0 {
		if tasks, err = releaseAgents(ctx, tx, teamID, userID, agents); err != nil {
			return nil, err
		}
	}

	res, err := tx.ExecContext(ctx, `DELETE FROM members WHERE team_id = ? AND user_id = ?`, teamID, userID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return tasks, tx.Commit()
}

// releaseAgents takes the agents out of the team and archives those that no
// other team of the user uses.
func releaseAgents(ctx context.Context, tx *sql.Tx, teamID, userID string, agents map[string]bool) ([]string, error) {
	ids := make([]any, 0, len(agents))
	for id := range agents {
		ids = append(ids, id)
	}
	in := "(" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")"
	withTeam := func(args ...any) []any { return append(append([]any{}, ids...), args...) }

	// The agents that another team of the user uses stay active.
	shared := map[string]bool{}
	rows, err := tx.QueryContext(ctx, `SELECT team_id FROM members WHERE user_id = ? AND team_id != ?`, userID, teamID)
	if err != nil {
		return nil, err
	}
	var others []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			rows.Close()
			return nil, err
		}
		others = append(others, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, other := range others {
		used, err := agentsOfTeam(ctx, tx, userID, other)
		if err != nil {
			return nil, err
		}
		for id := range used {
			shared[id] = true
		}
	}

	now := nowStr()
	var archived []any
	for id := range agents {
		if !shared[id] {
			archived = append(archived, id)
		}
	}
	if len(archived) > 0 {
		inArchived := "(" + strings.TrimSuffix(strings.Repeat("?,", len(archived)), ",") + ")"
		if _, err := tx.ExecContext(ctx,
			`UPDATE agents SET archived_at = COALESCE(archived_at, ?), updated_at = ? WHERE id IN `+inArchived,
			append([]any{now, now}, archived...)...); err != nil {
			return nil, err
		}
	}

	tasks, err := endJobsTx(ctx, tx, "cancelled", "",
		`agent_id IN `+in+` AND room_task_id IN (SELECT id FROM tasks WHERE team_id = ?)`, withTeam(teamID)...)
	if err != nil {
		return nil, err
	}

	for _, q := range []string{
		`UPDATE projects SET owner_agent_id = NULL, owner_since = NULL WHERE owner_agent_id IN ` + in + ` AND team_id = ?`,
		`UPDATE project_states SET agent_id = NULL WHERE agent_id IN ` + in + ` AND project_id IN (SELECT id FROM projects WHERE team_id = ?)`,
		`UPDATE lark_bindings SET agent_id = NULL WHERE agent_id IN ` + in + ` AND team_id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, q, withTeam(teamID)...); err != nil {
			return nil, err
		}
	}
	if err := clearRoleAgents(ctx, tx, teamID, agents); err != nil {
		return nil, err
	}
	return tasks, nil
}

// clearRoleAgents removes the agents from the roles of the workflows of the
// projects of the team.
func clearRoleAgents(ctx context.Context, tx *sql.Tx, teamID string, agents map[string]bool) error {
	rows, err := tx.QueryContext(ctx,
		`SELECT pw.project_id, pw.workflow_id, pw.role_agents FROM project_workflows pw
		   JOIN projects p ON p.id = pw.project_id WHERE p.team_id = ?`, teamID)
	if err != nil {
		return err
	}
	type binding struct{ project, workflow, roles string }
	var list []binding
	for rows.Next() {
		var b binding
		if err := rows.Scan(&b.project, &b.workflow, &b.roles); err != nil {
			rows.Close()
			return err
		}
		list = append(list, b)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, b := range list {
		roles := map[string]string{}
		if err := json.Unmarshal([]byte(b.roles), &roles); err != nil {
			continue
		}
		changed := false
		for role, agent := range roles {
			if agents[agent] {
				delete(roles, role)
				changed = true
			}
		}
		if !changed {
			continue
		}
		raw, err := json.Marshal(roles)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE project_workflows SET role_agents = ? WHERE project_id = ? AND workflow_id = ?`,
			string(raw), b.project, b.workflow); err != nil {
			return err
		}
	}
	return nil
}

// UpdateTeam changes the fields that are not nil. A slug that another team
// has is a conflict.
func (s *Store) UpdateTeam(ctx context.Context, teamID string, name, slug *string) error {
	sets, args := []string{}, []any{}
	if name != nil {
		n := strings.TrimSpace(*name)
		if n == "" {
			return fmt.Errorf("%w: a team needs a name", ErrInvalid)
		}
		sets, args = append(sets, "name = ?"), append(args, n)
	}
	if slug != nil {
		if !ValidTeamSlug(*slug) {
			return fmt.Errorf("%w: a slug has 2 to %d lower-case letters, digits and hyphens", ErrInvalid, maxTeamSlug)
		}
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM teams WHERE slug = ? AND id != ?`, *slug, teamID).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			return fmt.Errorf("%w: a team with the slug %q exists", ErrConflict, *slug)
		}
		sets, args = append(sets, "slug = ?"), append(args, *slug)
	}
	if len(sets) == 0 {
		return nil
	}
	sets, args = append(sets, "updated_at = ?"), append(args, nowStr(), teamID)
	res, err := s.db.ExecContext(ctx, `UPDATE teams SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return fmt.Errorf("%w: a team with the slug %q exists", ErrConflict, *slug)
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteTeam removes the team with its projects, tasks, labels, skills,
// workflows and integrations. The jobs of its tasks are cancelled and kept
// without their tasks: a daemon sees the cancel and stops the process, and
// the history of an agent keeps the job.
func (s *Store) DeleteTeam(ctx context.Context, teamID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := endJobsTx(ctx, tx, "cancelled", "the team was deleted",
		`room_task_id IN (SELECT id FROM tasks WHERE team_id = ?)`, teamID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE agent_tasks SET room_task_id = NULL WHERE room_task_id IN (SELECT id FROM tasks WHERE team_id = ?)`, teamID); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM teams WHERE id = ?`, teamID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}
