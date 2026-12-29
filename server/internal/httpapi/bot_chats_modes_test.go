package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestBotOperatingModesWorkListAndDirectWorkspace(t *testing.T) {
	f := newTableFixture(t)
	c := f.c

	// Attach a local repo root for this daemon so direct mode provisions it.
	resp, data := c.do(http.MethodPost, "/projects/"+f.projectID+"/repos", map[string]any{
		"daemonId": "dmn-1",
		"root":     "/tmp/repos/eng",
	})
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		t.Fatalf("set project repo: %d %s", resp.StatusCode, data)
	}

	// Default bot settings: delegate + structured.
	resp, data = c.do(http.MethodGet, "/projects/"+f.projectID+"/bot/settings", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get bot settings: %d %s", resp.StatusCode, data)
	}
	var st struct {
		CodeWorkMode         string `json:"codeWorkMode"`
		AskMode              string `json:"askMode"`
		DefaultModel         string `json:"defaultModel"`
		DefaultThinkingLevel string `json:"defaultThinkingLevel"`
	}
	c.mustJSON(data, &st)
	if st.CodeWorkMode != "delegate" || st.AskMode != "structured" {
		t.Fatalf("default settings = %+v", st)
	}

	// Admin updates to direct mode with model/thinking overrides.
	resp, data = c.do(http.MethodPatch, "/projects/"+f.projectID+"/bot/settings", map[string]any{
		"codeWorkMode":         "direct",
		"askMode":              "chat",
		"defaultModel":         "opus-next",
		"defaultThinkingLevel": "high",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("update bot settings: %d %s", resp.StatusCode, data)
	}

	// Next bot turn receives direct mode workDir, model override, and prompt guidance.
	f.say("Inspect the repo")
	j := f.mustClaim("turn")
	if j.WorkDir != "/tmp/repos/eng" {
		t.Fatalf("direct mode workDir = %q, want /tmp/repos/eng", j.WorkDir)
	}
	if !strings.Contains(j.Prompt, "Code work: **direct**") || !strings.Contains(j.Prompt, "Decisions/questions: **chat**") {
		t.Fatalf("prompt missing operating mode section:\n%s", j.Prompt)
	}
	if code, body := f.deliver(j, "handled", "Inspected."); code != http.StatusOK {
		t.Fatalf("deliver: %d %s", code, body)
	}
	f.complete(j, "", "sess-direct")

	// Create a task so GET /projects/{id}/bot/work reports active work.
	f.newTask("Refactor billing", "Todo")
	resp, data = c.do(http.MethodGet, "/projects/"+f.projectID+"/bot/work", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list bot work: %d %s", resp.StatusCode, data)
	}
	var work []struct {
		Identifier string `json:"identifier"`
		Title      string `json:"title"`
		State      string `json:"state"`
	}
	c.mustJSON(data, &work)
	if len(work) != 1 || work[0].Title != "Refactor billing" {
		t.Fatalf("bot work = %+v", work)
	}
}

func TestLiveHandlerSteerInterruptAndWorkerQuestionMediation(t *testing.T) {
	f := newTableFixture(t)
	c := f.c

	taskID := f.newTask("Implement CSV export", "Todo").ID
	f.complete(f.mustClaim("workspace"), `{"path":"/tmp/ws/ENG-1","branch":"cotask/eng-1","base":"main"}`, "")
	j := f.mustClaim("turn")
	if !j.AcceptsInput {
		t.Fatalf("streaming handler turn should accept live steer input")
	}

	// 1) Live steer without interrupt queues steer input for daemon polling + ack.
	resp, data := c.do(http.MethodPost, "/tasks/"+taskID+"/room/steer", map[string]any{
		"text": "Include UTF-8 BOM in CSV output",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("steer: %d %s", resp.StatusCode, data)
	}
	in := f.inputs(j)
	if len(in) != 1 || !strings.Contains(in[0].Text, "UTF-8 BOM") || !strings.Contains(in[0].Text, "COTASK_TEXT_") {
		t.Fatalf("live steer inputs = %+v", in)
	}
	if code, body := f.ackInputs(j, in[0].ID); code != http.StatusNoContent {
		t.Fatalf("ack steer: %d %s", code, body)
	}
	if got := f.inputs(j); len(got) != 0 {
		t.Fatalf("acked steer still returned: %+v", got)
	}

	// 2) Interrupt steer cancels running handler turn and immediately restarts in saved session.
	resp, data = c.do(http.MethodPost, "/tasks/"+taskID+"/room/steer", map[string]any{
		"text":      "Switch delimiter to semicolon",
		"interrupt": true,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("interrupt steer: %d %s", resp.StatusCode, data)
	}
	j2 := f.mustClaim("turn")
	if j2.ID == j.ID || !strings.Contains(j2.Prompt, "Switch delimiter to semicolon") {
		t.Fatalf("expected restarted handler turn with steer message, got id=%s prompt=%s", j2.ID, j2.Prompt)
	}

	// 3) Worker submits verdict=question -> parks in WaitWorkerAnswer, keeps room working, wakes Owner!
	worker := &client{t: t, base: c.base, token: j2.Env["COTASK_TURN_TOKEN"]}
	resp, data = worker.do(http.MethodPost, "/deliver", map[string]any{
		"verdict": "question",
		"body":    "Should empty cells be quoted?",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("worker question deliver: %d %s", resp.StatusCode, data)
	}
	f.complete(j2, "", "handler-sess-1")

	resp, data = c.do(http.MethodGet, "/tasks/"+taskID+"/room", nil)
	var room struct {
		Status string `json:"status"`
	}
	c.mustJSON(data, &room)
	if room.Status != "working" {
		t.Fatalf("room status while owner evaluates worker question = %q, want working", room.Status)
	}

	// Owner wakes with the worker's fenced question and replies via /room/reply-worker.
	ownerJob := f.mustClaim("turn")
	if !strings.Contains(ownerJob.Prompt, "Worker questions awaiting your reply") || !strings.Contains(ownerJob.Prompt, "Should empty cells be quoted?") {
		t.Fatalf("owner prompt missing worker question:\n%s", ownerJob.Prompt)
	}
	ownerAct := f.asAgent(ownerJob)
	resp, data = ownerAct.do(http.MethodPost, "/tasks/"+taskID+"/room/reply-worker", map[string]any{
		"answer": "Do not quote empty cells.",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reply-worker: %d %s", resp.StatusCode, data)
	}
	if code, body := f.deliver(ownerJob, "quiet", "Answered worker."); code != http.StatusOK {
		t.Fatalf("owner deliver: %d %s", code, body)
	}
	f.complete(ownerJob, "", "owner-sess-1")

	// Worker resumes in its saved session with the owner's answer!
	j3 := f.mustClaim("turn")
	if j3.PriorSessionID != "handler-sess-1" || !strings.Contains(j3.Prompt, "Do not quote empty cells.") {
		t.Fatalf("resumed worker job = prior=%q prompt=%s", j3.PriorSessionID, j3.Prompt)
	}
}

func TestMultiChatLifecycleNewChatScheduleNewChatAndMutedThreads(t *testing.T) {
	srv, api := newTestAPI(t)
	f := newTableFixtureOn(t, srv)
	c := f.c

	// Post a Home Channel message first to ensure complete isolation.
	f.say("Home channel ping")
	hj := f.mustClaim("turn")
	if code, body := f.deliver(hj, "handled", "Home pong."); code != http.StatusOK {
		t.Fatalf("home deliver: %d %s", code, body)
	}
	f.complete(hj, "", "sess-home")

	// 1) Create a topic chat with resultsTo=channel.
	resp, data := c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/chats", map[string]any{
		"title":     "Release checklist",
		"resultsTo": "channel",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create topic chat: %d %s", resp.StatusCode, data)
	}
	var chat struct {
		ID     string `json:"id"`
		Title  string `json:"title"`
		Status string `json:"status"`
	}
	c.mustJSON(data, &chat)
	if chat.ID == "" || chat.Status != "open" {
		t.Fatalf("chat = %+v", chat)
	}

	// Send message inside topic chat; Home Channel timeline must not include it.
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/channel/messages", map[string]any{
		"chatId": chat.ID,
		"text":   "Prepare v2.4 release notes",
	})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("post topic msg: %d %s", resp.StatusCode, data)
	}
	tj := f.mustClaim("turn")
	if tj.Env["COTASK_CHAT_ID"] != chat.ID || !strings.Contains(tj.Prompt, "Release checklist") {
		t.Fatalf("topic job missing chat context: env=%v prompt=%s", tj.Env, tj.Prompt)
	}
	if code, body := f.deliver(tj, "handled", "Release notes v2.4 ready."); code != http.StatusOK {
		t.Fatalf("topic deliver: %d %s", code, body)
	}
	f.complete(tj, "", "sess-topic")

	// Because resultsTo=channel, Home Channel receives the mirrored handled summary,
	// while raw topic user message stays strictly in the topic chat.
	homeEvs := f.channel()
	foundMirror := false
	for _, ev := range homeEvs {
		txt, _ := ev.Payload["text"].(string)
		if strings.Contains(txt, "Prepare v2.4 release notes") {
			t.Fatalf("topic user message leaked into Home Channel")
		}
		if ev.Payload["fromChatId"] == chat.ID && strings.Contains(txt, "Release notes v2.4 ready.") {
			foundMirror = true
		}
	}
	if !foundMirror {
		t.Fatalf("expected mirrored handled summary in Home Channel, got %+v", homeEvs)
	}

	// Close and reopen topic chat.
	resp, _ = c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/chats/"+chat.ID+"/close", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("close chat: %d", resp.StatusCode)
	}
	resp, _ = c.do(http.MethodPost, "/projects/"+f.projectID+"/channel/messages", map[string]any{
		"chatId": chat.ID,
		"text":   "Should fail while closed",
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("posting to closed chat: got %d, want 409", resp.StatusCode)
	}
	resp, _ = c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/chats/"+chat.ID+"/open", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reopen chat: %d", resp.StatusCode)
	}

	// 2) Fresh session (new-chat) clears SessionID while keeping history & memory, and work/forget succeeds.
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/new-chat", map[string]any{})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("new-chat: %d %s", resp.StatusCode, data)
	}
	f.say("After reset")
	rj := f.mustClaim("turn")
	if rj.PriorSessionID != "" {
		t.Fatalf("new-chat should clear prior session, got %q", rj.PriorSessionID)
	}
	if code, body := f.deliver(rj, "handled", "Fresh start."); code != http.StatusOK {
		t.Fatalf("deliver after reset: %d %s", code, body)
	}
	f.complete(rj, "", "sess-fresh")

	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/work/forget", map[string]any{})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("work/forget: %d %s", resp.StatusCode, data)
	}

	// 3) Schedule with runsIn=new_chat & resultsTo=none creates an isolated topic chat on tick.
	resp, data = c.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":    f.projectID,
		"name":         "Nightly audit",
		"mode":         "run_only",
		"instructions": "Run nightly dependency audit",
		"runsIn":       "new_chat",
		"resultsTo":    "none",
		"triggers":     []map[string]any{{"cron": "*/5 * * * *", "timezone": "UTC"}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create new_chat schedule: %d %s", resp.StatusCode, data)
	}
	tickAt(t, api, time.Now().UTC().Add(6*time.Minute))
	sj := f.mustClaim("turn")
	if sj.Env["COTASK_CHAT_ID"] == "" {
		t.Fatalf("new_chat schedule turn must run inside a topic chat")
	}
	homeCountBefore := len(f.channel())
	if code, body := f.deliver(sj, "handled", "Audit clean."); code != http.StatusOK {
		t.Fatalf("schedule topic deliver: %d %s", code, body)
	}
	f.complete(sj, "", "sess-sched")
	if len(f.channel()) != homeCountBefore {
		t.Fatalf("resultsTo=none must not post into Home Channel")
	}

	// 4) Muted thread CRUD.
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/muted-threads", map[string]any{
		"source":         "lark",
		"externalChatId": "oc_12345",
		"threadId":       "omt_999",
		"reason":         "Owner asked bot to leave thread",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("mute thread: %d %s", resp.StatusCode, data)
	}
	resp, data = c.do(http.MethodGet, "/projects/"+f.projectID+"/bot/muted-threads", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(data), "oc_12345") {
		t.Fatalf("list muted threads: %d %s", resp.StatusCode, data)
	}
}
