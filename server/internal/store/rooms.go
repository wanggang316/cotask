package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/workflow"
)

// AppendRoomEvent adds an entry to a room's timeline outside the engine.
func (s *Store) AppendRoomEvent(ctx context.Context, taskID string, ev engine.Event) error {
	if err := appendRoomEvent(ctx, s.db, taskID, ev); err != nil {
		return err
	}
	s.kickPush()
	return nil
}

// ListRoomEvents returns the timeline of a room after the given seq.
func (s *Store) ListRoomEvents(ctx context.Context, taskID string, after int64) ([]models.RoomEvent, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT e.task_id, e.seq, e.type, e.run_id, e.payload, e.created_at, u.id, COALESCE(NULLIF(u.name, ''), u.email)
		   FROM room_events e LEFT JOIN users u ON u.id = json_extract(e.payload, '$.userId')
		  WHERE e.task_id = ? AND e.seq > ? ORDER BY e.seq`, taskID, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.RoomEvent{}
	for rows.Next() {
		var ev models.RoomEvent
		var runID, authorID, authorName sql.NullString
		var payload, created string
		if err := rows.Scan(&ev.TaskID, &ev.Seq, &ev.Type, &runID, &payload, &created, &authorID, &authorName); err != nil {
			return nil, err
		}
		if authorID.Valid {
			ev.Author = &models.Author{ID: authorID.String, Name: authorName.String}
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
		var ownerState *engine.OwnerState
		if tc != nil {
			ownerState = tc.Owner
			room.Parked = tc.ParkedReason
			if ws := tc.Workspace; ws != nil {
				// Never expose host filesystem paths in shared room payloads
				// across any mode (worktree, in_place, or scratch).
				room.Workspace = &struct {
					Path   string `json:"path"`
					Branch string `json:"branch"`
					Base   string `json:"base"`
				}{"", ws.Branch, ws.Base}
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
			if tc != nil {
				if wqs := tc.ActiveWorkerQuestions(run.ID); len(wqs) > 0 {
					room.PendingWorkerQuestions = make([]models.RoomWorkerQuestion, len(wqs))
					for i, q := range wqs {
						room.PendingWorkerQuestions[i] = models.RoomWorkerQuestion{
							ID:       q.ID,
							Role:     q.Role,
							StepID:   q.StepID,
							Question: q.Question,
							AskedAt:  q.AskedAt,
						}
					}
				}
			}
		}

		if task.ProjectID == nil {
			if task.AssigneeAgentID != nil && *task.AssigneeAgentID != "" {
				r := models.RoomRole{Role: workflow.RoleOf(*task.AssigneeAgentID), AgentID: *task.AssigneeAgentID, Label: "Assigned agent"}
				if a, err := tx.Agent(ctx, *task.AssigneeAgentID); err == nil {
					r.AgentName, r.AgentProvider = a.Name, a.Provider
				}
				room.Roles = append(room.Roles, r)
			}
			return nil
		}
		set, err := tx.Settings(ctx, *task.ProjectID)
		if err != nil {
			return err
		}
		if set.OwnerAgentID != "" {
			room.Owner = &models.RoomOwner{AgentID: set.OwnerAgentID}
			ownerProvider := ""
			if a, err := tx.Agent(ctx, set.OwnerAgentID); err == nil {
				room.Owner.AgentName = a.Name
				ownerProvider = a.Provider
			}
			if ownerState != nil {
				room.Owner.Working, room.Owner.JobID = ownerState.JobID != "", ownerState.JobID
				if ask := ownerState.Ask; ask != nil && !room.Owner.Working {
					room.Owner.Ask = &models.RoomOwnerAsk{
						Status:      ask.Status,
						Text:        ask.Text,
						Options:     append([]string{}, ask.Options...),
						Recommended: ask.Recommended,
						Questions:   toModelQuestions(ask.Questions),
					}
				}
			}
			room.Roles = append(room.Roles, models.RoomRole{
				Role: engine.OwnerRole, AgentID: set.OwnerAgentID, AgentName: room.Owner.AgentName, AgentProvider: ownerProvider, Label: "Owner",
			})
		}
		table, err := tx.Table(ctx, *task.ProjectID)
		if err != nil {
			return err
		}
		if workflow.HasHandlers(table) {
			// One entry for each agent, labelled with the skills it follows.
			index := map[string]int{}
			for _, row := range table {
				if row.Handler != workflow.HandlerAgent || row.AgentID == "" {
					continue
				}
				label := ""
				if sk, err := tx.Skill(ctx, task.ID, row.SkillID); err == nil {
					label = sk.Name
				}
				role := workflow.RoleOf(row.AgentID)
				i, ok := index[role]
				if !ok {
					rr := models.RoomRole{Role: role, AgentID: row.AgentID, Label: label}
					if a, err := tx.Agent(ctx, row.AgentID); err == nil {
						rr.AgentName, rr.AgentProvider = a.Name, a.Provider
					}
					index[role] = len(room.Roles)
					room.Roles = append(room.Roles, rr)
					continue
				}
				if label != "" && !containsLabel(room.Roles[i].Label, label) {
					room.Roles[i].Label += ", " + label
				}
			}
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
						rr.AgentName, rr.AgentProvider = a.Name, a.Provider
					}
				}
				room.Roles = append(room.Roles, rr)
			}
		}
		sort.SliceStable(room.Roles, func(i, j int) bool {
			if (room.Roles[i].Role == engine.OwnerRole) != (room.Roles[j].Role == engine.OwnerRole) {
				return room.Roles[i].Role == engine.OwnerRole
			}
			return room.Roles[i].Role < room.Roles[j].Role
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if warnings, werr := s.TaskHygieneWarnings(ctx, taskID); werr == nil && len(warnings) > 0 {
		room.HygieneWarnings = warnings
	}
	return room, nil
}

func toModelQuestions(qs []engine.StructuredQuestion) []models.StructuredQuestion {
	if len(qs) == 0 {
		return nil
	}
	out := make([]models.StructuredQuestion, len(qs))
	for i, q := range qs {
		out[i] = models.StructuredQuestion{
			ID:          q.ID,
			Question:    q.Question,
			Options:     append([]string{}, q.Options...),
			Recommended: q.Recommended,
			Multi:       q.Multi,
			Answer:      append([]string{}, q.Answer...),
			AnsweredBy:  q.AnsweredBy,
			AnsweredAt:  q.AnsweredAt,
		}
	}
	return out
}

// containsLabel reports whether a list of labels, joined by ", ", has label.
func containsLabel(list, label string) bool {
	for _, l := range strings.Split(list, ", ") {
		if l == label {
			return true
		}
	}
	return false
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
		`SELECT j.status, j.kind, a.name,
		        COALESCE((SELECT n.name FROM machine_names n WHERE n.user_id = r.user_id AND n.daemon_id = r.daemon_id), r.name),
		        r.last_seen_at, a.max_concurrent_tasks,
		        (SELECT COUNT(*) FROM agent_tasks o WHERE o.agent_id = j.agent_id AND o.kind = 'turn'
		            AND COALESCE(o.role, '') != 'owner' AND o.status IN ('dispatched', 'running'))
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

// roomReceipt finds the message of a person with a client id (ADR 0017).
func roomReceipt(ctx context.Context, q dbtx, taskID, userID, clientID string) (*models.RoomEvent, error) {
	var ev models.RoomEvent
	var runID, authorID, authorName sql.NullString
	var payload, created string
	err := q.QueryRowContext(ctx,
		`SELECT e.task_id, e.seq, e.type, e.run_id, e.payload, e.created_at, u.id, COALESCE(NULLIF(u.name, ''), u.email)
		   FROM room_events e LEFT JOIN users u ON u.id = json_extract(e.payload, '$.userId')
		  WHERE e.task_id = ? AND e.type = 'message' AND json_extract(e.payload, '$.userId') = ?
		    AND json_extract(e.payload, '$.clientId') = ?`, taskID, userID, clientID,
	).Scan(&ev.TaskID, &ev.Seq, &ev.Type, &runID, &payload, &created, &authorID, &authorName)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if authorID.Valid {
		ev.Author = &models.Author{ID: authorID.String, Name: authorName.String}
	}
	ev.RunID = strPtr(runID)
	ev.Payload = json.RawMessage(payload)
	ev.CreatedAt = parseTime(created)
	return &ev, nil
}

// RoomReceipt returns the message of a person with a client id, or nil.
func (s *Store) RoomReceipt(ctx context.Context, taskID, userID, clientID string) (*models.RoomEvent, error) {
	return roomReceipt(ctx, s.db, taskID, userID, clientID)
}

func (e *engineTx) HasRoomMessage(ctx context.Context, taskID, userID, clientID string) (bool, error) {
	ev, err := roomReceipt(ctx, e.tx, taskID, userID, clientID)
	return ev != nil, err
}
