package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/workflow"
)

// AppendRoomEvent adds an entry to a room's timeline outside the engine.
func (s *Store) AppendRoomEvent(ctx context.Context, taskID string, ev engine.Event) error {
	return appendRoomEvent(ctx, s.db, taskID, ev)
}

// ListRoomEvents returns the timeline of a room after the given seq.
func (s *Store) ListRoomEvents(ctx context.Context, taskID string, after int64) ([]models.RoomEvent, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT task_id, seq, type, run_id, payload, created_at FROM room_events
		  WHERE task_id = ? AND seq > ? ORDER BY seq`, taskID, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.RoomEvent{}
	for rows.Next() {
		var ev models.RoomEvent
		var runID sql.NullString
		var payload, created string
		if err := rows.Scan(&ev.TaskID, &ev.Seq, &ev.Type, &runID, &payload, &created); err != nil {
			return nil, err
		}
		ev.RunID = strPtr(runID)
		ev.Payload = json.RawMessage(payload)
		ev.CreatedAt = parseTime(created)
		out = append(out, ev)
	}
	return out, rows.Err()
}

// GetRoom returns the state of a task's room: its status, the active run and
// the roles of the workflows that the task's project enables.
func (s *Store) GetRoom(ctx context.Context, taskID string) (*models.Room, error) {
	task, err := s.GetTask(ctx, taskID)
	if err != nil {
		return nil, err
	}
	room := &models.Room{TaskID: taskID, Status: task.RoomStatus, Detail: task.RoomDetail, Roles: []models.RoomRole{}}

	if err := s.db.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(seq), 0) FROM room_events WHERE task_id = ?`, taskID).Scan(&room.LastSeq); err != nil {
		return nil, err
	}

	err = s.EngineTx(ctx, func(tx engine.Tx) error {
		tc, err := tx.Context(ctx, taskID)
		if err != nil {
			return err
		}
		if tc != nil {
			room.Parked = tc.ParkedReason
			if ws := tc.Workspace; ws != nil {
				room.Workspace = &struct {
					Path   string `json:"path"`
					Branch string `json:"branch"`
					Base   string `json:"base"`
				}{ws.Path, ws.Branch, ws.Base}
			}
		}

		run, err := tx.ActiveRun(ctx, taskID)
		if err != nil {
			return err
		}
		var def *workflow.Definition
		if run != nil {
			b, err := tx.Binding(ctx, run.VersionID, strOrEmpty(task.ProjectID))
			if err != nil && !errors.Is(err, engine.ErrNotFound) {
				return err
			}
			if b != nil {
				def = b.Def
			}
			room.Run = roomRun(run, def)
			if et, ok := tx.(*engineTx); ok {
				room.Run.Waiting = et.whyQueued(ctx, room.Run.JobID)
			}
		}

		if task.ProjectID == nil {
			return nil
		}
		bindings, err := tx.Bindings(ctx, *task.ProjectID)
		if err != nil {
			return err
		}
		seen := map[string]bool{}
		for _, b := range bindings {
			for role := range b.Def.Roles {
				if seen[role] {
					continue
				}
				seen[role] = true
				rr := models.RoomRole{Role: role, AgentID: b.RoleAgents[role]}
				if rr.AgentID != "" {
					if a, err := tx.Agent(ctx, rr.AgentID); err == nil {
						rr.AgentName = a.Name
					}
				}
				room.Roles = append(room.Roles, rr)
			}
		}
		sort.Slice(room.Roles, func(i, j int) bool { return room.Roles[i].Role < room.Roles[j].Role })
		return nil
	})
	return room, err
}

func strOrEmpty(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// roomRun reduces a run to what a client shows, with the resolve actions
// that apply to its attention.
func roomRun(run *engine.Run, def *workflow.Definition) *models.RoomRun {
	out := &models.RoomRun{ID: run.ID, Workflow: run.Workflow, Status: string(run.Status), StartedAt: run.StartedAt}
	if len(run.State.Cursors) > 0 {
		c := run.State.Cursors[0]
		out.StepID = c.StepID
		if c.Wait != nil {
			out.WaitKind, out.Role, out.JobID = c.Wait.Kind, c.Wait.Role, c.Wait.JobID
		}
	}
	a := run.State.Attention
	if run.Status != engine.RunAttention || a == nil {
		return out
	}
	attn := &models.RoomAttn{Kind: a.Kind, Reason: a.Reason, StepID: a.StepID, Verdicts: []string{}}
	switch a.Kind {
	case engine.AttentionStep:
		attn.Actions = []string{engine.ResolveRestart, engine.ResolveCancel}
	case engine.AttentionIncomplete:
		attn.Actions = []string{engine.ResolveAccept, engine.ResolveRetry, engine.ResolveSkip, engine.ResolveCancel}
		if def != nil {
			if step := workflow.NewIndex(def).Step(a.StepID); step != nil && step.Expect != nil {
				attn.Verdicts = append(attn.Verdicts, step.Expect.Verdicts...)
			}
		}
	default:
		attn.Actions = []string{engine.ResolveRetry, engine.ResolveSkip, engine.ResolveCancel}
	}
	out.Attention = attn
	return out
}

// whyQueued explains a job that is still in the queue, so that a person does
// not wait for a machine that is off. It returns "" for a job that runs.
func (e *engineTx) whyQueued(ctx context.Context, jobID string) string {
	if jobID == "" {
		return ""
	}
	var status, kind, agent, machine string
	var lastSeen sql.NullString
	var limit, running int
	err := e.tx.QueryRowContext(ctx,
		`SELECT j.status, j.kind, a.name, r.name, r.last_seen_at, a.max_concurrent_tasks,
		        (SELECT COUNT(*) FROM agent_tasks o WHERE o.agent_id = j.agent_id AND o.kind = 'turn'
		            AND o.status IN ('dispatched', 'running'))
		   FROM agent_tasks j JOIN agents a ON a.id = j.agent_id JOIN runtimes r ON r.id = j.runtime_id
		  WHERE j.id = ?`, jobID).Scan(&status, &kind, &agent, &machine, &lastSeen, &limit, &running)
	if err != nil {
		return ""
	}
	offline := runtimeStatusFor(parseTimePtr(lastSeen)) != "online"
	if status == "dispatched" || status == "running" {
		if offline {
			return "The daemon on " + machine + " went offline while this ran. The job starts again when the daemon is back."
		}
		return ""
	}
	if status != "queued" {
		return ""
	}
	if offline {
		return "Waits for " + machine + ": the daemon on that machine is offline."
	}
	if kind == "turn" && running >= limit {
		return fmt.Sprintf("Waits for %s: it already runs %d turn(s), its limit.", agent, running)
	}
	return ""
}
