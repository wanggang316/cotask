package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/secrets"
)

// ErrInvalid reports input that breaks a rule of the store. Its message is
// safe to show to the person.
var ErrInvalid = errors.New("invalid")

// MaxAgentConcurrency bounds how many turns one agent runs at a time.
const MaxAgentConcurrency = 16

var envNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// AgentInput carries the fields of an agent that a person sets. A nil field
// is left unchanged on update.
type AgentInput struct {
	Name               *string
	Description        *string
	Instructions       *string
	RuntimeID          *string
	Model              *string
	ThinkingLevel      *string
	CustomArgs         *[]string
	MaxConcurrentTasks *int
	Visibility         *string
}

// validate checks the input for an agent of the user: a runtime must be a
// runtime of that user, so the agent runs on the user's machine.
func (in AgentInput) validate(ctx context.Context, q dbtx, userID string) error {
	if in.Name != nil && strings.TrimSpace(*in.Name) == "" {
		return fmt.Errorf("%w: the agent needs a name", ErrInvalid)
	}
	if in.MaxConcurrentTasks != nil && (*in.MaxConcurrentTasks < 1 || *in.MaxConcurrentTasks > MaxAgentConcurrency) {
		return fmt.Errorf("%w: concurrency must be 1 to %d", ErrInvalid, MaxAgentConcurrency)
	}
	if in.Visibility != nil && *in.Visibility != models.AgentPrivate && *in.Visibility != models.AgentTeam {
		return fmt.Errorf("%w: the visibility is private or team", ErrInvalid)
	}
	if in.RuntimeID != nil {
		var n int
		if err := q.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM runtimes WHERE id = ? AND user_id = ?`, *in.RuntimeID, userID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("%w: the runtime does not exist", ErrInvalid)
		}
	}
	return nil
}

// CreateAgent adds an agent of the user in the team on a runtime of the
// user. One runtime can carry several agents: the same CLI with different
// instructions.
func (s *Store) CreateAgent(ctx context.Context, teamID, userID string, in AgentInput) (*models.Agent, error) {
	if in.Name == nil || in.RuntimeID == nil {
		return nil, fmt.Errorf("%w: name and runtime are required", ErrInvalid)
	}
	if err := in.validate(ctx, s.db, userID); err != nil {
		return nil, err
	}
	args := []string{}
	if in.CustomArgs != nil {
		args = *in.CustomArgs
	}
	argsJSON, _ := json.Marshal(args)
	concurrency := 1
	if in.MaxConcurrentTasks != nil {
		concurrency = *in.MaxConcurrentTasks
	}
	visibility := models.AgentPrivate
	if in.Visibility != nil {
		visibility = *in.Visibility
	}
	id, now := newID(), nowStr()
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO agents (id, user_id, team_id, visibility, runtime_id, name, description, instructions, model, thinking_level, custom_args, max_concurrent_tasks, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, userID, teamID, visibility, *in.RuntimeID, strings.TrimSpace(*in.Name), deref(in.Description), deref(in.Instructions),
		strings.TrimSpace(deref(in.Model)), strings.TrimSpace(deref(in.ThinkingLevel)), string(argsJSON), concurrency, now, now); err != nil {
		return nil, err
	}
	return s.GetAgent(ctx, teamID, id)
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// UpdateAgent changes the fields of an agent of the team that are set in
// the input. A new runtime must be a runtime of the owner of the agent, also
// when an admin makes the change. It takes effect for the next job; the
// sessions of the old runtime stay there.
func (s *Store) UpdateAgent(ctx context.Context, teamID, id string, in AgentInput) (*models.Agent, error) {
	cur, err := s.GetAgent(ctx, teamID, id)
	if err != nil {
		return nil, err
	}
	if err := in.validate(ctx, s.db, cur.OwnerID); err != nil {
		return nil, err
	}
	var set []string
	var args []any
	add := func(col string, val any) {
		set = append(set, col+" = ?")
		args = append(args, val)
	}
	if in.Name != nil {
		add("name", strings.TrimSpace(*in.Name))
	}
	if in.Description != nil {
		add("description", *in.Description)
	}
	if in.Instructions != nil {
		add("instructions", *in.Instructions)
	}
	if in.RuntimeID != nil {
		add("runtime_id", *in.RuntimeID)
	}
	if in.Model != nil {
		add("model", strings.TrimSpace(*in.Model))
	}
	if in.ThinkingLevel != nil {
		add("thinking_level", strings.TrimSpace(*in.ThinkingLevel))
	}
	if in.CustomArgs != nil {
		body, _ := json.Marshal(*in.CustomArgs)
		add("custom_args", string(body))
	}
	if in.MaxConcurrentTasks != nil {
		add("max_concurrent_tasks", *in.MaxConcurrentTasks)
	}
	if in.Visibility != nil {
		add("visibility", *in.Visibility)
	}
	if len(set) == 0 {
		return cur, nil
	}
	add("updated_at", nowStr())
	args = append(args, id, teamID)
	res, err := s.db.ExecContext(ctx,
		`UPDATE agents SET `+strings.Join(set, ", ")+` WHERE id = ? AND team_id = ?`, args...)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return s.GetAgent(ctx, teamID, id)
}

// ArchiveAgent stops an agent from taking work and cancels its jobs. It
// returns the tasks whose rooms had such a job, for the engine to reconcile.
func (s *Store) ArchiveAgent(ctx context.Context, teamID, id string) ([]string, error) {
	now := nowStr()
	res, err := s.db.ExecContext(ctx,
		`UPDATE agents SET archived_at = COALESCE(archived_at, ?), updated_at = ? WHERE id = ? AND team_id = ?`,
		now, now, id, teamID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return s.CancelAgentJobs(ctx, id)
}

func (s *Store) RestoreAgent(ctx context.Context, teamID, id string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE agents SET archived_at = NULL, updated_at = ? WHERE id = ? AND team_id = ?`, nowStr(), id, teamID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// CancelAgentJobs cancels every job of the agent that has not ended. It
// returns the tasks whose rooms had such a job.
func (s *Store) CancelAgentJobs(ctx context.Context, agentID string) ([]string, error) {
	return s.endJobs(ctx, "cancelled", "", `agent_id = ?`, agentID)
}

// FailOrphanJobs fails the jobs that a daemon had claimed before it
// restarted. Their processes are gone, so they would stay "running" and hold
// the concurrency of their agents. It returns the tasks and the projects
// whose bots had such a job, to reconcile.
func (s *Store) FailOrphanJobs(ctx context.Context, userID, daemonID string) (tasks, botProjects []string, err error) {
	const where = `user_id = ? AND status IN ('dispatched', 'running')
		 AND runtime_id IN (SELECT id FROM runtimes WHERE daemon_id = ?)`
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()
	// A turn of a bot has no room task: its project is reconciled instead.
	rows, err := tx.QueryContext(ctx,
		`SELECT DISTINCT project_id FROM agent_tasks WHERE `+where+` AND role = ? AND project_id IS NOT NULL`,
		userID, daemonID, engine.BotRole)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, nil, err
		}
		botProjects = append(botProjects, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if tasks, err = endJobsTx(ctx, tx, "failed", "the daemon restarted while the job ran", where, userID, daemonID); err != nil {
		return nil, nil, err
	}
	return tasks, botProjects, tx.Commit()
}

// endJobs moves the active jobs that match the condition to a terminal
// status and returns the distinct room tasks they belong to.
func (s *Store) endJobs(ctx context.Context, status, reason, where string, args ...any) ([]string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	tasks, err := endJobsTx(ctx, tx, status, reason, where, args...)
	if err != nil {
		return nil, err
	}
	return tasks, tx.Commit()
}

// endJobsTx is endJobs in a transaction of the caller.
func endJobsTx(ctx context.Context, tx *sql.Tx, status, reason, where string, args ...any) ([]string, error) {
	active := ` AND status NOT IN ('completed', 'failed', 'cancelled')`
	rows, err := tx.QueryContext(ctx,
		`SELECT DISTINCT room_task_id FROM agent_tasks WHERE `+where+active+` AND room_task_id IS NOT NULL`, args...)
	if err != nil {
		return nil, err
	}
	var tasks []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		tasks = append(tasks, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	params := append([]any{status, reason, reason, nowStr()}, args...)
	if _, err := tx.ExecContext(ctx,
		`UPDATE agent_tasks SET status = ?, error = ?, failure_reason = ?, completed_at = ? WHERE `+where+active, params...); err != nil {
		return nil, err
	}
	return tasks, nil
}

// envKeys returns the sorted names of a stored environment. The names are
// not secret; only the values are sealed.
func envKeys(stored string) []string {
	env := map[string]string{}
	_ = json.Unmarshal([]byte(stored), &env)
	keys := make([]string, 0, len(env))
	for k := range env {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// envContext binds a sealed value to its agent and name, so that a value
// copied to another agent or name does not open.
func envContext(agentID, name string) string { return agentID + "/" + name }

// sealEnv makes the stored form of an environment: each value is sealed
// when the store has a key.
func (s *Store) sealEnv(agentID string, env map[string]string) (string, error) {
	out := make(map[string]string, len(env))
	for name, val := range env {
		if s.secrets != nil {
			sealed, err := s.secrets.Seal(val, envContext(agentID, name))
			if err != nil {
				return "", err
			}
			val = sealed
		}
		out[name] = val
	}
	body, err := json.Marshal(out)
	return string(body), err
}

// openEnv reads a stored environment with its plain values. A value that is
// not sealed (stored before the key was set) is read as it is.
func (s *Store) openEnv(agentID, stored string) (map[string]string, error) {
	env := map[string]string{}
	if stored != "" {
		if err := json.Unmarshal([]byte(stored), &env); err != nil {
			return nil, fmt.Errorf("the environment of agent %s: %w", agentID, err)
		}
	}
	for name, val := range env {
		if !secrets.IsSealed(val) {
			continue
		}
		if s.secrets == nil {
			return nil, errors.New("the environment of the agent is encrypted; set COTASK_SECRETS_KEY")
		}
		plain, err := s.secrets.Open(val, envContext(agentID, name))
		if err != nil {
			return nil, fmt.Errorf("the variable %s of agent %s: %w", name, agentID, err)
		}
		env[name] = plain
	}
	return env, nil
}

// SealAgentEnvs encrypts the values of the environments of the agents that
// are still plain text. The server runs it at each start, so the values of
// a database from before the key are encrypted once the key is set. Without
// a key it refuses a database that has encrypted values. It returns how many
// agents it changed.
func (s *Store) SealAgentEnvs(ctx context.Context) (int, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, custom_env FROM agents WHERE custom_env NOT IN ('', '{}')`)
	if err != nil {
		return 0, err
	}
	stored := map[string]string{}
	for rows.Next() {
		var id, env string
		if err := rows.Scan(&id, &env); err != nil {
			rows.Close()
			return 0, err
		}
		stored[id] = env
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	changed := 0
	for id, body := range stored {
		raw := map[string]string{}
		if err := json.Unmarshal([]byte(body), &raw); err != nil {
			return 0, fmt.Errorf("the environment of agent %s: %w", id, err)
		}
		plain := false
		for _, val := range raw {
			if secrets.IsSealed(val) {
				if s.secrets == nil {
					return 0, errors.New("the database has encrypted agent environments; set COTASK_SECRETS_KEY")
				}
			} else {
				plain = true
			}
		}
		if !plain || s.secrets == nil {
			continue
		}
		env, err := s.openEnv(id, body)
		if err != nil {
			return 0, err
		}
		sealed, err := s.sealEnv(id, env)
		if err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE agents SET custom_env = ? WHERE id = ?`, sealed, id); err != nil {
			return 0, err
		}
		changed++
	}
	return changed, tx.Commit()
}

// GetAgentEnv returns the environment variables of an agent of the team
// with their values. Only this call returns values.
func (s *Store) GetAgentEnv(ctx context.Context, teamID, id string) (map[string]string, error) {
	var stored string
	err := s.db.QueryRowContext(ctx,
		`SELECT custom_env FROM agents WHERE id = ? AND team_id = ?`, id, teamID).Scan(&stored)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return s.openEnv(id, stored)
}

// SetAgentEnv replaces the environment variables of an agent of the team.
// The names that cotask sets for a job are reserved.
func (s *Store) SetAgentEnv(ctx context.Context, teamID, id string, env map[string]string) error {
	for name := range env {
		if !envNamePattern.MatchString(name) {
			return fmt.Errorf("%w: %q is not a valid variable name", ErrInvalid, name)
		}
		if strings.HasPrefix(name, "COTASK_") || name == "STEP_OUT" {
			return fmt.Errorf("%w: %s is reserved", ErrInvalid, name)
		}
	}
	body, err := s.sealEnv(id, env)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE agents SET custom_env = ?, updated_at = ? WHERE id = ? AND team_id = ?`, body, nowStr(), id, teamID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListAgentJobs returns the latest jobs of an agent, newest first. A job of a
// task names the team of the task, so that a link opens its room there.
func (s *Store) ListAgentJobs(ctx context.Context, agentID string, limit int) ([]models.AgentJob, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT j.id, j.kind, j.status, COALESCE(j.role, ''), j.room_task_id, COALESCE(t.identifier, ''), COALESCE(t.title, ''),
		        j.chat_session_id, j.failure_reason, j.created_at, j.started_at, j.completed_at,
		        tm.id, tm.slug,
		        COALESCE((SELECT SUM(u.input_tokens) FROM task_usage u WHERE u.task_id = j.id), 0),
		        COALESCE((SELECT SUM(u.output_tokens) FROM task_usage u WHERE u.task_id = j.id), 0)
		   FROM agent_tasks j LEFT JOIN tasks t ON t.id = j.room_task_id LEFT JOIN teams tm ON tm.id = t.team_id
		  WHERE j.agent_id = ? AND j.kind = 'turn'
		  ORDER BY j.created_at DESC, j.id DESC LIMIT ?`, agentID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.AgentJob{}
	for rows.Next() {
		var j models.AgentJob
		var taskID, chatID, started, completed, teamID, teamSlug sql.NullString
		var created string
		if err := rows.Scan(&j.ID, &j.Kind, &j.Status, &j.Role, &taskID, &j.TaskIdentifier, &j.TaskTitle,
			&chatID, &j.FailureReason, &created, &started, &completed, &teamID, &teamSlug, &j.InputTokens, &j.OutputTokens); err != nil {
			return nil, err
		}
		j.TaskID, j.ChatSessionID = strPtr(taskID), strPtr(chatID)
		if teamID.Valid {
			j.Team = &models.JobTeam{ID: teamID.String, Slug: teamSlug.String}
		}
		j.CreatedAt = parseTime(created)
		j.StartedAt, j.CompletedAt = parseTimePtr(started), parseTimePtr(completed)
		out = append(out, j)
	}
	return out, rows.Err()
}

// AgentUsage sums the turns and the tokens of an agent over the last days.
func (s *Store) AgentUsage(ctx context.Context, agentID string, days int) (*models.AgentUsage, error) {
	if days <= 0 || days > 365 {
		days = 30
	}
	since := time.Now().UTC().AddDate(0, 0, -days).Format(rfc3339)
	u := &models.AgentUsage{Days: days}
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*),
		        COALESCE(SUM(status = 'completed'), 0),
		        COALESCE(SUM(status = 'failed'), 0)
		   FROM agent_tasks WHERE agent_id = ? AND kind = 'turn' AND created_at >= ?`,
		agentID, since).Scan(&u.Turns, &u.Completed, &u.Failed); err != nil {
		return nil, err
	}
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(u.input_tokens), 0), COALESCE(SUM(u.output_tokens), 0),
		        COALESCE(SUM(u.cache_read_tokens), 0), COALESCE(SUM(u.cache_write_tokens), 0)
		   FROM task_usage u JOIN agent_tasks j ON j.id = u.task_id
		  WHERE j.agent_id = ? AND j.created_at >= ?`,
		agentID, since).Scan(&u.InputTokens, &u.OutputTokens, &u.CacheReadTokens, &u.CacheWriteTokens)
	return u, err
}
