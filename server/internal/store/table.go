package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/skills"
	"github.com/gump/cotask/server/internal/workflow"
)

// StateLine is the line of one state in the state table. A nil field of an
// update keeps the stored value; an empty string clears it.
type StateLine struct {
	Handler     *string
	AgentID     *string
	SkillID     *string
	NextStateID *string
	BackStateID *string
}

// SetStateLine changes the line of a state. The line is checked as a whole:
// an agent handler needs an agent and a skill, an owner handler needs a
// skill, and the next and back states are states of the same project.
func (s *Store) SetStateLine(ctx context.Context, id string, in StateLine) (*models.ProjectState, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	cur, err := scanState(tx.QueryRowContext(ctx, stateSelect+` WHERE id = ?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	apply := func(dst **string, src *string) {
		if src == nil {
			return
		}
		if *src == "" {
			*dst = nil
		} else {
			v := *src
			*dst = &v
		}
	}
	if in.Handler != nil {
		cur.Handler = *in.Handler
	}
	apply(&cur.AgentID, in.AgentID)
	apply(&cur.SkillID, in.SkillID)
	apply(&cur.NextStateID, in.NextStateID)
	apply(&cur.BackStateID, in.BackStateID)

	switch cur.Handler {
	case workflow.HandlerNone:
		cur.AgentID, cur.SkillID = nil, nil
	case workflow.HandlerAgent:
		if cur.AgentID == nil || cur.SkillID == nil {
			return nil, fmt.Errorf("%w: a state that an agent handles needs an agent and a skill", ErrInvalid)
		}
		var n int
		if err := tx.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM agents WHERE id = ? AND team_id = (SELECT team_id FROM projects WHERE id = ?)`,
			*cur.AgentID, cur.ProjectID).Scan(&n); err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, fmt.Errorf("%w: the agent does not exist", ErrInvalid)
		}
	case workflow.HandlerOwner:
		cur.AgentID = nil
		if cur.SkillID == nil {
			return nil, fmt.Errorf("%w: a state that the owner handles needs a skill", ErrInvalid)
		}
	default:
		return nil, fmt.Errorf("%w: the handler is agent, owner or empty", ErrInvalid)
	}
	if cur.Category.Terminal() && cur.Handler != workflow.HandlerNone {
		return nil, fmt.Errorf("%w: a done or canceled state has no handler", ErrInvalid)
	}
	if cur.SkillID != nil {
		var n int
		if err := tx.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM skills WHERE id = ? AND team_id = (SELECT team_id FROM projects WHERE id = ?)`,
			*cur.SkillID, cur.ProjectID).Scan(&n); err != nil {
			return nil, err
		}
		if n == 0 {
			return nil, fmt.Errorf("%w: the skill does not exist", ErrInvalid)
		}
	}
	for _, target := range []*string{cur.NextStateID, cur.BackStateID} {
		if target == nil {
			continue
		}
		if *target == cur.ID {
			return nil, fmt.Errorf("%w: a state cannot go to itself", ErrInvalid)
		}
		if _, err := stateByID(ctx, tx, cur.ProjectID, *target); err != nil {
			return nil, err
		}
	}
	beforeDirect, err := projectUsesDirectExecutionTx(ctx, tx, cur.ProjectID)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE project_states SET handler = ?, agent_id = ?, skill_id = ?, next_state_id = ?, back_state_id = ? WHERE id = ?`,
		cur.Handler, nullStr(cur.AgentID), nullStr(cur.SkillID), nullStr(cur.NextStateID), nullStr(cur.BackStateID), id); err != nil {
		return nil, err
	}
	afterDirect, err := projectUsesDirectExecutionTx(ctx, tx, cur.ProjectID)
	if err != nil {
		return nil, err
	}
	// Preserve existing direct-agent arming when the project stays in lightweight
	// direct mode (e.g. no-op empty handler or next/back link edits). Disarm
	// whenever direct mode is suspended or re-entered from handler/workflow mode.
	if !(beforeDirect && afterDirect) {
		if err := disarmProjectDirectTasksTx(ctx, tx, cur.ProjectID, !afterDirect); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return cur, nil
}

// tableRows returns the state table of a project in board order, with the
// names of the next and back states.
func tableRows(ctx context.Context, q dbtx, projectID string) ([]workflow.Row, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT s.id, s.name, s.category, s.handler, COALESCE(s.agent_id, ''), COALESCE(s.skill_id, ''),
		        COALESCE(n.name, ''), COALESCE(b.name, '')
		   FROM project_states s
		   LEFT JOIN project_states n ON n.id = s.next_state_id
		   LEFT JOIN project_states b ON b.id = s.back_state_id
		  WHERE s.project_id = ? ORDER BY s.position, s.created_at`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []workflow.Row
	for rows.Next() {
		var r workflow.Row
		if err := rows.Scan(&r.StateID, &r.State, &r.Category, &r.Handler, &r.AgentID, &r.SkillID, &r.Next, &r.Back); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// standardLine is one line of the standard state table.
type standardLine struct {
	state      string
	handler    string
	skill      string
	next, back string
}

// standardTable is the process that a new project gets: the owner makes the
// request clear, an agent builds it, an agent reviews it, the owner accepts
// it, an agent merges it.
var standardTable = []standardLine{
	{"Backlog", workflow.HandlerOwner, skills.Clarify, "Todo", ""},
	{"Todo", workflow.HandlerAgent, skills.Implement, "In Review", ""},
	{"In Progress", workflow.HandlerAgent, skills.Implement, "In Review", ""},
	{"In Review", workflow.HandlerAgent, skills.Review, "Reviewed", "In Progress"},
	{"Reviewed", workflow.HandlerOwner, skills.Accept, "Merging", "In Progress"},
	{"Merging", workflow.HandlerAgent, skills.Land, "Done", "In Progress"},
}

// InstallStandardTable gives a project the standard state table: it adds the
// states that are missing, fills the line of each state, makes agentID the
// handler of every agent line and the owner of the project, and removes the
// workflows of the library from the project. A line that already has a
// handler is left as it is.
func (s *Store) InstallStandardTable(ctx context.Context, projectID, agentID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	team, err := projectTeam(ctx, tx, projectID)
	if err != nil {
		return err
	}
	if err := ensureBuiltinSkills(ctx, tx, team); err != nil {
		return err
	}

	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM agents WHERE id = ? AND team_id = ?`, agentID, team).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: choose an agent for the standard process", ErrInvalid)
	}
	seeds := make([]StateSeed, len(workflow.TemplateStates))
	for i, st := range workflow.TemplateStates {
		seeds[i] = StateSeed{Name: st.Name, Category: models.TaskStatus(st.Category)}
	}
	if err := ensureStates(ctx, tx, projectID, seeds); err != nil {
		return err
	}
	stateID := func(name string) (any, error) {
		if name == "" {
			return nil, nil
		}
		st, err := stateByName(ctx, tx, projectID, name)
		if err != nil {
			return nil, err
		}
		if st == nil {
			return nil, fmt.Errorf("%w: state %s", ErrNotFound, name)
		}
		return st.id, nil
	}
	for _, line := range standardTable {
		id, err := stateID(line.state)
		if err != nil {
			return err
		}
		next, err := stateID(line.next)
		if err != nil {
			return err
		}
		back, err := stateID(line.back)
		if err != nil {
			return err
		}
		var skillID string
		if err := tx.QueryRowContext(ctx, `SELECT id FROM skills WHERE slug = ? AND team_id = ?`, line.skill, team).Scan(&skillID); err != nil {
			return fmt.Errorf("skill %s: %w", line.skill, err)
		}
		var agent any
		if line.handler == workflow.HandlerAgent {
			agent = agentID
		}
		if _, err := tx.ExecContext(ctx,
			`UPDATE project_states SET handler = ?, agent_id = ?, skill_id = ?, next_state_id = ?, back_state_id = ?
			  WHERE id = ? AND handler = ''`,
			line.handler, agent, skillID, next, back, id); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE projects SET owner_agent_id = ?, owner_since = ? WHERE id = ? AND owner_agent_id IS NULL`,
		agentID, nowStr(), projectID); err != nil {
		return err
	}
	// The agent of the table is the bot of the project too, until a person
	// chooses another one.
	if _, err := tx.ExecContext(ctx,
		`UPDATE projects SET bot_agent_id = ?, bot_since = ? WHERE id = ? AND bot_agent_id IS NULL`,
		agentID, nowStr(), projectID); err != nil {
		return err
	}
	// The state table replaces the workflows of the library.
	if _, err := tx.ExecContext(ctx, `DELETE FROM project_workflows WHERE project_id = ?`, projectID); err != nil {
		return err
	}
	if err := disarmProjectDirectTasksTx(ctx, tx, projectID, true); err != nil {
		return err
	}
	return tx.Commit()
}

// --- skills ---

const skillSelect = `SELECT id, slug, name, description, content, builtin, created_by, created_at, updated_at FROM skills`

func scanSkill(scan func(...any) error) (*models.Skill, error) {
	var sk models.Skill
	var created, updated string
	var createdBy sql.NullString
	if err := scan(&sk.ID, &sk.Slug, &sk.Name, &sk.Description, &sk.Content, &sk.Builtin, &createdBy, &created, &updated); err != nil {
		return nil, err
	}
	sk.CreatedBy = strPtr(createdBy)
	sk.CreatedAt, sk.UpdatedAt = parseTime(created), parseTime(updated)
	return &sk, nil
}

// EnsureBuiltinSkills adds to each team the skills that ship with cotask
// and that the team does not have yet, and brings the built-in skills that
// no person changed to the text of this release. It does not change a skill
// that a person edited.
func (s *Store) EnsureBuiltinSkills(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM teams`)
	if err != nil {
		return err
	}
	var teams []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		teams = append(teams, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, team := range teams {
		if err := ensureBuiltinSkills(ctx, s.db, team); err != nil {
			return err
		}
	}
	return nil
}

func ensureBuiltinSkills(ctx context.Context, q dbtx, teamID string) error {
	list, err := skills.Builtin()
	if err != nil {
		return err
	}
	now := nowStr()
	for _, sk := range list {
		if _, err := q.ExecContext(ctx,
			`INSERT INTO skills (id, team_id, slug, name, description, content, builtin, created_at, updated_at, created_by)
			 VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?, (SELECT user_id FROM members WHERE team_id = ? AND role = 'owner'
			                                     ORDER BY created_at, user_id LIMIT 1))
			 ON CONFLICT(team_id, slug) DO UPDATE
			   SET name = excluded.name, description = excluded.description,
			       content = excluded.content, updated_at = excluded.updated_at
			 WHERE skills.builtin = 1 AND skills.customized = 0
			   AND (skills.name <> excluded.name OR skills.description <> excluded.description
			        OR skills.content <> excluded.content)`,
			newID(), teamID, sk.Slug, sk.Name, sk.Description, sk.Content, now, now, teamID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) ListSkills(ctx context.Context, teamID string) ([]models.Skill, error) {
	rows, err := s.db.QueryContext(ctx, skillSelect+` WHERE team_id = ? ORDER BY builtin DESC, name`, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Skill{}
	for rows.Next() {
		sk, err := scanSkill(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *sk)
	}
	return out, rows.Err()
}

// GetSkill finds a skill of the team by id or slug.
func (s *Store) GetSkill(ctx context.Context, teamID, idOrSlug string) (*models.Skill, error) {
	return getSkill(ctx, s.db, teamID, idOrSlug)
}

func getSkill(ctx context.Context, q dbtx, teamID, idOrSlug string) (*models.Skill, error) {
	sk, err := scanSkill(q.QueryRowContext(ctx,
		skillSelect+` WHERE team_id = ? AND (id = ? OR slug = ?) ORDER BY id = ? DESC LIMIT 1`,
		teamID, idOrSlug, idOrSlug, idOrSlug).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return sk, err
}

// slugOf makes a slug from a name: lower case, words joined by a hyphen.
func slugOf(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case b.Len() > 0 && !dash:
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

// CreateSkill adds a skill of the team, created by the user createdBy.
func (s *Store) CreateSkill(ctx context.Context, teamID, createdBy, name, description, content string) (*models.Skill, error) {
	name = strings.TrimSpace(name)
	slug := slugOf(name)
	if slug == "" {
		return nil, fmt.Errorf("%w: the name of a skill needs a letter or a digit", ErrInvalid)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM skills WHERE slug = ? AND team_id = ?`, slug, teamID).Scan(&n); err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, fmt.Errorf("%w: a skill named %q exists", ErrConflict, name)
	}
	id, now := newID(), nowStr()
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO skills (id, team_id, slug, name, description, content, builtin, created_at, updated_at, created_by) VALUES (?, ?, ?, ?, ?, ?, 0, ?, ?, ?)`,
		id, teamID, slug, name, description, content, now, now, nullIfEmpty(createdBy)); err != nil {
		return nil, err
	}
	return s.GetSkill(ctx, teamID, id)
}

// UpdateSkill changes the fields that are not nil. The slug does not change.
func (s *Store) UpdateSkill(ctx context.Context, teamID, id string, name, description, content *string) (*models.Skill, error) {
	sk, err := s.GetSkill(ctx, teamID, id)
	if err != nil {
		return nil, err
	}
	if name != nil {
		if strings.TrimSpace(*name) == "" {
			return nil, fmt.Errorf("%w: the name is empty", ErrInvalid)
		}
		sk.Name = strings.TrimSpace(*name)
	}
	if description != nil {
		sk.Description = *description
	}
	if content != nil {
		sk.Content = *content
	}
	// A person who changes a built-in skill keeps the text: later releases
	// no longer replace it.
	if _, err := s.db.ExecContext(ctx,
		`UPDATE skills SET customized = customized OR name <> ? OR description <> ? OR content <> ?,
		                   name = ?, description = ?, content = ?, updated_at = ? WHERE id = ?`,
		sk.Name, sk.Description, sk.Content, sk.Name, sk.Description, sk.Content, nowStr(), sk.ID); err != nil {
		return nil, err
	}
	return s.GetSkill(ctx, teamID, sk.ID)
}

// DeleteSkill removes a skill that no state uses and that did not ship with
// cotask.
func (s *Store) DeleteSkill(ctx context.Context, teamID, id string) error {
	sk, err := s.GetSkill(ctx, teamID, id)
	if err != nil {
		return err
	}
	if sk.Builtin {
		return fmt.Errorf("%w: a skill that ships with cotask cannot be deleted", ErrConflict)
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM project_states WHERE skill_id = ?`, sk.ID).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("%w: %d state(s) use the skill", ErrConflict, n)
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM skills WHERE id = ?`, sk.ID)
	return err
}
