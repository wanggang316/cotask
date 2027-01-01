package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/workflow"
)

const workflowSelect = `SELECT w.id, w.slug, w.name, w.description, w.created_at, w.updated_at,
       COALESCE(v.id, ''), COALESCE(v.version, 0), COALESCE(v.definition, '{}')
  FROM workflows w LEFT JOIN workflow_versions v ON v.id = w.current_version_id`

func scanWorkflow(scan func(...any) error) (*models.Workflow, error) {
	var w models.Workflow
	var created, updated, def string
	if err := scan(&w.ID, &w.Slug, &w.Name, &w.Description, &created, &updated, &w.VersionID, &w.Version, &def); err != nil {
		return nil, err
	}
	w.CreatedAt, w.UpdatedAt = parseTime(created), parseTime(updated)
	w.Definition = json.RawMessage(def)
	return &w, nil
}

func (s *Store) ListWorkflows(ctx context.Context, teamID string) ([]models.Workflow, error) {
	rows, err := s.db.QueryContext(ctx, workflowSelect+` WHERE w.team_id = ? ORDER BY w.slug`, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Workflow{}
	for rows.Next() {
		w, err := scanWorkflow(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *w)
	}
	return out, rows.Err()
}

// GetWorkflow resolves a workflow of the team by id or by slug.
func (s *Store) GetWorkflow(ctx context.Context, teamID, idOrSlug string) (*models.Workflow, error) {
	return getWorkflow(ctx, s.db, teamID, idOrSlug)
}

func getWorkflow(ctx context.Context, q dbtx, teamID, idOrSlug string) (*models.Workflow, error) {
	w, err := scanWorkflow(q.QueryRowContext(ctx,
		workflowSelect+` WHERE w.team_id = ? AND (w.id = ? OR w.slug = ?) ORDER BY w.id = ? DESC LIMIT 1`,
		teamID, idOrSlug, idOrSlug, idOrSlug).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return w, err
}

// SaveWorkflow stores a definition under a slug of the team. It creates the
// workflow, or adds a new version when the definition differs from the
// current one. The caller validates the definition.
func (s *Store) SaveWorkflow(ctx context.Context, teamID, slug string, def *workflow.Definition) (*models.Workflow, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	w, err := saveWorkflow(ctx, tx, teamID, slug, def)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return w, nil
}

func saveWorkflow(ctx context.Context, tx *sql.Tx, teamID, slug string, def *workflow.Definition) (*models.Workflow, error) {
	slug = strings.TrimSpace(slug)
	if slug == "" {
		return nil, fmt.Errorf("%w: a workflow needs a slug", ErrConflict)
	}
	body, err := def.JSON()
	if err != nil {
		return nil, err
	}
	now := nowStr()

	cur, err := getWorkflow(ctx, tx, teamID, slug)
	switch {
	case errors.Is(err, ErrNotFound):
		cur = &models.Workflow{ID: newID(), Slug: slug}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO workflows (id, team_id, slug, name, description, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			cur.ID, teamID, slug, def.Name, def.Description, now, now); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	case jsonEqual(cur.Definition, body):
		return cur, nil
	}

	versionID := newID()
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO workflow_versions (id, workflow_id, version, definition, created_at) VALUES (?, ?, ?, ?, ?)`,
		versionID, cur.ID, cur.Version+1, string(body), now); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE workflows SET name = ?, description = ?, current_version_id = ?, updated_at = ? WHERE id = ?`,
		def.Name, def.Description, versionID, now, cur.ID); err != nil {
		return nil, err
	}
	return getWorkflow(ctx, tx, teamID, cur.ID)
}

func jsonEqual(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	ax, _ := json.Marshal(x)
	by, _ := json.Marshal(y)
	return string(ax) == string(by)
}

// DeleteWorkflow removes a workflow and its versions. Active runs keep
// working only as long as their version exists, so the caller must not delete
// a workflow that a project still enables.
func (s *Store) DeleteWorkflow(ctx context.Context, teamID, id string) error {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM project_workflows WHERE workflow_id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("%w: a project still enables this workflow", ErrConflict)
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM workflows WHERE id = ? AND team_id = ?`, id, teamID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- project bindings ---

func (s *Store) ListProjectWorkflows(ctx context.Context, projectID string) ([]models.ProjectWorkflow, error) {
	return listProjectWorkflows(ctx, s.db, projectID)
}

func listProjectWorkflows(ctx context.Context, q dbtx, projectID string) ([]models.ProjectWorkflow, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT pw.project_id, pw.workflow_id, w.slug, w.name, pw.position, pw.role_agents, pw.inputs
		   FROM project_workflows pw JOIN workflows w ON w.id = pw.workflow_id
		  WHERE pw.project_id = ? ORDER BY pw.position, w.slug`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.ProjectWorkflow{}
	for rows.Next() {
		var pw models.ProjectWorkflow
		var roles, inputs string
		if err := rows.Scan(&pw.ProjectID, &pw.WorkflowID, &pw.Slug, &pw.Name, &pw.Position, &roles, &inputs); err != nil {
			return nil, err
		}
		pw.RoleAgents, pw.Inputs = map[string]string{}, map[string]any{}
		_ = json.Unmarshal([]byte(roles), &pw.RoleAgents)
		_ = json.Unmarshal([]byte(inputs), &pw.Inputs)
		out = append(out, pw)
	}
	return out, rows.Err()
}

// SetProjectWorkflow enables a workflow in a project, or updates its role
// bindings and inputs. It refuses a workflow whose trigger states the project
// does not have, or that another enabled workflow already triggers on.
func (s *Store) SetProjectWorkflow(ctx context.Context, projectID, workflowID string, roleAgents map[string]string, inputs map[string]any) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := setProjectWorkflow(ctx, tx, projectID, workflowID, roleAgents, inputs); err != nil {
		return err
	}
	return tx.Commit()
}

func setProjectWorkflow(ctx context.Context, tx *sql.Tx, projectID, workflowID string, roleAgents map[string]string, inputs map[string]any) error {
	team, err := projectTeam(ctx, tx, projectID)
	if err != nil {
		return err
	}
	w, err := getWorkflow(ctx, tx, team, workflowID)
	if err != nil {
		return err
	}
	def, err := workflow.ParseJSON(w.Definition)
	if err != nil {
		return err
	}

	// Every trigger state must be a state of the project.
	for _, name := range def.On.States {
		st, err := stateByName(ctx, tx, projectID, name)
		if err != nil {
			return err
		}
		if st == nil {
			return fmt.Errorf("%w: the workflow %s triggers on %q, which is not a state of the project", ErrInvalidState, w.Slug, name)
		}
	}
	// At most one enabled workflow triggers on a state.
	others, err := listProjectWorkflows(ctx, tx, projectID)
	if err != nil {
		return err
	}
	for _, other := range others {
		if other.WorkflowID == w.ID {
			continue
		}
		ow, err := getWorkflow(ctx, tx, team, other.WorkflowID)
		if err != nil {
			return err
		}
		odef, err := workflow.ParseJSON(ow.Definition)
		if err != nil {
			return err
		}
		for _, a := range def.On.States {
			for _, b := range odef.On.States {
				if strings.EqualFold(a, b) {
					return fmt.Errorf("%w: the workflows %s and %s both trigger on %q", ErrConflict, w.Slug, ow.Slug, a)
				}
			}
		}
	}

	if roleAgents == nil {
		roleAgents = map[string]string{}
	}
	if inputs == nil {
		inputs = map[string]any{}
	}
	roles, _ := json.Marshal(roleAgents)
	ins, _ := json.Marshal(inputs)
	var maxPos sql.NullFloat64
	if err := tx.QueryRowContext(ctx, `SELECT MAX(position) FROM project_workflows WHERE project_id = ?`, projectID).Scan(&maxPos); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO project_workflows (project_id, workflow_id, position, role_agents, inputs) VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(project_id, workflow_id) DO UPDATE SET role_agents = excluded.role_agents, inputs = excluded.inputs`,
		projectID, w.ID, maxPos.Float64+1, string(roles), string(ins))
	if err != nil {
		return err
	}
	return disarmProjectDirectTasksTx(ctx, tx, projectID, true)
}

func (s *Store) RemoveProjectWorkflow(ctx context.Context, projectID, workflowID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx,
		`DELETE FROM project_workflows WHERE project_id = ? AND workflow_id = ?`, projectID, workflowID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	// Disarm any tasks in this project so removing the last workflow never
	// auto-launches a dormant private-agent assignment without fresh authorization.
	if err := disarmProjectDirectTasksTx(ctx, tx, projectID, false); err != nil {
		return err
	}
	return tx.Commit()
}

// InstallTemplates copies the workflows that ship with cotask into the
// library, adds the states they need to the project and enables them there.
// Each role is bound to defaultAgentID when it is not empty. A workflow or a
// binding that exists is left as it is.
func (s *Store) InstallTemplates(ctx context.Context, projectID, defaultAgentID string) error {
	tpls, err := workflow.Templates()
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	team, err := projectTeam(ctx, tx, projectID)
	if err != nil {
		return err
	}

	seeds := make([]StateSeed, len(workflow.TemplateStates))
	for i, st := range workflow.TemplateStates {
		seeds[i] = StateSeed{Name: st.Name, Category: models.TaskStatus(st.Category)}
	}
	if err := ensureStates(ctx, tx, projectID, seeds); err != nil {
		return err
	}

	enabled, err := listProjectWorkflows(ctx, tx, projectID)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, pw := range enabled {
		have[pw.WorkflowID] = true
	}
	for _, tp := range tpls {
		w, err := getWorkflow(ctx, tx, team, tp.Slug)
		if errors.Is(err, ErrNotFound) {
			w, err = saveWorkflow(ctx, tx, team, tp.Slug, tp.Definition)
		}
		if err != nil {
			return err
		}
		if have[w.ID] {
			continue
		}
		roles := map[string]string{}
		if defaultAgentID != "" {
			for role := range tp.Definition.Roles {
				roles[role] = defaultAgentID
			}
		}
		if err := setProjectWorkflow(ctx, tx, projectID, w.ID, roles, nil); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// --- project repositories ---

func (s *Store) ListProjectRepos(ctx context.Context, projectID string) ([]models.ProjectRepo, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT project_id, user_id, daemon_id, root, base_branch FROM project_repos
		  WHERE project_id = ? ORDER BY user_id, daemon_id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.ProjectRepo{}
	for rows.Next() {
		var r models.ProjectRepo
		if err := rows.Scan(&r.ProjectID, &r.UserID, &r.DaemonID, &r.Root, &r.BaseBranch); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListProjectReposForUser returns only the caller's own local repository
// entries for projectID.
func (s *Store) ListProjectReposForUser(ctx context.Context, projectID, userID string) ([]models.ProjectRepo, error) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return []models.ProjectRepo{}, nil
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT project_id, user_id, daemon_id, root, base_branch FROM project_repos
		  WHERE project_id = ? AND user_id = ? ORDER BY daemon_id`, projectID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.ProjectRepo{}
	for rows.Next() {
		var r models.ProjectRepo
		if err := rows.Scan(&r.ProjectID, &r.UserID, &r.DaemonID, &r.Root, &r.BaseBranch); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SetProjectRepo records where the repository of a project is on the machine
// of a user. An empty root removes the record. Keeps project_resources synced
// in the same transaction.
func (s *Store) SetProjectRepo(ctx context.Context, r models.ProjectRepo) error {
	userID := strings.TrimSpace(r.UserID)
	daemonID := strings.TrimSpace(r.DaemonID)
	if userID == "" || daemonID == "" {
		return fmt.Errorf("%w: userId and daemonId are required", ErrInvalid)
	}
	root := strings.TrimSpace(r.Root)
	if root != "" {
		validated, err := models.ValidateLocalPath(root)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrInvalid, err)
		}
		root = validated
	}
	base := strings.TrimSpace(r.BaseBranch)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := nowStr()
	if root == "" {
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM project_repos WHERE project_id = ? AND user_id = ? AND daemon_id = ?`, r.ProjectID, userID, daemonID); err != nil {
			return err
		}
	} else {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO project_repos (project_id, user_id, daemon_id, root, base_branch) VALUES (?, ?, ?, ?, ?)
			 ON CONFLICT(project_id, user_id, daemon_id) DO UPDATE SET root = excluded.root, base_branch = excluded.base_branch`,
			r.ProjectID, userID, daemonID, root, base); err != nil {
			return err
		}
	}
	if err := syncPrimaryLocalFromLegacyTx(ctx, tx, r.ProjectID, userID, daemonID, root, base, now); err != nil {
		return err
	}
	return tx.Commit()
}
