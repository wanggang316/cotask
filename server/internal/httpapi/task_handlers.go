package httpapi

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
	"github.com/gump/cotask/server/internal/workflow"
)

func (a *API) handleListTasks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.TaskFilter{
		Owner:   ownerScope(r),
		Search:  q.Get("search"),
		SortBy:  q.Get("sortBy"),
		SortDir: q.Get("sortDir"),
	}

	for _, s := range splitCSV(q, "status") {
		st := models.TaskStatus(s)
		if st.Valid() {
			f.Statuses = append(f.Statuses, st)
		}
	}
	for _, p := range splitCSV(q, "priority") {
		if n, err := strconv.Atoi(p); err == nil {
			f.Priorities = append(f.Priorities, models.Priority(n))
		}
	}
	if q.Get("noProject") == "true" {
		f.NoProject = true
	} else if pid := q.Get("projectId"); pid != "" {
		f.ProjectID = &pid
	}
	if parent := q.Get("parentId"); parent != "" {
		f.ParentID = &parent
	}
	if aid := q.Get("assigneeId"); aid != "" {
		f.AssigneeID = &aid
	}
	if aaid := q.Get("assigneeAgentId"); aaid != "" {
		f.AssigneeAgentID = &aaid
	}
	f.LabelIDs = splitCSV(q, "label")
	if l := q.Get("limit"); l != "" {
		if n, err := strconv.Atoi(l); err == nil {
			f.Limit = n
		}
	}
	if o := q.Get("offset"); o != "" {
		if n, err := strconv.Atoi(o); err == nil {
			f.Offset = n
		}
	}

	tasks, err := a.store.ListTasks(r.Context(), teamIDFrom(r.Context()), f)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, tasks)
}

type taskCreateRequest struct {
	Part        int      `json:"part,omitempty"`
	SourceText  string   `json:"sourceText,omitempty"`
	SourceSeq   int64    `json:"sourceSeq,omitempty"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	DoneMeans   string   `json:"doneMeans"`
	WaitingNote string   `json:"waitingNote"`
	Status      string   `json:"status"`
	StateID     *string  `json:"stateId"`
	Priority    int      `json:"priority"`
	ProjectID       *string  `json:"projectId"`
	ParentID        *string  `json:"parentId"`
	AssigneeID      *string  `json:"assigneeId"`
	AssigneeAgentID *string  `json:"assigneeAgentId"`
	CloseOnMerge    *bool    `json:"closeOnMerge"`
	Estimate        *int     `json:"estimate"`
	DueDate     *string  `json:"dueDate"`
	LabelIDs    []string `json:"labelIds"`
}

func (a *API) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	var req taskCreateRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	req.Title = strings.TrimSpace(req.Title)
	if req.Title == "" {
		writeErr(w, http.StatusBadRequest, "title is required")
		return
	}
	status := models.TaskStatus(req.Status)
	if req.Status == "" {
		status = models.StatusBacklog
	} else if !status.Valid() {
		writeErr(w, http.StatusBadRequest, "invalid status")
		return
	}
	priority := models.Priority(req.Priority)
	if !priority.Valid() {
		writeErr(w, http.StatusBadRequest, "priority must be 0-4")
		return
	}

	// A sub-task names its parent by id or by identifier.
	team := teamIDFrom(r.Context())
	if !a.assignable(r, team, emptyToNil(req.AssigneeID)) {
		writeErr(w, http.StatusBadRequest, errNotAMember)
		return
	}
	assigneeAgentID := emptyToNil(req.AssigneeAgentID)
	if ag, msg, ok := a.assignableAgent(r, team, assigneeAgentID); !ok {
		writeErr(w, http.StatusBadRequest, msg)
		return
	} else if ag != nil && (isBotTurn(r) || ownerScope(r).TaskID != "" || !canBindAgent(r.Context(), ag)) {
		writeErr(w, http.StatusForbidden, "you cannot bind this agent to a task")
		return
	}
	parentID := emptyToNil(req.ParentID)
	if parentID != nil {
		parent, err := a.store.TeamTask(r.Context(), team, *parentID)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "the parent task does not exist")
			return
		}
		parentID = &parent.ID
		if req.ProjectID == nil || *req.ProjectID == "" {
			req.ProjectID = parent.ProjectID
		}
	}
	if scope := ownerScope(r); scope.TaskID != "" {
		if req.ProjectID == nil || *req.ProjectID != scope.ProjectID || (parentID != nil && *parentID != scope.TaskID) {
			writeErr(w, http.StatusForbidden, "the owner can only create work in its project under its own task")
			return
		}
		if parentID == nil && (status != models.StatusBacklog || emptyToNil(req.StateID) != nil) {
			writeErr(w, http.StatusForbidden, "create a separate follow-up in the default backlog")
			return
		}
	}
	t, created, err := a.store.CreateTask(ownerWriteContext(r), team, store.TaskInput{
		ViaBot:      a.actor(r).By == engine.BotRole,
		SourceSeq:   req.SourceSeq,
		Part:        req.Part,
		SourceText:  req.SourceText,
		Title:       req.Title,
		Description: req.Description,
		DoneMeans:   req.DoneMeans,
		WaitingNote: req.WaitingNote,
		Status:      status,
		StateID:     emptyToNil(req.StateID),
		Priority:    priority,
		ProjectID:       emptyToNil(req.ProjectID),
		ParentID:        parentID,
		AssigneeID:      emptyToNil(req.AssigneeID),
		AssigneeAgentID: assigneeAgentID,
		CloseOnMerge:    req.CloseOnMerge,
		Estimate:        req.Estimate,
		DueDate:     emptyToNil(req.DueDate),
		LabelIDs:    req.LabelIDs,
		CreatedBy:   userIDFrom(r.Context()),
	})
	if err != nil {
		if errors.Is(err, store.ErrDraftOwnerUnavailable) && req.ProjectID != nil {
			a.hub.Publish(channelTopic(*req.ProjectID), "changed", map[string]string{"projectId": *req.ProjectID})
		}
		writeTaskErr(w, err)
		return
	}
	if !created {
		a.writeTask(w, r, http.StatusCreated, t.ID)
		return
	}
	if by := a.actor(r).By; by != "user" && parentID != nil {
		// The room of the parent shows the sub-task that an agent created.
		_ = a.store.AppendRoomEvent(r.Context(), *parentID, engine.Event{Type: engine.EventSubtask, Payload: map[string]any{
			"identifier": t.Identifier, "title": t.Title, "state": t.State, "created": true, "by": by,
		}})
	}
	if t.AssigneeID != nil {
		a.store.NotifyAssigned(r.Context(), t.ID, *t.AssigneeID, a.actor(r).Stamp(nil))
	}
	a.reconcile(r, t.ID)
	a.writeTask(w, r, http.StatusCreated, t.ID)
}

// writeTaskErr maps store errors of a task write, the state rules included.
func writeTaskErr(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrInvalidState) {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeStoreErr(w, err)
}

// writeTask writes the task as it is after the engine ran, because a
// workflow can have moved it.
func (a *API) writeTask(w http.ResponseWriter, r *http.Request, status int, id string) {
	t, err := a.store.GetTask(r.Context(), id)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, status, t)
}

func (a *API) handleGetTask(w http.ResponseWriter, r *http.Request) {
	t, err := a.store.GetTask(r.Context(), taskIDFrom(r))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// handleUpdateTask decodes into a presence map so callers can distinguish
// "clear this field" (explicit null) from "leave unchanged" (key absent).
func (a *API) handleUpdateTask(w http.ResponseWriter, r *http.Request) {
	var raw map[string]json.RawMessage
	if err := decode(r, &raw); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}

	fields := map[string]any{}
	var labelIDs *[]string
	var expectedVersion *int64
	var forceClose, checkBlockers bool
	var closeReason string

	for key, msg := range raw {
		switch key {
		case "title":
			var v string
			if err := json.Unmarshal(msg, &v); err != nil {
				writeErr(w, http.StatusBadRequest, "title must be a string")
				return
			}
			if strings.TrimSpace(v) == "" {
				writeErr(w, http.StatusBadRequest, "title cannot be empty")
				return
			}
			fields["title"] = strings.TrimSpace(v)
		case "description":
			var v string
			_ = json.Unmarshal(msg, &v)
			fields["description"] = v
		case "doneMeans":
			var v string
			_ = json.Unmarshal(msg, &v)
			fields["done_means"] = strings.TrimSpace(v)
		case "waitingNote":
			var v string
			_ = json.Unmarshal(msg, &v)
			fields["waiting_note"] = strings.TrimSpace(v)
		case "expectedVersion":
			var v int64
			if err := json.Unmarshal(msg, &v); err != nil || v <= 0 {
				writeErr(w, http.StatusBadRequest, "expectedVersion must be a positive integer")
				return
			}
			expectedVersion = &v
		case "force":
			var v bool
			if err := json.Unmarshal(msg, &v); err != nil {
				writeErr(w, http.StatusBadRequest, "force must be a boolean")
				return
			}
			forceClose = v
		case "checkBlockers":
			var v bool
			_ = json.Unmarshal(msg, &v)
			checkBlockers = v
		case "closeReason":
			var v string
			_ = json.Unmarshal(msg, &v)
			closeReason = strings.TrimSpace(v)
		case "status":
			var v string
			_ = json.Unmarshal(msg, &v)
			if !models.TaskStatus(v).Valid() {
				writeErr(w, http.StatusBadRequest, "invalid status")
				return
			}
			fields["status"] = v
		case "stateId":
			var v string
			if err := json.Unmarshal(msg, &v); err != nil || strings.TrimSpace(v) == "" {
				writeErr(w, http.StatusBadRequest, "stateId must be a state id")
				return
			}
			fields["state_id"] = v
		case "priority":
			var v int
			if err := json.Unmarshal(msg, &v); err != nil || !models.Priority(v).Valid() {
				writeErr(w, http.StatusBadRequest, "priority must be 0-4")
				return
			}
			fields["priority"] = v
		case "projectId":
			fields["project_id"] = nullableString(msg)
		case "assigneeId":
			v := nullableString(msg)
			if id, ok := v.(string); ok && !a.assignable(r, teamIDFrom(r.Context()), &id) {
				writeErr(w, http.StatusBadRequest, errNotAMember)
				return
			}
			fields["assignee_id"] = v
		case "assigneeAgentId":
			v, ok := strictNullableString(msg)
			if !ok {
				writeErr(w, http.StatusBadRequest, "assigneeAgentId must be a string or null")
				return
			}
			fields["assignee_agent_id"] = v
		case "closeOnMerge":
			v, ok := nullableBoolInt(msg)
			if !ok {
				writeErr(w, http.StatusBadRequest, "closeOnMerge must be a boolean or null")
				return
			}
			fields["close_on_merge"] = v
		case "estimate":
			fields["estimate"] = nullableInt(msg)
		case "dueDate":
			fields["due_date"] = nullableString(msg)
		case "position":
			var v float64
			if err := json.Unmarshal(msg, &v); err != nil {
				writeErr(w, http.StatusBadRequest, "position must be a number")
				return
			}
			fields["position"] = v
		case "labelIds":
			var v []string
			if err := json.Unmarshal(msg, &v); err != nil {
				writeErr(w, http.StatusBadRequest, "labelIds must be an array")
				return
			}
			labelIDs = &v
		}
	}

	id := taskIDFrom(r)
	before, err := a.store.GetTask(r.Context(), id)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	rawAgent, hasAgentField := fields["assignee_agent_id"]
	effectiveAgentID := ""
	if hasAgentField {
		effectiveAgentID, _ = rawAgent.(string)
	} else if before.AssigneeAgentID != nil {
		effectiveAgentID = *before.AssigneeAgentID
	}

	beforeProjectID := ""
	if before.ProjectID != nil {
		beforeProjectID = *before.ProjectID
	}
	targetProjectID := beforeProjectID
	projectChanged := false
	if rawProj, hasProj := fields["project_id"]; hasProj {
		nextProj, _ := rawProj.(string)
		projectChanged = nextProj != beforeProjectID
		targetProjectID = nextProj
	}

	targetStatus := before.Status
	hasStateOrStatusChange := false
	if sid, ok := fields["state_id"].(string); ok && sid != "" {
		if st, serr := a.store.GetState(r.Context(), sid); serr == nil {
			targetStatus = st.Category
		}
		hasStateOrStatusChange = true
	} else if stStr, ok := fields["status"].(string); ok && stStr != "" {
		targetStatus = models.TaskStatus(stStr)
		hasStateOrStatusChange = true
	}

	isDirectTrigger := func(st models.TaskStatus) bool {
		return st == models.StatusTodo || st == models.StatusInProgress
	}

	if effectiveAgentID != "" {
		usesDirect, derr := a.store.ProjectUsesDirectExecution(r.Context(), targetProjectID)
		if derr != nil {
			writeStoreErr(w, derr)
			return
		}
		agentChanged := hasAgentField && (before.AssigneeAgentID == nil || *before.AssigneeAgentID != effectiveAgentID)
		explicitReArm := hasAgentField && !before.DirectAgentArmed && usesDirect
		enteringDirectTrigger := usesDirect && !isDirectTrigger(before.Status) && isDirectTrigger(targetStatus)
		activatingDormant := usesDirect && !before.DirectAgentArmed && isDirectTrigger(targetStatus) && (projectChanged || hasStateOrStatusChange)

		if agentChanged {
			ag, msg, valid := a.assignableAgent(r, teamIDFrom(r.Context()), &effectiveAgentID)
			if !valid {
				writeErr(w, http.StatusBadRequest, msg)
				return
			}
			if ag != nil && (isBotTurn(r) || ownerScope(r).TaskID != "" || !canBindAgent(r.Context(), ag)) {
				writeErr(w, http.StatusForbidden, "you cannot bind this agent to a task")
				return
			}
			if usesDirect {
				fields["direct_agent_armed"] = 1
			} else {
				fields["direct_agent_armed"] = 0
			}
		} else if projectChanged || enteringDirectTrigger || activatingDormant || explicitReArm {
			ag, gerr := a.store.GetAgent(r.Context(), teamIDFrom(r.Context()), effectiveAgentID)
			if isBotTurn(r) || ownerScope(r).TaskID != "" || gerr != nil || !canBindAgent(r.Context(), ag) {
				writeErr(w, http.StatusForbidden, "you cannot bind or activate this agent on a task")
				return
			}
			if ag.ArchivedAt != nil {
				writeErr(w, http.StatusBadRequest, "the assigned agent is archived")
				return
			}
			if usesDirect {
				fields["direct_agent_armed"] = 1
			} else {
				fields["direct_agent_armed"] = 0
			}
		}
	}
	by := a.actor(r)
	if by.By == engine.OwnerRole {
		if msg := a.ownerMoveRefused(r, before, fields); msg != "" {
			writeErr(w, http.StatusForbidden, msg)
			return
		}
	}
	if by.By == engine.BotRole {
		if msg := a.botMoveRefused(r, before, fields); msg != "" {
			writeErr(w, http.StatusForbidden, msg)
			return
		}
	}
	// Close guard is evaluated atomically inside UpdateTaskWithOpts for all
	// callers transitioning an open task into a terminal state.
	_ = checkBlockers
	excludeJob := a.store.TurnJobID(r.Context(), r.Header.Get("X-Cotask-Turn-Token"))
	if closeReason != "" {
		fields["close_reason"] = closeReason
	}
	t, channel, err := a.store.UpdateTaskWithOpts(ownerWriteContext(r), id, by.By, fields, labelIDs, store.UpdateTaskOpts{
		ExpectedVersion:    expectedVersion,
		CheckCloseBlockers: true,
		ForceClose:         forceClose,
		CloseReason:        closeReason,
		ExcludeJobID:       excludeJob,
	})
	if channel != "" {
		a.hub.Publish(channelTopic(channel), "changed", map[string]string{"projectId": channel})
	}
	if err != nil {
		var vce *store.VersionConflictError
		if errors.As(err, &vce) {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":          vce.Error(),
				"currentVersion": vce.CurrentVersion,
			})
			return
		}
		var cbe *store.CloseBlockersError
		if errors.As(err, &cbe) {
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":    cbe.Error(),
				"blockers": cbe.Blockers,
			})
			return
		}
		writeTaskErr(w, err)
		return
	}
	if t.AssigneeID != nil && (before.AssigneeID == nil || *before.AssigneeID != *t.AssigneeID) {
		a.store.NotifyAssigned(r.Context(), id, *t.AssigneeID, by.Stamp(nil))
	}
	for _, change := range a.fieldChanges(r, before, t) {
		ev := engine.Event{Type: engine.EventFieldChanged, Payload: by.Stamp(change)}
		if err := a.store.AppendRoomEvent(r.Context(), id, ev); err != nil {
			slog.Warn("field change", "task", id, "err", err)
		}
	}
	// A move by a person is part of the room's history, and it can start or
	// interrupt a workflow.
	if t.State != before.State && t.ProjectID != nil {
		ev := engine.Event{Type: engine.EventStateChanged, Payload: by.Stamp(map[string]any{
			"from": before.State, "to": t.State,
		})}
		if err := a.engine.Emit(r.Context(), id, ev); err != nil {
			slog.Warn("reconcile", "task", id, "err", err)
		}
		if parent, err := a.store.NoteParent(r.Context(), id); err == nil && parent != "" {
			a.reconcile(r, parent)
		}
	} else if t.ProjectID == nil && t.Status != before.Status {
		ev := engine.Event{Type: engine.EventStateChanged, Payload: by.Stamp(map[string]any{
			"from": string(before.Status), "to": string(t.Status),
		})}
		if err := a.engine.Emit(r.Context(), id, ev); err != nil {
			slog.Warn("reconcile", "task", id, "err", err)
		}
		if parent, err := a.store.NoteParent(r.Context(), id); err == nil && parent != "" {
			a.reconcile(r, parent)
		}
	} else {
		a.reconcile(r, id)
	}
	a.writeTask(w, r, http.StatusOK, id)
}

func (a *API) handleDeleteTask(w http.ResponseWriter, r *http.Request) {
	t, err := a.store.GetTask(r.Context(), taskIDFrom(r))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if !canManageCreated(r.Context(), t.CreatedBy) {
		writeForbidden(w)
		return
	}
	if err := a.store.DeleteTask(ownerWriteContext(r), taskIDFrom(r)); err != nil {
		writeStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- query helpers ---

// splitCSV returns all values for key, supporting both repeated params and a
// single comma-separated value (e.g. ?status=todo,done).
func splitCSV(q map[string][]string, key string) []string {
	var out []string
	for _, v := range q[key] {
		for _, part := range strings.Split(v, ",") {
			if part = strings.TrimSpace(part); part != "" {
				out = append(out, part)
			}
		}
	}
	return out
}

func emptyToNil(p *string) *string {
	if p == nil || strings.TrimSpace(*p) == "" {
		return nil
	}
	return p
}

const errNotAMember = "the assignee is not a member of the team"

// assignable reports whether a user can be the assignee of a task of the
// team: no assignee, or a member of the team.
func (a *API) assignable(r *http.Request, team string, userID *string) bool {
	if userID == nil {
		return true
	}
	_, err := a.store.MemberTeam(r.Context(), *userID, team)
	return err == nil
}

func (a *API) assignableAgent(r *http.Request, team string, agentID *string) (*models.Agent, string, bool) {
	if agentID == nil {
		return nil, "", true
	}
	ag, err := a.store.GetAgent(r.Context(), team, *agentID)
	if err != nil {
		return nil, "the assigned agent does not exist in this team", false
	}
	if ag.ArchivedAt != nil {
		return nil, "the assigned agent is archived", false
	}
	return ag, "", true
}

// strictNullableString accepts only JSON null or string (empty/whitespace clears
// to nil) and rejects all other JSON types.
func strictNullableString(msg json.RawMessage) (any, bool) {
	if strings.TrimSpace(string(msg)) == "null" {
		return nil, true
	}
	var v string
	if err := json.Unmarshal(msg, &v); err != nil {
		return nil, false
	}
	v = strings.TrimSpace(v)
	if v == "" {
		return nil, true
	}
	return v, true
}

func nullableBoolInt(msg json.RawMessage) (any, bool) {
	if strings.TrimSpace(string(msg)) == "null" {
		return nil, true
	}
	var v bool
	if err := json.Unmarshal(msg, &v); err != nil {
		return nil, false
	}
	if v {
		return 1, true
	}
	return 0, true
}

// nullableString returns nil for JSON null/empty, else the string value.
func nullableString(msg json.RawMessage) any {
	if string(msg) == "null" {
		return nil
	}
	var v string
	if err := json.Unmarshal(msg, &v); err != nil || strings.TrimSpace(v) == "" {
		return nil
	}
	return v
}

func nullableInt(msg json.RawMessage) any {
	if string(msg) == "null" {
		return nil
	}
	var v int
	if err := json.Unmarshal(msg, &v); err != nil {
		return nil
	}
	return v
}

// ownerMoveRefused returns a message when the owner of a task tries to move
// it out of a state that it handles, in a project that keeps that decision
// for the person.
func (a *API) ownerMoveRefused(r *http.Request, before *models.Task, fields map[string]any) string {
	_, moves := fields["state_id"]
	_, status := fields["status"]
	if (!moves && !status) || before.ProjectID == nil || before.StateID == nil {
		return ""
	}
	p, err := a.store.GetProject(r.Context(), before.TeamID, *before.ProjectID)
	if err != nil || p.OwnerMayMerge {
		return ""
	}
	st, err := a.store.GetState(r.Context(), *before.StateID)
	if err != nil || st.Handler != workflow.HandlerOwner {
		return ""
	}
	return "in this project only a person moves a task out of " + st.Name + "; reply with the status escalate"
}

// isClosingMove reports whether fields transition an open task into done or canceled.
func (a *API) isClosingMove(r *http.Request, before *models.Task, fields map[string]any) (bool, error) {
	if before.Status.Terminal() {
		return false, nil
	}
	if sid, ok := fields["state_id"].(string); ok && sid != "" {
		st, err := a.store.GetState(r.Context(), sid)
		if err != nil {
			return false, err
		}
		return st.Category.Terminal(), nil
	}
	if st, ok := fields["status"].(string); ok && st != "" {
		return models.TaskStatus(st).Terminal(), nil
	}
	return false, nil
}
