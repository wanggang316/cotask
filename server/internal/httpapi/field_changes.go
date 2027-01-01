package httpapi

import (
	"net/http"
	"slices"

	"github.com/gump/cotask/server/internal/models"
)

// fieldChanges lists the changes of an update that the activity of the task
// shows, one entry for each field, other than a move between states, which
// is a state_changed event. Values are what a person reads: names, not ids.
func (a *API) fieldChanges(r *http.Request, before, after *models.Task) []map[string]any {
	var out []map[string]any
	change := func(field string, from, to any) {
		out = append(out, map[string]any{"field": field, "from": from, "to": to})
	}
	if before.Title != after.Title {
		change("title", before.Title, after.Title)
	}
	if after.ProjectID == nil && before.ProjectID == nil && before.Status != after.Status {
		change("status", string(before.Status), string(after.Status))
	}
	if before.Priority != after.Priority {
		change("priority", int(before.Priority), int(after.Priority))
	}
	if str(before.AssigneeID) != str(after.AssigneeID) {
		change("assignee", a.userName(r, before.AssigneeID), a.userName(r, after.AssigneeID))
	}
	if str(before.AssigneeAgentID) != str(after.AssigneeAgentID) {
		change("assigneeAgentId", a.agentName(r, before.AssigneeAgentID), a.agentName(r, after.AssigneeAgentID))
	}
	if !boolPtrEqual(before.CloseOnMerge, after.CloseOnMerge) {
		change("closeOnMerge", boolPtrAny(before.CloseOnMerge), boolPtrAny(after.CloseOnMerge))
	}
	if str(before.ProjectID) != str(after.ProjectID) {
		change("project", a.projectName(r, before.ProjectID), a.projectName(r, after.ProjectID))
	}
	if str(before.DueDate) != str(after.DueDate) {
		change("dueDate", str(before.DueDate), str(after.DueDate))
	}
	if num(before.Estimate) != num(after.Estimate) {
		change("estimate", num(before.Estimate), num(after.Estimate))
	}
	added, removed := labelDiff(before.Labels, after.Labels)
	if len(added) > 0 || len(removed) > 0 {
		out = append(out, map[string]any{"field": "labels", "added": added, "removed": removed})
	}
	return out
}

func (a *API) userName(r *http.Request, id *string) string {
	if id == nil || *id == "" {
		return ""
	}
	u, err := a.store.GetUser(r.Context(), *id)
	if err != nil {
		return ""
	}
	if u.Name != "" {
		return u.Name
	}
	return u.Email
}

func (a *API) projectName(r *http.Request, id *string) string {
	if id == nil || *id == "" {
		return ""
	}
	p, err := a.store.GetProject(r.Context(), teamIDFrom(r.Context()), *id)
	if err != nil {
		return ""
	}
	return p.Name
}

func (a *API) agentName(r *http.Request, id *string) string {
	if id == nil || *id == "" {
		return ""
	}
	ag, err := a.store.GetAgent(r.Context(), teamIDFrom(r.Context()), *id)
	if err != nil {
		return *id
	}
	return ag.Name
}

func boolPtrEqual(a, b *bool) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}

func boolPtrAny(p *bool) any {
	if p == nil {
		return nil
	}
	return *p
}

// labelDiff returns the names of the labels that an update added and removed.
func labelDiff(before, after []models.Label) (added, removed []string) {
	has := func(list []models.Label, id string) bool {
		return slices.ContainsFunc(list, func(l models.Label) bool { return l.ID == id })
	}
	added, removed = []string{}, []string{}
	for _, l := range after {
		if !has(before, l.ID) {
			added = append(added, l.Name)
		}
	}
	for _, l := range before {
		if !has(after, l.ID) {
			removed = append(removed, l.Name)
		}
	}
	return added, removed
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func num(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}
