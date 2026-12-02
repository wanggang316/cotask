package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/gump/cotask/server/internal/models"
)

// runtimeOnlineWindow is how recently a runtime must have checked in to count
// as online.
const runtimeOnlineWindow = 90 * time.Second

func runtimeStatusFor(lastSeen *time.Time) string {
	if lastSeen != nil && time.Since(*lastSeen) <= runtimeOnlineWindow {
		return "online"
	}
	return "offline"
}

// defaultAgentName derives a friendly agent name from a provider key.
func defaultAgentName(provider string) string {
	switch strings.ToLower(provider) {
	case "claude":
		return "Claude"
	case "codex":
		return "Codex"
	case "cursor":
		return "Cursor"
	case "opencode":
		return "OpenCode"
	case "":
		return "Agent"
	default:
		return strings.ToUpper(provider[:1]) + provider[1:]
	}
}

// RegisterRuntimes upserts the daemon's runtimes by (user, daemon_id,
// provider) and marks them online. The key has the user: another user who
// sends the same daemon id gets runtimes of its own and cannot take over
// these. Each team of the user gets a default agent for each runtime that
// the user has no agent for in that team. It returns the registered runtimes.
func (s *Store) RegisterRuntimes(ctx context.Context, userID, daemonID, deviceName string, runtimes []models.RuntimeRegister) ([]models.Runtime, error) {
	return s.RegisterDaemon(ctx, userID, models.RegisterRequest{DaemonID: daemonID, DeviceName: deviceName, Runtimes: runtimes})
}

// RegisterDaemon is RegisterRuntimes with the kind and the OS of the machine,
// which the daemon reports each time it registers.
func (s *Store) RegisterDaemon(ctx context.Context, userID string, req models.RegisterRequest) ([]models.Runtime, error) {
	daemonID, deviceName, runtimes := req.DaemonID, req.DeviceName, req.Runtimes
	kind, osName := NormalizeDeviceKind(req.DeviceKind), NormalizeDeviceOS(req.DeviceOS)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	now := nowStr()
	ids := make([]string, 0, len(runtimes))
	for _, rr := range runtimes {
		provider := strings.TrimSpace(rr.Provider)
		if provider == "" {
			continue
		}
		var id string
		err := tx.QueryRowContext(ctx,
			`SELECT id FROM runtimes WHERE user_id = ? AND daemon_id = ? AND provider = ?`, userID, daemonID, provider).Scan(&id)
		switch {
		case errors.Is(err, sql.ErrNoRows):
			id = newID()
			if _, err := tx.ExecContext(ctx,
				`INSERT INTO runtimes (id, user_id, daemon_id, name, device_kind, device_os, provider, version, status, last_seen_at, created_at, updated_at)
				 VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'online', ?, ?, ?)`,
				id, userID, daemonID, deviceName, kind, osName, provider, rr.Version, now, now, now); err != nil {
				return nil, err
			}
		case err != nil:
			return nil, err
		default:
			if _, err := tx.ExecContext(ctx,
				`UPDATE runtimes SET name = ?, device_kind = ?, device_os = ?, version = ?, status = 'online', last_seen_at = ?, updated_at = ? WHERE id = ?`,
				deviceName, kind, osName, rr.Version, now, now, id); err != nil {
				return nil, err
			}
		}
		ids = append(ids, id)
	}
	if err := ensureDefaultAgents(ctx, tx, userID, ""); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return []models.Runtime{}, nil
	}
	return s.runtimesByIDs(ctx, userID, ids)
}

// ensureDefaultAgents gives the user a private default agent for each
// runtime of the user that the user has no agent for in the team. An empty
// teamID means every team of the user.
func ensureDefaultAgents(ctx context.Context, tx *sql.Tx, userID, teamID string) error {
	rows, err := tx.QueryContext(ctx,
		`SELECT m.team_id, r.id, r.provider FROM members m JOIN runtimes r ON r.user_id = m.user_id
		  WHERE m.user_id = ? AND (? = '' OR m.team_id = ?)
		    AND NOT EXISTS (SELECT 1 FROM agents a
		                     WHERE a.user_id = m.user_id AND a.team_id = m.team_id AND a.runtime_id = r.id)
		  ORDER BY m.team_id, r.created_at, r.id`, userID, teamID, teamID)
	if err != nil {
		return err
	}
	type missing struct{ team, runtime, provider string }
	var add []missing
	for rows.Next() {
		var m missing
		if err := rows.Scan(&m.team, &m.runtime, &m.provider); err != nil {
			rows.Close()
			return err
		}
		add = append(add, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	now := nowStr()
	for _, m := range add {
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO agents (id, user_id, team_id, visibility, runtime_id, name, description, instructions, model, thinking_level, custom_args, max_concurrent_tasks, created_at, updated_at)
			 VALUES (?, ?, ?, 'private', ?, ?, '', '', '', '', '[]', 1, ?, ?)`,
			newID(), userID, m.team, m.runtime, defaultAgentName(m.provider), now, now); err != nil {
			return err
		}
	}
	return nil
}

// HeartbeatRuntimes refreshes last_seen for the given runtimes owned by the
// user, returning the ids that are not (or no longer) owned by the user.
func (s *Store) HeartbeatRuntimes(ctx context.Context, userID string, ids []string) ([]string, error) {
	now := nowStr()
	gone := []string{}
	for _, id := range ids {
		res, err := s.db.ExecContext(ctx,
			`UPDATE runtimes SET last_seen_at = ?, status = 'online', updated_at = ? WHERE id = ? AND user_id = ?`,
			now, now, id, userID)
		if err != nil {
			return nil, err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			gone = append(gone, id)
		}
	}
	return gone, nil
}

// connected: the machine of the runtime has a token that is not revoked.
// The name of the machine is the name that the user gave it, or else the device
// name that the daemon reported.
const runtimeSelect = `SELECT id, daemon_id, COALESCE((SELECT n.name FROM machine_names n WHERE n.user_id = runtimes.user_id AND n.daemon_id = runtimes.daemon_id), name), name, device_kind, device_os, provider, version, last_seen_at, created_at, updated_at,
	EXISTS (SELECT 1 FROM machine_tokens m WHERE m.user_id = runtimes.user_id AND m.daemon_id = runtimes.daemon_id AND m.revoked_at IS NULL)
	FROM runtimes`

func scanRuntime(scan func(...any) error) (models.Runtime, error) {
	var rt models.Runtime
	var lastSeen sql.NullString
	var created, updated string
	if err := scan(&rt.ID, &rt.DaemonID, &rt.Name, &rt.DeviceName, &rt.DeviceKind, &rt.DeviceOS, &rt.Provider, &rt.Version, &lastSeen, &created, &updated, &rt.Connected); err != nil {
		return models.Runtime{}, err
	}
	rt.LastSeenAt = parseTimePtr(lastSeen)
	rt.CreatedAt = parseTime(created)
	rt.UpdatedAt = parseTime(updated)
	rt.Status = runtimeStatusFor(rt.LastSeenAt)
	return rt, nil
}

// ListRuntimes returns the user's runtimes with presence computed from
// last_seen vs the online window.
func (s *Store) ListRuntimes(ctx context.Context, userID string) ([]models.Runtime, error) {
	rows, err := s.db.QueryContext(ctx, runtimeSelect+` WHERE user_id = ? ORDER BY created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Runtime{}
	for rows.Next() {
		rt, err := scanRuntime(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, rt)
	}
	return out, rows.Err()
}

func (s *Store) runtimesByIDs(ctx context.Context, userID string, ids []string) ([]models.Runtime, error) {
	ph := make([]string, len(ids))
	args := make([]any, 0, len(ids)+1)
	args = append(args, userID)
	for i, id := range ids {
		ph[i] = "?"
		args = append(args, id)
	}
	rows, err := s.db.QueryContext(ctx,
		runtimeSelect+` WHERE user_id = ? AND id IN (`+strings.Join(ph, ",")+`) ORDER BY created_at`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Runtime{}
	for rows.Next() {
		rt, err := scanRuntime(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, rt)
	}
	return out, rows.Err()
}

const agentSelect = `SELECT a.id, COALESCE(a.team_id, ''), a.user_id, a.visibility, a.runtime_id, a.name, a.description, a.instructions, a.model, a.thinking_level, a.custom_args, a.max_concurrent_tasks, a.created_at, a.updated_at, r.provider, r.last_seen_at,
	       a.archived_at, a.custom_env,
	       COALESCE((SELECT n.name FROM machine_names n WHERE n.user_id = r.user_id AND n.daemon_id = r.daemon_id), r.name), r.daemon_id, r.device_kind, r.device_os,
	       (SELECT COUNT(*) FROM agent_tasks t WHERE t.agent_id = a.id AND t.kind = 'turn' AND t.status IN ('dispatched', 'running')),
	       (SELECT COUNT(*) FROM agent_tasks t WHERE t.agent_id = a.id AND t.kind = 'turn' AND t.status = 'queued')
	FROM agents a JOIN runtimes r ON r.id = a.runtime_id`

func scanAgent(scan func(...any) error) (models.Agent, error) {
	var ag models.Agent
	var customArgs string
	var created, updated, customEnv string
	var lastSeen, archived sql.NullString
	if err := scan(&ag.ID, &ag.TeamID, &ag.OwnerID, &ag.Visibility, &ag.RuntimeID, &ag.Name, &ag.Description, &ag.Instructions, &ag.Model,
		&ag.ThinkingLevel, &customArgs, &ag.MaxConcurrentTasks, &created, &updated, &ag.Provider, &lastSeen,
		&archived, &customEnv, &ag.RuntimeName, &ag.DaemonID, &ag.MachineKind, &ag.MachineOS, &ag.RunningTasks, &ag.QueuedTasks); err != nil {
		return models.Agent{}, err
	}
	ag.ArchivedAt = parseTimePtr(archived)
	ag.EnvKeys = envKeys(customEnv)
	ag.CustomArgs = []string{}
	if customArgs != "" {
		_ = json.Unmarshal([]byte(customArgs), &ag.CustomArgs)
		if ag.CustomArgs == nil {
			ag.CustomArgs = []string{}
		}
	}
	ag.CreatedAt = parseTime(created)
	ag.UpdatedAt = parseTime(updated)
	ag.RuntimeStatus = runtimeStatusFor(parseTimePtr(lastSeen))
	switch {
	case ag.ArchivedAt != nil:
		ag.Status = "archived"
	case ag.RuntimeStatus != "online":
		ag.Status = "offline"
	case ag.RunningTasks > 0:
		ag.Status = "working"
	default:
		ag.Status = "idle"
	}
	return ag, nil
}

// ListAgents returns the agents of the team joined with their runtime's
// provider and presence: the agents of the user, or with everyone, the
// agents of every member. Archived agents are included only on request.
func (s *Store) ListAgents(ctx context.Context, teamID, userID string, everyone, includeArchived bool) ([]models.Agent, error) {
	q := agentSelect + ` WHERE a.team_id = ? AND (? OR a.user_id = ?)`
	if !includeArchived {
		q += ` AND a.archived_at IS NULL`
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY a.created_at, a.id`, teamID, everyone, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Agent{}
	for rows.Next() {
		ag, err := scanAgent(rows.Scan)
		if err != nil {
			return nil, err
		}
		out = append(out, ag)
	}
	return out, rows.Err()
}

// GetAgent returns an agent of the team. An agent of another team is not
// found.
func (s *Store) GetAgent(ctx context.Context, teamID, id string) (*models.Agent, error) {
	ag, err := scanAgent(s.db.QueryRowContext(ctx, agentSelect+` WHERE a.team_id = ? AND a.id = ?`, teamID, id).Scan)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &ag, nil
}
