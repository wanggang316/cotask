package httpapi_test

import (
	"net/http"
	"testing"
)

func TestNewEndpointsSmoke(t *testing.T) {
	srv := newTestServer(t)
	c := &client{t: t, base: srv.URL + "/api"}

	// bootstrap user
	_, data := c.do(http.MethodPost, "/auth/register", map[string]string{
		"email": "s@example.com", "password": "secret123", "name": "S",
	})
	var auth struct{ Token string }
	c.mustJSON(data, &auth)
	c.token = auth.Token
	c.useFirstTeam()

	// settings: default then patch
	resp, data := c.do(http.MethodGet, "/settings", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("get settings: %d %s", resp.StatusCode, data)
	}
	var s struct {
		Theme       string         `json:"theme"`
		Preferences map[string]any `json:"preferences"`
	}
	c.mustJSON(data, &s)
	if s.Theme != "system" {
		t.Fatalf("default theme: %q", s.Theme)
	}
	resp, data = c.do(http.MethodPatch, "/settings", map[string]any{
		"theme":       "dark",
		"preferences": map[string]any{"a": 1},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("patch settings: %d %s", resp.StatusCode, data)
	}
	c.mustJSON(data, &s)
	if s.Theme != "dark" || s.Preferences["a"] == nil {
		t.Fatalf("patched settings wrong: %s", data)
	}

	// agents/runtimes/chat lists are empty arrays
	for _, p := range []string{"/agents", "/runtimes", "/chat/sessions"} {
		resp, data = c.do(http.MethodGet, p, nil)
		if resp.StatusCode != 200 {
			t.Fatalf("get %s: %d %s", p, resp.StatusCode, data)
		}
		if string(data) != "[]\n" && string(data) != "[]" {
			t.Fatalf("expected empty array for %s, got %s", p, data)
		}
	}

	// daemon register -> creates runtime + default agent, then chat works
	resp, data = c.do(http.MethodPost, "/daemon/register", map[string]any{
		"daemonId":   "dmn-1",
		"deviceName": "Mac",
		"cliVersion": "0.0.1",
		"runtimes":   []map[string]string{{"provider": "claude", "version": "1.0", "name": "claude"}},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("register: %d %s", resp.StatusCode, data)
	}
	var reg struct {
		Runtimes []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"runtimes"`
	}
	c.mustJSON(data, &reg)
	if len(reg.Runtimes) != 1 || reg.Runtimes[0].Status != "online" {
		t.Fatalf("register runtimes: %s", data)
	}
	rid := reg.Runtimes[0].ID

	_, data = c.do(http.MethodGet, "/agents", nil)
	var agents []struct {
		ID            string `json:"id"`
		Name          string `json:"name"`
		Provider      string `json:"provider"`
		RuntimeStatus string `json:"runtimeStatus"`
	}
	c.mustJSON(data, &agents)
	if len(agents) != 1 || agents[0].Name != "Claude" || agents[0].RuntimeStatus != "online" {
		t.Fatalf("auto agent: %s", data)
	}
	agentID := agents[0].ID

	// create chat session + send message -> enqueues a task
	resp, data = c.do(http.MethodPost, "/chat/sessions", map[string]any{"agentId": agentID, "title": "Hi"})
	if resp.StatusCode != 201 {
		t.Fatalf("create session: %d %s", resp.StatusCode, data)
	}
	var sess struct{ ID string }
	c.mustJSON(data, &sess)

	resp, data = c.do(http.MethodPost, "/chat/sessions/"+sess.ID+"/messages", map[string]any{"content": "hello"})
	if resp.StatusCode != 201 {
		t.Fatalf("send message: %d %s", resp.StatusCode, data)
	}
	var sent struct{ MessageID, TaskID string }
	c.mustJSON(data, &sent)
	if sent.TaskID == "" || sent.MessageID == "" {
		t.Fatalf("send result: %s", data)
	}

	// pending-task reflects the queued task
	_, data = c.do(http.MethodGet, "/chat/sessions/"+sess.ID+"/pending-task", nil)
	var pending struct{ TaskID, Status string }
	c.mustJSON(data, &pending)
	if pending.TaskID != sent.TaskID || pending.Status != "queued" {
		t.Fatalf("pending: %s", data)
	}

	// daemon claims the task atomically
	resp, data = c.do(http.MethodPost, "/daemon/runtimes/"+rid+"/tasks/claim", map[string]any{})
	if resp.StatusCode != 200 {
		t.Fatalf("claim: %d %s", resp.StatusCode, data)
	}
	var claim struct {
		Task *struct {
			ID       string `json:"id"`
			Provider string `json:"provider"`
			Prompt   string `json:"prompt"`
		} `json:"task"`
	}
	c.mustJSON(data, &claim)
	if claim.Task == nil || claim.Task.ID != sent.TaskID || claim.Task.Provider != "claude" || claim.Task.Prompt != "hello" {
		t.Fatalf("claim task: %s", data)
	}

	// second claim returns null
	_, data = c.do(http.MethodPost, "/daemon/runtimes/"+rid+"/tasks/claim", map[string]any{})
	c.mustJSON(data, &claim)
	if claim.Task != nil {
		t.Fatalf("expected empty claim, got %s", data)
	}

	// start + messages + complete drive the lifecycle
	if resp, _ = c.do(http.MethodPost, "/daemon/tasks/"+sent.TaskID+"/start", map[string]any{}); resp.StatusCode != 204 {
		t.Fatalf("start: %d", resp.StatusCode)
	}
	if resp, _ = c.do(http.MethodPost, "/daemon/tasks/"+sent.TaskID+"/messages", map[string]any{
		"messages": []map[string]any{{"seq": 1, "type": "text", "content": "thinking..."}},
	}); resp.StatusCode != 204 {
		t.Fatalf("messages: %d", resp.StatusCode)
	}
	_, data = c.do(http.MethodGet, "/tasks/"+sent.TaskID+"/messages", nil)
	var tmsgs []struct {
		Seq     int    `json:"seq"`
		Content string `json:"content"`
	}
	c.mustJSON(data, &tmsgs)
	if len(tmsgs) != 1 || tmsgs[0].Seq != 1 {
		t.Fatalf("task messages: %s", data)
	}
	if resp, _ = c.do(http.MethodPost, "/daemon/tasks/"+sent.TaskID+"/complete", map[string]any{
		"output": "done!", "sessionId": "agent-sess", "workDir": "/tmp", "usage": []any{},
	}); resp.StatusCode != 204 {
		t.Fatalf("complete: %d", resp.StatusCode)
	}

	// transcript now has user + assistant, session has unread
	_, data = c.do(http.MethodGet, "/chat/sessions/"+sess.ID+"/messages", nil)
	var msgs []struct {
		Role      string `json:"role"`
		Content   string `json:"content"`
		ElapsedMs *int64 `json:"elapsedMs"`
	}
	c.mustJSON(data, &msgs)
	if len(msgs) != 2 || msgs[1].Role != "assistant" || msgs[1].Content != "done!" || msgs[1].ElapsedMs == nil {
		t.Fatalf("transcript: %s", data)
	}
	_, data = c.do(http.MethodGet, "/chat/sessions", nil)
	var sessions []struct {
		ID        string `json:"id"`
		HasUnread bool   `json:"hasUnread"`
	}
	c.mustJSON(data, &sessions)
	if len(sessions) != 1 || !sessions[0].HasUnread {
		t.Fatalf("unread: %s", data)
	}
	if resp, _ = c.do(http.MethodPost, "/chat/sessions/"+sess.ID+"/read", nil); resp.StatusCode != 204 {
		t.Fatalf("read: %d", resp.StatusCode)
	}

	// public SSE stream rejects a missing token (and the route is reachable)
	noauth := &client{t: t, base: srv.URL + "/api"}
	if resp, _ = noauth.do(http.MethodGet, "/chat/sessions/"+sess.ID+"/stream", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("stream without token: %d", resp.StatusCode)
	}

	// lark create without server key -> 500 (route wired, validation reached)
	resp, _ = c.do(http.MethodPost, "/integrations/lark/bindings", map[string]any{
		"appId": "cli_x", "appSecret": "sec", "verificationToken": "vt",
	})
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("lark create expected 500 (no key), got %d", resp.StatusCode)
	}
	// lark bindings list works and is empty
	_, data = c.do(http.MethodGet, "/integrations/lark/bindings", nil)
	if string(data) != "[]\n" {
		t.Fatalf("lark list: %s", data)
	}
}
