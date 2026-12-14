package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/gump/cotask/server/internal/engine"
)

// One problem per receipt for now. The server owns the part number so a
// repeated bot turn cannot accidentally create a new part.
const firstPart = 1

func prepareDraft(ctx context.Context, tx *sql.Tx, in *TaskInput) (string, error) {
	project := *in.ProjectID
	var existing string
	err := tx.QueryRowContext(ctx, `SELECT task_id FROM channel_parts WHERE project_id=? AND source_seq=? AND part=?`, project, in.SourceSeq, firstPart).Scan(&existing)
	if !errors.Is(err, sql.ErrNoRows) {
		return existing, err
	}
	var state, user, text string
	err = tx.QueryRowContext(ctx, `SELECT s.id, json_extract(e.payload,'$.userId'), COALESCE(json_extract(e.payload,'$.text'),'')
 FROM project_events e JOIN projects p ON p.id=e.project_id JOIN project_states s ON s.project_id=p.id
 WHERE e.project_id=? AND e.seq=? AND e.type='message' AND json_extract(e.payload,'$.by')='user'
 AND p.owner_agent_id IS NOT NULL AND s.name='Draft' AND s.category='backlog' AND s.handler IN ('','owner')`, project, in.SourceSeq).Scan(&state, &user, &text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: expected a person’s message, a Draft state and an owner", ErrInvalidState)
	}
	if err != nil {
		return "", err
	}
	in.StateID = &state
	in.CreatedBy = user
	in.Description = text
	return "", nil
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
	_, err := appendChannelEvent(ctx, tx, project, engine.Event{Type: engine.ChannelAction, Payload: map[string]any{
		"action": "handoff", "identifier": key, "sourceSeq": in.SourceSeq, "part": firstPart, "userId": in.CreatedBy,
		"text": fmt.Sprintf("Handed %s to the owner for clarification (Draft)", key),
	}})
	return err
}
