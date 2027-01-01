package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/workflow"
)

// Errors of the state rules.
var (
	ErrInvalidState = errors.New("the state does not belong to the project")
	ErrStateInUse   = errors.New("the state has tasks or is the last state of its category")
	ErrConflict     = errors.New("conflict")
)

// dbtx is the part of *sql.DB and *sql.Tx that queries need.
type dbtx interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// StateSeed is a state to create in a project.
type StateSeed struct {
	Name     string
	Category models.TaskStatus
}

// defaultStates are the states of a new project: one for each category.
var defaultStates = []StateSeed{
	{"Backlog", models.StatusBacklog},
	{"Todo", models.StatusTodo},
	{"In Progress", models.StatusInProgress},
	{"Done", models.StatusDone},
	{"Canceled", models.StatusCanceled},
}

// ensureStates adds the seeds that the project does not have yet, by name.
// A new state goes after the last state of its category, so that the board
// keeps the order backlog, todo, in progress, done, canceled.
func ensureStates(ctx context.Context, q dbtx, projectID string, seeds []StateSeed) error {
	for _, seed := range seeds {
		var n int
		if err := q.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM project_states WHERE project_id = ? AND name = ?`, projectID, seed.Name).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		pos, err := positionAfterCategory(ctx, q, projectID, seed.Category)
		if err != nil {
			return err
		}
		if _, err := q.ExecContext(ctx,
			`INSERT INTO project_states (id, project_id, name, category, position, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
			newID(), projectID, seed.Name, string(seed.Category), pos, nowStr()); err != nil {
			return err
		}
	}
	return nil
}

// categoryRank orders the categories on the board.
func categoryRank(c models.TaskStatus) int {
	for i, v := range models.ValidStatuses {
		if v == c {
			return i
		}
	}
	return len(models.ValidStatuses)
}

// positionAfterCategory returns a position after the last state whose
// category is not later than the given one, and before the next state.
func positionAfterCategory(ctx context.Context, q dbtx, projectID string, category models.TaskStatus) (float64, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT category, position FROM project_states WHERE project_id = ? ORDER BY position`, projectID)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	prev, next, found, hasNext := 0.0, 0.0, false, false
	for rows.Next() {
		var cat string
		var pos float64
		if err := rows.Scan(&cat, &pos); err != nil {
			return 0, err
		}
		if categoryRank(models.TaskStatus(cat)) <= categoryRank(category) {
			prev, found = pos, true
		} else if !hasNext {
			next, hasNext = pos, true
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	switch {
	case hasNext && found:
		return (prev + next) / 2, nil
	case hasNext:
		return next - 1, nil
	default:
		return prev + 1, nil
	}
}

const stateSelect = `SELECT id, project_id, name, category, position, created_at, handler, agent_id, skill_id, next_state_id, back_state_id FROM project_states`

func scanState(scan func(...any) error) (*models.ProjectState, error) {
	var st models.ProjectState
	var category, created string
	var agent, skill, next, back sql.NullString
	if err := scan(&st.ID, &st.ProjectID, &st.Name, &category, &st.Position, &created,
		&st.Handler, &agent, &skill, &next, &back); err != nil {
		return nil, err
	}
	st.AgentID, st.SkillID = strPtr(agent), strPtr(skill)
	st.NextStateID, st.BackStateID = strPtr(next), strPtr(back)
	st.Category = models.TaskStatus(category)
	st.CreatedAt = parseTime(created)
	return &st, nil
}

// ListStates returns the states of a project of the team in board order. An
// empty projectID returns the states of every project of the team.
func (s *Store) ListStates(ctx context.Context, teamID, projectID string) ([]models.ProjectState, error) {
	q := stateSelect + ` WHERE project_id IN (SELECT id FROM projects WHERE team_id = ?)`
	args := []any{teamID}
	if projectID != "" {
		q += ` AND project_id = ?`
		args = append(args, projectID)
	}
	q += ` ORDER BY project_id, position, created_at`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.ProjectState{}
	for rows.Next() {
		st, err := scanState(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *st)
	}
	return out, rows.Err()
}

func (s *Store) GetState(ctx context.Context, id string) (*models.ProjectState, error) {
	st, err := scanState(s.db.QueryRowContext(ctx, stateSelect+` WHERE id = ?`, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return st, err
}

// CreateState adds a state to a project, after the states of its category.
func (s *Store) CreateState(ctx context.Context, projectID, name string, category models.TaskStatus) (*models.ProjectState, error) {
	name = strings.TrimSpace(name)
	var n int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM project_states WHERE project_id = ? AND name = ?`, projectID, name).Scan(&n); err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, fmt.Errorf("%w: the project already has a state named %q", ErrConflict, name)
	}
	if err := ensureStates(ctx, s.db, projectID, []StateSeed{{Name: name, Category: category}}); err != nil {
		return nil, err
	}
	st, err := scanState(s.db.QueryRowContext(ctx,
		stateSelect+` WHERE project_id = ? AND name = ?`, projectID, name).Scan)
	return st, err
}

// A category change can close many tasks without individual room events.
func retireStateOwners(ctx context.Context, tx *sql.Tx, stateID string) error {
	rows, err := tx.QueryContext(ctx, `SELECT t.id FROM tasks t JOIN task_contexts c ON c.task_id=t.id
		WHERE t.state_id=? AND json_extract(c.state, '$.owner.jobId') IS NOT NULL`, stateID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	e := &engineTx{tx: tx}
	for _, id := range ids {
		if err := e.retireOwner(ctx, id, false); err != nil {
			return err
		}
	}
	return nil
}

// UpdateState renames or moves a state, or changes its category. A change of
// category also changes the status of the tasks in the state.
func (s *Store) UpdateState(ctx context.Context, id string, name *string, category *models.TaskStatus, position *float64) (*models.ProjectState, error) {
	return s.UpdateStateWithOpts(ctx, id, name, category, position, false, "")
}

// UpdateStateWithOpts updates a state, enforcing task close blockers when
// transitioning a state category to terminal unless force is set.
func (s *Store) UpdateStateWithOpts(ctx context.Context, id string, name *string, category *models.TaskStatus, position *float64, force bool, closeReason string) (*models.ProjectState, error) {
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
	if name != nil && !strings.EqualFold(strings.TrimSpace(*name), cur.Name) {
		if err := stateFreeOfWorkflows(ctx, tx, cur.ProjectID, cur.Name); err != nil {
			return nil, err
		}
	}
	if name != nil {
		trimmed := strings.TrimSpace(*name)
		var n int
		if err := tx.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM project_states WHERE project_id = ? AND name = ? AND id != ?`, cur.ProjectID, trimmed, id).Scan(&n); err != nil {
			return nil, err
		}
		if n > 0 {
			return nil, fmt.Errorf("%w: the project already has a state named %q", ErrConflict, trimmed)
		}
		cur.Name = trimmed
	}
	if position != nil {
		cur.Position = *position
	}
	if category != nil && *category != cur.Category {
		cur.Category = *category
		now := nowStr()
		if cur.Category.Terminal() {
			// Enforce close blockers across every open task in this state
			// before transitioning the state category to terminal.
			rows, err := tx.QueryContext(ctx,
				`SELECT id, identifier FROM tasks WHERE state_id = ? AND status NOT IN ('done', 'canceled') ORDER BY number ASC`, id)
			if err != nil {
				return nil, err
			}
			type openTaskRef struct {
				id         string
				identifier string
			}
			var openTasks []openTaskRef
			for rows.Next() {
				var r openTaskRef
				if err := rows.Scan(&r.id, &r.identifier); err != nil {
					rows.Close()
					return nil, err
				}
				openTasks = append(openTasks, r)
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return nil, err
			}
			if !force {
				var allBlockers []string
				for _, tk := range openTasks {
					blockers, berr := taskCloseBlockersTx(ctx, tx, tk.id, "")
					if berr != nil {
						return nil, berr
					}
					for _, b := range blockers {
						allBlockers = append(allBlockers, fmt.Sprintf("%s: %s", tk.identifier, b))
					}
				}
				if len(allBlockers) > 0 {
					return nil, &CloseBlockersError{Blockers: allBlockers}
				}
			}
			if err := retireStateOwners(ctx, tx, id); err != nil {
				return nil, err
			}
			for _, tk := range openTasks {
				if err := cancelTerminalTaskWaitsTx(ctx, tx, tk.id, now); err != nil {
					return nil, err
				}
			}
			trimmedReason := strings.TrimSpace(closeReason)
			if _, err := tx.ExecContext(ctx,
				`UPDATE tasks
				    SET status = ?, completed_at = ?, direct_agent_armed = 0,
				        waiting_note = '', waiting_since = NULL, waiting_checked_at = NULL,
				        close_reason = CASE WHEN ? != '' THEN ? ELSE close_reason END,
				        version = version + 1, updated_at = ?
				  WHERE state_id = ?`,
				string(cur.Category), now, trimmedReason, trimmedReason, now, id); err != nil {
				return nil, err
			}
		} else {
			// Changing a state's category (e.g. backlog -> todo) must never
			// silently activate private direct-agent assignments in that state.
			if _, err := tx.ExecContext(ctx,
				`UPDATE tasks
				    SET status = ?, completed_at = NULL, direct_agent_armed = 0, version = version + 1, updated_at = ?
				  WHERE state_id = ?`,
				string(cur.Category), now, id); err != nil {
				return nil, err
			}
		}
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE project_states SET name = ?, category = ?, position = ? WHERE id = ?`,
		cur.Name, string(cur.Category), cur.Position, id); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return cur, nil
}

// DeleteState removes a state that has no task. A project keeps at least one
// state for each category, because a task status must always map to a state.
func (s *Store) DeleteState(ctx context.Context, id string) error {
	st, err := s.GetState(ctx, id)
	if err != nil {
		return err
	}
	var tasks, sameCategory int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE state_id = ?`, id).Scan(&tasks); err != nil {
		return err
	}
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM project_states WHERE project_id = ? AND category = ?`, st.ProjectID, string(st.Category)).Scan(&sameCategory); err != nil {
		return err
	}
	if tasks > 0 || sameCategory <= 1 {
		return ErrStateInUse
	}
	if err := stateFreeOfWorkflows(ctx, s.db, st.ProjectID, st.Name); err != nil {
		return err
	}
	// Other lines that go to this state lose that target.
	if _, err := s.db.ExecContext(ctx,
		`UPDATE project_states SET next_state_id = NULL WHERE next_state_id = ?`, id); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx,
		`UPDATE project_states SET back_state_id = NULL WHERE back_state_id = ?`, id); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM project_states WHERE id = ?`, id)
	return err
}

// stateRef is a state as the task rules need it.
type stateRef struct {
	id       string
	name     string
	category models.TaskStatus
}

func stateByID(ctx context.Context, q dbtx, projectID, stateID string) (*stateRef, error) {
	var st stateRef
	var category string
	err := q.QueryRowContext(ctx,
		`SELECT id, name, category FROM project_states WHERE id = ? AND project_id = ?`, stateID, projectID).
		Scan(&st.id, &st.name, &category)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrInvalidState
	}
	st.category = models.TaskStatus(category)
	return &st, err
}

func stateByName(ctx context.Context, q dbtx, projectID, name string) (*stateRef, error) {
	var st stateRef
	var category string
	err := q.QueryRowContext(ctx,
		`SELECT id, name, category FROM project_states WHERE project_id = ? AND name = ?`, projectID, name).
		Scan(&st.id, &st.name, &category)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	st.category = models.TaskStatus(category)
	return &st, err
}

// firstStateOf returns the first state of a category in a project.
func firstStateOf(ctx context.Context, q dbtx, projectID string, category models.TaskStatus) (*stateRef, error) {
	var st stateRef
	err := q.QueryRowContext(ctx,
		`SELECT id, name FROM project_states WHERE project_id = ? AND category = ? ORDER BY position LIMIT 1`,
		projectID, string(category)).Scan(&st.id, &st.name)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: the project has no state of the category %s", ErrInvalidState, category)
	}
	st.category = category
	return &st, err
}

// stateFreeOfWorkflows refuses a rename or a removal of a state that an
// enabled workflow of the project names: as a trigger, or as the target of a
// transition. A workflow finds its states by name, so the change would stop
// it without a message.
func stateFreeOfWorkflows(ctx context.Context, q dbtx, projectID, state string) error {
	enabled, err := listProjectWorkflows(ctx, q, projectID)
	if err != nil || len(enabled) == 0 {
		return err
	}
	team, err := projectTeam(ctx, q, projectID)
	if err != nil {
		return err
	}
	for _, pw := range enabled {
		w, err := getWorkflow(ctx, q, team, pw.WorkflowID)
		if err != nil {
			return err
		}
		def, err := workflow.ParseJSON(w.Definition)
		if err != nil {
			return err
		}
		names := append([]string{}, def.On.States...)
		for _, step := range workflow.NewIndex(def).All() {
			if step.Kind == workflow.KindTransition && step.State != "" {
				names = append(names, step.State)
			}
		}
		for _, name := range names {
			if strings.EqualFold(name, state) {
				return fmt.Errorf("%w: the workflow %s uses the state %q; disable the workflow or change it first", ErrConflict, w.Slug, state)
			}
		}
	}
	return nil
}
