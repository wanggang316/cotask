package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/engine"
)

func TestTaskOptimisticConcurrencyWaitingHygieneAndCloseGuard(t *testing.T) {
	srv, api := newTestAPI(t)
	f := newTableFixtureOn(t, srv)
	c := f.c

	// Create task in Backlog (no handler) with doneMeans and waitingNote.
	resp, data := c.do(http.MethodPost, "/tasks", map[string]any{
		"title":       "Roll out billing v2",
		"projectId":   f.projectID,
		"stateId":     f.states["Backlog"],
		"doneMeans":   "All staging and prod smoke checks pass",
		"waitingNote": "Waiting on Stripe webhook approval",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create task: %d %s", resp.StatusCode, data)
	}
	var task struct {
		ID           string `json:"id"`
		Version      int64  `json:"version"`
		DoneMeans    string `json:"doneMeans"`
		WaitingNote  string `json:"waitingNote"`
		WaitingSince string `json:"waitingSince"`
		RoomStatus   string `json:"roomStatus"`
		CloseReason  string `json:"closeReason"`
	}
	c.mustJSON(data, &task)
	if task.Version != 1 || task.DoneMeans != "All staging and prod smoke checks pass" || task.WaitingNote != "Waiting on Stripe webhook approval" {
		t.Fatalf("created task = %+v", task)
	}
	if task.RoomStatus != string(engine.StatusWaiting) {
		t.Fatalf("roomStatus = %q, want waiting", task.RoomStatus)
	}

	// Room reports waiting status and hygiene warning because no wakeup is linked.
	resp, data = c.do(http.MethodGet, "/tasks/"+task.ID+"/room", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get room: %d %s", resp.StatusCode, data)
	}
	var room struct {
		Status          string   `json:"status"`
		HygieneWarnings []string `json:"hygieneWarnings"`
	}
	c.mustJSON(data, &room)
	if room.Status != string(engine.StatusWaiting) {
		t.Fatalf("room.Status = %q, want waiting", room.Status)
	}
	if len(room.HygieneWarnings) == 0 || !strings.Contains(room.HygieneWarnings[0], "no linked wakeup") {
		t.Fatalf("hygieneWarnings = %v, want missing wakeup warning", room.HygieneWarnings)
	}

	// Optimistic concurrency: matching expectedVersion succeeds and increments version.
	resp, data = c.do(http.MethodPatch, "/tasks/"+task.ID, map[string]any{
		"doneMeans":       "All smoke checks and rollback rehearsal pass",
		"expectedVersion": 1,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("update with expectedVersion=1: %d %s", resp.StatusCode, data)
	}
	c.mustJSON(data, &task)
	if task.Version != 2 {
		t.Fatalf("version after update = %d, want 2", task.Version)
	}

	// Stale expectedVersion returns 409 with currentVersion.
	resp, data = c.do(http.MethodPatch, "/tasks/"+task.ID, map[string]any{
		"title":           "Stale edit",
		"expectedVersion": 1,
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("stale expectedVersion: got %d %s, want 409", resp.StatusCode, data)
	}
	var conflict struct {
		CurrentVersion int64 `json:"currentVersion"`
	}
	c.mustJSON(data, &conflict)
	if conflict.CurrentVersion != 2 {
		t.Fatalf("conflict.CurrentVersion = %d, want 2", conflict.CurrentVersion)
	}

	// 3-day stale-wait checkback wakes the owner when clock advances >72h.
	tickAt(t, api, time.Now().UTC().Add(73*time.Hour))
	resp, data = c.do(http.MethodGet, "/tasks/"+task.ID+"/room/events", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("room events: %d %s", resp.StatusCode, data)
	}
	if !strings.Contains(string(data), "3-day checkback") {
		t.Fatalf("expected 3-day checkback wakeup event, got %s", data)
	}

	// Close guard: attach an active wakeup, verify checkBlockers=true returns 409.
	future := time.Now().UTC().Add(2 * time.Hour).Format(time.RFC3339)
	resp, data = c.do(http.MethodPost, "/tasks/"+task.ID+"/wakeups", map[string]any{
		"at":          future,
		"instruction": "Check Stripe dashboard",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create wakeup: %d %s", resp.StatusCode, data)
	}

	resp, data = c.do(http.MethodPatch, "/tasks/"+task.ID, map[string]any{
		"stateId":       f.states["Done"],
		"checkBlockers": true,
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("close guard checkBlockers: got %d %s, want 409", resp.StatusCode, data)
	}
	var guard struct {
		Blockers []string `json:"blockers"`
	}
	c.mustJSON(data, &guard)
	if len(guard.Blockers) == 0 || !strings.Contains(strings.Join(guard.Blockers, ","), "active wakeup") {
		t.Fatalf("blockers = %v, want active wakeup", guard.Blockers)
	}

	// Force close with closeReason succeeds and records closeReason.
	resp, data = c.do(http.MethodPatch, "/tasks/"+task.ID, map[string]any{
		"stateId":       f.states["Done"],
		"checkBlockers": true,
		"force":         true,
		"closeReason":   "Stripe approved out of band",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("forced close: %d %s", resp.StatusCode, data)
	}
	c.mustJSON(data, &task)
	if task.CloseReason != "Stripe approved out of band" || task.WaitingNote != "" {
		t.Fatalf("closed task = %+v", task)
	}

	// Owner closing its own task during its own turn must NOT be blocked by its own active job.
	resp, data = c.do(http.MethodPost, "/tasks", map[string]any{
		"title":     "Owner self-close check",
		"projectId": f.projectID,
		"stateId":   f.states["Backlog"],
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create task2: %d %s", resp.StatusCode, data)
	}
	var task2 struct {
		ID string `json:"id"`
	}
	c.mustJSON(data, &task2)
	resp, data = c.do(http.MethodPost, "/tasks/"+task2.ID+"/room/messages", map[string]any{"text": "All done, please close."})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("post room msg: %d %s", resp.StatusCode, data)
	}
	oj := f.mustClaim("turn")
	ownerAct := f.asAgent(oj)
	resp, data = ownerAct.do(http.MethodPatch, "/tasks/"+task2.ID, map[string]any{"stateId": f.states["Done"]})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("owner closing own task with no other blockers: %d %s", resp.StatusCode, data)
	}
}

func TestStructuredMultiQuestionBotAndOwnerAsks(t *testing.T) {
	f := draftProject(t)
	c := f.c

	// 1) Bot multi-question structured ask + /channel/answer.
	f.say("Set up telemetry for the project")
	j := f.mustClaim("turn")
	bot := &client{t: t, base: c.base, token: j.Env["COTASK_TURN_TOKEN"]}

	resp, data := bot.do(http.MethodPost, "/deliver", map[string]any{
		"verdict": "waiting",
		"body":    "Pick telemetry setup",
		"questions": []map[string]any{
			{
				"id":          "q1",
				"question":    "Which exporter?",
				"options":     []string{"OTLP", "Prometheus"},
				"recommended": 0,
				"multi":       false,
			},
			{
				"id":       "q2",
				"question": "Which environments?",
				"options":  []string{"staging", "prod", "local"},
				"multi":    true,
			},
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("bot structured ask deliver: %d %s", resp.StatusCode, data)
	}
	f.complete(j, "", "bot-sess-ask")

	resp, data = c.do(http.MethodGet, "/projects/"+f.projectID+"/bot", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get bot: %d %s", resp.StatusCode, data)
	}
	var botView struct {
		Status string `json:"status"`
		Ask    *struct {
			Text      string `json:"text"`
			Questions []struct {
				ID          string   `json:"id"`
				Question    string   `json:"question"`
				Options     []string `json:"options"`
				Recommended int      `json:"recommended"`
				Multi       bool     `json:"multi"`
				Answer      []string `json:"answer"`
			} `json:"questions"`
		} `json:"ask"`
	}
	c.mustJSON(data, &botView)
	if botView.Status != "needs_input" || botView.Ask == nil || len(botView.Ask.Questions) != 2 {
		t.Fatalf("botView = %+v", botView)
	}

	// Partial answer (q1 only) keeps ask open without waking bot.
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/channel/answer", map[string]any{
		"answers": []map[string]any{{"questionId": "q1", "values": []string{"OTLP"}}},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("partial channel answer: %d %s", resp.StatusCode, data)
	}
	var ansResp struct {
		AllAnswered bool `json:"allAnswered"`
	}
	c.mustJSON(data, &ansResp)
	if ansResp.AllAnswered {
		t.Fatalf("expected partial answer to keep ask open")
	}

	// Complete answer (q2 multi-select) clears ask and wakes bot with both answers.
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/channel/answer", map[string]any{
		"answers": []map[string]any{{"questionId": "q2", "values": []string{"staging", "prod"}}},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("final channel answer: %d %s", resp.StatusCode, data)
	}
	c.mustJSON(data, &ansResp)
	if !ansResp.AllAnswered {
		t.Fatalf("expected allAnswered=true")
	}
	j2 := f.mustClaim("turn")
	if !strings.Contains(j2.Prompt, "OTLP") || !strings.Contains(j2.Prompt, "staging, prod") {
		t.Fatalf("resumed bot prompt missing structured answers:\n%s", j2.Prompt)
	}
	if code, body := f.deliver(j2, "handled", "Configured OTLP for staging and prod."); code != http.StatusOK {
		t.Fatalf("deliver: %d %s", code, body)
	}
	f.complete(j2, "", "bot-sess-ask")

	// 2) Owner structured ask on a task room + /tasks/{id}/room/answer.
	task, ownerJob := handoff(t, f, "Configure OTLP exporter")
	owner := &client{t: t, base: c.base, token: ownerJob.Env["COTASK_TURN_TOKEN"]}
	resp, data = owner.do(http.MethodPost, "/deliver", map[string]any{
		"verdict": "escalate",
		"body":    "Confirm sampling rate",
		"questions": []map[string]any{
			{
				"id":          "rate",
				"question":    "Trace sampling rate?",
				"options":     []string{"10%", "100%"},
				"recommended": 0,
			},
		},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("owner structured ask deliver: %d %s", resp.StatusCode, data)
	}
	f.complete(ownerJob, "", "owner-sess-1")

	resp, data = c.do(http.MethodGet, "/tasks/"+task.ID+"/room", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("get room: %d %s", resp.StatusCode, data)
	}
	var roomView struct {
		Status string `json:"status"`
		Owner  *struct {
			Ask *struct {
				Status    string `json:"status"`
				Text      string `json:"text"`
				Questions []struct {
					ID       string   `json:"id"`
					Question string   `json:"question"`
					Options  []string `json:"options"`
				} `json:"questions"`
			} `json:"ask"`
		} `json:"owner"`
	}
	c.mustJSON(data, &roomView)
	if roomView.Status != "needs_input" || roomView.Owner == nil || roomView.Owner.Ask == nil || len(roomView.Owner.Ask.Questions) != 1 {
		t.Fatalf("roomView = %+v", roomView)
	}

	resp, data = c.do(http.MethodPost, "/tasks/"+task.ID+"/room/answer", map[string]any{
		"answers": []map[string]any{{"questionId": "rate", "values": []string{"10%"}}},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("room answer: %d %s", resp.StatusCode, data)
	}
	ownerJob2 := f.mustClaim("turn")
	if !strings.Contains(ownerJob2.Prompt, "10%") {
		t.Fatalf("woken owner prompt missing answer:\n%s", ownerJob2.Prompt)
	}
}
