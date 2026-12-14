package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/gump/cotask/server/internal/engine"
)

// RelayOwners retries committed deliveries independently of both agent turns.
// An empty task selects all pending work for the periodic sweep.
func (s *Store) RelayOwners(ctx context.Context, task string, publish func(string)) error {
	rows, err := s.db.QueryContext(ctx, `SELECT job_id FROM owner_relays WHERE ?='' OR task_id=? ORDER BY task_id,room_seq`, task, task)
	if err != nil {
		return err
	}
	var jobs []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		jobs = append(jobs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var failures error
	for _, id := range jobs {
		project, err := s.relayOwner(ctx, id)
		if err != nil {
			failures = errors.Join(failures, err)
		} else if project != "" {
			publish(project)
		}
	}
	return failures
}

func (s *Store) relayOwner(ctx context.Context, job string) (string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var task string
	var seq int64
	err = tx.QueryRowContext(ctx, "DELETE FROM owner_relays WHERE job_id=? RETURNING task_id,room_seq", job).Scan(&task, &seq)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}

	// A delayed post must still belong to this project and its current owner.
	// Discard revoked work so a later grant cannot publish old private text.
	var project, key, quote, status, text string
	var source int64
	err = tx.QueryRowContext(ctx, `SELECT p.id,t.identifier,c.source_seq,
        COALESCE(NULLIF(json_extract(e.payload,'$.text'),''),json_extract(e.payload,'$.files[0].name'),''),
 json_extract(r.payload,'$.status'),json_extract(r.payload,'$.text')
        FROM channel_parts c JOIN tasks t ON t.id=c.task_id AND t.project_id=c.project_id
        JOIN projects p ON p.id=c.project_id AND p.team_id=t.team_id
        JOIN project_events e ON e.project_id=c.project_id AND e.seq=c.source_seq
        JOIN members sender ON sender.team_id=p.team_id AND sender.user_id=json_extract(e.payload,'$.userId')
        JOIN room_events r ON r.task_id=t.id AND r.seq=?
        JOIN agent_tasks j ON j.id=? AND j.room_task_id=t.id AND j.role='owner' AND j.agent_id=p.owner_agent_id
        JOIN agents a ON a.id=j.agent_id AND a.team_id=p.team_id AND a.archived_at IS NULL
        JOIN members m ON m.team_id=p.team_id AND m.user_id=j.user_id
        WHERE c.task_id=? AND j.status!='cancelled'`, seq, job, task).Scan(&project, &key, &source, &quote, &status, &text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", tx.Commit()
	}
	if err != nil {
		return "", err
	}
	_, err = appendChannelEvent(ctx, tx, project, engine.Event{Type: engine.ChannelMessage, Payload: map[string]any{
		"by": engine.OwnerRole, "status": status, "text": text, "identifier": key, "sourceSeq": source, "replyTo": source, "quote": quote,
	}})
	if err != nil {
		return "", err
	}
	return project, tx.Commit()
}
