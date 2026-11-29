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

	"github.com/gump/cotask/server/internal/models"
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
}

func (in AgentInput) validate(ctx context.Context, q dbtx, userID string) error {
	if in.Name != nil && strings.TrimSpace(*in.Name) == "" {
		return fmt.Errorf("%w: the agent needs a name", ErrInvalid)
	}
	if in.MaxConcurrentTasks != nil && (*in.MaxConcurrentTasks < 1 || *in.MaxConcurrentTasks > MaxAgentConcurrency) {
		return fmt.Errorf("%w: concurrency must be 1 to %d", ErrInvalid, MaxAgentConcurrency)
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

// CreateAgent adds an agent on a runtime. One runtime can carry several
// agents: the same CLI with different instructions.
func (s *Store) CreateAgent(ctx context.Context, userID string, in AgentInput) (*models.Agent, error) {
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
	id, now := newID(), nowStr()
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO agents (id, user_id, runtime_id, name, description, instructions, model, thinking_level, custom_args, max_concurrent_tasks, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		id, userID, *in.RuntimeID, strings.TrimSpace(*in.Name), deref(in.Description), deref(in.Instructions),
		strings.TrimSpace(deref(in.Model)), strings.TrimSpace(deref(in.ThinkingLevel)), string(argsJSON), concurrency, now, now); err != nil {
		return nil, err
	}
	return s.GetAgent(ctx, userID, id)
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// UpdateAgent changes the fields that are set in the input. A new runtime
// takes effect for the next job; the sessions of the old runtime stay there.
func (s *Store) UpdateAgent(ctx context.Context, userID, id string, in AgentInput) (*models.Agent, error) {
	if err := in.validate(ctx, s.db, userID); err != nil {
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
	if len(set) == 0 {
		return s.GetAgent(ctx, userID, id)
	}
	add("updated_at", nowStr())
	args = append(args, id, userID)
	res, err := s.db.ExecContext(ctx,
		`UPDATE agents SET `+strings.Join(set, ", ")+` WHERE id = ? AND user_id = ?`, args...)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return s.GetAgent(ctx, userID, id)
}

// ArchiveAgent stops an agent from taking work and cancels its jobs. It
// returns the tasks whose rooms had such a job, for the engine to reconcile.
func (s *Store) ArchiveAgent(ctx context.Context, userID, id string) ([]string, error) {
	now := nowStr()
	res, err := s.db.ExecContext(ctx,
		`UPDATE agents SET archived_at = COALESCE(archived_at, ?), updated_at = ? WHERE id = ? AND user_id = ?`,
		now, now, id, userID)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	return s.CancelAgentJobs(ctx, userID, id)
}

func (s *Store) RestoreAgent(ctx context.Context, userID, id string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE agents SET archived_at = NULL, updated_at = ? WHERE id = ? AND user_id = ?`, nowStr(), id, userID)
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
func (s *Store) CancelAgentJobs(ctx context.Context, userID, agentID string) ([]string, error) {
	return s.endJobs(ctx, "cancelled", "", `agent_id = ? AND user_id = ?`, agentID, userID)
}

// FailOrphanJobs fails the jobs that a daemon had claimed before it
// restarted. Their processes are gone, so they would stay "running" and hold
// the concurrency of their agents. It returns the tasks to reconcile.
func (s *Store) FailOrphanJobs(ctx context.Context, userID, daemonID string) ([]string, error) {
	return s.endJobs(ctx, "failed", "the daemon restarted while the job ran",
		`user_id = ? AND status IN ('dispatched', 'running')
		 AND runtime_id IN (SELECT id FROM runtimes WHERE daemon_id = ?)`, userID, daemonID)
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

// envKeys returns the sorted names of a stored environment.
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

// GetAgentEnv returns the environment variables of an agent with their
// values. Only this call returns values.
func (s *Store) GetAgentEnv(ctx context.Context, userID, id string) (map[string]string, error) {
	var stored string
	err := s.db.QueryRowContext(ctx,
		`SELECT custom_env FROM agents WHERE id = ? AND user_id = ?`, id, userID).Scan(&stored)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	env := map[string]string{}
	_ = json.Unmarshal([]byte(stored), &env)
	return env, nil
}

// SetAgentEnv replaces the environment variables of an agent. The names that
// cotask sets for a job are reserved.
func (s *Store) SetAgentEnv(ctx context.Context, userID, id string, env map[string]string) error {
	for name := range env {
		if !envNamePattern.MatchString(name) {
			return fmt.Errorf("%w: %q is not a valid variable name", ErrInvalid, name)
		}
		if strings.HasPrefix(name, "COTASK_") || name == "STEP_OUT" {
			return fmt.Errorf("%w: %s is reserved", ErrInvalid, name)
		}
	}
	if env == nil {
		env = map[string]string{}
	}
	body, _ := json.Marshal(env)
	res, err := s.db.ExecContext(ctx,
		`UPDATE agents SET custom_env = ?, updated_at = ? WHERE id = ? AND user_id = ?`, string(body), nowStr(), id, userID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListAgentJobs returns the latest jobs of an agent, newest first.
func (s *Store) ListAgentJobs(ctx context.Context, userID, agentID string, limit int) ([]models.AgentJob, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT j.id, j.kind, j.status, COALESCE(j.role, ''), j.room_task_id, COALESCE(t.identifier, ''), COALESCE(t.title, ''),
		        j.chat_session_id, j.failure_reason, j.created_at, j.started_at, j.completed_at,
		        COALESCE((SELECT SUM(u.input_tokens) FROM task_usage u WHERE u.task_id = j.id), 0),
		        COALESCE((SELECT SUM(u.output_tokens) FROM task_usage u WHERE u.task_id = j.id), 0)
		   FROM agent_tasks j LEFT JOIN tasks t ON t.id = j.room_task_id
		  WHERE j.agent_id = ? AND j.user_id = ? AND j.kind = 'turn'
		  ORDER BY j.created_at DESC, j.id DESC LIMIT ?`, agentID, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.AgentJob{}
	for rows.Next() {
		var j models.AgentJob
		var taskID, chatID, started, completed sql.NullString
		var created string
		if err := rows.Scan(&j.ID, &j.Kind, &j.Status, &j.Role, &taskID, &j.TaskIdentifier, &j.TaskTitle,
			&chatID, &j.FailureReason, &created, &started, &completed, &j.InputTokens, &j.OutputTokens); err != nil {
			return nil, err
		}
		j.TaskID, j.ChatSessionID = strPtr(taskID), strPtr(chatID)
		j.CreatedAt = parseTime(created)
		j.StartedAt, j.CompletedAt = parseTimePtr(started), parseTimePtr(completed)
		out = append(out, j)
	}
	return out, rows.Err()
}

// AgentUsage sums the turns and the tokens of an agent over the last days.
func (s *Store) AgentUsage(ctx context.Context, userID, agentID string, days int) (*models.AgentUsage, error) {
	if days <= 0 || days > 365 {
		days = 30
	}
	since := time.Now().UTC().AddDate(0, 0, -days).Format(rfc3339)
	u := &models.AgentUsage{Days: days}
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*),
		        COALESCE(SUM(status = 'completed'), 0),
		        COALESCE(SUM(status = 'failed'), 0)
		   FROM agent_tasks WHERE agent_id = ? AND user_id = ? AND kind = 'turn' AND created_at >= ?`,
		agentID, userID, since).Scan(&u.Turns, &u.Completed, &u.Failed); err != nil {
		return nil, err
	}
	err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(SUM(u.input_tokens), 0), COALESCE(SUM(u.output_tokens), 0),
		        COALESCE(SUM(u.cache_read_tokens), 0), COALESCE(SUM(u.cache_write_tokens), 0)
		   FROM task_usage u JOIN agent_tasks j ON j.id = u.task_id
		  WHERE j.agent_id = ? AND j.user_id = ? AND j.created_at >= ?`,
		agentID, userID, since).Scan(&u.InputTokens, &u.OutputTokens, &u.CacheReadTokens, &u.CacheWriteTokens)
	return u, err
}
