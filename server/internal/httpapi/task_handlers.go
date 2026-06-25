package httpapi

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

func (a *API) handleListTasks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	f := store.TaskFilter{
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
	if aid := q.Get("assigneeId"); aid != "" {
		f.AssigneeID = &aid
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

	tasks, err := a.store.ListTasks(r.Context(), f)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, tasks)
}

type taskCreateRequest struct {
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Status      string   `json:"status"`
	Priority    int      `json:"priority"`
	ProjectID   *string  `json:"projectId"`
	AssigneeID  *string  `json:"assigneeId"`
	Estimate    *int     `json:"estimate"`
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

	t, err := a.store.CreateTask(r.Context(), store.TaskInput{
		Title:       req.Title,
		Description: req.Description,
		Status:      status,
		Priority:    priority,
		ProjectID:   emptyToNil(req.ProjectID),
		AssigneeID:  emptyToNil(req.AssigneeID),
		Estimate:    req.Estimate,
		DueDate:     emptyToNil(req.DueDate),
		LabelIDs:    req.LabelIDs,
	})
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

func (a *API) handleGetTask(w http.ResponseWriter, r *http.Request) {
	t, err := a.store.GetTask(r.Context(), chi.URLParam(r, "id"))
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
		case "status":
			var v string
			_ = json.Unmarshal(msg, &v)
			if !models.TaskStatus(v).Valid() {
				writeErr(w, http.StatusBadRequest, "invalid status")
				return
			}
			fields["status"] = v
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
			fields["assignee_id"] = nullableString(msg)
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

	t, err := a.store.UpdateTask(r.Context(), chi.URLParam(r, "id"), fields, labelIDs)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (a *API) handleDeleteTask(w http.ResponseWriter, r *http.Request) {
	if err := a.store.DeleteTask(r.Context(), chi.URLParam(r, "id")); err != nil {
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
