package httpapi_test

import (
	"net/http"
	"testing"
)

// A change of a field of a task is an entry of its activity, with names a
// person reads; a move between states stays a state_changed event.
func TestAChangeOfAFieldIsInTheActivity(t *testing.T) {
	f := newRoomFixture(t)
	c := f.c
	_, data := c.do(http.MethodPost, "/tasks", map[string]any{"title": "Fields", "projectId": f.projectID, "stateId": f.states["Backlog"]})
	var task struct{ ID string }
	c.mustJSON(data, &task)
	_, data = c.do(http.MethodGet, "/auth/me", nil)
	var me struct{ ID string }
	c.mustJSON(data, &me)

	if resp, data := c.do(http.MethodPatch, "/tasks/"+task.ID, map[string]any{"priority": 3, "assigneeId": me.ID, "title": "Fields, renamed"}); resp.StatusCode != 200 {
		t.Fatalf("patch: %d %s", resp.StatusCode, data)
	}
	c.do(http.MethodPatch, "/tasks/"+task.ID, map[string]any{"priority": 3})

	_, data = c.do(http.MethodGet, "/tasks/"+task.ID+"/room/events", nil)
	var events []struct {
		Type    string
		Payload map[string]any
		Author  *struct{ ID string }
	}
	c.mustJSON(data, &events)
	got := map[string]map[string]any{}
	for _, ev := range events {
		if ev.Type != "field_changed" {
			continue
		}
		field := ev.Payload["field"].(string)
		if got[field] != nil {
			t.Fatalf("two changes of %s; an update that changes nothing must add none", field)
		}
		if ev.Author == nil || ev.Author.ID != me.ID {
			t.Fatalf("change of %s without its author", field)
		}
		got[field] = ev.Payload
	}
	if len(got) != 3 {
		t.Fatalf("changes = %v, want title, priority and assignee", got)
	}
	if got["priority"]["from"] != 0.0 || got["priority"]["to"] != 3.0 {
		t.Fatalf("priority change = %v", got["priority"])
	}
	if got["assignee"]["from"] != "" || got["assignee"]["to"] != "Gump" {
		t.Fatalf("assignee change = %v", got["assignee"])
	}
	if got["title"]["to"] != "Fields, renamed" {
		t.Fatalf("title change = %v", got["title"])
	}
}

// The roles of a room name the provider of their agent, for its brand mark.
func TestTheRolesOfARoomNameTheProviderOfTheirAgent(t *testing.T) {
	f := newRoomFixture(t)
	c := f.c
	_, data := c.do(http.MethodPost, "/tasks", map[string]any{"title": "Marks", "projectId": f.projectID, "stateId": f.states["Backlog"]})
	var task struct{ ID string }
	c.mustJSON(data, &task)
	_, data = c.do(http.MethodGet, "/tasks/"+task.ID+"/room", nil)
	var room struct {
		Roles []struct{ Role, AgentProvider string }
	}
	c.mustJSON(data, &room)
	if len(room.Roles) == 0 {
		t.Fatalf("no roles: %s", data)
	}
	for _, r := range room.Roles {
		if r.AgentProvider != "claude" {
			t.Fatalf("role %s has provider %q, want claude", r.Role, r.AgentProvider)
		}
	}
}
