package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
)

func (e *engineTx) BotPartialOutput(ctx context.Context, projectID, jobID string) (string, error) {
	msgs, err := botTurnMessages(ctx, e.tx, projectID, jobID)
	if err != nil {
		return "", err
	}
	var text []string
	for _, line := range models.BotOutputLines(msgs) {
		text = append(text, line.Text)
	}
	return strings.Join(text, "\n\n"), nil
}

// BotTx runs fn in one transaction. It implements engine.BotStore. As for
// EngineTx, fn must use only the BotTx it receives.
func (s *Store) BotTx(ctx context.Context, fn func(engine.BotTx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := fn(&engineTx{tx: tx}); err != nil {
		return err
	}
	return tx.Commit()
}

func (e *engineTx) BotProject(ctx context.Context, projectID string) (*engine.BotProject, error) {
	var p engine.BotProject
	var bot, since, owner sql.NullString
	err := e.tx.QueryRowContext(ctx,
		`SELECT id, team_id, key, name, description, bot_agent_id, bot_since, owner_agent_id, owner_may_merge
		   FROM projects WHERE id = ?`, projectID).
		Scan(&p.ID, &p.TeamID, &p.Key, &p.Name, &p.Description, &bot, &since, &owner, &p.OwnerMayMerge)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, engine.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	p.BotAgentID, p.OwnerAgentID = bot.String, owner.String
	if since.Valid {
		p.BotSince = parseTime(since.String)
	}
	return &p, nil
}

func (e *engineTx) BotState(ctx context.Context, projectID string) (*engine.BotState, error) {
	return botState(ctx, e.tx, projectID)
}

func botState(ctx context.Context, q dbtx, projectID string) (*engine.BotState, error) {
	var state string
	err := q.QueryRowContext(ctx, `SELECT state FROM project_bots WHERE project_id = ?`, projectID).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var st engine.BotState
	if err := json.Unmarshal([]byte(state), &st); err != nil {
		return nil, fmt.Errorf("bot of project %s: %w", projectID, err)
	}
	return &st, nil
}

func (e *engineTx) SaveBotState(ctx context.Context, projectID string, st *engine.BotState) error {
	state, err := json.Marshal(st)
	if err != nil {
		return err
	}
	_, err = e.tx.ExecContext(ctx,
		`INSERT INTO project_bots (project_id, state, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(project_id) DO UPDATE SET state = excluded.state, updated_at = excluded.updated_at`,
		projectID, string(state), nowStr())
	return err
}

func (e *engineTx) ChannelAfter(ctx context.Context, projectID string, seq int64) ([]engine.ChannelEvent, error) {
	rows, err := e.tx.QueryContext(ctx,
		`SELECT e.seq, e.type, e.payload, e.created_at, COALESCE(NULLIF(u.name, ''), u.email, '')
		   FROM project_events e LEFT JOIN users u ON u.id = json_extract(e.payload, '$.userId')
		  WHERE e.project_id = ? AND e.seq > ?
            AND NOT (e.type='message' AND json_extract(e.payload,'$.sourceSeq') IS NOT NULL)
            ORDER BY e.seq`, projectID, seq)
	if err != nil {
		return nil, err
	}
	var out []engine.ChannelEvent
	for rows.Next() {
		var ev engine.ChannelEvent
		var payload, created string
		if err := rows.Scan(&ev.Seq, &ev.Type, &payload, &created, &ev.Author); err != nil {
			rows.Close()
			return nil, err
		}
		ev.Payload = map[string]any{}
		_ = json.Unmarshal([]byte(payload), &ev.Payload)
		ev.At = parseTime(created)
		out = append(out, ev)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].Type == engine.ChannelMessage && out[i].Payload["by"] == "user" {
			routed, err := channelSourceFullyRouted(ctx, e.tx, projectID, out[i])
			if err != nil {
				return nil, err
			}
			out[i].HandedOff = routed
		}
	}
	return out, nil
}

// channelSourceFullyRouted returns true when every part of a channel message
// has a non-failed route and only punctuation or whitespace remains unrouted.
func channelSourceFullyRouted(ctx context.Context, tx *sql.Tx, projectID string, ev engine.ChannelEvent) (bool, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT handling, source_text FROM channel_parts WHERE project_id = ? AND source_seq = ? ORDER BY part`,
		projectID, ev.Seq)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	remaining, _ := ev.Payload["text"].(string)
	count := 0
	for rows.Next() {
		var handling, excerpt string
		if err := rows.Scan(&handling, &excerpt); err != nil {
			return false, err
		}
		count++
		if handling == "failed" {
			return false, nil
		}
		offset := strings.Index(remaining, excerpt)
		if offset < 0 {
			return false, nil
		}
		if hasWordChar(remaining[:offset]) {
			return false, nil
		}
		remaining = remaining[offset+len(excerpt):]
	}
	if err := rows.Err(); err != nil || count == 0 {
		return false, err
	}
	return !hasWordChar(remaining), nil
}

func hasWordChar(s string) bool {
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

func (e *engineTx) AppendChannel(ctx context.Context, projectID string, ev engine.Event) error {
	_, err := appendChannelEvent(ctx, e.tx, projectID, ev)
	return err
}

func appendChannelEvent(ctx context.Context, q dbtx, projectID string, ev engine.Event) (int64, error) {
	payload := ev.Payload
	if payload == nil {
		payload = map[string]any{}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}
	var seq int64
	err = q.QueryRowContext(ctx,
		`INSERT INTO project_events (project_id, seq, type, payload, created_at)
		 VALUES (?, (SELECT COALESCE(MAX(seq), 0) + 1 FROM project_events WHERE project_id = ?), ?, ?, ?)
		 RETURNING seq`,
		projectID, projectID, ev.Type, string(body), nowStr()).Scan(&seq)
	return seq, err
}

// BotNotices finds the events of the tasks of the project after since that
// the bot must know: the owner of a task needs a person, and a task that the
// bot created ended.
func (e *engineTx) BotNotices(ctx context.Context, projectID string, since time.Time) ([]string, time.Time, error) {
	// RFC 3339 with nanoseconds does not sort as text; the second is a lower
	// bound that does, and the exact time is checked below.
	from := since.UTC().Format("2006-01-02T15:04:05")
	// Older deliveries have no project stamp. If the issue has a receipt,
	// never replay an unscoped escalation in a different project.
	type notice struct {
		at   time.Time
		text string
	}
	var found []notice
	rows, err := e.tx.QueryContext(ctx,
		`SELECT t.identifier, t.title, e.type, e.payload, e.created_at
		   FROM room_events e JOIN tasks t ON t.id = e.task_id
		  WHERE t.project_id = ? AND e.created_at >= ?
		    AND COALESCE(json_extract(e.payload, '$.projectId'), t.project_id) = t.project_id
		    AND COALESCE(json_extract(e.payload, '$.transferGeneration'), 0) = t.transfer_generation
		    AND COALESCE(json_extract(e.payload, '$.ownerGeneration'), 0) =
		        (SELECT owner_generation FROM projects WHERE id=t.project_id)
		    AND ((e.type = 'message' AND json_extract(e.payload, '$.by') = 'owner'
		          AND json_extract(e.payload, '$.status') = 'escalate'
		          AND json_extract(e.payload, '$.channelSourceSeq') IS NULL
		          AND (json_extract(e.payload, '$.projectId') IS NOT NULL OR
		               NOT EXISTS (SELECT 1 FROM channel_parts c WHERE c.task_id=t.id)))
		      OR (e.type = 'attention' AND json_extract(e.payload, '$.kind') = 'owner'))
		  ORDER BY e.created_at`, projectID, from)
	if err != nil {
		return nil, since, err
	}
	for rows.Next() {
		var ident, title, typ, payload, created string
		if err := rows.Scan(&ident, &title, &typ, &payload, &created); err != nil {
			rows.Close()
			return nil, since, err
		}
		at := parseTime(created)
		if !at.After(since) {
			continue
		}
		var p struct{ Text, Reason string }
		_ = json.Unmarshal([]byte(payload), &p)
		text := fmt.Sprintf("The owner of %s (%s) needs a person: %s", ident, title, firstLineOf(p.Text))
		if typ == "attention" {
			text = fmt.Sprintf("The owner of %s (%s) could not work: %s", ident, title, firstLineOf(p.Reason))
		}
		found = append(found, notice{at, text})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, since, err
	}

	rows, err = e.tx.QueryContext(ctx,
		`SELECT t.identifier, t.title, COALESCE(ps.name, t.status), t.completed_at
		   FROM tasks t LEFT JOIN project_states ps ON ps.id = t.state_id
		  WHERE t.project_id = ? AND t.via_bot = 1 AND t.status IN ('done', 'canceled')
		    AND t.completed_at >= ?`, projectID, from)
	if err != nil {
		return nil, since, err
	}
	for rows.Next() {
		var ident, title, state, completed string
		if err := rows.Scan(&ident, &title, &state, &completed); err != nil {
			rows.Close()
			return nil, since, err
		}
		at := parseTime(completed)
		if !at.After(since) {
			continue
		}
		found = append(found, notice{at, fmt.Sprintf("The task %s (%s) that you created is now %s.", ident, title, state)})
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, since, err
	}

	sort.SliceStable(found, func(i, j int) bool { return found[i].at.Before(found[j].at) })
	until := since
	var texts []string
	for _, n := range found {
		texts = append(texts, n.text)
		if n.at.After(until) {
			until = n.at
		}
	}
	return texts, until, nil
}

func firstLineOf(s string) string {
	for i, r := range s {
		if r == '\n' {
			return s[:i]
		}
	}
	return s
}

func (e *engineTx) OpenTasks(ctx context.Context, projectID string, limit int) ([]engine.BotTask, int, error) {
	var total int
	if err := e.tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM tasks WHERE project_id = ? AND status NOT IN ('done', 'canceled')`, projectID).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := e.tx.QueryContext(ctx,
		`SELECT t.identifier, t.title, COALESCE(ps.name, t.status), t.priority,
		        COALESCE(NULLIF(u.name, ''), u.email, ''), COALESCE(tc.status, '')
		   FROM tasks t
		   LEFT JOIN project_states ps ON ps.id = t.state_id
		   LEFT JOIN users u ON u.id = t.assignee_id
		   LEFT JOIN task_contexts tc ON tc.task_id = t.id
		  WHERE t.project_id = ? AND t.status NOT IN ('done', 'canceled')
		  ORDER BY CASE t.priority WHEN 0 THEN 5 ELSE 5 - t.priority END, t.number
		  LIMIT ?`, projectID, limit)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []engine.BotTask
	for rows.Next() {
		var t engine.BotTask
		if err := rows.Scan(&t.Identifier, &t.Title, &t.State, &t.Priority, &t.Assignee, &t.RoomStatus); err != nil {
			return nil, 0, err
		}
		out = append(out, t)
	}
	return out, total, rows.Err()
}

func (e *engineTx) TeamSkill(ctx context.Context, teamID, slug string) (*engine.Skill, error) {
	sk, err := getSkill(ctx, e.tx, teamID, slug)
	if errors.Is(err, ErrNotFound) {
		return nil, engine.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &engine.Skill{ID: sk.ID, Name: sk.Name, Content: sk.Content}, nil
}

// EnqueueBot adds a turn of the bot to the queue of the runtime of its agent.
func (e *engineTx) EnqueueBot(ctx context.Context, spec engine.BotJobSpec) (string, error) {
	var runtimeID, userID string
	err := e.tx.QueryRowContext(ctx,
		`SELECT runtime_id, user_id FROM agents WHERE id = ?`, spec.AgentID).Scan(&runtimeID, &userID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("the bot agent %s: %w", spec.AgentID, engine.ErrNotFound)
	}
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(jobPayload{Env: spec.Env})
	if err != nil {
		return "", err
	}
	id := newID()
	_, err = e.tx.ExecContext(ctx,
		`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, prior_session_id, work_dir,
		                          kind, project_id, requester_id, role, token, payload, created_at)
		 VALUES (?, ?, ?, ?, 'queued', ?, ?, ?, 'turn', ?, ?, ?, ?, ?, ?)`,
		id, userID, spec.AgentID, runtimeID, spec.Prompt, nullIfEmpty(spec.PriorSessionID), nullIfEmpty(spec.WorkDir),
		spec.ProjectID, nullIfEmpty(spec.RequesterID), engine.BotRole, spec.Token, string(payload), nowStr())
	return id, err
}

func (e *engineTx) BotProjectIDs(ctx context.Context) ([]string, error) {
	rows, err := e.tx.QueryContext(ctx,
		`SELECT id FROM projects WHERE bot_agent_id IS NOT NULL
		 UNION SELECT project_id FROM project_bots WHERE json_extract(state, '$.jobId') IS NOT NULL`)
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

// ── Channel, outside the engine ─────────────────────────────────────────────

// ListChannelEvents returns the events of the channel of a project after
// seq, oldest first.
func (s *Store) ListChannelEvents(ctx context.Context, projectID string, after int64, limit int) ([]models.ChannelEvent, error) {
	wholeChannel := after == 0 && limit == 0
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	// The newest events when the client asks for the whole channel.
	q := `SELECT seq, type, payload, created_at, author FROM (
	        SELECT e.seq, e.type, e.payload, e.created_at, COALESCE(NULLIF(u.name, ''), u.email, '') AS author
	          FROM project_events e LEFT JOIN users u ON u.id = json_extract(e.payload, '$.userId')
	         WHERE e.project_id = ? AND e.seq > ? ORDER BY e.seq DESC LIMIT ?) ORDER BY seq`
	// Keep unresolved messages actionable. A recent action also needs its
	// source so the sender can see the result immediately after selection.
	if wholeChannel {
		q = `WITH recent AS (
 SELECT seq,type,payload FROM project_events WHERE project_id=?1 AND seq>?2 ORDER BY seq DESC LIMIT ?3
 ), visible AS (
 SELECT seq FROM recent
 UNION SELECT source_seq FROM channel_parts WHERE project_id=?1 AND handling IN ('pending','failed')
 UNION SELECT json_extract(payload,'$.sourceSeq') FROM recent WHERE type='action'
 )
 SELECT e.seq,e.type,e.payload,e.created_at,COALESCE(NULLIF(u.name,''),u.email,'')
 FROM project_events e LEFT JOIN users u ON u.id=json_extract(e.payload,'$.userId')
 WHERE e.project_id=?1 AND e.seq IN (SELECT seq FROM visible) ORDER BY e.seq`
	} else if after > 0 {
		q = `SELECT e.seq, e.type, e.payload, e.created_at, COALESCE(NULLIF(u.name, ''), u.email, '')
	           FROM project_events e LEFT JOIN users u ON u.id = json_extract(e.payload, '$.userId')
	          WHERE e.project_id = ? AND e.seq > ? ORDER BY e.seq LIMIT ?`
	}
	rows, err := s.db.QueryContext(ctx, q, projectID, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.ChannelEvent{}
	for rows.Next() {
		var ev models.ChannelEvent
		var payload, created string
		if err := rows.Scan(&ev.Seq, &ev.Type, &payload, &created, &ev.Author); err != nil {
			return nil, err
		}
		ev.Payload = json.RawMessage(payload)
		ev.CreatedAt = parseTime(created)
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, s.attachChannelParts(ctx, projectID, out)
}

// AppendChannelEvent writes an event in the channel of a project without
// waking the bot: a record of what the bot did.
func (s *Store) AppendChannelEvent(ctx context.Context, projectID string, ev engine.Event) (int64, error) {
	return appendChannelEvent(ctx, s.db, projectID, ev)
}

// ChannelProposal is a change of the settings that the bot proposed.
type ChannelProposal struct {
	Seq         int64
	Method      string
	Path        string
	Body        json.RawMessage
	Summary     string
	Status      string // pending | applied | dismissed
	RequesterID string
}

// GetChannelProposal returns a proposal of the channel of a project.
func (s *Store) GetChannelProposal(ctx context.Context, projectID string, seq int64) (*ChannelProposal, error) {
	var payload string
	err := s.db.QueryRowContext(ctx,
		`SELECT payload FROM project_events WHERE project_id = ? AND seq = ? AND type = ?`,
		projectID, seq, engine.ChannelProposal).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var p struct {
		Method, Path, Summary, Status, RequesterID string
		Body                                       json.RawMessage
	}
	if err := json.Unmarshal([]byte(payload), &p); err != nil {
		return nil, err
	}
	return &ChannelProposal{Seq: seq, Method: p.Method, Path: p.Path, Body: p.Body, Summary: p.Summary,
		Status: p.Status, RequesterID: p.RequesterID}, nil
}

// DecideChannelProposal marks a pending proposal applied or dismissed by a
// person. It returns ErrConflict when the proposal is decided already.
func (s *Store) DecideChannelProposal(ctx context.Context, projectID string, seq int64, status, userID, result string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE project_events
		    SET payload = json_set(payload, '$.status', ?, '$.userId', ?, '$.result', ?, '$.decidedAt', ?)
		  WHERE project_id = ? AND seq = ? AND type = ? AND json_extract(payload, '$.status') = 'pending'`,
		status, userID, result, nowStr(), projectID, seq, engine.ChannelProposal)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("%w: the proposal is decided already", ErrConflict)
	}
	return nil
}

// GetBotState returns the state of the bot of a project, or nil.
func (s *Store) GetBotState(ctx context.Context, projectID string) (*engine.BotState, error) {
	return botState(ctx, s.db, projectID)
}

// botStatus is the status of the bot of a project from the stored state, or
// "" when the project has no bot and no turn of a bot runs.
func botStatus(hasBot bool, state sql.NullString) string {
	var st *engine.BotState
	if state.Valid {
		st = &engine.BotState{}
		if err := json.Unmarshal([]byte(state.String), st); err != nil {
			st = nil
		}
	}
	if !hasBot && !st.Working() {
		return ""
	}
	return st.Status()
}

// BotStatusOf returns the team of a project and the status of its bot.
func (s *Store) BotStatusOf(ctx context.Context, projectID string) (teamID, status string, err error) {
	var bot, state sql.NullString
	err = s.db.QueryRowContext(ctx,
		`SELECT p.team_id, p.bot_agent_id, b.state
		   FROM projects p LEFT JOIN project_bots b ON b.project_id = p.id
		  WHERE p.id = ?`, projectID).Scan(&teamID, &bot, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", err
	}
	return teamID, botStatus(bot.Valid, state), nil
}

// BotTurn is the turn of the bot of a token.
type BotTurn struct {
	JobID       string
	ProjectID   string
	TeamID      string
	RequesterID string
	Active      bool
}

// BotTurnOf returns the turn of the bot that a turn token names, or nil when
// the token is not one of a turn of a bot.
func (s *Store) BotTurnOf(ctx context.Context, token string) (*BotTurn, error) {
	if token == "" {
		return nil, nil
	}
	var t BotTurn
	var requester sql.NullString
	var status string
	err := s.db.QueryRowContext(ctx,
		`SELECT j.id, j.project_id, p.team_id, j.requester_id, j.status
		   FROM agent_tasks j JOIN projects p ON p.id = j.project_id
		  WHERE j.token = ? AND j.role = ?`, token, engine.BotRole).
		Scan(&t.JobID, &t.ProjectID, &t.TeamID, &requester, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	t.RequesterID = requester.String
	t.Active = status == "queued" || status == "dispatched" || status == "running"
	return &t, nil
}

// BotJobProject returns the project of a job of the daemon of a user when the
// job is a turn of a bot, else "". It returns ErrNotFound for a job of
// another user.
func (s *Store) BotJobProject(ctx context.Context, userID, jobID string) (string, error) {
	var project, role sql.NullString
	err := s.db.QueryRowContext(ctx,
		`SELECT project_id, role FROM agent_tasks WHERE id = ? AND user_id = ?`, jobID, userID).Scan(&project, &role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil || role.String != engine.BotRole {
		return "", err
	}
	return project.String, nil
}

// TaskProject returns the project of a task, or "".
func (s *Store) TaskProject(ctx context.Context, taskID string) (string, error) {
	var p sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT project_id FROM tasks WHERE id = ?`, taskID).Scan(&p)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return p.String, err
}

// MarkTaskViaBot records that the bot created a task.
func (s *Store) MarkTaskViaBot(ctx context.Context, taskID string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE tasks SET via_bot = 1 WHERE id = ?`, taskID)
	return err
}

// StateProject returns the project of a state, or ErrNotFound.
func (s *Store) StateProject(ctx context.Context, stateID string) (string, error) {
	var p string
	err := s.db.QueryRowContext(ctx, `SELECT project_id FROM project_states WHERE id = ?`, stateID).Scan(&p)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return p, err
}

// Find the original message even after it leaves the latest page of the channel.
func channelReceipt(ctx context.Context, q dbtx, projectID, userID, clientID string) (*models.ChannelEvent, error) {
	var ev models.ChannelEvent
	var payload, created string
	err := q.QueryRowContext(ctx, `SELECT seq, type, payload, created_at FROM project_events
		WHERE project_id = ? AND type = 'message' AND json_extract(payload, '$.userId') = ?
		AND json_extract(payload, '$.clientId') = ?`, projectID, userID, clientID).Scan(&ev.Seq, &ev.Type, &payload, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ev.Payload = json.RawMessage(payload)
	ev.CreatedAt = parseTime(created)
	return &ev, nil
}

func (s *Store) ChannelReceipt(ctx context.Context, projectID, userID, clientID string) (*models.ChannelEvent, error) {
	return channelReceipt(ctx, s.db, projectID, userID, clientID)
}

func (e *engineTx) HasChannelMessage(ctx context.Context, projectID, userID, clientID string) (bool, error) {
	ev, err := channelReceipt(ctx, e.tx, projectID, userID, clientID)
	return ev != nil, err
}
