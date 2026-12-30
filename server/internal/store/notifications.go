package store

import (
	"context"
	"database/sql"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
)

// The types of a notification.
const (
	NotifyNeedsInput  = "needs_input" // an agent or a workflow waits for a person
	NotifyComment     = "comment"     // a message in the room
	NotifyAssigned    = "assigned"    // the task was assigned to the person
	NotifyCompleted   = "completed"   // the task reached a done state
	NotifyCanceled    = "canceled"    // the task reached a canceled state
	NotifyPullRequest = "pull_request"
	NotifySubtask     = "subtask" // a sub-task reached a terminal state
)

// notice is one notification to send about a task, before it has recipients.
type notice struct {
	typ   string
	actor models.NotificationActor
	text  string
}

// snippet makes a one-line text of at most 200 characters.
func snippet(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 200 {
		return string(r[:199]) + "…"
	}
	return s
}

func payloadString(p map[string]any, key string) string {
	v, _ := p[key].(string)
	return v
}

// noticeFor says which notification an event of a room makes, if any. Only
// what a person should act on or know about makes one, the way Linear
// notifies about comments, assignments, completions and cancellations.
func noticeFor(ctx context.Context, q dbtx, taskID string, ev engine.Event) (notice, bool) {
	p := ev.Payload
	var n notice
	switch ev.Type {
	case engine.EventMessage:
		n.typ, n.text = NotifyComment, snippet(payloadString(p, "text"))
		switch payloadString(p, "status") {
		case engine.OwnerWaiting, engine.OwnerEscalate:
			n.typ = NotifyNeedsInput
		}
	case engine.EventAttention:
		n.typ, n.text = NotifyNeedsInput, snippet(payloadString(p, "reason"))
	case engine.EventInputAsked, engine.EventWorkerQuestionNeedsInput:
		n.typ, n.text = NotifyNeedsInput, snippet(payloadString(p, "text"))
	case engine.EventStateChanged:
		to := payloadString(p, "to")
		if to == "" {
			return n, false
		}
		var status string
		if err := q.QueryRowContext(ctx, `SELECT status FROM tasks WHERE id = ?`, taskID).Scan(&status); err != nil {
			return n, false
		}
		switch models.TaskStatus(status) {
		case models.StatusDone:
			n.typ = NotifyCompleted
		case models.StatusCanceled:
			n.typ = NotifyCanceled
		default:
			return n, false
		}
		n.text = to
	case engine.EventPullRequest:
		action := payloadString(p, "action")
		switch action {
		case "linked", "opened", "merged", "closed":
		default:
			return n, false
		}
		n.typ = NotifyPullRequest
		num, _ := p["number"].(int)
		if f, ok := p["number"].(float64); ok {
			num = int(f)
		}
		title := payloadString(p, "title")
		n.text = action + " pull request"
		if num > 0 {
			n.text += " #" + strconv.Itoa(num)
		}
		if title != "" {
			n.text += ": " + title
		}
		n.text = snippet(n.text)
		n.actor = models.NotificationActor{Kind: "system", Name: "GitHub"}
	case engine.EventSubtask:
		if created, _ := p["created"].(bool); created {
			return n, false
		}
		n.typ = NotifySubtask
		n.text = snippet(strings.TrimSpace(payloadString(p, "identifier") + " " + payloadString(p, "title") + " → " + payloadString(p, "state")))
	default:
		return n, false
	}
	if n.actor.Kind == "" {
		n.actor = eventActor(ctx, q, taskID, p)
	}
	return n, true
}

// eventActor finds who made an event: a person, the agent of a role of the
// room, or the workflow.
func eventActor(ctx context.Context, q dbtx, taskID string, p map[string]any) models.NotificationActor {
	if uid := payloadString(p, "userId"); uid != "" {
		var name, email string
		if err := q.QueryRowContext(ctx, `SELECT name, email FROM users WHERE id = ?`, uid).Scan(&name, &email); err == nil {
			if name == "" {
				name = email
			}
			return models.NotificationActor{Kind: "user", ID: uid, Name: name}
		}
	}
	by := payloadString(p, "by")
	if by == "" || by == "user" {
		return models.NotificationActor{Kind: "system", Name: "Workflow"}
	}
	var agentID string
	// The agent of the latest job of the role in the room.
	err := q.QueryRowContext(ctx,
		`SELECT agent_id FROM agent_tasks WHERE room_task_id = ? AND role = ? ORDER BY created_at DESC LIMIT 1`,
		taskID, by).Scan(&agentID)
	if err != nil {
		// The owner or the bot of the project of the task.
		col := "p.owner_agent_id"
		if by == engine.BotRole {
			col = "p.bot_agent_id"
		}
		var id sql.NullString
		_ = q.QueryRowContext(ctx,
			`SELECT `+col+` FROM tasks t JOIN projects p ON p.id = t.project_id WHERE t.id = ?`, taskID).Scan(&id)
		agentID = id.String
	}
	if agentID != "" {
		var name, provider string
		err := q.QueryRowContext(ctx,
			`SELECT a.name, COALESCE(r.provider, '') FROM agents a LEFT JOIN runtimes r ON r.id = a.runtime_id WHERE a.id = ?`,
			agentID).Scan(&name, &provider)
		if err == nil {
			return models.NotificationActor{Kind: "agent", ID: agentID, Name: name, Provider: provider}
		}
	}
	return models.NotificationActor{Kind: "agent", Name: "Agent"}
}

// subscribers are the members of the team of a task who follow it: its
// creator, its assignee, the people who wrote in its room and the people who
// subscribed, without the people who unsubscribed.
func subscribers(ctx context.Context, q dbtx, taskID string) (teamID string, users []string, err error) {
	rows, err := q.QueryContext(ctx, `
		WITH t AS (SELECT id, team_id, created_by, assignee_id FROM tasks WHERE id = ?1),
		cand(user_id) AS (
			SELECT created_by FROM t WHERE created_by IS NOT NULL
			UNION SELECT assignee_id FROM t WHERE assignee_id IS NOT NULL
			UNION SELECT json_extract(payload, '$.userId') FROM room_events
			       WHERE task_id = ?1 AND type = 'message' AND json_extract(payload, '$.userId') IS NOT NULL
			UNION SELECT user_id FROM task_subscriptions WHERE task_id = ?1 AND subscribed = 1
		)
		SELECT t.team_id, c.user_id FROM cand c
		  JOIN t
		  JOIN members m ON m.team_id = t.team_id AND m.user_id = c.user_id
		 WHERE c.user_id NOT IN (SELECT user_id FROM task_subscriptions WHERE task_id = ?1 AND subscribed = 0)`,
		taskID)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var u string
		if err := rows.Scan(&teamID, &u); err != nil {
			return "", nil, err
		}
		users = append(users, u)
	}
	return teamID, users, rows.Err()
}

// upsertNotification records a notice for one person. New activity on a task
// that the person has a notification for updates it, makes it unread and
// brings it back to the inbox, also from a snooze or a delete.
func upsertNotification(ctx context.Context, q dbtx, teamID, userID, taskID string, n notice, at string) error {
	_, err := q.ExecContext(ctx, `
		INSERT INTO notifications (id, team_id, user_id, task_id, type, actor_kind, actor_id, actor_name, text, created_at, sort_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(user_id, task_id) DO UPDATE SET
			type = excluded.type, actor_kind = excluded.actor_kind, actor_id = excluded.actor_id,
			actor_name = excluded.actor_name, text = excluded.text, created_at = excluded.created_at,
			sort_at = excluded.sort_at, snoozed_until = NULL, read_at = NULL, archived_at = NULL`,
		newID(), teamID, userID, taskID, n.typ, n.actor.Kind, n.actor.ID, n.actor.Name, n.text, at, at)
	return err
}

// notifyRoomEvent sends the notifications of an event of a room. A person
// who acts in a room has seen it: their notification of the task is read.
// It never fails the event: a problem is logged.
func notifyRoomEvent(ctx context.Context, q dbtx, taskID string, ev engine.Event) {
	at := nowStr()
	actorUser := payloadString(ev.Payload, "userId")
	if actorUser != "" {
		if _, err := q.ExecContext(ctx,
			`UPDATE notifications SET read_at = ? WHERE user_id = ? AND task_id = ? AND read_at IS NULL`,
			at, actorUser, taskID); err != nil {
			slog.Warn("notify: read", "task", taskID, "err", err)
		}
	}
	n, ok := noticeFor(ctx, q, taskID, ev)
	if !ok {
		return
	}
	teamID, users, err := subscribers(ctx, q, taskID)
	if err != nil {
		slog.Warn("notify: subscribers", "task", taskID, "err", err)
		return
	}
	for _, u := range users {
		if u == actorUser {
			continue
		}
		if err := upsertNotification(ctx, q, teamID, u, taskID, n, at); err != nil {
			slog.Warn("notify", "task", taskID, "user", u, "err", err)
			continue
		}
		if err := queuePush(ctx, q, teamID, u, taskID, n, at); err != nil {
			slog.Warn("notify: push", "task", taskID, "user", u, "err", err)
		}
	}
}

// NotifyAssigned tells a person that a task was assigned to them. by is the
// actor as engine.Actor.Stamp writes it; nobody is told about their own act.
func (s *Store) NotifyAssigned(ctx context.Context, taskID, assigneeID string, by map[string]any) {
	if assigneeID == "" || (payloadString(by, "by") == "user" && payloadString(by, "userId") == assigneeID) {
		return
	}
	var teamID string
	if err := s.db.QueryRowContext(ctx, `SELECT team_id FROM tasks WHERE id = ?`, taskID).Scan(&teamID); err != nil {
		return
	}
	n := notice{typ: NotifyAssigned, actor: eventActor(ctx, s.db, taskID, by)}
	if err := upsertNotification(ctx, s.db, teamID, assigneeID, taskID, n, nowStr()); err != nil {
		slog.Warn("notify: assigned", "task", taskID, "err", err)
	}
}

const notificationSelect = `
	SELECT n.id, n.task_id, n.type, n.actor_kind, n.actor_id, n.actor_name, COALESCE(u.avatar_url, ''),
	       COALESCE(r.provider, ''), n.text, n.created_at, n.sort_at, n.snoozed_until, n.read_at,
	       t.identifier, t.title, t.status, COALESCE(ps.name, ''), t.priority, t.project_id,
	       COALESCE(tc.status, '')
	  FROM notifications n
	  JOIN tasks t ON t.id = n.task_id
	  LEFT JOIN project_states ps ON ps.id = t.state_id
	  LEFT JOIN task_contexts tc ON tc.task_id = t.id
	  LEFT JOIN users u ON n.actor_kind = 'user' AND u.id = n.actor_id
	  LEFT JOIN agents a ON n.actor_kind = 'agent' AND a.id = n.actor_id
	  LEFT JOIN runtimes r ON r.id = a.runtime_id`

func scanNotification(rows *sql.Rows) (models.Notification, error) {
	var n models.Notification
	var created, sortAt string
	var snoozed, read, project sql.NullString
	var status string
	err := rows.Scan(&n.ID, &n.TaskID, &n.Type, &n.Actor.Kind, &n.Actor.ID, &n.Actor.Name, &n.Actor.AvatarURL,
		&n.Actor.Provider, &n.Text, &created, &sortAt, &snoozed, &read,
		&n.Task.Identifier, &n.Task.Title, &status, &n.Task.State, &n.Task.Priority, &project,
		&n.Task.RoomStatus)
	if err != nil {
		return n, err
	}
	n.Task.ID = n.TaskID
	n.Task.Status = models.TaskStatus(status)
	n.Task.ProjectID = strPtr(project)
	// The same rule as a task: no task context is an idle room, a done task
	// a done one.
	if n.Task.RoomStatus == "" {
		n.Task.RoomStatus = "idle"
	}
	if n.Task.Status == models.StatusDone {
		n.Task.RoomStatus = "done"
	}
	n.CreatedAt = parseTime(created)
	n.SortAt = parseTime(sortAt)
	n.SnoozedUntil = parseTimePtr(snoozed)
	n.ReadAt = parseTimePtr(read)
	return n, nil
}

// ListNotifications returns the inbox of a person in a team, newest first.
// snoozed adds the notifications that are snoozed now.
func (s *Store) ListNotifications(ctx context.Context, teamID, userID string, snoozed bool) ([]models.Notification, error) {
	q := notificationSelect + ` WHERE n.team_id = ? AND n.user_id = ? AND n.archived_at IS NULL`
	args := []any{teamID, userID}
	if !snoozed {
		q += ` AND n.sort_at <= ?`
		args = append(args, nowStr())
	}
	q += ` ORDER BY n.sort_at DESC LIMIT 500`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Notification{}
	now := time.Now()
	for rows.Next() {
		n, err := scanNotification(rows)
		if err != nil {
			return nil, err
		}
		if n.SnoozedUntil != nil && !n.SnoozedUntil.After(now) {
			// The snooze is over: the notification is back.
			n.SnoozedUntil = nil
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// InboxCount is the badge of the inbox.
type InboxCount struct {
	Unread     int `json:"unread"`
	NeedsInput int `json:"needsInput"`
}

// CountUnread counts the unread notifications in the inbox of a person.
func (s *Store) CountUnread(ctx context.Context, teamID, userID string) (InboxCount, error) {
	var c InboxCount
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(SUM(type = 'needs_input'), 0) FROM notifications
		 WHERE team_id = ? AND user_id = ? AND archived_at IS NULL AND read_at IS NULL AND sort_at <= ?`,
		teamID, userID, nowStr()).Scan(&c.Unread, &c.NeedsInput)
	return c, err
}

// notificationAction changes one notification of a person.
func (s *Store) notificationAction(ctx context.Context, teamID, userID, id, set string, args ...any) error {
	all := append(args, id, teamID, userID)
	res, err := s.db.ExecContext(ctx,
		`UPDATE notifications SET `+set+` WHERE id = ? AND team_id = ? AND user_id = ?`, all...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// MarkNotificationRead marks a notification read or unread.
func (s *Store) MarkNotificationRead(ctx context.Context, teamID, userID, id string, read bool) error {
	if read {
		return s.notificationAction(ctx, teamID, userID, id, `read_at = COALESCE(read_at, ?)`, nowStr())
	}
	return s.notificationAction(ctx, teamID, userID, id, `read_at = NULL`)
}

// MarkTaskNotificationRead marks the notification of a task read, when a
// person opens the task.
func (s *Store) MarkTaskNotificationRead(ctx context.Context, teamID, userID, taskID string) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE notifications SET read_at = ? WHERE team_id = ? AND user_id = ? AND task_id = ? AND read_at IS NULL`,
		nowStr(), teamID, userID, taskID)
	return err
}

// ArchiveNotification deletes a notification from the inbox. New activity of
// its task brings it back.
func (s *Store) ArchiveNotification(ctx context.Context, teamID, userID, id string) error {
	now := nowStr()
	return s.notificationAction(ctx, teamID, userID, id, `archived_at = ?, read_at = COALESCE(read_at, ?)`, now, now)
}

// SnoozeNotification hides a notification until a time; then it comes back
// unread. A zero time ends the snooze now.
func (s *Store) SnoozeNotification(ctx context.Context, teamID, userID, id string, until time.Time) error {
	if until.IsZero() || !until.After(time.Now()) {
		now := nowStr()
		return s.notificationAction(ctx, teamID, userID, id,
			`snoozed_until = NULL, sort_at = MAX(created_at, ?), read_at = NULL`, now)
	}
	at := until.UTC().Format(rfc3339)
	return s.notificationAction(ctx, teamID, userID, id, `snoozed_until = ?, sort_at = ?, read_at = NULL`, at, at)
}

// MarkAllNotificationsRead marks the inbox read.
func (s *Store) MarkAllNotificationsRead(ctx context.Context, teamID, userID string) error {
	now := nowStr()
	_, err := s.db.ExecContext(ctx,
		`UPDATE notifications SET read_at = ? WHERE team_id = ? AND user_id = ? AND read_at IS NULL AND archived_at IS NULL AND sort_at <= ?`,
		now, teamID, userID, now)
	return err
}

// ArchiveReadNotifications deletes the read notifications from the inbox.
func (s *Store) ArchiveReadNotifications(ctx context.Context, teamID, userID string) error {
	now := nowStr()
	_, err := s.db.ExecContext(ctx,
		`UPDATE notifications SET archived_at = ? WHERE team_id = ? AND user_id = ? AND read_at IS NOT NULL AND archived_at IS NULL AND sort_at <= ?`,
		now, teamID, userID, now)
	return err
}

// Subscribed reports whether a person follows a task.
func (s *Store) Subscribed(ctx context.Context, taskID, userID string) (bool, error) {
	_, users, err := subscribers(ctx, s.db, taskID)
	if err != nil {
		return false, err
	}
	for _, u := range users {
		if u == userID {
			return true, nil
		}
	}
	return false, nil
}

// SetSubscribed makes a person follow a task or stop following it. Stopping
// also deletes the notification of the task from the inbox.
func (s *Store) SetSubscribed(ctx context.Context, taskID, userID string, on bool) error {
	v := 0
	if on {
		v = 1
	}
	now := nowStr()
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO task_subscriptions (task_id, user_id, subscribed, created_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(task_id, user_id) DO UPDATE SET subscribed = excluded.subscribed`,
		taskID, userID, v, now); err != nil {
		return err
	}
	if !on {
		_, err := s.db.ExecContext(ctx,
			`UPDATE notifications SET archived_at = ?, read_at = COALESCE(read_at, ?) WHERE task_id = ? AND user_id = ? AND archived_at IS NULL`,
			now, now, taskID, userID)
		return err
	}
	return nil
}
