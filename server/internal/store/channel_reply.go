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
func (s *Store) ReplyChannel(ctx context.Context, project, user string, target int64, requested int, message engine.Event) (string, error) {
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
		if prior, err := channelReceipt(ctx, tx, project, "", user, client); err != nil || prior != nil {
			return "", err
		}
	}
	var source int64
	var quote string
	var part int
	var bound, task, key sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(json_extract(payload,'$.sourceSeq'),seq),
        COALESCE(NULLIF(json_extract(payload,'$.text'),''),json_extract(payload,'$.files[0].name'),''),
        COALESCE(json_extract(payload,'$.part'),0)
        FROM project_events WHERE project_id=? AND chat_id IS NULL AND seq=? AND type='message'
        AND json_extract(payload,'$.by') IN ('user','owner')`, project, target).Scan(&source, &quote, &part)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrInvalid
	}
	if err != nil {
		return "", err
	}
	// An owner question or nested reply pins its part. A split source
	// requires an explicit choice. Never guess from the order of bindings.
	if requested < 0 || (part != 0 && requested != 0 && requested != part) {
		return "", ErrInvalid
	}
	if part == 0 {
		part = requested
	}
	rows, err := tx.QueryContext(ctx, `SELECT c.part,c.task_id,t.id,t.identifier
        FROM channel_parts c LEFT JOIN tasks t ON t.id=c.task_id AND t.project_id=c.project_id
        WHERE c.project_id=? AND c.source_seq=? AND (?=0 OR c.part=?)`, project, source, part, part)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	unselected := part == 0
	found := false
	for rows.Next() {
		if found {
			return "", ErrInvalid
		}
		if err := rows.Scan(&part, &bound, &task, &key); err != nil {
			return "", err
		}
		found = true
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	// Older clients omit the part. A lone later part can arrive first.
	if unselected && part > 1 {
		return "", ErrInvalid
	}
	if !found && part > 1 && source == target {
		return "", ErrInvalid
	}
	if part == 0 {
		part = 1
	}
	if bound.Valid && !task.Valid {
		return "", ErrForbidden
	}
	p := message.Payload
	p["sourceProject"] = project
	p["replyTo"], p["sourceSeq"], p["quote"], p["part"] = target, source, quote, part
	if task.Valid {
		p["identifier"] = key.String
	}
	if _, err = appendChannelEvent(ctx, tx, project, message); err != nil {
		return "", err
	}
	if task.Valid {
		if err = insertRoomEvent(ctx, tx, task.String, message); err != nil {
			return "", err
		}
	}
	return task.String, tx.Commit()
}

// The first binding and its pending replies commit together. Replaying a
// handoff returns the existing task and cannot copy these replies again.
func appendChannelSource(ctx context.Context, tx dbtx, task string, source int64, ev engine.Event) error {
	var project string
	err := tx.QueryRowContext(ctx, `SELECT t.project_id FROM tasks t JOIN members m ON m.team_id=t.team_id
        JOIN project_events e ON e.project_id=t.project_id AND e.chat_id IS NULL AND e.seq=?
        WHERE t.id=? AND m.user_id=json_extract(e.payload,'$.userId')
        AND json_extract(e.payload,'$.replyTo') IS NULL`, source, task).Scan(&project)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrInvalidState
	}
	if err != nil {
		return err
	}
	ev.Payload["sourceProject"] = project
	if err := insertRoomEvent(ctx, tx, task, ev); err != nil {
		return err
	}
	part, _ := ev.Payload["part"].(int)
	rows, err := tx.QueryContext(ctx, `SELECT e.payload FROM project_events e
        JOIN projects p ON p.id=e.project_id
        JOIN members m ON m.team_id=p.team_id AND m.user_id=json_extract(e.payload,'$.userId')
        WHERE e.project_id=? AND e.chat_id IS NULL AND e.seq>? AND e.type='message' AND json_extract(e.payload,'$.by')='user'
        AND json_extract(e.payload,'$.sourceSeq')=? AND COALESCE(json_extract(e.payload,'$.part'),1)=? ORDER BY e.seq`, project, source, source, max(part, 1))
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
		if err := insertRoomEvent(ctx, tx, task, engine.Event{Type: engine.EventMessage, Payload: p}); err != nil {
			return err
		}
	}
	return rows.Err()
}
