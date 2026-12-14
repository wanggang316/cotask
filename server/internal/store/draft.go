package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/gump/cotask/server/internal/engine"
)

// One problem per receipt for now. The server owns the part number so a
// repeated bot turn cannot accidentally create a new part.
const firstPart = 1

func prepareDraft(ctx context.Context, tx *sql.Tx, in *TaskInput) (string, error) {
	project := *in.ProjectID
	var state string
	err := tx.QueryRowContext(ctx, `
        SELECT s.id FROM project_states s JOIN projects p ON p.id=s.project_id
        WHERE p.id=? AND p.owner_agent_id IS NOT NULL AND s.name='Draft' COLLATE BINARY
          AND s.category='backlog' AND s.handler IN ('','owner')`, project).Scan(&state)
	if errors.Is(err, sql.ErrNoRows) {
		if in.SourceSeq == 0 {
			return "", nil
		}
		return "", fmt.Errorf("%w: draft intake needs a Draft state and an owner", ErrInvalidState)
	}
	if err != nil {
		return "", err
	}
	if in.SourceSeq == 0 {
		return "", fmt.Errorf("%w: use --source-seq to hand new problems to the owner", ErrForbidden)
	}
	var existing string
	err = tx.QueryRowContext(ctx, `
        SELECT task_id FROM channel_parts WHERE project_id=? AND source_seq=? AND part=?`, project, in.SourceSeq, firstPart).Scan(&existing)
	if !errors.Is(err, sql.ErrNoRows) {
		return existing, err
	}
	err = tx.QueryRowContext(ctx, `
        SELECT json_extract(payload,'$.userId'), COALESCE(json_extract(payload,'$.text'),'')
        FROM project_events WHERE project_id=? AND seq=? AND type='message'
          AND json_extract(payload,'$.by')='user'`, project, in.SourceSeq).Scan(&in.CreatedBy, &in.Description)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: expected a channel message from a person", ErrInvalidState)
	}
	in.StateID = &state
	return "", err
}

func recordDraft(ctx context.Context, tx *sql.Tx, in TaskInput, id, key string) error {
	project := *in.ProjectID
	if _, err := tx.ExecContext(ctx, `INSERT INTO channel_parts(project_id,source_seq,part,task_id,handling) VALUES(?,?,?,?,'handed_off')`, project, in.SourceSeq, firstPart, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE tasks SET via_bot=1 WHERE id=?", id); err != nil {
		return err
	}
	var raw string
	if err := tx.QueryRowContext(ctx, "SELECT payload FROM project_events WHERE project_id=? AND seq=?", project, in.SourceSeq).Scan(&raw); err != nil {
		return err
	}
	var message map[string]any
	if err := json.Unmarshal([]byte(raw), &message); err != nil {
		return err
	}
	message["sourceSeq"] = in.SourceSeq
	if err := appendRoomEvent(ctx, tx, id, engine.Event{Type: engine.EventMessage, Payload: message}); err != nil {
		return err
	}
	queued, err := engine.QueueDraftOwner(ctx, &engineTx{tx: tx}, id)
	if err != nil {
		return err
	}
	if !queued {
		return fmt.Errorf("%w: the owner is unavailable. Restore or replace the owner and retry the same source message", ErrConflict)
	}
	_, err = appendChannelEvent(ctx, tx, project, engine.Event{Type: engine.ChannelAction, Payload: map[string]any{
		"action": "handoff", "identifier": key, "sourceSeq": in.SourceSeq, "part": firstPart, "userId": in.CreatedBy,
		"text": fmt.Sprintf("Handed %s to the owner for clarification (Draft)", key),
	}})
	return err
}

// checkDraftMove runs after state resolution, in the task update transaction.
// A status patch must follow the same rules as a move by state ID.
func checkDraftMove(ctx context.Context, tx *sql.Tx, id, actor string, fields map[string]any) error {
	if _, projectChange := fields["project_id"]; !projectChange && fields["state_id"] == nil && fields["status"] == nil {
		return nil
	}
	var project, handling, current, description, original string
	err := tx.QueryRowContext(ctx, `SELECT c.project_id, c.handling, COALESCE(t.state_id,''), t.description, COALESCE(json_extract(e.payload,'$.text'),'')
        FROM channel_parts c JOIN tasks t ON t.id=c.task_id
        JOIN project_events e ON e.project_id=c.project_id AND e.seq=c.source_seq
        WHERE c.task_id=? AND c.handling != 'started'`, id).Scan(&project, &handling, &current, &description, &original)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if next, ok := fields["project_id"]; ok && next != project {
		return ErrForbidden
	}
	target, _ := fields["state_id"].(string)
	if target == "" || target == current {
		return nil
	}
	var name, category string
	if err := tx.QueryRowContext(ctx, "SELECT name,category FROM project_states WHERE id=?", target).Scan(&name, &category); err != nil {
		return err
	}
	if actor != "user" && actor != engine.OwnerRole {
		return ErrForbidden
	}
	backlog := name == "Backlog" && category == "backlog"
	todo := name == "Todo" && category == "todo"
	if backlog || todo {
		if updated, ok := fields["description"].(string); ok {
			description = updated
		}
		if description == original || !readySpec(description) {
			return fmt.Errorf("%w: save the clarified acceptance criteria first", ErrForbidden)
		}
	}
	switch {
	case actor == "user" && handling == "canceled" && name == "Draft" && category == "backlog":
		handling = "handed_off"
	case backlog:
		handling = "backlog"
	case todo:
		if actor != "user" {
			var latest string
			err := tx.QueryRowContext(ctx, `SELECT COALESCE(json_extract(payload,'$.text'),'') FROM room_events
        WHERE task_id=? AND type='message' AND json_extract(payload,'$.by')='user' ORDER BY seq DESC LIMIT 1`, id).Scan(&latest)
			if err != nil {
				return err
			}
			if strings.TrimSpace(firstLineOf(latest)) != "/start" {
				return fmt.Errorf("%w: a person must authorize the start", ErrForbidden)
			}
		}
		handling = "started"
	case actor == "user" && category == "canceled":
		handling = "canceled"
	default:
		return ErrForbidden
	}
	_, err = tx.ExecContext(ctx, "UPDATE channel_parts SET handling=? WHERE task_id=?", handling, id)
	return err
}

func readySpec(description string) bool {
	criteria, ready := false, false
	for _, line := range strings.Split(description, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "## ") {
			if strings.EqualFold(line, "## Open questions") {
				return false
			}
			criteria = strings.EqualFold(line, "## Acceptance criteria")
		} else if criteria && line != "" {
			ready = true
		}
	}
	return ready
}

// OwnerWork returns unfinished handoffs by receipt and part. Read the current
// job and question together so a restart needs no separate status cache.
func (s *Store) OwnerWork(ctx context.Context, project string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `
        SELECT CASE WHEN p.part = 1 THEN CAST(p.source_seq AS TEXT)
                    ELSE printf('%d:%d',p.source_seq,p.part) END, CASE
          WHEN json_extract(c.state,'$.owner.ask.failed') THEN 'failed'
          WHEN json_extract(c.state,'$.owner.ask') IS NOT NULL THEN 'waiting'
          WHEN json_extract(c.state,'$.owner.replied') THEN ''
          WHEN j.status='queued' THEN 'queued'
          WHEN j.status IN ('running','dispatched') THEN 'active'
          WHEN j.status IN ('failed','cancelled') THEN 'failed'
          ELSE '' END
        FROM channel_parts p
        JOIN tasks t ON t.id=p.task_id AND t.project_id=p.project_id
        JOIN task_contexts c ON c.task_id=t.id
        LEFT JOIN agent_tasks j ON j.id=json_extract(c.state,'$.owner.jobId')
        WHERE p.project_id=? AND p.handling NOT IN ('canceled','forwarded') AND t.status NOT IN ('done','canceled')`, project)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	work := map[string]string{}
	for rows.Next() {
		var key, status string
		if err := rows.Scan(&key, &status); err != nil {
			return nil, err
		}
		if status != "" {
			work[key] = status
		}
	}
	return work, rows.Err()
}
