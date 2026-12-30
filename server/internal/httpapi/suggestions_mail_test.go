package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/auth"
	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/db"
	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/httpapi"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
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

func TestLookAroundDeduplicatesInFlightScanAndSweepsOrphans(t *testing.T) {
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	st := store.New(database)
	api := httpapi.New(st, auth.NewIssuer("test-secret"), config.Config{CORSOrigin: "*", UploadDir: t.TempDir()})
	srv := httptest.NewServer(api.Router())
	t.Cleanup(srv.Close)

	f := newTableFixtureOn(t, srv)
	c := f.c
	projectID := f.projectID

	// 1. Trigger look-around twice while queued: second call returns existing jobId without duplicates.
	runScan := func() string {
		t.Helper()
		resp, data := c.do(http.MethodPost, "/projects/"+projectID+"/bot/look-around/run", map[string]any{"focus": "hygiene"})
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("run look-around: %d %s", resp.StatusCode, data)
		}
		var out struct {
			JobID string `json:"jobId"`
		}
		c.mustJSON(data, &out)
		if out.JobID == "" {
			t.Fatalf("empty jobId: %s", data)
		}
		return out.JobID
	}

	firstID := runScan()
	secondID := runScan()
	if secondID != firstID {
		t.Fatalf("dedupe while queued: got %q, want existing %q", secondID, firstID)
	}
	var activeScans int
	if err := database.QueryRow(`SELECT COUNT(*) FROM agent_tasks WHERE project_id = ? AND role = ? AND status IN ('queued', 'dispatched', 'running')`,
		projectID, engine.BotScanRole).Scan(&activeScans); err != nil {
		t.Fatal(err)
	}
	if activeScans != 1 {
		t.Fatalf("active bot_scan rows = %d, want 1", activeScans)
	}

	// Claim the scan (moves to dispatched) and verify another trigger still returns the same jobId.
	scanJob := f.mustClaim("turn")
	if scanJob.ID != firstID {
		t.Fatalf("claimed job %q != %q", scanJob.ID, firstID)
	}
	if thirdID := runScan(); thirdID != firstID {
		t.Fatalf("dedupe while dispatched: got %q, want %q", thirdID, firstID)
	}

	// Queue a direct chat turn on the same agent (max_concurrent_tasks = 1).
	// While the dispatched bot_scan occupies the agent slot, ClaimTask must not dequeue the chat turn.
	resp, data := c.do(http.MethodPost, "/chat/sessions", map[string]any{"agentId": f.agentID, "title": "Direct check"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create chat: %d %s", resp.StatusCode, data)
	}
	var chatSess struct {
		ID string `json:"id"`
	}
	c.mustJSON(data, &chatSess)
	resp, data = c.do(http.MethodPost, "/chat/sessions/"+chatSess.ID+"/messages", map[string]any{"content": "Are you free?"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("send chat msg: %d %s", resp.StatusCode, data)
	}
	if blocked := f.claim(); blocked != nil {
		t.Fatalf("expected chat turn blocked while bot_scan occupies slot, got %+v", blocked)
	}

	// Simulate the runtime going offline past runtimeOnlineWindow and run RunSweeper.
	staleSeen := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339Nano)
	if _, err := database.Exec(`UPDATE runtimes SET last_seen_at = ? WHERE id = ?`, staleSeen, f.runtimeID); err != nil {
		t.Fatal(err)
	}
	sweepCtx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		api.RunSweeper(sweepCtx, 15*time.Millisecond)
		close(done)
	}()
	deadline := time.Now().Add(2 * time.Second)
	var scanStatus, scanReason string
	for time.Now().Before(deadline) {
		_ = database.QueryRow(`SELECT status, COALESCE(failure_reason, '') FROM agent_tasks WHERE id = ?`, scanJob.ID).Scan(&scanStatus, &scanReason)
		if scanStatus == "failed" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	cancel()
	<-done

	if scanStatus != "failed" || scanReason != "heartbeat_expired" {
		t.Fatalf("swept scan status=%q reason=%q, want failed/heartbeat_expired", scanStatus, scanReason)
	}

	// Bring runtime back online: ClaimTask must now dequeue the waiting chat turn.
	freshSeen := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := database.Exec(`UPDATE runtimes SET last_seen_at = ? WHERE id = ?`, freshSeen, f.runtimeID); err != nil {
		t.Fatal(err)
	}
	unblocked := f.mustClaim("turn")
	if unblocked.ID == scanJob.ID {
		t.Fatalf("claimed swept scan instead of waiting chat turn")
	}

	// A new TriggerLookAround now enqueues a fresh bot_scan job.
	freshScanID := runScan()
	if freshScanID == firstID {
		t.Fatalf("expected fresh bot_scan after previous orphan was swept, got same %q", freshScanID)
	}

	// Age the newly queued scan past the 30-minute TTL: TriggerLookAround must
	// sweep it first and enqueue a replacement rather than returning the stale ID.
	staleCreated := time.Now().UTC().Add(-31 * time.Minute).Format(time.RFC3339Nano)
	if _, err := database.Exec(`UPDATE agent_tasks SET created_at = ? WHERE id = ?`, staleCreated, freshScanID); err != nil {
		t.Fatal(err)
	}
	replacementID := runScan()
	if replacementID == freshScanID {
		t.Fatalf("expected TriggerLookAround to replace TTL-expired scan %q", freshScanID)
	}
	var expiredStatus, expiredReason string
	if err := database.QueryRow(`SELECT status, COALESCE(failure_reason, '') FROM agent_tasks WHERE id = ?`, freshScanID).Scan(&expiredStatus, &expiredReason); err != nil {
		t.Fatal(err)
	}
	if expiredStatus != "failed" || expiredReason != "scan_ttl_expired" {
		t.Fatalf("expired scan status=%q reason=%q, want failed/scan_ttl_expired", expiredStatus, expiredReason)
	}
}
