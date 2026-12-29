package httpapi_test

import (
	"net/http"
	"testing"
)

// ADR 0017: a room message with a client id is written once, and the
// receipt finds it.
func TestRoomMessageReceipt(t *testing.T) {
	f := newRoomFixture(t)
	task := f.newTask("Outbox", "Backlog")
	path := "/tasks/" + task.ID + "/room/messages/m-1"
	check := func(method, text string) map[string]any {
		t.Helper()
		var body any
		if method == http.MethodPost {
			body = map[string]string{"text": text}
		}
		resp, data := f.c.do(method, path, body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %s", method, resp.StatusCode, data)
		}
		var receipt struct {
			Accepted bool
			Event    map[string]any
		}
		f.c.mustJSON(data, &receipt)
		if receipt.Accepted != (receipt.Event != nil) {
			t.Fatalf("inconsistent receipt: %s", data)
		}
		return receipt.Event
	}
	if check(http.MethodGet, "") != nil {
		t.Fatal("receipt before the message")
	}
	first := check(http.MethodPost, "original")
	if first == nil {
		t.Fatal("no event")
	}
	again := check(http.MethodPost, "retry")
	if again["seq"] != first["seq"] || again["payload"].(map[string]any)["text"] != "original" {
		t.Fatalf("a repeat wrote again: %+v", again)
	}
	if got := check(http.MethodGet, ""); got["seq"] != first["seq"] {
		t.Fatalf("receipt: %+v", got)
	}

	var events []struct {
		Type    string
		Payload map[string]any
	}
	_, data := f.c.do(http.MethodGet, "/tasks/"+task.ID+"/room/events", nil)
	f.c.mustJSON(data, &events)
	n := 0
	for _, ev := range events {
		if ev.Type == "message" && ev.Payload["clientId"] == "m-1" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d messages with the client id", n)
	}

	if resp, _ := f.c.do(http.MethodPost, "/tasks/"+task.ID+"/room/messages/bad%20id", map[string]string{"text": "x"}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid client id: %d", resp.StatusCode)
	}
}

// ADR 0017: a chat message with a client id starts one turn, and the
// receipt finds it; the id of another session is a conflict.
func TestChatMessageReceipt(t *testing.T) {
	f := newRoomFixture(t)
	session := func() string {
		resp, data := f.c.do(http.MethodPost, "/chat/sessions", map[string]any{"agentId": f.agentID, "title": "Hi"})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create session: %d %s", resp.StatusCode, data)
		}
		var s struct{ ID string }
		f.c.mustJSON(data, &s)
		return s.ID
	}
	sid := session()
	base := "/chat/sessions/" + sid + "/messages/"

	var receipt struct {
		Accepted          bool
		MessageID, TaskID string
	}
	_, data := f.c.do(http.MethodGet, base+"c-1", nil)
	f.c.mustJSON(data, &receipt)
	if receipt.Accepted {
		t.Fatal("receipt before the message")
	}

	resp, data := f.c.do(http.MethodPost, base+"c-1", map[string]any{"content": "hello"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("send: %d %s", resp.StatusCode, data)
	}
	var sent struct{ MessageID, TaskID string }
	f.c.mustJSON(data, &sent)
	if sent.MessageID != "c-1" || sent.TaskID == "" {
		t.Fatalf("send result: %s", data)
	}

	resp, data = f.c.do(http.MethodPost, base+"c-1", map[string]any{"content": "hello again"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("repeat: %d %s", resp.StatusCode, data)
	}
	var again struct{ MessageID, TaskID string }
	f.c.mustJSON(data, &again)
	if again.TaskID != sent.TaskID {
		t.Fatalf("a repeat started another turn: %s", data)
	}

	_, data = f.c.do(http.MethodGet, base+"c-1", nil)
	f.c.mustJSON(data, &receipt)
	if !receipt.Accepted || receipt.TaskID != sent.TaskID {
		t.Fatalf("receipt: %s", data)
	}

	var msgs []struct{ ID, Role string }
	_, data = f.c.do(http.MethodGet, "/chat/sessions/"+sid+"/messages", nil)
	f.c.mustJSON(data, &msgs)
	users := 0
	for _, m := range msgs {
		if m.Role == "user" {
			users++
		}
	}
	if users != 1 {
		t.Fatalf("%d user messages", users)
	}

	other := session()
	if resp, data := f.c.do(http.MethodPost, "/chat/sessions/"+other+"/messages/c-1", map[string]any{"content": "x"}); resp.StatusCode != http.StatusConflict {
		t.Fatalf("an id of another session: %d %s", resp.StatusCode, data)
	}
}
