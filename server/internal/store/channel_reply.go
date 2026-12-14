package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/gump/cotask/server/internal/engine"
)

// ReplyChannel resolves a quote inside the receipt transaction. A reply to
// another reply inherits the original receipt, even before handoff.
func (s *Store) ReplyChannel(ctx context.Context, project, user string, target int64, message engine.Event) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	// Membership can change between HTTP authorization and this transaction.
	var allowed bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (
        SELECT 1 FROM projects p JOIN members m ON m.team_id = p.team_id
        WHERE p.id = ? AND m.user_id = ?
    )`, project, user).Scan(&allowed); err != nil {
		return "", err
	}
	if !allowed {
		return "", ErrForbidden
	}
	if client, _ := message.Payload["clientId"].(string); client != "" {
		if prior, err := channelReceipt(ctx, tx, project, user, client); err != nil || prior != nil {
			return "", err
		}
	}
	var source int64
	var quote string
	var bound, task, key sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(json_extract(e.payload,'$.sourceSeq'),e.seq),
        COALESCE(NULLIF(json_extract(e.payload,'$.text'),''),json_extract(e.payload,'$.files[0].name'),''),c.task_id,t.id,t.identifier
        FROM project_events e
        LEFT JOIN channel_parts c ON c.project_id=e.project_id AND c.source_seq=COALESCE(json_extract(e.payload,'$.sourceSeq'),e.seq) AND c.part=?
        LEFT JOIN tasks t ON t.id=c.task_id AND t.project_id=c.project_id
        WHERE e.project_id=? AND e.seq=? AND e.type='message' AND json_extract(e.payload,'$.by') IN ('user','owner')`, firstPart, project, target).Scan(&source, &quote, &bound, &task, &key)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrInvalid
	}
	if err != nil {
		return "", err
	}
	if bound.Valid && !task.Valid {
		return "", ErrForbidden
	}
	p := message.Payload
	p["replyTo"], p["sourceSeq"], p["quote"] = target, source, quote
	if task.Valid {
		p["identifier"] = key.String
	}
	if _, err = appendChannelEvent(ctx, tx, project, message); err != nil {
		return "", err
	}
	if task.Valid {
		if err = appendRoomEvent(ctx, tx, task.String, message); err != nil {
			return "", err
		}
	}
	return task.String, tx.Commit()
}

// The first binding and its pending replies commit together. Replaying a
// handoff returns the existing task and cannot copy these replies again.
func appendPendingReplies(ctx context.Context, tx *sql.Tx, project string, source int64, task string) error {
	rows, err := tx.QueryContext(ctx, `SELECT e.payload FROM project_events e
        JOIN projects p ON p.id=e.project_id
        JOIN members m ON m.team_id=p.team_id AND m.user_id=json_extract(e.payload,'$.userId')
        WHERE e.project_id=? AND e.seq>? AND e.type='message' AND json_extract(e.payload,'$.by')='user'
        AND json_extract(e.payload,'$.sourceSeq')=? ORDER BY e.seq`, project, source, source)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		var p map[string]any
		if err := json.Unmarshal([]byte(raw), &p); err != nil {
			return err
		}
		if err := appendRoomEvent(ctx, tx, task, engine.Event{Type: engine.EventMessage, Payload: p}); err != nil {
			return err
		}
	}
	return rows.Err()
}
