package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/gump/cotask/server/internal/engine"
)

// Pin the channel destination to the input the turn read. Both the queue
// and BotNotices use this decision, even if a binding changes before a sweep.
func (e *engineTx) appendOwnerDelivery(ctx context.Context, task string, ev engine.Event) error {
	p := ev.Payload
	var project string
	var source int64
	var part int
	err := e.tx.QueryRowContext(ctx, `SELECT c.project_id,c.source_seq,c.part
        FROM room_events input
        JOIN tasks t ON t.id=input.task_id
        JOIN channel_parts c ON c.task_id=t.id AND c.project_id=t.project_id
          AND c.source_seq=json_extract(input.payload,'$.sourceSeq')
          AND c.part=COALESCE(json_extract(input.payload,'$.part'),1)
        WHERE input.task_id=? AND input.seq=(
            SELECT max(i.seq) FROM room_events i WHERE i.task_id=input.task_id
            AND i.seq<=? AND i.type='message' AND json_extract(i.payload,'$.by')='user'
            AND json_extract(i.payload,'$.sourceSeq') IS NOT NULL)
          AND c.project_id=COALESCE(json_extract(input.payload,'$.sourceProject'),c.project_id)
          AND c.project_id=COALESCE(?,c.project_id)`, task, p["readSeq"], p["projectId"]).Scan(&project, &source, &part)
	if errors.Is(err, sql.ErrNoRows) {
		return insertRoomEvent(ctx, e.tx, task, ev)
	}
	if err != nil {
		return err
	}
	p["channelSourceSeq"], p["channelPart"] = source, part
	if err := insertRoomEvent(ctx, e.tx, task, ev); err != nil {
		return err
	}
	_, err = e.tx.ExecContext(ctx, `INSERT INTO owner_relays(job_id,project_id,task_id,room_seq)
        SELECT j.id,p.id,j.room_task_id,(SELECT max(seq) FROM room_events WHERE task_id=j.room_task_id)
        FROM projects p JOIN agent_tasks j ON j.agent_id=p.owner_agent_id
        WHERE j.id=? AND j.room_task_id=? AND p.id=? AND p.owner_generation=?`,
		p["jobId"], task, project, p["ownerGeneration"])
	return err
}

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
	var task, project string
	var seq int64
	err = tx.QueryRowContext(ctx, "DELETE FROM owner_relays WHERE job_id=? RETURNING project_id,task_id,room_seq", job).Scan(&project, &task, &seq)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}

	// A delayed post must still belong to this project and its current owner.
	// Discard revoked work so a later grant cannot publish old private text.
	var key, quote, status, text string
	var source int64
	var part int
	err = tx.QueryRowContext(ctx, `SELECT t.identifier,c.source_seq,c.part,
        COALESCE(NULLIF(json_extract(original.payload,'$.text'),''),NULLIF(json_extract(e.payload,'$.text'),''),json_extract(e.payload,'$.files[0].name'),''),
        json_extract(r.payload,'$.status'),json_extract(r.payload,'$.text')
        FROM channel_parts c JOIN tasks t ON t.id=c.task_id AND t.project_id=c.project_id
        JOIN projects p ON p.id=c.project_id AND p.team_id=t.team_id
        JOIN project_events e ON e.project_id=c.project_id AND e.seq=c.source_seq
        JOIN members sender ON sender.team_id=p.team_id AND sender.user_id=json_extract(e.payload,'$.userId')
        JOIN room_events r ON r.task_id=t.id AND r.seq=?
        AND json_extract(r.payload,'$.ownerGeneration')=p.owner_generation
        AND json_extract(r.payload,'$.transferGeneration')=t.transfer_generation
        AND c.source_seq=json_extract(r.payload,'$.channelSourceSeq')
        AND c.part=json_extract(r.payload,'$.channelPart')
        LEFT JOIN room_events original ON original.task_id=t.id AND original.type='message'
        AND json_extract(original.payload,'$.sourceProject')=p.id
        AND json_extract(original.payload,'$.sourceSeq')=c.source_seq AND COALESCE(json_extract(original.payload,'$.part'),1)=c.part
        AND json_extract(original.payload,'$.replyTo') IS NULL
        JOIN agent_tasks j ON j.id=? AND j.room_task_id=t.id AND j.role='owner' AND j.agent_id=p.owner_agent_id
        JOIN agents a ON a.id=j.agent_id AND a.team_id=p.team_id AND a.archived_at IS NULL
        JOIN members m ON m.team_id=p.team_id AND m.user_id=j.user_id
        WHERE c.task_id=? AND j.status!='cancelled' AND c.project_id=?`, seq, job, task, project).Scan(&key, &source, &part, &quote, &status, &text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", tx.Commit()
	}
	if err != nil {
		return "", err
	}
	_, err = appendChannelEvent(ctx, tx, project, engine.Event{Type: engine.ChannelMessage, Payload: map[string]any{
		"by": engine.OwnerRole, "status": status, "text": text, "identifier": key, "sourceSeq": source, "part": part, "replyTo": source, "quote": quote,
	}})
	if err != nil {
		return "", err
	}
	return project, tx.Commit()
}
