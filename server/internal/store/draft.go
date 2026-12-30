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

var ErrDraftOwnerUnavailable = fmt.Errorf("%w: the owner is unavailable. Restore or replace the owner and retry the same source message", ErrConflict)

func prepareDraft(ctx context.Context, tx *sql.Tx, in *TaskInput) (string, error) {
	project := *in.ProjectID
	var state string
	// A split can outlive its owner. Allow the same source to replay bindings
	// and record failed handoffs without opening intake for new messages.
	err := tx.QueryRowContext(ctx, `
        SELECT s.id FROM project_states s JOIN projects p ON p.id=s.project_id
        WHERE p.id=? AND s.name='Draft' COLLATE BINARY
          AND (p.owner_agent_id IS NOT NULL OR EXISTS (
              SELECT 1 FROM channel_parts WHERE project_id=p.id AND source_seq=?
          ))
          AND s.category='backlog' AND s.handler IN ('','owner')`, project, in.SourceSeq).Scan(&state)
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
	if in.ChoiceBy != "" {
		if err := restoreChoice(ctx, tx, in); err != nil {
			return "", err
		}
	}
	if err := loadSource(ctx, tx, in); err != nil {
		return "", err
	}
	var existing, handling string
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(task_id,''),handling FROM channel_parts WHERE project_id=? AND source_seq=? AND part=?`, project, in.SourceSeq, in.Part).Scan(&existing, &handling)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if in.ChoiceBy != "" {
		if in.CreatedBy != in.ChoiceBy {
			return "", ErrForbidden
		}
		if handling == "failed" {
			return "", ErrForbidden
		}
		if handling == "forwarded" {
			return "", ErrConflict
		}
		if handling == "pending" {
			if _, err := tx.ExecContext(ctx, "DELETE FROM channel_parts WHERE project_id=? AND source_seq=? AND part=?", project, in.SourceSeq, in.Part); err != nil {
				return "", err
			}
			in.Title = strings.SplitN(in.SourceText, "\n", 2)[0]
			if strings.TrimSpace(in.Title) == "" {
				in.Title = fmt.Sprintf("Channel message #%d", in.SourceSeq)
			}
		}
	} else if handling == "pending" || handling == "forwarded" {
		return "", ErrConflict
	}
	if existing != "" {
		return existing, nil
	}
	in.StateID = &state
	return "", nil
}

func loadSource(ctx context.Context, tx *sql.Tx, in *TaskInput) error {
	if in.Part == 0 {
		in.Part = 1
	}
	var original string
	err := tx.QueryRowContext(ctx, `SELECT json_extract(payload,'$.userId'), COALESCE(json_extract(payload,'$.text'),'')
 FROM project_events WHERE project_id=? AND chat_id IS NULL AND seq=? AND type='message' AND json_extract(payload,'$.by')='user'`, *in.ProjectID, in.SourceSeq).Scan(&in.CreatedBy, &original)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: expected a channel message from a person", ErrInvalidState)
	}
	if err != nil {
		return err
	}
	if in.Part < 1 || (in.Part > 1 && strings.TrimSpace(in.SourceText) == "") || !strings.Contains(original, in.SourceText) {
		return fmt.Errorf("%w: use a positive part and an exact source excerpt", ErrInvalidState)
	}
	if in.SourceText == "" {
		in.SourceText = original
	}
	in.Description = in.SourceText
	// A bot must not turn a quoted command into a person's approval.
	if original != in.SourceText && strings.TrimSpace(firstLineOf(in.SourceText)) == "/start" {
		return fmt.Errorf("%w: keep start authorization in a separate message", ErrInvalidState)
	}
	// Match each excerpt after its predecessor. An earlier quote can contain
	// the same words as a later request, even when the later part arrives first.
	rows, err := tx.QueryContext(ctx, `SELECT part,source_text FROM channel_parts WHERE project_id=? AND source_seq=?
 UNION SELECT ?,? ORDER BY part`, *in.ProjectID, in.SourceSeq, in.Part, in.SourceText)
	if err != nil {
		return err
	}
	defer rows.Close()
	remaining := original
	for rows.Next() {
		var part int
		var excerpt string
		if err := rows.Scan(&part, &excerpt); err != nil {
			return err
		}
		if part == in.Part && excerpt != in.SourceText {
			return ErrConflict
		}
		offset := strings.Index(remaining, excerpt)
		if offset < 0 {
			return ErrConflict
		}
		remaining = remaining[offset+len(excerpt):]
	}
	return rows.Err()
}

// Keep only the validated excerpt when the owner cannot take the Draft.
// The task number, room and owner job must roll back together.
func saveFailedDraft(ctx context.Context, tx *sql.Tx, in TaskInput) error {
	if _, err := tx.ExecContext(ctx, "ROLLBACK TO draft_creation"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO channel_parts(project_id,source_seq,part,handling,source_text)
 VALUES(?,?,?,'failed',?) ON CONFLICT(project_id,source_seq,part) DO NOTHING`, *in.ProjectID, in.SourceSeq, in.Part, in.SourceText); err != nil {
		return err
	}
	return tx.Commit()
}

func recordDraft(ctx context.Context, tx *sql.Tx, in TaskInput, id, key string) error {
	project := *in.ProjectID
	if _, err := tx.ExecContext(ctx, `INSERT INTO channel_parts(project_id,source_seq,part,task_id,handling,source_text) VALUES(?,?,?,?,'handed_off',?)
        ON CONFLICT(project_id,source_seq,part) DO UPDATE SET task_id=excluded.task_id, handling='handed_off' WHERE handling='failed'`, project, in.SourceSeq, in.Part, id, in.SourceText); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE tasks SET via_bot=1 WHERE id=?", id); err != nil {
		return err
	}
	if err := appendSource(ctx, tx, in, id); err != nil {
		return err
	}
	queued, err := engine.QueueDraftOwner(ctx, &engineTx{tx: tx}, id)
	if err != nil {
		return err
	}
	if !queued {
		return ErrDraftOwnerUnavailable
	}
	_, err = appendChannelEvent(ctx, tx, project, engine.Event{Type: engine.ChannelAction, Payload: map[string]any{
		"action": "handoff", "identifier": key, "sourceSeq": in.SourceSeq, "part": in.Part, "handling": "handed_off", "sourceText": in.SourceText, "userId": in.CreatedBy,
		"text": fmt.Sprintf("Handed %s to the owner for clarification (Draft)", key),
	}})
	return err
}

// checkDraftMove runs after state resolution, in the task update transaction.
// A status patch must follow the same rules as a move by state ID.
// It returns the project whose channel needs a refresh after commit.
func checkDraftMove(ctx context.Context, tx *sql.Tx, id, actor string, fields map[string]any) (string, error) {
	if _, projectChange := fields["project_id"]; !projectChange && fields["state_id"] == nil && fields["status"] == nil {
		return "", nil
	}
	var project, handling, current, description, original string
	err := tx.QueryRowContext(ctx, `SELECT c.project_id, c.handling, COALESCE(t.state_id,''), t.description, c.source_text
        FROM channel_parts c JOIN tasks t ON t.id=c.task_id
        WHERE c.task_id=? AND c.handling NOT IN ('started','forwarded')`, id).Scan(&project, &handling, &current, &description, &original)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if next, ok := fields["project_id"]; ok && next != project {
		return "", ErrForbidden
	}
	target, _ := fields["state_id"].(string)
	if target == "" || target == current {
		return "", nil
	}
	var name, category string
	if err := tx.QueryRowContext(ctx, "SELECT name,category FROM project_states WHERE id=?", target).Scan(&name, &category); err != nil {
		return "", err
	}
	if actor != "user" && actor != engine.OwnerRole {
		return "", ErrForbidden
	}
	backlog := name == "Backlog" && category == "backlog"
	todo := name == "Todo" && category == "todo"
	if backlog || todo {
		if updated, ok := fields["description"].(string); ok {
			description = updated
		}
		if description == original || !readySpec(description) {
			return "", fmt.Errorf("%w: save the clarified acceptance criteria first", ErrForbidden)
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
				return "", err
			}
			if strings.TrimSpace(firstLineOf(latest)) != "/start" {
				return "", fmt.Errorf("%w: a person must authorize the start", ErrForbidden)
			}
		}
		handling = "started"
	case actor == "user" && category == "canceled":
		handling = "canceled"
	default:
		return "", ErrForbidden
	}
	_, err = tx.ExecContext(ctx, "UPDATE channel_parts SET handling=? WHERE task_id=? AND handling != 'forwarded'", handling, id)
	return project, err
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

func appendSource(ctx context.Context, tx *sql.Tx, in TaskInput, id string) error {
	project := *in.ProjectID
	var raw string
	if err := tx.QueryRowContext(ctx, "SELECT payload FROM project_events WHERE project_id=? AND chat_id IS NULL AND seq=?", project, in.SourceSeq).Scan(&raw); err != nil {
		return err
	}
	var message map[string]any
	if err := json.Unmarshal([]byte(raw), &message); err != nil {
		return err
	}
	message["sourceProject"] = project
	message["sourceSeq"] = in.SourceSeq
	message["text"] = in.SourceText
	message["part"] = in.Part
	return appendRoomEvent(ctx, tx, id, engine.Event{Type: engine.EventMessage, Payload: message})
}
