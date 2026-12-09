package httpapi_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/models"
)

type inboxRow struct {
	ID           string
	TaskID       string
	Type         string
	Text         string
	ReadAt       *string
	SnoozedUntil *string
	Actor        struct{ Kind, ID, Name string }
	Task         struct{ Identifier, Title, RoomStatus string }
}

func inbox(c *client, query string) []inboxRow {
	c.t.Helper()
	resp, data := c.do(http.MethodGet, "/notifications"+query, nil)
	if resp.StatusCode != http.StatusOK {
		c.t.Fatalf("inbox: %d %s", resp.StatusCode, data)
	}
	var rows []inboxRow
	c.mustJSON(data, &rows)
	return rows
}

func unread(c *client) int {
	c.t.Helper()
	_, data := c.do(http.MethodGet, "/notifications/count", nil)
	var n struct{ Unread int }
	c.mustJSON(data, &n)
	return n.Unread
}

// TestInbox follows a task through the inbox: a comment and an assignment
// notify the people who follow it, one row for each task; read, snooze,
// delete and unsubscribe work as in Linear.
func TestInbox(t *testing.T) {
	f := newRoleFixture(t)
	owner, m := f.as[models.RoleOwner], f.as[models.RoleMember]

	_, data := owner.do(http.MethodPost, "/tasks", map[string]any{"title": "Ship the inbox"})
	var task struct{ ID string }
	owner.mustJSON(data, &task)

	// A comment of the member notifies the creator, not the member.
	if code := m.status(http.MethodPost, "/tasks/"+task.ID+"/room/messages", map[string]string{"text": "Looks good"}); code >= 300 {
		t.Fatalf("comment: %d", code)
	}
	rows := inbox(owner, "")
	if len(rows) != 1 || rows[0].Type != "comment" || rows[0].Text != "Looks good" || rows[0].Actor.Kind != "user" ||
		rows[0].Task.Title != "Ship the inbox" || rows[0].Task.RoomStatus != "idle" || rows[0].ReadAt != nil {
		t.Fatalf("owner inbox: %+v", rows)
	}
	if got := inbox(m, ""); len(got) != 0 {
		t.Fatalf("the member is told about their own comment: %+v", got)
	}
	if unread(owner) != 1 {
		t.Fatal("unread count")
	}

	// The member wrote in the room, so follows it: the reply of the owner
	// notifies the member and reads the owner's row.
	owner.status(http.MethodPost, "/tasks/"+task.ID+"/room/messages", map[string]string{"text": "Thanks"})
	if got := inbox(m, ""); len(got) != 1 || got[0].Text != "Thanks" {
		t.Fatalf("member inbox: %+v", got)
	}
	if unread(owner) != 0 {
		t.Fatal("acting in the room reads the notification")
	}

	// Assigning the task to the member updates the same row.
	owner.status(http.MethodPatch, "/tasks/"+task.ID, map[string]any{"assigneeId": f.ids[models.RoleMember]})
	got := inbox(m, "")
	if len(got) != 1 || got[0].Type != "assigned" {
		t.Fatalf("assigned: %+v", got)
	}
	id := got[0].ID

	// Read, unread, read all.
	m.status(http.MethodPost, "/notifications/"+id+"/read", nil)
	if unread(m) != 0 {
		t.Fatal("read")
	}
	m.status(http.MethodPost, "/notifications/"+id+"/unread", nil)
	if unread(m) != 1 {
		t.Fatal("unread")
	}
	m.status(http.MethodPost, "/notifications/read-all", nil)
	if unread(m) != 0 {
		t.Fatal("read all")
	}
	// Another person cannot change the row.
	if code := owner.status(http.MethodPost, "/notifications/"+id+"/read", nil); code != http.StatusNotFound {
		t.Fatalf("another person's notification: %d", code)
	}

	// Snooze hides the row; new activity brings it back unread.
	until := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	m.status(http.MethodPost, "/notifications/"+id+"/snooze", map[string]string{"until": until})
	if len(inbox(m, "")) != 0 || len(inbox(m, "?snoozed=true")) != 1 {
		t.Fatal("snooze")
	}
	owner.status(http.MethodPost, "/tasks/"+task.ID+"/room/messages", map[string]string{"text": "Ping"})
	if got := inbox(m, ""); len(got) != 1 || got[0].SnoozedUntil != nil || got[0].ReadAt != nil {
		t.Fatalf("activity ends the snooze: %+v", got)
	}

	// Delete the read rows; new activity brings the row back.
	m.status(http.MethodPost, "/notifications/"+id+"/read", nil)
	m.status(http.MethodPost, "/notifications/archive-read", nil)
	if len(inbox(m, "")) != 0 {
		t.Fatal("archive read")
	}
	owner.status(http.MethodPost, "/tasks/"+task.ID+"/room/messages", map[string]string{"text": "Again"})
	if len(inbox(m, "")) != 1 {
		t.Fatal("activity brings a deleted row back")
	}

	// Unsubscribe deletes the row and stops the notifications.
	_, data = m.do(http.MethodPut, "/tasks/"+task.ID+"/subscription", map[string]bool{"subscribed": false})
	var sub struct{ Subscribed bool }
	m.mustJSON(data, &sub)
	owner.status(http.MethodPost, "/tasks/"+task.ID+"/room/messages", map[string]string{"text": "Hello?"})
	if got := inbox(m, ""); len(got) != 0 || sub.Subscribed {
		t.Fatalf("unsubscribed: %+v", got)
	}
	_, data = m.do(http.MethodGet, "/tasks/"+task.ID+"/subscription", nil)
	m.mustJSON(data, &sub)
	if sub.Subscribed {
		t.Fatal("subscription")
	}
}
