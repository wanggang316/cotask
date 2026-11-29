package httpapi_test

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/gump/cotask/server/internal/config"
)

type authorView struct{ ID, Name string }

type eventView struct {
	Seq     int64
	Type    string
	Payload map[string]any
	Author  *authorView
}

// TestRoomEventsNameTheirPerson covers a team of two people: each event that a
// person makes stores the user, and the room returns the name of the user.
func TestRoomEventsNameTheirPerson(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{})
	base := srv.URL + "/api"

	a := &client{t: t, base: base}
	_, data := a.do(http.MethodPost, "/auth/register", map[string]string{"email": "a@example.com", "password": "secret123", "name": "Ann"})
	var reg struct {
		Token string
		User  struct{ ID string }
	}
	a.mustJSON(data, &reg)
	a.token = reg.Token
	a.useFirstTeam()

	b := addUser(t, st, base, "bob@example.com")
	b.team = a.team
	var bobID string
	if err := st.DB().QueryRow(`SELECT id FROM users WHERE email = 'bob@example.com'`).Scan(&bobID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec(`INSERT INTO members (team_id, user_id, role, created_at) VALUES (?, ?, 'member', '2026-01-01T00:00:00Z')`, a.team, bobID); err != nil {
		t.Fatal(err)
	}
	// A user of no team of the task.
	c := addUser(t, st, base, "carl@example.com")
	c.createTeam("Carl", "carl")
	var carlID string
	if err := st.DB().QueryRow(`SELECT id FROM users WHERE email = 'carl@example.com'`).Scan(&carlID); err != nil {
		t.Fatal(err)
	}

	project := a.mustCreate("/projects", map[string]string{"name": "Engine", "key": "ENG"})
	_, data = a.do(http.MethodGet, "/projects/"+project+"/states", nil)
	var states []struct{ ID, Name string }
	a.mustJSON(data, &states)
	task := a.mustCreate("/tasks", map[string]any{"title": "Export", "projectId": project, "stateId": states[0].ID})

	if code := b.status(http.MethodPost, "/tasks/"+task+"/room/messages", map[string]string{"text": "From Bob."}); code != http.StatusNoContent {
		t.Fatalf("message of Bob: %d", code)
	}
	if code := a.status(http.MethodPost, "/tasks/"+task+"/room/messages", map[string]string{"text": "From Ann."}); code != http.StatusNoContent {
		t.Fatalf("message of Ann: %d", code)
	}
	if code := b.status(http.MethodPatch, "/tasks/"+task, map[string]string{"stateId": states[1].ID}); code != http.StatusOK {
		t.Fatalf("move by Bob: %d", code)
	}
	if resp, data := upload(t, b, task, "notes.txt", "text/plain", []byte("notes")); resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload by Bob: %d %s", resp.StatusCode, data)
	}

	_, data = a.do(http.MethodGet, "/tasks/"+task+"/room/events", nil)
	var events []eventView
	if err := json.Unmarshal(data, &events); err != nil {
		t.Fatal(err)
	}
	want := map[string]authorView{
		"message:From Bob.": {bobID, "bob@example.com"},
		"message:From Ann.": {reg.User.ID, "Ann"},
		"state_changed:":    {bobID, "bob@example.com"},
		"attachment:":       {bobID, "bob@example.com"},
	}
	for _, ev := range events {
		text, _ := ev.Payload["text"].(string)
		w, ok := want[ev.Type+":"+text]
		if !ok {
			continue
		}
		delete(want, ev.Type+":"+text)
		if ev.Payload["by"] != "user" || ev.Payload["userId"] != w.ID {
			t.Errorf("%s %q stores by %v user %v, want user %s", ev.Type, text, ev.Payload["by"], ev.Payload["userId"], w.ID)
		}
		if ev.Author == nil || *ev.Author != w {
			t.Errorf("%s %q has the author %+v, want %+v", ev.Type, text, ev.Author, w)
		}
	}
	if len(want) > 0 {
		t.Fatalf("events not found: %v\n%s", want, data)
	}

	// The assignee of a task is a member of its team.
	if code := a.status(http.MethodPatch, "/tasks/"+task, map[string]string{"assigneeId": carlID}); code != http.StatusBadRequest {
		t.Errorf("assign a user of another team: %d, want 400", code)
	}
	if code := a.status(http.MethodPost, "/tasks", map[string]any{"title": "x", "assigneeId": carlID}); code != http.StatusBadRequest {
		t.Errorf("create with a user of another team: %d, want 400", code)
	}
	if code := a.status(http.MethodPatch, "/tasks/"+task, map[string]string{"assigneeId": bobID}); code != http.StatusOK {
		t.Errorf("assign a member: %d, want 200", code)
	}
}
