package httpapi_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
)

func doWithTurnToken(t *testing.T, c *client, turnToken, method, path string, body any) (int, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if c.team != "" {
		req.Header.Set("X-Cotask-Team", c.team)
	}
	if turnToken != "" {
		req.Header.Set("X-Cotask-Turn-Token", turnToken)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, data
}

func TestLookAroundScanReadOnlyGuardAndSuggestions(t *testing.T) {
	srv, api := newTestAPI(t)
	f := newTableFixtureOn(t, srv)
	c := f.c
	projectID := f.projectID

	// Interval < 30m must be rejected.
	resp, data := c.do(http.MethodPatch, "/projects/"+projectID+"/bot/look-around", map[string]any{
		"enabled":     true,
		"intervalMin": 10,
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("intervalMin < 30 status = %d (%s), want 400", resp.StatusCode, data)
	}

	resp, data = c.do(http.MethodPatch, "/projects/"+projectID+"/bot/look-around", map[string]any{
		"enabled":     true,
		"intervalMin": 60,
		"focus":       "flaky tests and dead code",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("enable look-around = %d (%s)", resp.StatusCode, data)
	}
	var cfg models.LookAroundSettings
	c.mustJSON(data, &cfg)
	if !cfg.Enabled || cfg.IntervalMin != 60 || cfg.NextAt == nil {
		t.Fatalf("unexpected look-around cfg: %+v", cfg)
	}

	// TickSchedules past NextAt triggers a read-only bot_scan job without bumping Streak.
	nextAt, err := time.Parse(time.RFC3339Nano, *cfg.NextAt)
	if err != nil {
		t.Fatalf("parse nextAt: %v", err)
	}
	tickAt(t, api, nextAt.Add(time.Minute))
	job := f.mustClaim("turn")
	scanToken := job.Env["COTASK_TURN_TOKEN"]
	if job.Env["COTASK_ROLE"] != engine.BotScanRole {
		t.Fatalf("expected COTASK_ROLE=bot_scan, got %q", job.Env["COTASK_ROLE"])
	}

	// Interactive bot state must NOT show working or polluted JobID.
	resp, data = c.do(http.MethodGet, "/projects/"+projectID+"/bot", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get bot = %d", resp.StatusCode)
	}
	var botView models.ProjectBot
	c.mustJSON(data, &botView)
	if botView.Working || botView.JobID != "" {
		t.Fatalf("bot_scan must not touch interactive BotState: %+v", botView)
	}

	// Strict read-only guard: GET project state allowed.
	if code, body := doWithTurnToken(t, c, scanToken, http.MethodGet, "/tasks", nil); code != http.StatusOK {
		t.Fatalf("bot_scan GET /tasks = %d (%s), want 200", code, body)
	}
	// Mutations on tasks, charter, memory, settings, mail must all be 403!
	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, "/tasks", map[string]any{"title": "Nope", "projectId": projectID}},
		{http.MethodPatch, "/projects/" + projectID + "/bot/charter", map[string]any{"purpose": "Nope"}},
		{http.MethodPost, "/projects/" + projectID + "/bot/memory/facts", map[string]any{"content": "Nope"}},
		{http.MethodPatch, "/projects/" + projectID + "/bot/settings", map[string]any{"codeWorkMode": "direct"}},
		{http.MethodPost, "/mail", map[string]any{"kind": "question", "toProjectId": projectID, "body": "hi"}},
	} {
		if code, body := doWithTurnToken(t, c, scanToken, tc.method, tc.path, tc.body); code != http.StatusForbidden {
			t.Fatalf("bot_scan %s %s = %d (%s), want 403", tc.method, tc.path, code, body)
		}
	}

	// Recording a suggestion IS allowed for bot_scan.
	code, body := doWithTurnToken(t, c, scanToken, http.MethodPost, "/projects/"+projectID+"/bot/suggestions", map[string]any{
		"dedupeKey": "flaky-auth-test",
		"title":     "Stabilize auth timeout test",
		"rationale": "Auth test sleeps 50ms and flakes under -race.",
		"proposedTask": map[string]any{
			"title":     "Stabilize auth timeout test",
			"doneMeans": "go test -race -count=10 passes",
			"priority":  2,
		},
	})
	if code != http.StatusCreated {
		t.Fatalf("bot_scan add suggestion = %d (%s), want 201", code, body)
	}
	// Duplicate open suggestion with same dedupeKey dedupes cleanly.
	code, body = doWithTurnToken(t, c, scanToken, http.MethodPost, "/projects/"+projectID+"/bot/suggestions", map[string]any{
		"dedupeKey": "flaky-auth-test",
		"title":     "Duplicate title",
		"rationale": "dup",
	})
	if code != http.StatusOK || !strings.Contains(string(body), `"deduped":true`) {
		t.Fatalf("duplicate suggestion = %d (%s), want 200 deduped", code, body)
	}

	// Deliver bot_scan: waiting verdict rejected, quiet accepted.
	if dcode, _ := f.deliver(job, "waiting", "ask"); dcode != http.StatusUnprocessableEntity {
		t.Fatalf("bot_scan deliver waiting = %d, want 422", dcode)
	}
	if dcode, dbody := f.deliver(job, "quiet", "scan done"); dcode != http.StatusOK {
		t.Fatalf("bot_scan deliver quiet = %d (%s), want 200", dcode, dbody)
	}
	f.complete(job, "", "")

	// List open suggestions and accept -> atomically creates task & links taskId.
	resp, data = c.do(http.MethodGet, "/projects/"+projectID+"/bot/suggestions?status=open", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list suggestions = %d (%s)", resp.StatusCode, data)
	}
	var list []models.BotSuggestion
	c.mustJSON(data, &list)
	if len(list) != 1 {
		t.Fatalf("open suggestions = %d, want 1", len(list))
	}
	resp, data = c.do(http.MethodPost, "/projects/"+projectID+"/bot/suggestions/"+list[0].ID+"/accept", nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("accept suggestion = %d (%s)", resp.StatusCode, data)
	}
	var accepted struct {
		Suggestion models.BotSuggestion `json:"suggestion"`
		Task       models.Task          `json:"task"`
	}
	c.mustJSON(data, &accepted)
	if accepted.Suggestion.Status != "accepted" || accepted.Suggestion.TaskID == nil || *accepted.Suggestion.TaskID != accepted.Task.ID {
		t.Fatalf("accept did not link task: %+v", accepted)
	}
	if accepted.Task.DoneMeans != "go test -race -count=10 passes" {
		t.Fatalf("task doneMeans = %q", accepted.Task.DoneMeans)
	}

	// Add second suggestion, dismiss it -> 14-day suppression blocks re-adding same key.
	resp, data = c.do(http.MethodPost, "/projects/"+projectID+"/bot/suggestions", map[string]any{
		"dedupeKey": "cleanup-css",
		"title":     "Remove unused CSS",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("add suggestion 2 = %d (%s)", resp.StatusCode, data)
	}
	var add2 struct {
		Suggestion models.BotSuggestion `json:"suggestion"`
	}
	c.mustJSON(data, &add2)
	resp, data = c.do(http.MethodPost, "/projects/"+projectID+"/bot/suggestions/"+add2.Suggestion.ID+"/dismiss", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("dismiss suggestion = %d (%s)", resp.StatusCode, data)
	}

	resp, data = c.do(http.MethodPost, "/projects/"+projectID+"/bot/suggestions", map[string]any{
		"dedupeKey": "cleanup-css",
		"title":     "Remove unused CSS again",
	})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(data), `"suppressed":true`) {
		t.Fatalf("dismissed key should be suppressed: %d %s", resp.StatusCode, data)
	}
}

func TestCrossBotDiscoveryAndTypedMail(t *testing.T) {
	f := newTableFixture(t)
	c := f.c
	projA := f.projectID

	// Create second project Beta and assign the bot/owner agent.
	resp, data := c.do(http.MethodPost, "/projects", map[string]any{
		"name": "Beta", "key": "BET",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create Beta project: %d %s", resp.StatusCode, data)
	}
	var projBObj struct {
		ID string `json:"id"`
	}
	c.mustJSON(data, &projBObj)
	projB := projBObj.ID
	resp, data = c.do(http.MethodPatch, "/projects/"+projB, map[string]any{
		"botAgentId": f.agentID, "ownerAgentId": f.agentID,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set Beta bot: %d %s", resp.StatusCode, data)
	}

	// GET /bots lists both active team bots.
	resp, data = c.do(http.MethodGet, "/bots", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /bots = %d %s", resp.StatusCode, data)
	}
	var bots []models.TeamBot
	c.mustJSON(data, &bots)
	if len(bots) != 2 {
		t.Fatalf("team bots = %d, want 2", len(bots))
	}

	// Wake Alpha bot so we have a real bot turn token for Alpha.
	resp, data = c.do(http.MethodPost, "/projects/"+projA+"/channel/messages", map[string]any{"text": "Coordinate with Beta"})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("post channel msg: %d %s", resp.StatusCode, data)
	}
	alphaJob := f.mustClaim("turn")
	alphaToken := alphaJob.Env["COTASK_TURN_TOKEN"]

	// Alpha bot can read GET /bots.
	if code, body := doWithTurnToken(t, c, alphaToken, http.MethodGet, "/bots", nil); code != http.StatusOK {
		t.Fatalf("bot GET /bots = %d (%s), want 200", code, body)
	}

	// 1. Handoff with toChatId="new" opens a topic chat in Beta and wakes Beta bot!
	code, body := doWithTurnToken(t, c, alphaToken, http.MethodPost, "/mail", map[string]any{
		"kind":        "handoff",
		"toProjectId": projB,
		"toChatId":    "new",
		"subject":     "API Schema v2",
		"body":        "Please migrate Beta endpoints to schema v2.",
	})
	if code != http.StatusCreated {
		t.Fatalf("handoff mail = %d (%s), want 201", code, body)
	}
	var handoff models.AgentMail
	c.mustJSON(body, &handoff)
	if handoff.ToChatID == nil || *handoff.ToChatID == "" {
		t.Fatalf("expected new topic chat id on handoff mail, got %+v", handoff)
	}
	betaJob := f.mustClaim("turn")
	betaToken := betaJob.Env["COTASK_TURN_TOKEN"]
	if !strings.Contains(betaJob.Prompt, "API Schema v2") || !strings.Contains(betaJob.Prompt, "<<COTASK_TEXT_") {
		t.Fatalf("Beta prompt missing fenced handoff content: %s", betaJob.Prompt)
	}

	// Create an open task in Alpha so we can test passive status mail + owed-reply 409.
	alphaTask := f.newTask("Track schema migration", "Backlog")

	// 2. While Beta owes Alpha a reply on the open handoff, status mail from Beta -> Alpha task MUST return 409!
	if code, body = doWithTurnToken(t, c, betaToken, http.MethodPost, "/mail", map[string]any{
		"kind":     "status",
		"toTaskId": alphaTask.ID,
		"subject":  "WIP",
		"body":     "Still looking",
	}); code != http.StatusConflict {
		t.Fatalf("status mail while owing reply = %d (%s), want 409", code, body)
	}

	// 3. Beta replies to the handoff (repeatable!) -> wakes Alpha back with fenced answer.
	if code, body = doWithTurnToken(t, c, betaToken, http.MethodPost, "/mail/"+handoff.ID+"/reply", map[string]any{
		"body": "Migration started on branch beta-v2.",
	}); code != http.StatusOK {
		t.Fatalf("reply 1 = %d (%s), want 200", code, body)
	}
	if code, body = doWithTurnToken(t, c, betaToken, http.MethodPost, "/mail/"+handoff.ID+"/reply", map[string]any{
		"body": "Migration complete and tests green.",
	}); code != http.StatusOK {
		t.Fatalf("reply 2 = %d (%s), want 200", code, body)
	}
	var replied models.AgentMail
	c.mustJSON(body, &replied)
	if len(replied.Replies) != 2 || replied.Status != "replied" {
		t.Fatalf("expected 2 replies & status=replied, got %+v", replied)
	}

	// 4. Now that Beta no longer owes a reply, status mail to Alpha's open task succeeds,
	// records EventMailStatus on the room, and NEVER wakes Alpha's task owner!
	if code, body = doWithTurnToken(t, c, betaToken, http.MethodPost, "/mail", map[string]any{
		"kind":     "status",
		"toTaskId": alphaTask.ID,
		"subject":  "FYI",
		"body":     "Beta v2 deployed to staging.",
	}); code != http.StatusCreated {
		t.Fatalf("passive status mail = %d (%s), want 201", code, body)
	}
	if dcode, _ := f.deliver(alphaJob, "handled", "done"); dcode != http.StatusOK {
		t.Fatalf("alpha deliver = %d", dcode)
	}
	f.complete(alphaJob, "", "")
	if dcode, _ := f.deliver(betaJob, "handled", "done"); dcode != http.StatusOK {
		t.Fatalf("beta deliver = %d", dcode)
	}
	f.complete(betaJob, "", "")

	// Check room events on alphaTask contain mail_status and NO owner job was enqueued for it.
	resp, data = c.do(http.MethodGet, "/tasks/"+alphaTask.ID+"/room/events", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("room events = %d %s", resp.StatusCode, data)
	}
	var roomEvents []models.RoomEvent
	c.mustJSON(data, &roomEvents)
	foundMailStatus := false
	for _, ev := range roomEvents {
		if ev.Type == engine.EventMailStatus {
			foundMailStatus = true
		}
	}
	if !foundMailStatus {
		t.Fatalf("expected mail_status event in alphaTask room, got %+v", roomEvents)
	}
	// Verify alphaTask room status is still idle (owner was NEVER woken by status mail).
	resp, data = c.do(http.MethodGet, "/tasks/"+alphaTask.ID+"/room", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get room = %d", resp.StatusCode)
	}
	var room struct {
		Status string `json:"status"`
	}
	c.mustJSON(data, &room)
	if room.Status != engine.StatusIdle {
		t.Fatalf("passive status mail must NOT wake task owner, got room status %q", room.Status)
	}

	// 5. Status mail without toTaskId -> 400; status mail to terminal task -> 400.
	if resp, data = c.do(http.MethodPost, "/mail", map[string]any{
		"kind": "status", "toProjectId": projA, "body": "missing task",
	}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status mail without toTaskId = %d (%s), want 400", resp.StatusCode, data)
	}
	resp, data = c.do(http.MethodGet, "/projects/"+projA+"/states", nil)
	var states []models.ProjectState
	c.mustJSON(data, &states)
	var doneStateID string
	for _, st := range states {
		if st.Category == models.StatusDone {
			doneStateID = st.ID
			break
		}
	}
	resp, _ = c.do(http.MethodPatch, "/tasks/"+alphaTask.ID, map[string]any{"stateId": doneStateID})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("move to done = %d", resp.StatusCode)
	}
	if resp, data = c.do(http.MethodPost, "/mail", map[string]any{
		"kind": "status", "toTaskId": alphaTask.ID, "body": "closed task",
	}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("status mail to terminal task = %d (%s), want 400", resp.StatusCode, data)
	}
}
