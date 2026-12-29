package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
)

// ChannelRoute takes keys from the bot or a stable task ID from the author.
type ChannelRoute struct {
	SourceSeq  int64    `json:"sourceSeq"`
	Part       int      `json:"part"`
	SourceText string   `json:"sourceText"`
	Candidates []string `json:"candidates"`
	Ask        bool     `json:"ask"`
	Target     string   `json:"target"`
}

type RouteResult struct {
	Handling   string `json:"handling"`
	Identifier string `json:"identifier,omitempty"`
	TaskID     string `json:"-"`
}

// Restore the saved excerpt. The client can select a destination, never edit the input.
func restoreChoice(ctx context.Context, tx *sql.Tx, in *TaskInput) error {
	err := tx.QueryRowContext(ctx, `SELECT source_text FROM channel_parts WHERE project_id=? AND source_seq=? AND part=?`, *in.ProjectID, in.SourceSeq, in.Part).Scan(&in.SourceText)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrForbidden
	}
	return err
}

func (s *Store) RouteChannel(ctx context.Context, team, project, author string, r ChannelRoute) (RouteResult, error) {
	var result RouteResult
	if r.Part == 0 {
		r.Part = 1
	}
	in := TaskInput{ProjectID: &project, SourceSeq: r.SourceSeq, Part: r.Part, SourceText: r.SourceText, ChoiceBy: author}
	if author != "" && r.Target == "new" {
		in.ViaBot = true
		task, created, err := s.CreateTask(ctx, team, in)
		if err != nil {
			return result, err
		}
		result.Identifier, result.Handling = task.Identifier, "handed_off"
		if created {
			result.TaskID = task.ID
		}
		return result, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	if author != "" {
		if err := restoreChoice(ctx, tx, &in); err != nil {
			return result, err
		}
	}
	if err := loadSource(ctx, tx, &in); err != nil {
		return result, err
	}
	if author != "" && author != in.CreatedBy {
		return result, ErrForbidden
	}
	var id, raw string
	err = tx.QueryRowContext(ctx, `SELECT c.handling,COALESCE(c.task_id,''),COALESCE(c.candidates,'[]'),COALESCE(t.identifier,'')
 FROM channel_parts c LEFT JOIN tasks t ON t.id=c.task_id AND t.project_id=c.project_id
 WHERE c.project_id=? AND source_seq=? AND part=?`, project, r.SourceSeq, r.Part).Scan(&result.Handling, &id, &raw, &result.Identifier)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return result, err
	}
	if result.Handling != "" && (author == "" || result.Handling != "pending") {
		if author != "" && id != r.Target {
			return result, ErrConflict
		}
		return result, nil
	}
	var ids []string
	if author != "" {
		if err := json.Unmarshal([]byte(raw), &ids); err != nil {
			return result, err
		}
		if !slices.Contains(ids, r.Target) {
			return result, ErrForbidden
		}
		err = tx.QueryRowContext(ctx, "SELECT identifier FROM tasks WHERE project_id=? AND id=?", project, r.Target).Scan(&result.Identifier)
		if errors.Is(err, sql.ErrNoRows) {
			return result, ErrNotFound
		}
		if err != nil {
			return result, err
		}
		id = r.Target
	} else {
		if len(r.Candidates) == 0 {
			return result, ErrInvalidState
		}
		for _, key := range r.Candidates {
			err = tx.QueryRowContext(ctx, "SELECT id,identifier FROM tasks WHERE project_id=? AND identifier=? COLLATE NOCASE", project, key).Scan(&id, &result.Identifier)
			if errors.Is(err, sql.ErrNoRows) {
				return result, ErrNotFound
			}
			if err != nil {
				return result, err
			}
			if slices.Contains(ids, id) {
				return result, ErrInvalidState
			}
			ids = append(ids, id)
		}
	}
	result.Handling = "forwarded"
	text := fmt.Sprintf("Sent message #%d, part %d to %s", r.SourceSeq, r.Part, result.Identifier)
	if author == "" && (len(ids) > 1 || r.Ask) {
		result.Handling = "pending"
		id, result.Identifier = "", ""
		text = fmt.Sprintf("Choose an issue for message #%d, part %d", r.SourceSeq, r.Part)
	} else {
		if err := appendSource(ctx, tx, in, id); err != nil {
			return result, err
		}
		result.TaskID = id
	}
	choices, err := json.Marshal(ids)
	if err != nil {
		return result, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO channel_parts(project_id,source_seq,part,task_id,handling,source_text,candidates)
 VALUES(?,?,?,NULLIF(?,''),?,?,?) ON CONFLICT(project_id,source_seq,part)
 DO UPDATE SET handling=excluded.handling, task_id=excluded.task_id WHERE handling='pending'`, project, r.SourceSeq, r.Part, id, result.Handling, in.SourceText, string(choices))
	if err != nil {
		return result, err
	}
	_, err = appendChannelEvent(ctx, tx, project, engine.Event{Type: engine.ChannelAction, Payload: map[string]any{
		"action": "route", "identifier": result.Identifier, "sourceSeq": r.SourceSeq, "part": r.Part, "handling": result.Handling, "text": text, "userId": in.CreatedBy,
	}})
	if err != nil {
		return result, err
	}
	return result, tx.Commit()
}

// Resolve candidates at read time so a moved or deleted task leaves the list.
func (s *Store) attachChannelParts(ctx context.Context, project string, events []models.ChannelEvent) error {
	// Pinned sources can be much older than the current page.
	var sources []int64
	for _, event := range events {
		if event.Type == engine.ChannelMessage {
			sources = append(sources, event.Seq)
		}
	}
	if len(sources) == 0 {
		return nil
	}
	seqs, err := json.Marshal(sources)
	if err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT c.source_seq,json_group_array(json_object(
 'part',c.part,'sourceText',c.source_text,'handling',c.handling,'identifier',COALESCE(t.identifier,''),
 'candidates',(SELECT json_group_array(json_object('id',x.id,'identifier',x.identifier,'title',x.title))
 FROM json_each(c.candidates) j JOIN tasks x ON j.value=x.id AND x.project_id=c.project_id WHERE c.handling='pending')
 ) ORDER BY c.part)
 FROM channel_parts c LEFT JOIN tasks t ON t.id=c.task_id AND t.project_id=c.project_id
 WHERE c.project_id=? AND c.source_seq IN (SELECT value FROM json_each(?)) GROUP BY c.source_seq ORDER BY c.source_seq`, project, string(seqs))
	if err != nil {
		return err
	}
	defer rows.Close()
	i := 0
	for rows.Next() {
		var seq int64
		var parts string
		if err := rows.Scan(&seq, &parts); err != nil {
			return err
		}
		for i < len(events) && events[i].Seq < seq {
			i++
		}
		if i < len(events) && events[i].Seq == seq {
			events[i].Parts = json.RawMessage(parts)
		}
	}
	return rows.Err()
}
