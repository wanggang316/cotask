package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/workflow"
)

// EngineTx runs fn in one transaction. It implements engine.Store.
//
// The database has one connection, so fn must use only the Tx it receives:
// a call on the store itself would wait for the connection that the
// transaction holds.
func (s *Store) EngineTx(ctx context.Context, fn func(engine.Tx) error) error {
	tx, err := s.beginTaskWrite(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(&engineTx{tx: tx}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.kickPush()
	return nil
}

// engineTx is the SQLite implementation of the engine's port.
type engineTx struct {
	tx *sql.Tx
}

func (e *engineTx) Task(ctx context.Context, taskID string) (*engine.Task, error) {
	var t engine.Task
	var projectID, key, name, projectDesc, projectPolicy, assigneeAgent, parent sql.NullString
	var closeOnMerge sql.NullInt64
	var directArmed int
	err := e.tx.QueryRowContext(ctx,
		`SELECT t.id, t.identifier, t.title, t.description, t.done_means, t.waiting_note, t.version,
		        COALESCE(ps.name, t.status), t.status, t.priority,
		        t.project_id, p.key, p.name, p.description, COALESCE(p.pr_merge_policy, 'done'),
		        t.assignee_agent_id, t.direct_agent_armed, t.close_on_merge, t.parent_id, t.transfer_generation
		   FROM tasks t
		   LEFT JOIN project_states ps ON ps.id = t.state_id
		   LEFT JOIN projects p ON p.id = t.project_id
		  WHERE t.id = ?`, taskID).
		Scan(&t.ID, &t.Identifier, &t.Title, &t.Description, &t.DoneMeans, &t.WaitingNote, &t.Version,
			&t.State, &t.Category, &t.Priority, &projectID, &key, &name, &projectDesc, &projectPolicy,
			&assigneeAgent, &directArmed, &closeOnMerge, &parent, &t.TransferGeneration)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, engine.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.ProjectID, t.ProjectKey, t.ProjectName, t.ProjectDescription = projectID.String, key.String, name.String, projectDesc.String
	t.ProjectPRMergePolicy = projectPolicy.String
	t.AssigneeAgentID = assigneeAgent.String
	t.DirectAgentArmed = directArmed != 0
	t.CloseOnMerge = boolPtr(closeOnMerge)
	t.ParentID = parent.String

	if t.ProjectID != "" {
		res, err := projectResourceSummariesTx(ctx, e.tx, t.ProjectID)
		if err != nil {
			return nil, err
		}
		t.ProjectResources = res
	}

	rows, err := e.tx.QueryContext(ctx,
		`SELECT l.name FROM task_labels tl JOIN labels l ON l.id = tl.label_id WHERE tl.task_id = ? ORDER BY l.name`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var label string
		if err := rows.Scan(&label); err != nil {
			return nil, err
		}
		t.Labels = append(t.Labels, label)
	}
	return &t, rows.Err()
}

const bindingSelect = `SELECT w.id, v.id, w.slug, v.definition, COALESCE(pw.role_agents, '{}'), COALESCE(pw.inputs, '{}')
  FROM workflow_versions v
  JOIN workflows w ON w.id = v.workflow_id`

func scanBinding(scan func(...any) error) (*engine.Binding, error) {
	var b engine.Binding
	var def, roles, inputs string
	if err := scan(&b.WorkflowID, &b.VersionID, &b.Slug, &def, &roles, &inputs); err != nil {
		return nil, err
	}
	d, err := workflow.ParseJSON([]byte(def))
	if err != nil {
		return nil, fmt.Errorf("workflow %s: %w", b.Slug, err)
	}
	b.Def = d
	b.RoleAgents, b.Inputs = map[string]string{}, map[string]any{}
	_ = json.Unmarshal([]byte(roles), &b.RoleAgents)
	_ = json.Unmarshal([]byte(inputs), &b.Inputs)
	return &b, nil
}

// generated returns the bindings that the state table of a project gives.
// ok is false for a project whose table has no handler: such a project uses
// the workflows of the library.
func (e *engineTx) generated(ctx context.Context, projectID string) (out []engine.Binding, ok bool, err error) {
	table, err := tableRows(ctx, e.tx, projectID)
	if err != nil || !workflow.HasHandlers(table) {
		return nil, false, err
	}
	for _, u := range workflow.Compile(table) {
		out = append(out, engine.Binding{
			WorkflowID: u.ID, VersionID: u.ID, Slug: u.Def.Name, Def: u.Def,
			RoleAgents: u.RoleAgents, Inputs: map[string]any{},
		})
	}
	return out, true, nil
}

func (e *engineTx) Bindings(ctx context.Context, projectID string) ([]engine.Binding, error) {
	if out, ok, err := e.generated(ctx, projectID); err != nil || ok {
		return out, err
	}
	rows, err := e.tx.QueryContext(ctx, bindingSelect+`
		  JOIN project_workflows pw ON pw.workflow_id = w.id AND pw.project_id = ?
		 WHERE v.id = w.current_version_id
		 ORDER BY pw.position, w.slug`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engine.Binding
	for rows.Next() {
		b, err := scanBinding(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

// Binding loads one version with the project's current role bindings. The
// version can be older than the current one, and the project can have
// disabled the workflow since the run started.
func (e *engineTx) Binding(ctx context.Context, versionID, projectID string) (*engine.Binding, error) {
	if strings.HasPrefix(versionID, workflow.DirectPrefix) {
		todoStates, inProgressStates, terminalStates, err := e.directStateGroups(ctx, projectID)
		if err != nil {
			return nil, err
		}
		if versionID == workflow.DirectCleanupID {
			u := workflow.CompileDirectCleanup(terminalStates)
			return &engine.Binding{
				WorkflowID: u.ID, VersionID: u.ID, Slug: u.Def.Name, Def: u.Def,
				RoleAgents: u.RoleAgents, Inputs: map[string]any{},
			}, nil
		}
		if agentID, ok := strings.CutPrefix(versionID, workflow.DirectWorkPrefix); ok && agentID != "" {
			u := workflow.CompileDirectWork(agentID, todoStates, inProgressStates)
			return &engine.Binding{
				WorkflowID: u.ID, VersionID: u.ID, Slug: u.Def.Name, Def: u.Def,
				RoleAgents: u.RoleAgents, Inputs: map[string]any{},
			}, nil
		}
		return &engine.Binding{
			WorkflowID: versionID, VersionID: versionID, Slug: "removed",
			Def:        &workflow.Definition{Name: "removed"},
			RoleAgents: map[string]string{}, Inputs: map[string]any{},
		}, nil
	}
	if strings.HasPrefix(versionID, workflow.GeneratedPrefix) {
		// The table is compiled when it is read: a run follows the line of
		// its state as it is now.
		out, _, err := e.generated(ctx, projectID)
		if err != nil {
			return nil, err
		}
		for i := range out {
			if out[i].VersionID == versionID {
				return &out[i], nil
			}
		}
		// The line lost its handler. The run finds no step and ends.
		return &engine.Binding{
			WorkflowID: versionID, VersionID: versionID, Slug: "removed",
			Def:        &workflow.Definition{Name: "removed"},
			RoleAgents: map[string]string{}, Inputs: map[string]any{},
		}, nil
	}
	b, err := scanBinding(e.tx.QueryRowContext(ctx, bindingSelect+`
		  LEFT JOIN project_workflows pw ON pw.workflow_id = w.id AND pw.project_id = ?
		 WHERE v.id = ?`, projectID, versionID).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("workflow version %s: %w", versionID, engine.ErrNotFound)
	}
	return b, err
}

func (e *engineTx) Context(ctx context.Context, taskID string) (*engine.Context, error) {
	var state string
	c := &engine.Context{TaskID: taskID}
	err := e.tx.QueryRowContext(ctx,
		`SELECT state, status, status_detail FROM task_contexts WHERE task_id = ?`, taskID).
		Scan(&state, &c.Status, &c.StatusDetail)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(state), c); err != nil {
		return nil, fmt.Errorf("task context %s: %w", taskID, err)
	}
	if c.Roles == nil {
		c.Roles = map[string]*engine.RoleState{}
	}
	if c.Deliveries == nil {
		c.Deliveries = map[string]engine.Delivery{}
	}
	return c, nil
}

func (e *engineTx) SaveContext(ctx context.Context, c *engine.Context) error {
	state, err := json.Marshal(c)
	if err != nil {
		return err
	}
	now := nowStr()
	_, err = e.tx.ExecContext(ctx,
		`INSERT INTO task_contexts (task_id, state, status, status_detail, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(task_id) DO UPDATE SET state = excluded.state, status = excluded.status,
		   status_detail = excluded.status_detail, updated_at = excluded.updated_at`,
		c.TaskID, string(state), c.Status, c.StatusDetail, now, now)
	return err
}

func (e *engineTx) DeleteContext(ctx context.Context, taskID string) error {
	_, err := e.tx.ExecContext(ctx, `DELETE FROM task_contexts WHERE task_id = ?`, taskID)
	return err
}

func (e *engineTx) ActiveRun(ctx context.Context, taskID string) (*engine.Run, error) {
	var r engine.Run
	var status, state, started string
	err := e.tx.QueryRowContext(ctx,
		`SELECT id, task_id, workflow_id, version_id, workflow, status, state, started_at
		   FROM runs WHERE task_id = ? AND status IN ('running', 'attention')
		  ORDER BY started_at DESC LIMIT 1`, taskID).
		Scan(&r.ID, &r.TaskID, &r.WorkflowID, &r.VersionID, &r.Workflow, &status, &state, &started)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.Status = engine.RunStatus(status)
	r.StartedAt = parseTime(started)
	if err := json.Unmarshal([]byte(state), &r.State); err != nil {
		return nil, fmt.Errorf("run %s: %w", r.ID, err)
	}
	if r.State.Vars == nil {
		r.State.Vars = map[string]any{}
	}
	if r.State.Inputs == nil {
		r.State.Inputs = map[string]any{}
	}
	if r.State.Steps == nil {
		r.State.Steps = map[string]engine.StepResult{}
	}
	if r.State.Loops == nil {
		r.State.Loops = map[string]int{}
	}
	return &r, nil
}

func (e *engineTx) SaveRun(ctx context.Context, r *engine.Run) error {
	state, err := json.Marshal(r.State)
	if err != nil {
		return err
	}
	var finished any
	if r.FinishedAt != nil {
		finished = r.FinishedAt.UTC().Format(rfc3339)
	}
	_, err = e.tx.ExecContext(ctx,
		`INSERT INTO runs (id, task_id, workflow_id, version_id, workflow, status, state, started_at, finished_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET status = excluded.status, state = excluded.state, finished_at = excluded.finished_at`,
		r.ID, r.TaskID, r.WorkflowID, r.VersionID, r.Workflow, string(r.Status), string(state),
		r.StartedAt.UTC().Format(rfc3339), finished)
	return err
}

func (e *engineTx) Job(ctx context.Context, jobID string) (*engine.Job, error) {
	var j engine.Job
	var kind string
	var session, workDir sql.NullString
	err := e.tx.QueryRowContext(ctx,
		`SELECT id, kind, status, output, error, session_id, work_dir FROM agent_tasks WHERE id = ?`, jobID).
		Scan(&j.ID, &kind, &j.Status, &j.Output, &j.Error, &session, &workDir)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, engine.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	j.Kind = engine.JobKind(kind)
	j.SessionID, j.WorkDir = session.String, workDir.String
	return &j, nil
}

func (e *engineTx) JobByToken(ctx context.Context, token string) (*engine.JobRef, error) {
	if token == "" {
		return nil, engine.ErrNotFound
	}
	var ref engine.JobRef
	var taskID, projectID, chatID, runID, stepID, role sql.NullString
	var status string
	err := e.tx.QueryRowContext(ctx,
		`SELECT id, room_task_id, project_id, bot_chat_id, run_id, step_id, role, status FROM agent_tasks WHERE token = ?`, token).
		Scan(&ref.JobID, &taskID, &projectID, &chatID, &runID, &stepID, &role, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, engine.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if role.String == engine.OwnerRole && status == engine.JobCancelled {
		return nil, engine.ErrNotExpecting
	}
	ref.TaskID, ref.RunID, ref.StepID, ref.Role = taskID.String, runID.String, stepID.String, role.String
	ref.ProjectID, ref.ChatID = projectID.String, chatID.String
	return &ref, nil
}

// jobPayload is the part of a job that only the daemon reads.
type jobPayload struct {
	Env           map[string]string   `json:"env,omitempty"`
	Script        string              `json:"script,omitempty"`
	TimeoutSec    int                 `json:"timeoutSec,omitempty"`
	DeadlineAt    string              `json:"deadlineAt,omitempty"`
	IsPrecheck    bool                `json:"isPrecheck,omitempty"`
	Scratch       bool                `json:"scratch,omitempty"`
	ReadOnly      bool                `json:"readOnly,omitempty"`
	ScanMode      string              `json:"scanMode,omitempty"`
	Workspace     *engine.WorkspaceOp `json:"workspace,omitempty"`
	Model         string              `json:"model,omitempty"`
	ThinkingLevel string              `json:"thinkingLevel,omitempty"`
}

// Enqueue adds a job to the queue of a runtime on the task's daemon. A turn
// goes to the runtime of its agent. A job without an agent needs only the
// machine: it goes to an agent of the task's team that belongs to the user
// of that machine. Without such an agent it fails with engine.ErrNoAgent.
func (e *engineTx) Enqueue(ctx context.Context, spec engine.JobSpec) (string, error) {
	var agentID, runtimeID, userID string
	var err error
	if spec.AgentID != "" {
		agentID = spec.AgentID
		err = e.tx.QueryRowContext(ctx,
			`SELECT runtime_id, user_id FROM agents WHERE id = ?`, agentID).Scan(&runtimeID, &userID)
		if errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("the agent %s of the %s job: %w", agentID, spec.Kind, engine.ErrNotFound)
		}
	} else {
		owner := spec.UserID
		if owner == "" {
			// A task context from before the user was kept: the user of
			// the last job of the task on the machine.
			if owner, err = e.machineUser(ctx, spec.TaskID, spec.DaemonID); err != nil {
				return "", err
			}
		}
		err = e.tx.QueryRowContext(ctx,
			`SELECT a.id, a.runtime_id, a.user_id FROM agents a JOIN runtimes r ON r.id = a.runtime_id
			  WHERE r.daemon_id = ? AND r.user_id = ? AND a.user_id = r.user_id
			    AND a.team_id = (SELECT team_id FROM tasks WHERE id = ?)
			  ORDER BY a.archived_at IS NOT NULL, a.created_at, a.id LIMIT 1`, spec.DaemonID, owner, spec.TaskID).
			Scan(&agentID, &runtimeID, &userID)
		if errors.Is(err, sql.ErrNoRows) {
			return "", fmt.Errorf("%w: the %s job needs an agent of the task's team on the machine %q of its user; add one on the Agents page",
				engine.ErrNoAgent, spec.Kind, spec.DaemonID)
		}
	}
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(jobPayload{Env: spec.Env, Script: spec.Script, Workspace: spec.Workspace})
	if err != nil {
		return "", err
	}
	id := newID()
	_, err = e.tx.ExecContext(ctx,
		`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, prior_session_id, work_dir,
		                          kind, room_task_id, run_id, step_id, role, token, payload, created_at)
		 VALUES (?, ?, ?, ?, 'queued', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, userID, agentID, runtimeID, spec.Prompt, nullIfEmpty(spec.PriorSessionID), nullIfEmpty(spec.WorkDir),
		string(spec.Kind), spec.TaskID, spec.RunID, spec.StepID, nullIfEmpty(spec.Role), nullIfEmpty(spec.Token),
		string(payload), nowStr())
	return id, err
}

// machineUser returns the user of the last job of the task on the daemon,
// or "" when the task has no job there.
func (e *engineTx) machineUser(ctx context.Context, taskID, daemonID string) (string, error) {
	var user string
	err := e.tx.QueryRowContext(ctx,
		`SELECT j.user_id FROM agent_tasks j JOIN runtimes r ON r.id = j.runtime_id
		  WHERE j.room_task_id = ? AND r.daemon_id = ?
		  ORDER BY j.created_at DESC, j.id DESC LIMIT 1`, taskID, daemonID).Scan(&user)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return user, err
}

func nullIfEmpty(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// ExpireTurn ends a claimed turn only while its runtime is still offline.
func (e *engineTx) ExpireTurn(ctx context.Context, jobID string, now time.Time) (bool, error) {
	res, err := e.tx.ExecContext(ctx, `UPDATE agent_tasks SET status = 'failed', error = ?, failure_reason = 'heartbeat_expired', completed_at = ?
		WHERE id = ? AND role IN ('owner','bot') AND status IN ('running', 'dispatched') AND EXISTS
		(SELECT 1 FROM runtimes WHERE id = agent_tasks.runtime_id AND (last_seen_at IS NULL OR julianday(last_seen_at) < julianday(?)))`,
		engine.HeartbeatExpired, nowStr(), jobID, now.Add(-runtimeOnlineWindow).UTC().Format(rfc3339))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n != 0, err
}

// ProjectUsesDirectExecution reports whether a project (or empty projectID)
// has zero configured workflows and zero state-table handlers, meaning tasks
// in that scope may execute via direct agent assignment.
func (s *Store) ProjectUsesDirectExecution(ctx context.Context, projectID string) (bool, error) {
	return projectUsesDirectExecutionTx(ctx, s.db, projectID)
}

func projectUsesDirectExecutionTx(ctx context.Context, q dbtx, projectID string) (bool, error) {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return true, nil
	}
	table, err := tableRows(ctx, q, projectID)
	if err != nil {
		return false, err
	}
	if workflow.HasHandlers(table) {
		return false, nil
	}
	var wfCount int
	if err := q.QueryRowContext(ctx,
		`SELECT COUNT(*)
		   FROM project_workflows pw
		   JOIN workflows w ON w.id = pw.workflow_id
		   JOIN workflow_versions v ON v.id = w.current_version_id
		  WHERE pw.project_id = ?`, projectID).Scan(&wfCount); err != nil {
		return false, err
	}
	return wfCount == 0, nil
}

// disarmProjectDirectTasksTx clears direct_agent_armed on all tasks of
// projectID inside tx and optionally cancels active direct: runs so adding or
// removing workflows or state-table handlers never revives private-agent
// assignments without fresh authorization.
func disarmProjectDirectTasksTx(ctx context.Context, tx *sql.Tx, projectID string, cancelDirectRuns bool) error {
	now := nowStr()
	if _, err := tx.ExecContext(ctx,
		`UPDATE tasks SET direct_agent_armed = 0, version = version + 1, updated_at = ?
		  WHERE project_id = ? AND direct_agent_armed != 0`, now, projectID); err != nil {
		return err
	}
	if !cancelDirectRuns {
		return nil
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE runs SET status = 'cancelled', finished_at = ?
		  WHERE task_id IN (SELECT id FROM tasks WHERE project_id = ?)
		    AND workflow_id LIKE 'direct:%'
		    AND status IN ('running', 'attention')`, now, projectID); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx,
		`UPDATE agent_tasks SET status = 'cancelled', completed_at = ?
		  WHERE room_task_id IN (SELECT id FROM tasks WHERE project_id = ?)
		    AND run_id IN (SELECT id FROM runs WHERE workflow_id LIKE 'direct:%')
		    AND status IN ('queued', 'dispatched', 'running')`, now, projectID)
	return err
}

// detachWorkspaceOnProjectMove cancels active runs and jobs, moves any active
// workspace into PendingCleanups with a cleanup job, clears all role session
// bindings, and resets parking so a task moved across projects never reuses
// the previous project's working directory or session.
func (e *engineTx) detachWorkspaceOnProjectMove(ctx context.Context, taskID, oldProjectID, identifier string) error {
	now := nowStr()
	if _, err := e.tx.ExecContext(ctx,
		`UPDATE runs SET status = 'cancelled', finished_at = ?
		  WHERE task_id = ? AND status IN ('running', 'attention')`, now, taskID); err != nil {
		return err
	}
	if _, err := e.tx.ExecContext(ctx,
		`UPDATE agent_tasks SET status = 'cancelled', completed_at = ?
		  WHERE room_task_id = ? AND status IN ('queued', 'dispatched', 'running')
		    AND NOT (kind = 'workspace' AND step_id = 'project-move-cleanup')`, now, taskID); err != nil {
		return err
	}
	tc, err := e.Context(ctx, taskID)
	if err != nil || tc == nil {
		return err
	}
	if tc.Workspace != nil {
		ws := tc.Workspace
		if ws.StorageKey != "" && tc.DaemonID != "" {
			userID := tc.UserID
			if userID == "" {
				userID, _ = e.machineUser(ctx, taskID, tc.DaemonID)
			}
			found := false
			for i := range tc.PendingCleanups {
				if tc.PendingCleanups[i].StorageKey == ws.StorageKey {
					if tc.PendingCleanups[i].Path == "" {
						tc.PendingCleanups[i].Path = ws.Path
					}
					if tc.PendingCleanups[i].Branch == "" {
						tc.PendingCleanups[i].Branch = ws.Branch
					}
					if tc.PendingCleanups[i].ExecutionMode == "" {
						tc.PendingCleanups[i].ExecutionMode = ws.ExecutionMode
					}
					found = true
					break
				}
			}
			if !found {
				tc.PendingCleanups = append(tc.PendingCleanups, engine.PendingWorkspaceCleanup{
					StorageKey:    ws.StorageKey,
					DaemonID:      tc.DaemonID,
					UserID:        userID,
					Path:          ws.Path,
					Branch:        ws.Branch,
					ExecutionMode: ws.ExecutionMode,
				})
			}
		}
		tc.Workspace = nil
	}
	for _, rs := range tc.Roles {
		if rs != nil {
			rs.SessionID = ""
			rs.StorageKey = ""
			rs.ProjectID = ""
		}
	}
	tc.ParkedState, tc.ParkedReason, tc.ParkedWorkflowID = "", "", ""
	for i := range tc.PendingCleanups {
		pc := &tc.PendingCleanups[i]
		if pc.CleanupJobID != "" || pc.StorageKey == "" || pc.DaemonID == "" {
			continue
		}
		userID := pc.UserID
		if userID == "" {
			userID = tc.UserID
		}
		if userID == "" {
			userID, _ = e.machineUser(ctx, taskID, pc.DaemonID)
		}
		op := &engine.WorkspaceOp{
			Op:            "cleanup",
			TaskID:        taskID,
			Name:          identifier,
			StorageKey:    pc.StorageKey,
			Path:          pc.Path,
			Branch:        pc.Branch,
			Root:          pc.Root,
			URL:           pc.URL,
			ExecutionMode: pc.ExecutionMode,
		}
		if oldProjectID != "" {
			if op.Root == "" && op.URL == "" {
				if repo, rerr := e.Repo(ctx, oldProjectID, userID, pc.DaemonID); rerr == nil && repo != nil {
					op.Root, op.URL = repo.Root, repo.URL
				}
			}
			if resources, rerr := e.ProjectResourcesForDaemon(ctx, oldProjectID, userID, pc.DaemonID); rerr == nil {
				op.Resources = resources
			}
		}
		jobID, jerr := e.Enqueue(ctx, engine.JobSpec{
			Kind: engine.JobWorkspace, TaskID: taskID, StepID: "project-move-cleanup",
			DaemonID: pc.DaemonID, UserID: userID, Workspace: op,
		})
		if jerr == nil {
			pc.CleanupJobID = jobID
		} else if !errors.Is(jerr, engine.ErrNoAgent) {
			return jerr
		}
		var teamID string
		_ = e.tx.QueryRowContext(ctx, `SELECT team_id FROM tasks WHERE id = ?`, taskID).Scan(&teamID)
		if rerr := e.RecordWorkspaceCleanup(ctx, engine.WorkspaceCleanupRecord{
			StorageKey:    pc.StorageKey,
			TaskID:        taskID,
			TeamID:        teamID,
			Identifier:    identifier,
			ProjectID:     oldProjectID,
			UserID:        userID,
			DaemonID:      pc.DaemonID,
			WorkspacePath: pc.Path,
			Branch:        pc.Branch,
			RepoRoot:      op.Root,
			RepoURL:       op.URL,
			ExecutionMode: pc.ExecutionMode,
			Resources:     op.Resources,
			CleanupJobID:  pc.CleanupJobID,
		}); rerr != nil {
			return rerr
		}
	}
	return e.SaveContext(ctx, tc)
}

func upsertWorkspaceCleanupTx(ctx context.Context, tx *sql.Tx, rec engine.WorkspaceCleanupRecord) error {
	if strings.TrimSpace(rec.StorageKey) == "" || strings.TrimSpace(rec.DaemonID) == "" {
		return nil
	}
	resJSON := "[]"
	if len(rec.Resources) > 0 {
		if b, err := json.Marshal(rec.Resources); err == nil {
			resJSON = string(b)
		}
	}
	now := nowStr()
	_, err := tx.ExecContext(ctx,
		`INSERT INTO workspace_cleanups (
		    storage_key, task_id, team_id, identifier, project_id, user_id, daemon_id,
		    workspace_path, branch, repo_root, repo_url, execution_mode, resources_json,
		    cleanup_job_id, status, created_at, updated_at
		 ) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'pending', ?, ?)
		 ON CONFLICT(storage_key) DO UPDATE SET
		    team_id = CASE WHEN excluded.team_id != '' THEN excluded.team_id ELSE workspace_cleanups.team_id END,
		    identifier = CASE WHEN excluded.identifier != '' THEN excluded.identifier ELSE workspace_cleanups.identifier END,
		    project_id = CASE WHEN excluded.project_id != '' THEN excluded.project_id ELSE workspace_cleanups.project_id END,
		    user_id = CASE WHEN excluded.user_id != '' THEN excluded.user_id ELSE workspace_cleanups.user_id END,
		    workspace_path = CASE WHEN excluded.workspace_path != '' THEN excluded.workspace_path ELSE workspace_cleanups.workspace_path END,
		    branch = CASE WHEN excluded.branch != '' THEN excluded.branch ELSE workspace_cleanups.branch END,
		    repo_root = CASE WHEN excluded.repo_root != '' THEN excluded.repo_root ELSE workspace_cleanups.repo_root END,
		    repo_url = CASE WHEN excluded.repo_url != '' THEN excluded.repo_url ELSE workspace_cleanups.repo_url END,
		    execution_mode = CASE WHEN excluded.execution_mode != '' THEN excluded.execution_mode ELSE workspace_cleanups.execution_mode END,
		    resources_json = CASE WHEN excluded.resources_json != '[]' THEN excluded.resources_json ELSE workspace_cleanups.resources_json END,
		    cleanup_job_id = COALESCE(excluded.cleanup_job_id, workspace_cleanups.cleanup_job_id),
		    status = CASE WHEN workspace_cleanups.status = 'completed' THEN 'completed' ELSE 'pending' END,
		    updated_at = excluded.updated_at`,
		rec.StorageKey, rec.TaskID, rec.TeamID, rec.Identifier, rec.ProjectID, rec.UserID, rec.DaemonID,
		rec.WorkspacePath, rec.Branch, rec.RepoRoot, rec.RepoURL, rec.ExecutionMode, resJSON,
		nullIfEmpty(rec.CleanupJobID), now, now)
	return err
}

func (e *engineTx) RecordWorkspaceCleanup(ctx context.Context, rec engine.WorkspaceCleanupRecord) error {
	if rec.TeamID == "" && rec.TaskID != "" {
		_ = e.tx.QueryRowContext(ctx, `SELECT team_id FROM tasks WHERE id = ?`, rec.TaskID).Scan(&rec.TeamID)
	}
	return upsertWorkspaceCleanupTx(ctx, e.tx, rec)
}

// enqueueOrReuseWorkspaceCleanupTx is the single transactional scheduling path
// for workspace cleanups keyed by storage_key:
//   - upserts durable metadata in workspace_cleanups without overwriting an
//     existing active job or completed status;
//   - returns completed=true when the key is already completed (or its linked
//     job reached completed);
//   - reuses the existing cleanup_job_id when its agent_tasks row is still
//     queued, dispatched, or running;
//   - otherwise clears any stale failed/cancelled/missing link and enqueues at
//     most one new detached cleanup job inside tx.
func enqueueOrReuseWorkspaceCleanupTx(ctx context.Context, tx *sql.Tx, rec engine.WorkspaceCleanupRecord, stepID string) (string, bool, error) {
	if strings.TrimSpace(rec.StorageKey) == "" || strings.TrimSpace(rec.DaemonID) == "" {
		return "", true, nil
	}
	if rec.TeamID == "" && rec.TaskID != "" {
		_ = tx.QueryRowContext(ctx, `SELECT team_id FROM tasks WHERE id = ?`, rec.TaskID).Scan(&rec.TeamID)
	}
	// Do not pass a caller-supplied stale CleanupJobID into upsert; preserve the
	// authoritative cleanup_job_id currently tracked in workspace_cleanups.
	meta := rec
	meta.CleanupJobID = ""
	if err := upsertWorkspaceCleanupTx(ctx, tx, meta); err != nil {
		return "", false, err
	}

	var status string
	var linkedJob sql.NullString
	if err := tx.QueryRowContext(ctx,
		`SELECT status, cleanup_job_id FROM workspace_cleanups WHERE storage_key = ?`, rec.StorageKey).
		Scan(&status, &linkedJob); err != nil {
		return "", false, err
	}
	if status == "completed" {
		return "", true, nil
	}

	now := nowStr()
	// Check the durable linked job first, falling back to any job ID carried by
	// task_contexts so pre-existing active jobs are also reused cleanly.
	candidateJobID := strings.TrimSpace(linkedJob.String)
	if candidateJobID == "" {
		candidateJobID = strings.TrimSpace(rec.CleanupJobID)
	}
	if candidateJobID != "" {
		var jobStatus string
		var jobErr string
		err := tx.QueryRowContext(ctx, `SELECT status, COALESCE(error, '') FROM agent_tasks WHERE id = ?`, candidateJobID).
			Scan(&jobStatus, &jobErr)
		if err == nil {
			switch jobStatus {
			case "completed":
				if _, uerr := tx.ExecContext(ctx,
					`UPDATE workspace_cleanups SET status = 'completed', cleanup_job_id = ?, last_error = '', updated_at = ? WHERE storage_key = ?`,
					candidateJobID, now, rec.StorageKey); uerr != nil {
					return "", false, uerr
				}
				return "", true, nil
			case "queued", "dispatched", "running":
				if !linkedJob.Valid || linkedJob.String != candidateJobID {
					if _, uerr := tx.ExecContext(ctx,
						`UPDATE workspace_cleanups SET cleanup_job_id = ?, updated_at = ? WHERE storage_key = ?`,
						candidateJobID, now, rec.StorageKey); uerr != nil {
						return "", false, uerr
					}
				}
				return candidateJobID, false, nil
			}
			// Linked job failed or was cancelled: clear it before retrying.
			if _, uerr := tx.ExecContext(ctx,
				`UPDATE workspace_cleanups SET cleanup_job_id = NULL, last_error = CASE WHEN ? != '' THEN ? ELSE last_error END, updated_at = ? WHERE storage_key = ?`,
				jobErr, jobErr, now, rec.StorageKey); uerr != nil {
				return "", false, uerr
			}
		} else if errors.Is(err, sql.ErrNoRows) {
			if linkedJob.Valid {
				if _, uerr := tx.ExecContext(ctx,
					`UPDATE workspace_cleanups SET cleanup_job_id = NULL, updated_at = ? WHERE storage_key = ?`,
					now, rec.StorageKey); uerr != nil {
					return "", false, uerr
				}
			}
		} else {
			return "", false, err
		}
	}

	jobID, err := enqueueCleanupForRecordTx(ctx, tx, rec.StorageKey, stepID)
	if err != nil {
		return "", false, err
	}
	return jobID, false, nil
}

func (e *engineTx) EnqueueOrReuseWorkspaceCleanup(ctx context.Context, rec engine.WorkspaceCleanupRecord, stepID string) (string, bool, error) {
	return enqueueOrReuseWorkspaceCleanupTx(ctx, e.tx, rec, stepID)
}

func (e *engineTx) AllProjectLocalPaths(ctx context.Context, projectID string) ([]string, error) {
	if strings.TrimSpace(projectID) == "" {
		return nil, nil
	}
	rows, err := e.tx.QueryContext(ctx,
		`SELECT local_path FROM project_resources
		  WHERE project_id = ? AND kind = 'local_directory' AND local_path != ''`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// enqueueCleanupForRecordTx attempts to enqueue a detached (room_task_id = NULL)
// cleanup job for a persisted workspace_cleanups row. When no eligible agent
// exists on that daemon, it leaves status = 'pending' with cleanup_job_id = NULL
// so a later sweep retries once an agent returns.
func enqueueCleanupForRecordTx(ctx context.Context, tx *sql.Tx, storageKey, stepID string) (string, error) {
	var rec engine.WorkspaceCleanupRecord
	var resJSON string
	if err := tx.QueryRowContext(ctx,
		`SELECT storage_key, task_id, team_id, identifier, project_id, user_id, daemon_id,
		        workspace_path, branch, repo_root, repo_url, execution_mode, resources_json
		   FROM workspace_cleanups WHERE storage_key = ? AND status = 'pending'`, storageKey).
		Scan(&rec.StorageKey, &rec.TaskID, &rec.TeamID, &rec.Identifier, &rec.ProjectID,
			&rec.UserID, &rec.DaemonID, &rec.WorkspacePath, &rec.Branch, &rec.RepoRoot,
			&rec.RepoURL, &rec.ExecutionMode, &resJSON); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return "", err
	}
	now := nowStr()
	var agentID, runtimeID, userID string
	err := tx.QueryRowContext(ctx,
		`SELECT a.id, a.runtime_id, a.user_id FROM agents a JOIN runtimes r ON r.id = a.runtime_id
		  WHERE r.daemon_id = ? AND r.user_id = ? AND a.user_id = r.user_id
		    AND (? = '' OR a.team_id = ?)
		  ORDER BY a.archived_at IS NOT NULL, a.created_at, a.id LIMIT 1`,
		rec.DaemonID, rec.UserID, rec.TeamID, rec.TeamID).Scan(&agentID, &runtimeID, &userID)
	if errors.Is(err, sql.ErrNoRows) {
		if _, uerr := tx.ExecContext(ctx,
			`UPDATE workspace_cleanups SET cleanup_job_id = NULL, attempts = attempts + 1, last_error = ?, updated_at = ? WHERE storage_key = ?`,
			"no eligible agent on daemon", now, storageKey); uerr != nil {
			return "", uerr
		}
		return "", engine.ErrNoAgent
	}
	if err != nil {
		return "", err
	}
	var resources []engine.WorkspaceResource
	_ = json.Unmarshal([]byte(resJSON), &resources)
	op := &engine.WorkspaceOp{
		Op:            "cleanup",
		TaskID:        rec.TaskID,
		Name:          rec.Identifier,
		StorageKey:    rec.StorageKey,
		Path:          rec.WorkspacePath,
		Branch:        rec.Branch,
		Root:          rec.RepoRoot,
		URL:           rec.RepoURL,
		ExecutionMode: rec.ExecutionMode,
		Resources:     resources,
	}
	payload, err := json.Marshal(jobPayload{Workspace: op})
	if err != nil {
		return "", err
	}
	jobID := newID()
	if stepID == "" {
		stepID = "workspace-cleanup"
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, prior_session_id, work_dir,
		                          kind, room_task_id, run_id, step_id, role, token, payload, created_at)
		 VALUES (?, ?, ?, ?, 'queued', '', NULL, NULL, ?, NULL, NULL, ?, NULL, NULL, ?, ?)`,
		jobID, userID, agentID, runtimeID, string(engine.JobWorkspace), stepID, string(payload), now); err != nil {
		return "", err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE workspace_cleanups SET cleanup_job_id = ?, attempts = attempts + 1, last_error = '', updated_at = ? WHERE storage_key = ?`,
		jobID, now, storageKey); err != nil {
		return "", err
	}
	return jobID, nil
}

// SweepWorkspaceCleanups reconciles all pending workspace_cleanups rows: marks
// completed jobs done, clears missing/failed/cancelled job links, and retries
// detached cleanup enqueue whenever an eligible agent is available.
func (e *engineTx) SweepWorkspaceCleanups(ctx context.Context) error {
	now := nowStr()
	// 1. Mark pending cleanups whose linked job reached completed.
	if _, err := e.tx.ExecContext(ctx,
		`UPDATE workspace_cleanups
		    SET status = 'completed', last_error = '', updated_at = ?
		  WHERE status = 'pending' AND cleanup_job_id IS NOT NULL
		    AND EXISTS (SELECT 1 FROM agent_tasks j WHERE j.id = workspace_cleanups.cleanup_job_id AND j.status = 'completed')`,
		now); err != nil {
		return err
	}
	// 2. Clear cleanup_job_id when linked job failed, was cancelled, or vanished (e.g. task cascade delete).
	if _, err := e.tx.ExecContext(ctx,
		`UPDATE workspace_cleanups
		    SET cleanup_job_id = NULL,
		        last_error = COALESCE((SELECT j.error FROM agent_tasks j WHERE j.id = workspace_cleanups.cleanup_job_id), last_error),
		        updated_at = ?
		  WHERE status = 'pending' AND cleanup_job_id IS NOT NULL
		    AND NOT EXISTS (SELECT 1 FROM agent_tasks j WHERE j.id = workspace_cleanups.cleanup_job_id AND j.status IN ('queued', 'dispatched', 'running', 'completed'))`,
		now); err != nil {
		return err
	}
	// 3. Re-enqueue detached cleanup jobs for all pending rows without an active job.
	rows, err := e.tx.QueryContext(ctx,
		`SELECT storage_key FROM workspace_cleanups WHERE status = 'pending' AND cleanup_job_id IS NULL ORDER BY updated_at ASC`)
	if err != nil {
		return err
	}
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			rows.Close()
			return err
		}
		keys = append(keys, k)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, k := range keys {
		if _, err := enqueueCleanupForRecordTx(ctx, e.tx, k, "sweep-cleanup"); err != nil && !errors.Is(err, engine.ErrNoAgent) {
			return err
		}
	}
	return nil
}

// enqueueDetachedCleanup persists the cleanup intent in workspace_cleanups and
// attempts to enqueue a detached (room_task_id = NULL) workspace cleanup job.
// If no eligible agent is currently available, the durable workspace_cleanups
// row remains pending so future sweeps retry automatically.
func (e *engineTx) enqueueDetachedCleanup(ctx context.Context, teamID, taskID, identifier, projectID string, pc engine.PendingWorkspaceCleanup, stepID string) error {
	if pc.StorageKey == "" || pc.DaemonID == "" {
		return nil
	}
	owner := pc.UserID
	if owner == "" {
		var err error
		if owner, err = e.machineUser(ctx, taskID, pc.DaemonID); err != nil {
			return err
		}
	}
	rec := engine.WorkspaceCleanupRecord{
		StorageKey:    pc.StorageKey,
		TaskID:        taskID,
		TeamID:        teamID,
		Identifier:    identifier,
		ProjectID:     projectID,
		UserID:        owner,
		DaemonID:      pc.DaemonID,
		WorkspacePath: pc.Path,
		Branch:        pc.Branch,
		RepoRoot:      pc.Root,
		RepoURL:       pc.URL,
		ExecutionMode: pc.ExecutionMode,
	}
	if projectID != "" {
		if rec.RepoRoot == "" && rec.RepoURL == "" {
			if repo, rerr := e.Repo(ctx, projectID, owner, pc.DaemonID); rerr == nil && repo != nil {
				rec.RepoRoot, rec.RepoURL = repo.Root, repo.URL
			}
		}
		if resources, rerr := e.ProjectResourcesForDaemon(ctx, projectID, owner, pc.DaemonID); rerr == nil {
			rec.Resources = resources
		}
	}
	if _, _, err := enqueueOrReuseWorkspaceCleanupTx(ctx, e.tx, rec, stepID); err != nil && !errors.Is(err, engine.ErrNoAgent) {
		return err
	}
	return nil
}

func (e *engineTx) retireOwner(ctx context.Context, taskID string, transfer bool) error {
	tc, err := e.Context(ctx, taskID)
	if err != nil || tc == nil || tc.Owner == nil {
		return err
	}
	os := tc.Owner
	// A reply can precede new input while the daemon job is still active.
	// Sweep both cases, but rewind only an unanswered turn.
	pending := os.TransferPending || os.JobID != ""
	if transfer && os.JobID != "" && !os.Replied {
		os.ReadSeq = os.PrevSeq
	}
	if err := tc.StopOwner(ctx, e); err != nil {
		return err
	}
	if transfer {
		tc.Owner = &engine.OwnerState{ReadSeq: os.ReadSeq, TransferPending: pending}
	}
	return e.SaveContext(ctx, tc)
}

func (e *engineTx) CancelJob(ctx context.Context, jobID string) error {
	_, err := e.tx.ExecContext(ctx,
		`UPDATE agent_tasks SET status = 'cancelled', completed_at = ?
		  WHERE id = ? AND status NOT IN ('completed', 'failed', 'cancelled')`, nowStr(), jobID)
	return err
}

func (e *engineTx) Agent(ctx context.Context, agentID string) (*engine.Agent, error) {
	var a engine.Agent
	var seen sql.NullString
	err := e.tx.QueryRowContext(ctx,
		`SELECT a.id, a.name, r.daemon_id, a.user_id, a.archived_at IS NOT NULL, r.provider, r.last_seen_at
		   FROM agents a JOIN runtimes r ON r.id = a.runtime_id WHERE a.id = ?`, agentID).
		Scan(&a.ID, &a.Name, &a.DaemonID, &a.UserID, &a.Archived, &a.Provider, &seen)
	a.Online = runtimeStatusFor(parseTimePtr(seen)) == "online"
	if errors.Is(err, sql.ErrNoRows) {
		return nil, engine.ErrNotFound
	}
	return &a, err
}

func (e *engineTx) MachineUser(ctx context.Context, taskID, daemonID string) (string, error) {
	return e.machineUser(ctx, taskID, daemonID)
}

func (e *engineTx) Repo(ctx context.Context, projectID, userID, daemonID string) (*engine.Repo, error) {
	userID = strings.TrimSpace(userID)
	daemonID = strings.TrimSpace(daemonID)
	// Fail closed when caller user identity is missing so private local_directory
	// rows can never leak across users.
	if userID == "" {
		return nil, nil
	}
	var r engine.Repo
	var sparseJSON string
	// 1. Primary (or first ordered) local_directory strictly matching (projectID, userID, daemonID).
	if daemonID != "" {
		err := e.tx.QueryRowContext(ctx,
			`SELECT local_path, base_branch, sparse_paths, execution_mode FROM project_resources
			  WHERE project_id = ? AND kind = 'local_directory' AND daemon_id = ? AND user_id = ?
			  ORDER BY is_primary DESC, position ASC, id ASC LIMIT 1`,
			projectID, daemonID, userID).
			Scan(&r.Root, &r.Base, &sparseJSON, &r.ExecutionMode)
		if err == nil {
			r.SparsePaths = decodeSparsePaths(sparseJSON)
			return &r, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	// 2. Primary (or first ordered) git_repo for the project.
	err := e.tx.QueryRowContext(ctx,
		`SELECT repo_url, base_branch, sparse_paths, execution_mode FROM project_resources
		  WHERE project_id = ? AND kind = 'git_repo'
		  ORDER BY is_primary DESC, position ASC, id ASC LIMIT 1`,
		projectID).
		Scan(&r.URL, &r.Base, &sparseJSON, &r.ExecutionMode)
	if err == nil {
		r.SparsePaths = decodeSparsePaths(sparseJSON)
		return &r, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	// 3. Legacy fallback: project_repos (strictly user-scoped) then projects.repo_url.
	if daemonID != "" {
		err = e.tx.QueryRowContext(ctx,
			`SELECT root, base_branch FROM project_repos
			  WHERE project_id = ? AND daemon_id = ? AND user_id = ?
			  LIMIT 1`, projectID, daemonID, userID).
			Scan(&r.Root, &r.Base)
		if err == nil {
			r.ExecutionMode = "worktree"
			return &r, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	err = e.tx.QueryRowContext(ctx, `SELECT repo_url, repo_branch FROM projects WHERE id = ?`, projectID).
		Scan(&r.URL, &r.Base)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && r.URL == "") {
		return nil, nil
	}
	r.ExecutionMode = "worktree"
	return &r, err
}

func (e *engineTx) HasRepo(ctx context.Context, projectID string) (bool, error) {
	var exists bool
	err := e.tx.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM project_repos WHERE project_id = ?)
		    OR EXISTS (SELECT 1 FROM project_resources WHERE project_id = ? AND kind = 'local_directory')`,
		projectID, projectID).Scan(&exists)
	return exists, err
}

func (e *engineTx) ProjectResourcesForDaemon(ctx context.Context, projectID, userID, daemonID string) ([]engine.WorkspaceResource, error) {
	return projectResourcesForDaemonTx(ctx, e.tx, projectID, userID, daemonID, strings.TrimSpace(userID) != "" && strings.TrimSpace(daemonID) != "")
}

func (e *engineTx) Skill(ctx context.Context, taskID, idOrSlug string) (*engine.Skill, error) {
	var team string
	if err := e.tx.QueryRowContext(ctx, `SELECT team_id FROM tasks WHERE id = ?`, taskID).Scan(&team); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, engine.ErrNotFound
		}
		return nil, err
	}
	sk, err := getSkill(ctx, e.tx, team, idOrSlug)
	if errors.Is(err, ErrNotFound) {
		return nil, engine.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &engine.Skill{ID: sk.ID, Name: sk.Name, Content: sk.Content}, nil
}

func (e *engineTx) Table(ctx context.Context, projectID string) ([]workflow.Row, error) {
	return tableRows(ctx, e.tx, projectID)
}

func (e *engineTx) Settings(ctx context.Context, projectID string) (*engine.Settings, error) {
	var set engine.Settings
	var owner, since sql.NullString
	err := e.tx.QueryRowContext(ctx,
		`SELECT owner_agent_id, owner_may_merge, owner_since, owner_generation FROM projects WHERE id = ?`, projectID).
		Scan(&owner, &set.OwnerMayMerge, &since, &set.OwnerGeneration)
	if errors.Is(err, sql.ErrNoRows) {
		return &set, nil
	}
	if err != nil {
		return nil, err
	}
	set.OwnerAgentID = owner.String
	if since.Valid {
		set.OwnerSince = parseTime(since.String)
	}
	return &set, nil
}

func (e *engineTx) Files(ctx context.Context, taskID string) ([]engine.File, error) {
	rows, err := e.tx.QueryContext(ctx,
		`SELECT id, name, content_type, size FROM attachments WHERE task_id = ? ORDER BY created_at, id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engine.File
	for rows.Next() {
		var f engine.File
		if err := rows.Scan(&f.ID, &f.Name, &f.ContentType, &f.Size); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (e *engineTx) EventsAfter(ctx context.Context, taskID string, seq int64) ([]engine.RoomEvent, error) {
	rows, err := e.tx.QueryContext(ctx,
		`SELECT e.seq, e.type, e.payload, e.created_at, COALESCE(NULLIF(u.name, ''), u.email, '')
		   FROM room_events e LEFT JOIN users u ON u.id = json_extract(e.payload, '$.userId')
		  WHERE e.task_id = ? AND e.seq > ? ORDER BY e.seq`, taskID, seq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engine.RoomEvent
	for rows.Next() {
		var ev engine.RoomEvent
		var payload, created string
		if err := rows.Scan(&ev.Seq, &ev.Type, &payload, &created, &ev.Author); err != nil {
			return nil, err
		}
		ev.Payload = map[string]any{}
		_ = json.Unmarshal([]byte(payload), &ev.Payload)
		ev.At = parseTime(created)
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (e *engineTx) SetTaskState(ctx context.Context, taskID, state string) error {
	var projectID sql.NullString
	if err := e.tx.QueryRowContext(ctx, `SELECT project_id FROM tasks WHERE id = ?`, taskID).Scan(&projectID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return engine.ErrNotFound
		}
		return err
	}
	now := nowStr()
	if !projectID.Valid || projectID.String == "" {
		st := models.TaskStatus(strings.ToLower(strings.TrimSpace(state)))
		if !st.Valid() {
			return engine.ErrUnknownState
		}
		if st.Terminal() {
			if _, err := e.tx.ExecContext(ctx,
				`UPDATE tasks
				    SET state_id = NULL, status = ?, completed_at = ?,
				        waiting_note = '', waiting_since = NULL, waiting_checked_at = NULL,
				        version = version + 1, updated_at = ?
				  WHERE id = ?`,
				string(st), now, now, taskID); err != nil {
				return err
			}
			if err := cancelTerminalTaskWaitsTx(ctx, e.tx, taskID, now); err != nil {
				return err
			}
		} else {
			if _, err := e.tx.ExecContext(ctx,
				`UPDATE tasks
				    SET state_id = NULL, status = ?, completed_at = NULL,
				        version = version + 1, updated_at = ?
				  WHERE id = ?`,
				string(st), now, taskID); err != nil {
				return err
			}
		}
		_, err := noteParent(ctx, e.tx, taskID)
		return err
	}
	st, err := stateByName(ctx, e.tx, projectID.String, state)
	if err != nil {
		return err
	}
	if st == nil {
		return engine.ErrUnknownState
	}
	if st.category.Terminal() {
		_, err = e.tx.ExecContext(ctx,
			`UPDATE tasks
			    SET state_id = ?, status = ?, completed_at = ?,
			        waiting_note = '', waiting_since = NULL, waiting_checked_at = NULL,
			        version = version + 1, updated_at = ?
			  WHERE id = ?`,
			st.id, string(st.category), now, now, taskID)
		if err != nil {
			return err
		}
		if err := cancelTerminalTaskWaitsTx(ctx, e.tx, taskID, now); err != nil {
			return err
		}
	} else {
		_, err = e.tx.ExecContext(ctx,
			`UPDATE tasks SET state_id = ?, status = ?, completed_at = NULL, version = version + 1, updated_at = ? WHERE id = ?`,
			st.id, string(st.category), now, taskID)
		if err != nil {
			return err
		}
	}
	// The sweep gives the owner of the parent its turn.
	_, err = noteParent(ctx, e.tx, taskID)
	return err
}

// cancelTerminalTaskWaitsTx cancels active task wakeups and event waits when a
// task enters a terminal state (done or canceled).
func cancelTerminalTaskWaitsTx(ctx context.Context, q dbtx, taskID, now string) error {
	if _, err := q.ExecContext(ctx,
		`UPDATE task_wakeups SET status = 'canceled', next_run_at = NULL, updated_at = ?
		  WHERE task_id = ? AND status = 'active'`, now, taskID); err != nil {
		return err
	}
	if _, err := q.ExecContext(ctx,
		`UPDATE event_waits SET status = 'canceled', updated_at = ?
		  WHERE task_id = ? AND status = 'active'`, now, taskID); err != nil {
		return err
	}
	return nil
}

func (e *engineTx) AppendEvent(ctx context.Context, taskID string, ev engine.Event) error {
	if ev.Type == engine.EventMessage && ev.Payload["by"] == engine.OwnerRole && ev.Payload["status"] != nil {
		return e.appendOwnerDelivery(ctx, taskID, ev)
	}
	return appendRoomEvent(ctx, e.tx, taskID, ev)
}

func appendRoomEvent(ctx context.Context, q dbtx, taskID string, ev engine.Event) error {
	// Draft creation and forwarding both copy a channel source into the room.
	// Bind pending replies in that transaction before the owner can start.
	if source, ok := ev.Payload["sourceSeq"].(int64); ok && ev.Type == engine.EventMessage {
		return appendChannelSource(ctx, q, taskID, source, ev)
	}
	return insertRoomEvent(ctx, q, taskID, ev)
}

func insertRoomEvent(ctx context.Context, q dbtx, taskID string, ev engine.Event) error {
	payload := ev.Payload
	if payload == nil {
		payload = map[string]any{}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx,
		`INSERT INTO room_events (task_id, seq, type, run_id, payload, created_at)
		 VALUES (?, (SELECT COALESCE(MAX(seq), 0) + 1 FROM room_events WHERE task_id = ?), ?, ?, ?, ?)`,
		taskID, taskID, ev.Type, nullIfEmpty(ev.RunID), string(body), nowStr())
	if err != nil {
		return err
	}
	notifyRoomEvent(ctx, q, taskID, engine.Event{Type: ev.Type, RunID: ev.RunID, Payload: payload})
	return nil
}

func (e *engineTx) MessageAfter(ctx context.Context, taskID string, seq int64) (*engine.Message, error) {
	msgs, err := e.messages(ctx, taskID, seq, 1)
	if err != nil || len(msgs) == 0 {
		return nil, err
	}
	return &msgs[0], nil
}

func (e *engineTx) MessagesAfter(ctx context.Context, taskID string, seq int64) ([]engine.Message, error) {
	return e.messages(ctx, taskID, seq, -1)
}

func (e *engineTx) messages(ctx context.Context, taskID string, seq int64, limit int) ([]engine.Message, error) {
	rows, err := e.tx.QueryContext(ctx,
		`SELECT e.seq, e.payload, COALESCE(NULLIF(u.name, ''), u.email, '')
		   FROM room_events e LEFT JOIN users u ON u.id = json_extract(e.payload, '$.userId')
		  WHERE e.task_id = ? AND e.type = ? AND e.seq > ? ORDER BY e.seq LIMIT ?`,
		taskID, engine.EventMessage, seq, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engine.Message
	for rows.Next() {
		var m engine.Message
		var payload string
		if err := rows.Scan(&m.Seq, &payload, &m.Author); err != nil {
			return nil, err
		}
		var p struct {
			Text   string `json:"text"`
			By     string `json:"by"`
			UserID string `json:"userId"`
		}
		_ = json.Unmarshal([]byte(payload), &p)
		m.Text, m.By, m.UserID = p.Text, p.By, p.UserID
		out = append(out, m)
	}
	return out, rows.Err()
}

// SweepTaskIDs lists the tasks that can have engine work: a task with a
// live run, owner turn or pending transfer, an open task with a direct agent,
// a terminal task that still has a task context to clean up, or an open or
// tracked task in a workflow project.
func (e *engineTx) SweepTaskIDs(ctx context.Context) ([]string, error) {
	rows, err := e.tx.QueryContext(ctx,
		`SELECT task_id FROM runs WHERE status IN ('running', 'attention')
		 UNION
		 SELECT task_id FROM task_contexts WHERE json_extract(state, '$.owner.jobId') IS NOT NULL
		    OR json_extract(state, '$.owner.transferPending') = 1
		    OR COALESCE(json_array_length(json_extract(state, '$.pendingCleanups')), 0) > 0
		 UNION
		 SELECT id FROM tasks
		  WHERE status NOT IN ('done', 'canceled')
		    AND assignee_agent_id IS NOT NULL AND assignee_agent_id != ''
		 UNION
		 SELECT c.task_id FROM task_contexts c
		   JOIN tasks t ON t.id = c.task_id
		  WHERE t.status IN ('done', 'canceled')
		 UNION
		 SELECT t.id FROM tasks t
		  WHERE (t.project_id IN (SELECT project_id FROM project_workflows)
		         OR t.project_id IN (SELECT project_id FROM project_states WHERE handler != ''))
		    AND (t.status NOT IN ('done', 'canceled')
		         OR EXISTS (SELECT 1 FROM task_contexts c WHERE c.task_id = t.id))`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (e *engineTx) directStateGroups(ctx context.Context, projectID string) (todo, inProgress, terminal []string, err error) {
	if projectID == "" {
		return []string{"todo"}, []string{"in_progress"}, []string{"done", "canceled"}, nil
	}
	rows, err := tableRows(ctx, e.tx, projectID)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, r := range rows {
		switch r.Category {
		case "todo":
			todo = append(todo, r.State)
		case "in_progress":
			inProgress = append(inProgress, r.State)
		case "done", "canceled":
			terminal = append(terminal, r.State)
		}
	}
	return todo, inProgress, terminal, nil
}
