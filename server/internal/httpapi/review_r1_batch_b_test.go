package httpapi_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/auth"
	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/db"
	"github.com/gump/cotask/server/internal/httpapi"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

func sendSignedWebhookWithDelivery(t *testing.T, baseURL, secret, eventName, deliveryID string, payload map[string]any) (int, []byte) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(raw)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	req, err := http.NewRequest(http.MethodPost, baseURL+"/github/webhook", strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Event", eventName)
	req.Header.Set("X-Hub-Signature-256", sig)
	if deliveryID != "" {
		req.Header.Set("X-GitHub-Delivery", deliveryID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var buf []byte
	buf, _ = json.Marshal(nil)
	dec := make([]byte, 0, 256)
	tmp := make([]byte, 256)
	for {
		n, rerr := resp.Body.Read(tmp)
		if n > 0 {
			dec = append(dec, tmp[:n]...)
		}
		if rerr != nil {
			break
		}
	}
	_ = buf
	return resp.StatusCode, dec
}

// Finding #13 [Medium]: All bot_scan-allowed GET endpoints are strictly pure
// reads (zero database mutations across schedules, runs, suggestions, settings).
func TestReviewR1_13_ScanGetRequestsHaveZeroWriteEffects(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "pure-get.db")
	database, err := db.Open(dbPath)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	st := store.New(database)
	api := httpapi.New(st, auth.NewIssuer("test-secret"), config.Config{
		CORSOrigin: "*",
		UploadDir:  t.TempDir(),
	})
	srv := httptest.NewServer(api.Router())
	t.Cleanup(srv.Close)

	f := newTableFixtureOn(t, srv)
	c := f.c

	// Create a second project with no project_bot_settings row yet.
	resp, data := c.do(http.MethodPost, "/projects", map[string]any{"name": "Untouched", "key": "UNT"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create second project: %d %s", resp.StatusCode, data)
	}
	var proj2 struct{ ID string }
	c.mustJSON(data, &proj2)

	// Seed an unsettled schedule run (running run pointing at a Done task) and a due snoozed suggestion.
	resp, data = c.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":    f.projectID,
		"name":         "Unsettled schedule",
		"mode":         "create_task",
		"instructions": "Work",
		"triggers":     []map[string]any{{"cron": "0 9 * * *", "timezone": "UTC"}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create schedule: %d %s", resp.StatusCode, data)
	}
	var sc struct{ ID string }
	c.mustJSON(data, &sc)
	resp, data = c.do(http.MethodPost, "/schedules/"+sc.ID+"/run", nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("run schedule: %d %s", resp.StatusCode, data)
	}
	var run struct {
		ID     string `json:"id"`
		TaskID string `json:"taskId"`
	}
	c.mustJSON(data, &run)
	// Force-complete the created task so schedule_runs is stale/unsettled until TickSchedules runs.
	resp, data = c.do(http.MethodPatch, "/tasks/"+run.TaskID, map[string]any{
		"stateId":     f.states["Done"],
		"force":       true,
		"closeReason": "seed unsettled run",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("close schedule task: %d %s", resp.StatusCode, data)
	}

	// Seed a snoozed suggestion whose snoozed_until is already in the past.
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/suggestions", map[string]any{
		"dedupeKey": "due-snooze",
		"title":     "Due snoozed suggestion",
		"rationale": "Should project as open without mutating DB on GET",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create suggestion: %d %s", resp.StatusCode, data)
	}
	var sugRes struct {
		Suggestion struct{ ID string } `json:"suggestion"`
	}
	c.mustJSON(data, &sugRes)
	past := time.Now().UTC().Add(-10 * time.Minute).Format(time.RFC3339Nano)
	if _, err := database.Exec(`UPDATE bot_suggestions SET status = 'snoozed', snoozed_until = ? WHERE id = ?`, past, sugRes.Suggestion.ID); err != nil {
		t.Fatal(err)
	}

	// Snapshot raw DB values BEFORE invoking GET endpoints.
	var runStatusBefore, sugStatusBefore string
	var settingsRowsBefore int
	if err := database.QueryRow(`SELECT status FROM schedule_runs WHERE id = ?`, run.ID).Scan(&runStatusBefore); err != nil {
		t.Fatal(err)
	}
	if err := database.QueryRow(`SELECT status FROM bot_suggestions WHERE id = ?`, sugRes.Suggestion.ID).Scan(&sugStatusBefore); err != nil {
		t.Fatal(err)
	}
	if err := database.QueryRow(`SELECT COUNT(*) FROM project_bot_settings WHERE project_id = ?`, proj2.ID).Scan(&settingsRowsBefore); err != nil {
		t.Fatal(err)
	}
	if runStatusBefore != "running" || sugStatusBefore != "snoozed" || settingsRowsBefore != 0 {
		t.Fatalf("unexpected pre-GET snapshot: run=%q sug=%q settings=%d", runStatusBefore, sugStatusBefore, settingsRowsBefore)
	}

	// Call all GET endpoints (including scan-allowed read endpoints).
	for _, path := range []string{
		"/schedules",
		"/schedules/" + sc.ID,
		"/schedules/" + sc.ID + "/runs",
		"/projects/" + f.projectID + "/bot/suggestions?status=open",
		"/projects/" + proj2.ID + "/bot/look-around",
		"/projects/" + proj2.ID + "/bot/charter",
		"/projects/" + proj2.ID + "/bot/settings",
		"/projects/" + proj2.ID + "/bot/memory",
		"/bots",
	} {
		resp, data := c.do(http.MethodGet, path, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, resp.StatusCode, data)
		}
		if strings.Contains(path, "/bot/suggestions") && !strings.Contains(string(data), "Due snoozed suggestion") {
			t.Fatalf("GET suggestions should project expired snooze as open: %s", data)
		}
	}

	// Assert ZERO rows were mutated by any GET request!
	var runStatusAfter, sugStatusAfter string
	var settingsRowsAfter int
	_ = database.QueryRow(`SELECT status FROM schedule_runs WHERE id = ?`, run.ID).Scan(&runStatusAfter)
	_ = database.QueryRow(`SELECT status FROM bot_suggestions WHERE id = ?`, sugRes.Suggestion.ID).Scan(&sugStatusAfter)
	_ = database.QueryRow(`SELECT COUNT(*) FROM project_bot_settings WHERE project_id = ?`, proj2.ID).Scan(&settingsRowsAfter)
	if runStatusAfter != "running" || sugStatusAfter != "snoozed" || settingsRowsAfter != 0 {
		t.Fatalf("GET endpoints mutated DB rows! run=%q sug=%q settings=%d", runStatusAfter, sugStatusAfter, settingsRowsAfter)
	}

	// Scheduler maintenance tick DOES settle runs and unsnooze due suggestions cleanly.
	tickAt(t, api, time.Now().UTC())
	_ = database.QueryRow(`SELECT status FROM schedule_runs WHERE id = ?`, run.ID).Scan(&runStatusAfter)
	_ = database.QueryRow(`SELECT status FROM bot_suggestions WHERE id = ?`, sugRes.Suggestion.ID).Scan(&sugStatusAfter)
	if runStatusAfter != "completed" || sugStatusAfter != "open" {
		t.Fatalf("TickSchedules should settle runs & unsnooze suggestions: run=%q sug=%q", runStatusAfter, sugStatusAfter)
	}
}

// Finding #14 [Medium]: Engine workflow state moves bump tasks.version and
// clear waiting fields / active waits on terminal states.
func TestReviewR1_14_EngineMoveBumpsVersionAndRejectsStalePatch(t *testing.T) {
	f := newTableFixture(t)
	c := f.c

	// Create a task in Backlog (no immediate engine move) with waitingNote + wakeup.
	resp, data := c.do(http.MethodPost, "/tasks", map[string]any{
		"title":       "Version bumped by engine",
		"projectId":   f.projectID,
		"stateId":     f.states["Backlog"],
		"waitingNote": "Waiting for go-ahead",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create task: %d %s", resp.StatusCode, data)
	}
	var tk struct {
		ID      string `json:"id"`
		Version int64  `json:"version"`
	}
	c.mustJSON(data, &tk)

	// Move to Todo -> HTTP move bumps version (1 -> 2) AND engine move Todo -> In Progress bumps version (2 -> 3)!
	resp, data = c.do(http.MethodPatch, "/tasks/"+tk.ID, map[string]any{
		"stateId": f.states["Todo"],
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("move to Todo: %d %s", resp.StatusCode, data)
	}
	var afterInProgress struct {
		Version int64  `json:"version"`
		State   string `json:"state"`
	}
	c.mustJSON(data, &afterInProgress)
	if afterInProgress.State != "In Progress" || afterInProgress.Version != tk.Version+2 {
		t.Fatalf("expected In Progress with version %d (HTTP + engine move), got %+v", tk.Version+2, afterInProgress)
	}

	// Now complete workspace + handler delivery so ONLY the engine moves In Progress -> In Review!
	f.complete(f.mustClaim("workspace"), `{"path":"/tmp/ws/v","branch":"b","base":"main"}`, "")
	j := f.mustClaim("turn")
	if code, body := f.deliver(j, "done", "Implemented."); code != http.StatusOK {
		t.Fatalf("deliver done: %d %s", code, body)
	}
	f.complete(j, "", "sess-coder")

	resp, data = c.do(http.MethodGet, "/tasks/"+tk.ID, nil)
	var afterEngine struct {
		Version int64  `json:"version"`
		State   string `json:"state"`
	}
	c.mustJSON(data, &afterEngine)
	if afterEngine.State != "In Review" || afterEngine.Version != afterInProgress.Version+1 {
		t.Fatalf("engine move to In Review must bump version from %d to %d, got %+v", afterInProgress.Version, afterInProgress.Version+1, afterEngine)
	}

	// Stale PATCH using pre-engine expectedVersion MUST fail with 409 + currentVersion!
	resp, data = c.do(http.MethodPatch, "/tasks/"+tk.ID, map[string]any{
		"title":           "Stale update",
		"expectedVersion": afterInProgress.Version,
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("stale patch after engine move: got %d (%s), want 409", resp.StatusCode, data)
	}
	var conflict struct {
		CurrentVersion int64 `json:"currentVersion"`
	}
	c.mustJSON(data, &conflict)
	if conflict.CurrentVersion != afterEngine.Version {
		t.Fatalf("conflict currentVersion = %d, want %d", conflict.CurrentVersion, afterEngine.Version)
	}

	// Verify terminal transition clears waitingNote and cancels active wakeups/waits.
	resp, data = c.do(http.MethodPost, "/tasks/"+tk.ID+"/wakeups", map[string]any{
		"at":          time.Now().UTC().Add(time.Hour).Format(time.RFC3339),
		"instruction": "check later",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create wakeup: %d %s", resp.StatusCode, data)
	}
	resp, data = c.do(http.MethodPatch, "/tasks/"+tk.ID, map[string]any{
		"stateId":     f.states["Done"],
		"force":       true,
		"closeReason": "completed manually",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("force close: %d %s", resp.StatusCode, data)
	}
	var doneTask struct {
		WaitingNote string `json:"waitingNote"`
	}
	c.mustJSON(data, &doneTask)
	if doneTask.WaitingNote != "" {
		t.Fatalf("waitingNote should be cleared on terminal state, got %q", doneTask.WaitingNote)
	}
	resp, data = c.do(http.MethodGet, "/tasks/"+tk.ID+"/wakeups", nil)
	var wakeups []struct{ Status string }
	c.mustJSON(data, &wakeups)
	for _, w := range wakeups {
		if w.Status == "active" {
			t.Fatalf("active wakeup remained after terminal move: %+v", wakeups)
		}
	}
}

// Finding #15 [Medium]: Closing a busy topic chat cancels its active turn,
// rejects late deliveries (409), blocks Home mirroring, and reopens cleanly.
func TestReviewR1_15_CloseBusyTopicChatCancelsTurnAndBlocksLateMirror(t *testing.T) {
	f := newTableFixture(t)
	c := f.c

	// Create a topic chat configured to mirror handled results to Home Channel.
	resp, data := c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/chats", map[string]any{
		"title":     "Mirror Topic",
		"resultsTo": "channel",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create chat: %d %s", resp.StatusCode, data)
	}
	var chat struct{ ID string }
	c.mustJSON(data, &chat)

	// Post a message in the topic chat so a bot turn starts.
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/channel/messages?chatId="+chat.ID, map[string]any{
		"text": "Run slow report",
	})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("post topic: %d %s", resp.StatusCode, data)
	}
	j := f.mustClaim("turn")

	// Close the topic chat WHILE the bot turn is actively running!
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/chats/"+chat.ID+"/close", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("close busy chat: %d %s", resp.StatusCode, data)
	}
	var closedChat struct {
		Status  string `json:"status"`
		Working bool   `json:"working"`
	}
	c.mustJSON(data, &closedChat)
	if closedChat.Status != "closed" || closedChat.Working {
		t.Fatalf("closed chat should be idle/closed, got %+v", closedChat)
	}

	// Late delivery from the cancelled turn MUST fail with 409 Conflict and MUST NOT mirror to Home Channel!
	if code, body := f.deliver(j, "handled", "Late report that must not mirror"); code != http.StatusConflict {
		t.Fatalf("late delivery on closed chat: got %d (%s), want 409", code, body)
	}
	resp, data = c.do(http.MethodGet, "/projects/"+f.projectID+"/channel", nil)
	if strings.Contains(string(data), "Late report that must not mirror") {
		t.Fatalf("closed topic chat leaked mirrored result into Home Channel: %s", data)
	}

	// Reopening the topic chat cleanly accepts new messages and starts a fresh turn.
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/chats/"+chat.ID+"/open", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reopen chat: %d %s", resp.StatusCode, data)
	}
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/channel/messages?chatId="+chat.ID, map[string]any{
		"text": "Fresh prompt after reopen",
	})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("post after reopen: %d %s", resp.StatusCode, data)
	}
	j2 := f.mustClaim("turn")
	if j2.ID == j.ID || !strings.Contains(j2.Prompt, "Fresh prompt after reopen") {
		t.Fatalf("expected fresh turn after reopen, got %+v", j2)
	}
}

// Finding #16 [Medium]: Validate mail destinations before persistence, record
// fromChatId, and route replies back to the originating topic chat.
func TestReviewR1_16_MailDestinationValidationAndTopicToTopicReply(t *testing.T) {
	f := newTableFixture(t)
	c := f.c

	// Create Project B with bot/owner configured.
	resp, data := c.do(http.MethodPost, "/projects", map[string]any{"name": "Beta", "key": "BET"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create projB: %d %s", resp.StatusCode, data)
	}
	var projB struct{ ID string }
	c.mustJSON(data, &projB)
	resp, data = c.do(http.MethodPatch, "/projects/"+projB.ID, map[string]any{
		"botAgentId": f.agentID, "ownerAgentId": f.agentID,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("configure projB: %d %s", resp.StatusCode, data)
	}
	resp, data = c.do(http.MethodGet, "/projects/"+projB.ID+"/states", nil)
	var bStates []struct{ ID string }
	c.mustJSON(data, &bStates)
	resp, data = c.do(http.MethodPost, "/tasks", map[string]any{
		"title": "Beta task", "projectId": projB.ID, "stateId": bStates[0].ID,
	})
	var taskB struct{ ID string }
	c.mustJSON(data, &taskB)

	// 1) Contradictory (toProjectId=projA, toTaskId=taskInProjB) -> 400.
	resp, data = c.do(http.MethodPost, "/mail", map[string]any{
		"kind": "question", "toProjectId": f.projectID, "toTaskId": taskB.ID, "body": "Mismatch",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("contradictory project/task: got %d (%s), want 400", resp.StatusCode, data)
	}

	// 2) Closed or nonexistent toChatId -> 409 / 404 before persisting mail.
	resp, data = c.do(http.MethodPost, "/projects/"+projB.ID+"/bot/chats", map[string]any{"title": "Closed target"})
	var closedTarget struct{ ID string }
	c.mustJSON(data, &closedTarget)
	_, _ = c.do(http.MethodPost, "/projects/"+projB.ID+"/bot/chats/"+closedTarget.ID+"/close", nil)
	resp, data = c.do(http.MethodPost, "/mail", map[string]any{
		"kind": "question", "toProjectId": projB.ID, "toChatId": closedTarget.ID, "body": "To closed",
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("mail to closed chat: got %d (%s), want 409", resp.StatusCode, data)
	}
	resp, data = c.do(http.MethodPost, "/mail", map[string]any{
		"kind": "question", "toProjectId": projB.ID, "toChatId": "nonexistent-chat", "body": "To missing",
	})
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("mail to missing chat: got %d (%s), want 404", resp.StatusCode, data)
	}

	// 3) Topic-to-topic question & reply routes back to originating topic chat!
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/chats", map[string]any{"title": "Alpha Topic"})
	var chatA struct{ ID string }
	c.mustJSON(data, &chatA)
	resp, data = c.do(http.MethodPost, "/projects/"+projB.ID+"/bot/chats", map[string]any{"title": "Beta Topic"})
	var chatB struct{ ID string }
	c.mustJSON(data, &chatB)

	// Start turn in chatA to get topic-scoped bot turn token.
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/channel/messages?chatId="+chatA.ID, map[string]any{"text": "Ask Beta Topic"})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("wake chatA: %d %s", resp.StatusCode, data)
	}
	jA := f.mustClaim("turn")
	tokA := jA.Env["COTASK_TURN_TOKEN"]

	code, data := doWithTurnToken(t, c, tokA, http.MethodPost, "/mail", map[string]any{
		"kind": "question", "toProjectId": projB.ID, "toChatId": chatB.ID,
		"subject": "Topic Ping", "body": "What version of Go?",
	})
	if code != http.StatusCreated {
		t.Fatalf("topic-to-topic send: %d %s", code, data)
	}
	var sent struct {
		ID         string `json:"id"`
		FromChatID string `json:"fromChatId"`
		ToChatID   string `json:"toChatId"`
	}
	c.mustJSON(data, &sent)
	if sent.FromChatID != chatA.ID || sent.ToChatID != chatB.ID {
		t.Fatalf("expected fromChatId=%s toChatId=%s, got %+v", chatA.ID, chatB.ID, sent)
	}
	// Finish chatA turn so it can wake on reply.
	if code, body := f.deliver(jA, "handled", "Asked Beta."); code != http.StatusOK {
		t.Fatalf("deliver jA: %d %s", code, body)
	}
	f.complete(jA, "", "sess-chatA")

	// Beta Topic receives the question and replies!
	jB := f.mustClaim("turn")
	tokB := jB.Env["COTASK_TURN_TOKEN"]
	if code, body := doWithTurnToken(t, c, tokB, http.MethodPost, "/mail/"+sent.ID+"/reply", map[string]any{
		"body": "Go 1.24",
	}); code != http.StatusOK {
		t.Fatalf("reply from chatB: %d %s", code, body)
	}
	// Reply MUST land in chatA (NOT Home Channel of projA)!
	resp, data = c.do(http.MethodGet, "/projects/"+f.projectID+"/channel?chatId="+chatA.ID, nil)
	if !strings.Contains(string(data), "Go 1.24") {
		t.Fatalf("expected reply routed back to originating chatA, got: %s", data)
	}
	resp, data = c.do(http.MethodGet, "/projects/"+f.projectID+"/channel", nil)
	if strings.Contains(string(data), "Go 1.24") {
		t.Fatalf("reply should not have gone to Home Channel while chatA is open: %s", data)
	}

	// Close chatA and send a second reply -> falls back cleanly to Home Channel!
	_, _ = c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/chats/"+chatA.ID+"/close", nil)
	if code, body := doWithTurnToken(t, c, tokB, http.MethodPost, "/mail/"+sent.ID+"/reply", map[string]any{
		"body": "Correction: Go 1.25",
	}); code != http.StatusOK {
		t.Fatalf("second reply after chatA closed: %d %s", code, body)
	}
	resp, data = c.do(http.MethodGet, "/projects/"+f.projectID+"/channel", nil)
	if !strings.Contains(string(data), "Correction: Go 1.25") || !strings.Contains(string(data), "was closed") {
		t.Fatalf("expected fallback reply in Home Channel after chatA closed: %s", data)
	}
}

// Finding #17 [Medium]: Concurrent mail replies never clobber one another, and
// owed-reply checks match exact task identity so sibling tasks never block.
func TestReviewR1_17_ConcurrentMailRepliesAndSiblingTaskStatusIsolation(t *testing.T) {
	f := newTableFixture(t)
	c := f.c

	// Create sibling tasks A and B in the same project.
	taskA := f.newTask("Sibling Task A", "Backlog").ID
	taskB := f.newTask("Sibling Task B", "Backlog").ID

	// Wake owner of Task A so Task A sends a question to the project bot.
	resp, data := c.do(http.MethodPost, "/tasks/"+taskA+"/room/messages", map[string]any{"text": "Ask bot"})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("wake taskA: %d %s", resp.StatusCode, data)
	}
	jOwnerA := f.mustClaim("turn")
	tokOwnerA := jOwnerA.Env["COTASK_TURN_TOKEN"]

	code, data := doWithTurnToken(t, c, tokOwnerA, http.MethodPost, "/mail", map[string]any{
		"kind": "question", "toProjectId": f.projectID, "subject": "From A", "body": "Need info from bot",
	})
	if code != http.StatusCreated {
		t.Fatalf("taskA question to bot: %d %s", code, data)
	}
	var qFromA struct{ ID string }
	c.mustJSON(data, &qFromA)

	// Project bot wakes up to handle qFromA.
	jBot := f.mustClaim("turn")
	tokBot := jBot.Env["COTASK_TURN_TOKEN"]

	// 1) Bot owes a reply to Task A -> status mail to Task A is refused (409).
	if code, body := doWithTurnToken(t, c, tokBot, http.MethodPost, "/mail", map[string]any{
		"kind": "status", "toTaskId": taskA, "body": "Passive status to A",
	}); code != http.StatusConflict {
		t.Fatalf("status mail to Task A while owing reply: got %d (%s), want 409", code, body)
	}
	// 2) Bot does NOT owe a reply to sibling Task B -> status mail to Task B succeeds (201)!
	if code, body := doWithTurnToken(t, c, tokBot, http.MethodPost, "/mail", map[string]any{
		"kind": "status", "toTaskId": taskB, "body": "Passive status to sibling B",
	}); code != http.StatusCreated {
		t.Fatalf("status mail to sibling Task B must not be blocked by Task A: got %d (%s), want 201", code, body)
	}

	// 3) Concurrent replies to qFromA must ALL persist without losing any reply!
	const nReplies = 6
	var wg sync.WaitGroup
	errs := make(chan error, nReplies)
	for i := 0; i < nReplies; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			code, body := doWithTurnToken(t, c, tokBot, http.MethodPost, "/mail/"+qFromA.ID+"/reply", map[string]any{
				"body": fmt.Sprintf("concurrent-reply-%d", idx),
			})
			if code != http.StatusOK {
				errs <- fmt.Errorf("reply %d: %d %s", idx, code, body)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	resp, data = c.do(http.MethodGet, "/mail?kind=question", nil)
	var mails []models.AgentMail
	c.mustJSON(data, &mails)
	var found *models.AgentMail
	for i := range mails {
		if mails[i].ID == qFromA.ID {
			found = &mails[i]
		}
	}
	if found == nil || len(found.Replies) != nReplies {
		t.Fatalf("expected %d concurrent replies preserved, got %+v", nReplies, found)
	}
}

// Finding #18 [Medium]: Enforce watch-pr 1..2 budget cap, expiry check during
// matching, strict webhook action filters, X-GitHub-Delivery dedup, and
// remediation-only attempt increments.
func TestReviewR1_18_WatchPRBudgetCapExpiryActionFilterDedupAndAttemptRules(t *testing.T) {
	f, _, st, secret := newGitHubWaitFixture(t)
	c := f.c

	_, _ = c.do(http.MethodPatch, "/projects/"+f.projectID, map[string]any{"repoUrl": "https://github.com/acme/cap"})
	_ = st.UpsertInstallation(t.Context(), store.InstallationInput{ID: 88, Account: "acme", AccountType: "Organization"})
	_ = st.ClaimInstallation(t.Context(), 88, c.team)
	_, _ = c.do(http.MethodPatch, "/projects/"+f.projectID+"/bot/charter", map[string]any{"trustedGithubLogins": []string{"reviewer-ok"}})

	taskID := f.newTask("PR guardrails", "Backlog").ID
	_, _ = c.do(http.MethodPost, "/tasks/"+taskID+"/pull-requests", map[string]any{"url": "https://github.com/acme/cap/pull/21"})

	// 1) Budget cap: maxAttempts > 2 rejected in HTTP (400) and store (ErrInvalid).
	resp, data := c.do(http.MethodPost, "/tasks/"+taskID+"/watch-pr", map[string]any{"maxAttempts": 3})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("watch-pr maxAttempts=3: got %d (%s), want 400", resp.StatusCode, data)
	}
	if _, err := st.CreateEventWait(t.Context(), store.EventWaitInput{
		ProjectID: f.projectID, TaskID: &taskID, Kind: models.WaitKindWatchPR,
		EventPattern: "pr.review", MaxAttempts: 5,
	}); err == nil {
		t.Fatal("store CreateEventWait must reject watch-pr maxAttempts=5")
	}

	// 2) Overdue wait (deadline already passed before TickSchedules) MUST NOT match!
	past := time.Now().UTC().Add(-2 * time.Minute)
	expiredWait, err := st.CreateEventWait(t.Context(), store.EventWaitInput{
		ProjectID: f.projectID, TaskID: &taskID, Kind: models.WaitKindWatchPR,
		EventPattern: "pr.review,pr.comment,pr.ci_finished", Filter: map[string]string{"repo": "acme/cap", "prNumber": "21"},
		DeadlineAt: &past, MaxAttempts: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	sendSignedWebhookWithDelivery(t, c.base, secret, "pull_request_review", "deliv-expired-1", map[string]any{
		"action": "submitted", "installation": map[string]any{"id": 88},
		"repository": map[string]any{"full_name": "acme/cap"}, "pull_request": map[string]any{"number": 21},
		"review": map[string]any{"state": "changes_requested", "body": "Fix", "user": map[string]any{"login": "reviewer-ok"}},
	})
	gotExpired, err := st.GetEventWait(t.Context(), expiredWait.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotExpired.AttemptCount != 0 {
		t.Fatalf("overdue wait must not match before expiry tick, got %+v", gotExpired)
	}
	_ = st.CancelEventWait(t.Context(), expiredWait.ID, f.projectID, taskID)

	// 3) Create active watch-pr with maxAttempts=2.
	resp, data = c.do(http.MethodPost, "/tasks/"+taskID+"/watch-pr", map[string]any{"maxAttempts": 2})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("watch-pr: %d %s", resp.StatusCode, data)
	}
	var w struct{ ID string }
	c.mustJSON(data, &w)

	// 4) Edited/dismissed/deleted webhook actions are strictly ignored (attemptCount stays 0).
	sendSignedWebhookWithDelivery(t, c.base, secret, "pull_request_review", "deliv-edit-rev", map[string]any{
		"action": "edited", "installation": map[string]any{"id": 88},
		"repository": map[string]any{"full_name": "acme/cap"}, "pull_request": map[string]any{"number": 21},
		"review": map[string]any{"state": "changes_requested", "body": "Edited", "user": map[string]any{"login": "reviewer-ok"}},
	})
	sendSignedWebhookWithDelivery(t, c.base, secret, "pull_request_review_comment", "deliv-edit-rc", map[string]any{
		"action": "edited", "installation": map[string]any{"id": 88},
		"repository": map[string]any{"full_name": "acme/cap"}, "pull_request": map[string]any{"number": 21},
		"comment": map[string]any{"body": "Edited inline", "user": map[string]any{"login": "reviewer-ok"}},
	})
	cur, _ := st.GetEventWait(t.Context(), w.ID)
	if cur.AttemptCount != 0 {
		t.Fatalf("non-submitted/non-created actions must not increment attemptCount: %+v", cur)
	}

	// 5) Delivery dedup: same X-GitHub-Delivery replayed twice consumes ONLY 1 attempt!
	reviewPayload := map[string]any{
		"action": "submitted", "installation": map[string]any{"id": 88},
		"repository": map[string]any{"full_name": "acme/cap"}, "pull_request": map[string]any{"number": 21},
		"review": map[string]any{"state": "changes_requested", "body": "Add test", "user": map[string]any{"login": "reviewer-ok"}},
	}
	sendSignedWebhookWithDelivery(t, c.base, secret, "pull_request_review", "deliv-dup-42", reviewPayload)
	code, dupBody := sendSignedWebhookWithDelivery(t, c.base, secret, "pull_request_review", "deliv-dup-42", reviewPayload)
	if code != http.StatusOK || !strings.Contains(string(dupBody), "duplicate") {
		t.Fatalf("duplicate webhook delivery: %d %s", code, dupBody)
	}
	cur, _ = st.GetEventWait(t.Context(), w.ID)
	if cur.AttemptCount != 1 {
		t.Fatalf("duplicate delivery must only consume 1 attempt, got %+v", cur)
	}

	// 6) Settling event (approved review) settles wait WITHOUT incrementing attemptCount (stays 1!).
	sendSignedWebhookWithDelivery(t, c.base, secret, "pull_request_review", "deliv-approve-1", map[string]any{
		"action": "submitted", "installation": map[string]any{"id": 88},
		"repository": map[string]any{"full_name": "acme/cap"}, "pull_request": map[string]any{"number": 21},
		"review": map[string]any{"state": "approved", "body": "LGTM", "user": map[string]any{"login": "reviewer-ok"}},
	})
	cur, _ = st.GetEventWait(t.Context(), w.ID)
	if cur.Status != models.WaitStatusFired || cur.AttemptCount != 1 {
		t.Fatalf("approval must settle without incrementing attempts: got %+v", cur)
	}
}

// Finding #19 [Medium]: Create validates 1<=precheckTimeoutSec<=300, and shell
// prechecks execute asynchronously without blocking TickSchedules or wakeups.
func TestReviewR1_19_AsyncNonBlockingSchedulePrecheckAndCreateTimeoutValidation(t *testing.T) {
	srv, _, api := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	c := f.c

	_, _ = c.do(http.MethodPost, "/projects/"+f.projectID+"/repos", map[string]any{
		"daemonId": "dmn-1", "root": "/tmp/async-repo",
	})

	// 1) Create rejects precheckTimeoutSec == 0 and 301.
	for _, badTimeout := range []int{0, 301} {
		resp, data := c.do(http.MethodPost, "/schedules", map[string]any{
			"projectId":          f.projectID,
			"name":               "Bad timeout",
			"mode":               "run_only",
			"agentId":            f.agentID,
			"precheckCmd":        "test -f .go",
			"precheckTimeoutSec": badTimeout,
			"triggers":           []map[string]any{{"cron": "*/5 * * * *", "timezone": "UTC"}},
		})
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("precheckTimeoutSec=%d: got %d (%s), want 400", badTimeout, resp.StatusCode, data)
		}
	}

	// 2) Create a shell-precheck schedule (15s timeout) + a task wakeup due at the same tick.
	resp, data := c.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":          f.projectID,
		"name":               "Async precheck sched",
		"mode":               "run_only",
		"agentId":            f.agentID,
		"instructions":       "Run after precheck passes",
		"precheckCmd":        "test -f .ready",
		"precheckTimeoutSec": 15,
		"triggers":           []map[string]any{{"cron": "0 * * * *", "timezone": "UTC"}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create async schedule: %d %s", resp.StatusCode, data)
	}
	var sc struct{ ID string }
	c.mustJSON(data, &sc)

	taskID := f.newTask("Wakeup alongside precheck", "Backlog").ID
	dueTime := time.Now().UTC().Truncate(time.Hour).Add(time.Hour + time.Minute)
	resp, data = c.do(http.MethodPost, "/tasks/"+taskID+"/wakeups", map[string]any{
		"at":          dueTime.Add(-30 * time.Second).Format(time.RFC3339),
		"instruction": "Must not be blocked by shell precheck",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create wakeup: %d %s", resp.StatusCode, data)
	}

	// TickSchedules MUST return immediately (< 2s, NOT block 15s!) AND fire the wakeup!
	started := time.Now()
	tickAt(t, api, dueTime)
	if elapsed := time.Since(started); elapsed > 2*time.Second {
		t.Fatalf("TickSchedules blocked for %v on shell precheck!", elapsed)
	}

	// Both the async precheck exec job AND the task wakeup owner turn should be queued.
	var precheckJob, ownerJob *claimedJob
	for i := 0; i < 4; i++ {
		j := f.claim()
		if j == nil {
			break
		}
		if j.Kind == "exec" {
			precheckJob = j
		} else if j.Kind == "turn" && strings.Contains(j.Prompt, "Must not be blocked by shell precheck") {
			ownerJob = j
		}
	}
	if precheckJob == nil {
		t.Fatal("expected async shell precheck exec job to be queued")
	}
	if ownerJob == nil {
		t.Fatal("expected task wakeup to fire on the same tick without waiting for precheck")
	}

	// Run is still pending while precheck runs; completing exec job + next tick completes schedule & wakes bot!
	f.complete(precheckJob, "ok", "")
	tickAt(t, api, dueTime.Add(2*time.Second))
	resp, data = c.do(http.MethodGet, "/schedules/"+sc.ID+"/runs", nil)
	var runs []struct{ Status string }
	c.mustJSON(data, &runs)
	if len(runs) == 0 || runs[0].Status != "completed" {
		t.Fatalf("expected completed run after precheck succeeded, got %+v", runs)
	}
	botTurn := f.mustClaim("turn")
	if !strings.Contains(botTurn.Prompt, "Run after precheck passes") {
		t.Fatalf("expected bot turn woken after precheck passed, got:\n%s", botTurn.Prompt)
	}

	// 3) Timeout path: enqueue another precheck that never completes -> tick past deadline cancels & skips it.
	resp, data = c.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":          f.projectID,
		"name":               "Timeout precheck sched",
		"mode":               "run_only",
		"agentId":            f.agentID,
		"instructions":       "Never runs",
		"precheckCmd":        "sleep 60",
		"precheckTimeoutSec": 5,
		"triggers":           []map[string]any{{"cron": "0 * * * *", "timezone": "UTC"}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create timeout schedule: %d %s", resp.StatusCode, data)
	}
	var scTimeout struct{ ID string }
	c.mustJSON(data, &scTimeout)
	tStart := time.Now().UTC().Truncate(time.Hour).Add(time.Hour + time.Minute)
	tickAt(t, api, tStart)
	// Advance past 5s precheck timeout without completing the exec job (still inside the same hour).
	tickAt(t, api, tStart.Add(10*time.Second))
	resp, data = c.do(http.MethodGet, "/schedules/"+scTimeout.ID+"/runs", nil)
	var timeoutRuns []struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	c.mustJSON(data, &timeoutRuns)
	if len(timeoutRuns) == 0 || timeoutRuns[0].Status != "skipped" || !strings.Contains(timeoutRuns[0].Reason, "timed out") {
		t.Fatalf("expected timed out precheck run to be skipped, got %+v", timeoutRuns)
	}
}

// Finding #20 [Medium]: Verify all 4 combinations of (runsIn, resultsTo).
func TestReviewR1_20_ScheduleRoutingAllFourCombinations(t *testing.T) {
	f := newTableFixture(t)
	c := f.c

	cases := []struct {
		name              string
		runsIn            string
		resultsTo         string
		replyText         string
		wantHomeVisible   bool
		wantHomeQuiet     bool
		wantTopicVisible  bool
	}{
		{"channel-channel", "channel", "channel", "REPLY_CH_CH", true, false, false},
		{"channel-none", "channel", "none", "REPLY_CH_NONE", false, true, false},
		{"new-channel", "new_chat", "channel", "REPLY_NEW_CH", true, false, true},
		{"new-none", "new_chat", "none", "REPLY_NEW_NONE", false, false, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, data := c.do(http.MethodPost, "/schedules", map[string]any{
				"projectId":    f.projectID,
				"name":         "Sched-" + tc.name,
				"mode":         "run_only",
				"instructions": "Run " + tc.name,
				"runsIn":       tc.runsIn,
				"resultsTo":    tc.resultsTo,
				"triggers":     []map[string]any{{"cron": "0 9 * * *", "timezone": "UTC"}},
			})
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("create %s: %d %s", tc.name, resp.StatusCode, data)
			}
			var sc struct{ ID string }
			c.mustJSON(data, &sc)

			resp, data = c.do(http.MethodPost, "/schedules/"+sc.ID+"/run", nil)
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("run %s: %d %s", tc.name, resp.StatusCode, data)
			}
			j := f.mustClaim("turn")
			if code, body := f.deliver(j, "handled", tc.replyText); code != http.StatusOK {
				t.Fatalf("deliver %s: %d %s", tc.name, code, body)
			}
			f.complete(j, "", "sess-"+tc.name)

			resp, data = c.do(http.MethodGet, "/projects/"+f.projectID+"/channel", nil)
			var homeEvents []struct {
				Type    string         `json:"type"`
				Payload map[string]any `json:"payload"`
			}
			c.mustJSON(data, &homeEvents)
			var sawVisible, sawQuiet bool
			for _, ev := range homeEvents {
				txt, _ := ev.Payload["text"].(string)
				if strings.Contains(txt, tc.replyText) {
					if ev.Type == "message" {
						sawVisible = true
					}
					if ev.Type == "quiet" {
						sawQuiet = true
					}
				}
			}
			if sawVisible != tc.wantHomeVisible || sawQuiet != tc.wantHomeQuiet {
				t.Fatalf("%s Home Channel mismatch: visible=%v (want %v) quiet=%v (want %v)",
					tc.name, sawVisible, tc.wantHomeVisible, sawQuiet, tc.wantHomeQuiet)
			}
			if tc.wantTopicVisible {
				chatID := j.Env["COTASK_CHAT_ID"]
				if chatID == "" {
					t.Fatalf("%s expected COTASK_CHAT_ID on topic schedule turn", tc.name)
				}
				resp, data = c.do(http.MethodGet, "/projects/"+f.projectID+"/channel?chatId="+chatID, nil)
				if !strings.Contains(string(data), tc.replyText) {
					t.Fatalf("%s expected reply in topic chat %s: %s", tc.name, chatID, data)
				}
			}
		})
	}
}

// Finding #21 [Medium]: Project-scoped thread mutes and exact Lark bot mention unmuting.
func TestReviewR1_21_ProjectScopedThreadMutesAndExactLarkBotMentionUnmute(t *testing.T) {
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	c := f.c

	// Create Project B in the same team.
	resp, data := c.do(http.MethodPost, "/projects", map[string]any{"name": "Project B", "key": "PRB"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create projB: %d %s", resp.StatusCode, data)
	}
	var projB struct{ ID string }
	c.mustJSON(data, &projB)

	// Both Project A and Project B independently mute the same external Lark thread.
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/muted-threads", map[string]any{
		"source": "lark", "externalChatId": "oc_shared", "threadId": "th_1", "reason": "A quiet",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("mute A: %d %s", resp.StatusCode, data)
	}
	var muteA struct{ ID string }
	c.mustJSON(data, &muteA)

	resp, data = c.do(http.MethodPost, "/projects/"+projB.ID+"/bot/muted-threads", map[string]any{
		"source": "lark", "externalChatId": "oc_shared", "threadId": "th_1", "reason": "B quiet",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("mute B: %d %s", resp.StatusCode, data)
	}
	var muteB struct{ ID string }
	c.mustJSON(data, &muteB)

	if muteA.ID == muteB.ID {
		t.Fatalf("project mutes must be independent rows, got shared ID %s", muteA.ID)
	}
	// Project B listing shows ONLY muteB; deleting muteA under Project B returns 404!
	resp, data = c.do(http.MethodGet, "/projects/"+projB.ID+"/bot/muted-threads", nil)
	var listB []struct{ ID string }
	c.mustJSON(data, &listB)
	if len(listB) != 1 || listB[0].ID != muteB.ID {
		t.Fatalf("projB muted threads = %+v, want only %s", listB, muteB.ID)
	}
	resp, _ = c.do(http.MethodDelete, "/projects/"+projB.ID+"/bot/muted-threads/"+muteA.ID, nil)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-project delete muteA via projB: got %d, want 404", resp.StatusCode)
	}

	// Set up an active Lark binding with explicit BotOpenID bound to f.agentID.
	uid := userID(c)
	binding, err := st.CreateLarkBinding(t.Context(), uid, c.team, store.LarkBindingInput{
		Name:               "Cotask Bot",
		AppID:              "cli_test_app",
		AppSecretEncrypted: []byte("enc-secret"),
		BotOpenID:          "ou_cotask_bot",
		VerificationToken:  "vtok-test",
		AgentID:            &f.agentID,
	})
	if err != nil {
		t.Fatalf("create lark binding: %v", err)
	}

	postLark := func(eventID, text string, mentions []map[string]any) {
		t.Helper()
		contentBytes, _ := json.Marshal(map[string]string{"text": text})
		body := map[string]any{
			"schema": "2.0",
			"header": map[string]any{
				"event_id":   eventID,
				"event_type": "im.message.receive_v1",
				"app_id":     binding.AppID,
				"token":      "vtok-test",
			},
			"event": map[string]any{
				"message": map[string]any{
					"chat_id":      "oc_shared",
					"thread_id":    "th_1",
					"message_type": "text",
					"content":      string(contentBytes),
					"mentions":     mentions,
				},
			},
		}
		raw, _ := json.Marshal(body)
		resp, err := http.Post(srv.URL+"/api/lark/events", "application/json", strings.NewReader(string(raw)))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("lark webhook %s: %d", eventID, resp.StatusCode)
		}
	}

	// 1) Email address containing '@' must not unmute.
	postLark("ev-email", "Please contact alice@example.com about deploys", nil)
	if muted, _ := st.IsLarkThreadMutedForProject(t.Context(), c.team, f.projectID, "oc_shared", "th_1"); !muted {
		t.Fatal("email address with @ must not unmute Lark thread")
	}
	if j := f.claim(); j != nil {
		t.Fatalf("muted thread with email @ must not enqueue job, got %+v", j)
	}

	// 2) Mentioning a different user must not unmute.
	postLark("ev-other-mention", "@Bob can you review?", []map[string]any{
		{"key": "@_user_1", "name": "Bob", "id": map[string]any{"open_id": "ou_other_person"}},
	})
	if muted, _ := st.IsLarkThreadMutedForProject(t.Context(), c.team, f.projectID, "oc_shared", "th_1"); !muted {
		t.Fatal("mentioning another user must not unmute Lark thread")
	}
	if j := f.claim(); j != nil {
		t.Fatalf("muted thread mentioning other user must not enqueue job, got %+v", j)
	}

	// 3) Structured mention targeting exact BotOpenID unmutes and enqueues chat turn.
	postLark("ev-bot-mention", "@_user_1 status update please", []map[string]any{
		{"key": "@_user_1", "name": "Cotask Bot", "id": map[string]any{"open_id": "ou_cotask_bot"}},
	})
	if muted, _ := st.IsLarkThreadMutedForProject(t.Context(), c.team, f.projectID, "oc_shared", "th_1"); muted {
		t.Fatal("exact bot mention should have unmuted Lark thread")
	}
	if j := f.claim(); j == nil {
		t.Fatal("exact bot mention should have enqueued chat job")
	}
}

// Finding #23 [Low]: Bodyless quiet delivery succeeds in HTTP/Engine for both
// Project Bot and Task Owner.
func TestReviewR1_23_BodylessQuietDeliverEngineAndHTTP(t *testing.T) {
	f := newTableFixture(t)
	c := f.c

	// 1) Bot bodyless quiet delivery -> 200 OK.
	f.say("Background ping")
	jBot := f.mustClaim("turn")
	if code, body := f.deliver(jBot, "quiet", ""); code != http.StatusOK {
		t.Fatalf("bot bodyless quiet deliver: got %d (%s), want 200", code, body)
	}
	f.complete(jBot, "", "bot-quiet")

	// 2) Owner bodyless quiet delivery -> 200 OK.
	taskID := f.newTask("Quiet owner task", "Backlog").ID
	resp, data := c.do(http.MethodPost, "/tasks/"+taskID+"/room/messages", map[string]any{"text": "FYI"})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("room say: %d %s", resp.StatusCode, data)
	}
	jOwner := f.mustClaim("turn")
	if code, body := f.deliver(jOwner, "quiet", ""); code != http.StatusOK {
		t.Fatalf("owner bodyless quiet deliver: got %d (%s), want 200", code, body)
	}
}
