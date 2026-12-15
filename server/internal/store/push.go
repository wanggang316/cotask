package store

import (
	"context"
	"database/sql"
	"encoding/hex"
	"strings"
	"time"
)

// Push notifications on iOS; see docs/plans/ios-push.md. A device registers
// its APNs token. A needs-input notification queues a push in the
// transaction that writes the notification, and the worker of package push
// sends it after the commit.

// The APNs environments of a device token.
const (
	PushDevelopment = "development"
	PushProduction  = "production"
)

// PushDevice is a device that receives the pushes of a person.
type PushDevice struct {
	Token       string
	Environment string
}

// PushJob is a queued push with the devices of its person.
type PushJob struct {
	ID             string
	UserID         string
	TeamID         string
	TaskID         string
	NotificationID string
	Title          string
	Body           string
	Attempts       int
	// Badge is the number of unread notifications of the person in all
	// teams.
	Badge   int
	Devices []PushDevice
}

// NormalizePushToken checks an APNs device token and returns it in lower
// case hex. ErrInvalid when it is not one.
func NormalizePushToken(token string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(token))
	if len(t) < 32 || len(t) > 200 || len(t)%2 != 0 {
		return "", ErrInvalid
	}
	if _, err := hex.DecodeString(t); err != nil {
		return "", ErrInvalid
	}
	return t, nil
}

// RegisterPushDevice registers the APNs token of a device of a person, or
// refreshes it. A token that another person had moves to this one: the last
// sign-in on a device wins.
func (s *Store) RegisterPushDevice(ctx context.Context, userID, token, environment, bundleID string) error {
	t, err := NormalizePushToken(token)
	if err != nil {
		return err
	}
	if environment != PushDevelopment && environment != PushProduction {
		return ErrInvalid
	}
	now := nowStr()
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO push_devices (token, user_id, environment, bundle_id, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(token) DO UPDATE SET
			user_id = excluded.user_id, environment = excluded.environment,
			bundle_id = excluded.bundle_id, updated_at = excluded.updated_at`,
		t, userID, environment, strings.TrimSpace(bundleID), now, now)
	return err
}

// RemovePushDevice removes a device of a person, such as at sign-out. A
// token that is not theirs is left alone.
func (s *Store) RemovePushDevice(ctx context.Context, userID, token string) error {
	t, err := NormalizePushToken(token)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `DELETE FROM push_devices WHERE token = ? AND user_id = ?`, t, userID)
	return err
}

// ForgetPushDevice removes a token that APNs no longer accepts.
func (s *Store) ForgetPushDevice(ctx context.Context, token string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM push_devices WHERE token = ?`, token)
	return err
}

// PushDevices lists the devices of a person.
func (s *Store) PushDevices(ctx context.Context, userID string) ([]PushDevice, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT token, environment FROM push_devices WHERE user_id = ? ORDER BY updated_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PushDevice
	for rows.Next() {
		var d PushDevice
		if err := rows.Scan(&d.Token, &d.Environment); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// PushQueued signals that a transaction which may have queued a push
// committed. The worker also looks at the queue on a timer, so a missed
// signal only delays a push.
func (s *Store) PushQueued() <-chan struct{} { return s.pushKick }

func (s *Store) kickPush() {
	select {
	case s.pushKick <- struct{}{}:
	default:
	}
}

// pushBody is the text of the push of a notice, the way the inbox says it.
func pushBody(n notice) string {
	who := n.actor.Name
	if who == "" {
		who = "Someone"
	}
	if n.text == "" {
		return who + " needs your input"
	}
	return who + " needs your input: " + n.text
}

// queuePush queues the push of a needs-input notification for a person who
// has a device. It runs in the transaction of the notification.
func queuePush(ctx context.Context, q dbtx, teamID, userID, taskID string, n notice, at string) error {
	if n.typ != NotifyNeedsInput {
		return nil
	}
	_, err := q.ExecContext(ctx, `
		INSERT INTO push_outbox (id, user_id, team_id, task_id, notification_id, title, body, next_at, created_at)
		SELECT ?, ?, ?, t.id,
		       COALESCE((SELECT id FROM notifications WHERE user_id = ? AND task_id = t.id), ''),
		       CASE WHEN t.identifier = '' THEN t.title ELSE t.identifier || ' · ' || t.title END,
		       ?, ?, ?
		  FROM tasks t
		 WHERE t.id = ? AND EXISTS (SELECT 1 FROM push_devices WHERE user_id = ?)`,
		newID(), userID, teamID, userID, pushBody(n), at, at, taskID, userID)
	return err
}

// DuePushes returns the queued pushes that are due, oldest first, with the
// devices and the badge of their person.
func (s *Store) DuePushes(ctx context.Context, limit int) ([]PushJob, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, user_id, team_id, task_id, notification_id, title, body, attempts
		  FROM push_outbox WHERE next_at <= ? ORDER BY next_at, id LIMIT ?`, nowStr(), limit)
	if err != nil {
		return nil, err
	}
	var jobs []PushJob
	for rows.Next() {
		var j PushJob
		if err := rows.Scan(&j.ID, &j.UserID, &j.TeamID, &j.TaskID, &j.NotificationID, &j.Title, &j.Body, &j.Attempts); err != nil {
			rows.Close()
			return nil, err
		}
		jobs = append(jobs, j)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// The database has one connection: the rows are closed before the next
	// queries.
	for i := range jobs {
		j := &jobs[i]
		if j.Devices, err = s.PushDevices(ctx, j.UserID); err != nil {
			return nil, err
		}
		err := s.db.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM notifications
			 WHERE user_id = ? AND archived_at IS NULL AND read_at IS NULL AND sort_at <= ?`,
			j.UserID, nowStr()).Scan(&j.Badge)
		if err != nil && err != sql.ErrNoRows {
			return nil, err
		}
	}
	return jobs, nil
}

// FinishPush removes a push from the queue: it was sent, or it is dropped.
func (s *Store) FinishPush(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM push_outbox WHERE id = ?`, id)
	return err
}

// RetryPush keeps a push in the queue for another attempt at a later time.
func (s *Store) RetryPush(ctx context.Context, id string, attempts int, at time.Time) error {
	_, err := s.db.ExecContext(ctx, `UPDATE push_outbox SET attempts = ?, next_at = ? WHERE id = ?`,
		attempts, at.UTC().Format(rfc3339), id)
	return err
}

// ClearPushes drops the queue, when the server has no key to send it.
func (s *Store) ClearPushes(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM push_outbox`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
