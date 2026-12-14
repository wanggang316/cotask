package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
)

func draftProject(t *testing.T) *roomFixture {
	t.Helper()
	f := newTableFixture(t)
	f.states["Draft"] = f.c.mustCreate("/projects/"+f.projectID+"/states", map[string]string{"name": "Draft", "category": "backlog"})
	return f
}

func handoff(t *testing.T, f *roomFixture, text string) (taskView, *claimedJob) {
	t.Helper()
	path := "/projects/" + f.projectID + "/channel/messages/first"
	for range 2 {
		resp, data := f.c.do("POST", path, map[string]string{"text": text})
		if resp.StatusCode != 200 {
			t.Fatalf("receipt %d %s", resp.StatusCode, data)
		}
	}
	source := f.lastOf("message")
	if source == nil || f.lastOf("action") != nil {
		t.Fatal("expected receipt only")
	}
	j := f.mustClaim("turn")
	if !strings.Contains(j.Prompt, "--source-seq") || !strings.Contains(j.Prompt, strings.ReplaceAll(text, "\n", "\n  ")) {
		t.Fatal("missing intake instructions or input")
	}
	bot := f.asAgent(j)
	if resp, _ := bot.do("POST", "/tasks", map[string]any{"projectId": f.projectID, "title": "Skip intake", "status": "todo"}); resp.StatusCode != 403 {
		t.Fatalf("bot bypassed Draft: %d", resp.StatusCode)
	}
	if resp, _ := bot.do("POST", "/tasks", map[string]any{"projectId": f.projectID, "title": "Invalid", "sourceSeq": source.Seq + 100}); resp.StatusCode != 400 {
		t.Fatalf("invalid source: %d", resp.StatusCode)
	}
	input := map[string]any{"projectId": f.projectID, "title": "Fix export", "sourceSeq": source.Seq}
	if resp, _ := f.c.do("POST", "/tasks", input); resp.StatusCode != 403 {
		t.Fatalf("human forged handoff: %d", resp.StatusCode)
	}
	var task taskView
	for range 2 {
		resp, data := bot.do("POST", "/tasks", input)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("draft %d %s", resp.StatusCode, data)
		}
		bot.mustJSON(data, &task)
		if task.Identifier != "ENG-1" || task.State != "Draft" {
			t.Fatalf("draft: %+v", task)
		}
	}
	if code, _ := f.move(bot, task.ID, "Backlog"); code != 403 {
		t.Fatalf("bot moved the draft: %d", code)
	}
	if code, body := f.deliver(j, "handled", "See ENG-1."); code != 200 {
		t.Fatal(body)
	}
	f.complete(j, "", "bot-session")
	n := 0
	for _, ev := range f.channel() {
		if ev.Type == "action" {
			n++
			if ev.Payload["identifier"] != "ENG-1" || ev.Payload["sourceSeq"] != float64(source.Seq) || ev.Payload["action"] != "handoff" || ev.Payload["part"] != float64(1) {
				t.Fatalf("handoff: %+v", ev)
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d handoffs", n)
	}
	owner := f.mustClaim("turn")
	if owner.Env["COTASK_ROLE"] != "owner" || !strings.Contains(owner.Prompt, text) {
		t.Fatalf("owner: %s", owner.Prompt)
	}
	return task, owner
}

func TestDraftReceiptReplay(t *testing.T) {
	f := draftProject(t)
	_, owner := handoff(t, f, "Export fails with an empty board.")
	if code, body := f.deliver(owner, "waiting", "Which format?"); code != 200 {
		t.Fatal(body)
	}
	f.complete(owner, "", "owner-session")
	f.c.do("POST", "/projects/"+f.projectID+"/channel/messages/first", map[string]string{"text": "Again"})
	if job := f.claim(); job != nil {
		t.Fatal("duplicate wakeup")
	}
}

func TestDraftStatusQuery(t *testing.T) {
	f := draftProject(t)
	f.say("What is the project status?")
	j := f.mustClaim("turn")
	if !strings.Contains(j.Prompt, "Answer status questions without creating a task") || !strings.Contains(j.Prompt, "no open task") {
		t.Fatal("missing status guidance")
	}
	if code, body := f.deliver(j, "handled", "No open tasks."); code != 200 {
		t.Fatal(body)
	}
	f.complete(j, "", "bot-session")
	_, data := f.c.do("GET", "/tasks", nil)
	var tasks []taskView
	f.c.mustJSON(data, &tasks)
	if len(tasks) != 0 || f.lastOf("message").Payload["text"] != "No open tasks." || f.claim() != nil {
		t.Fatal("expected only a status reply")
	}
}

func TestDraftClarification(t *testing.T) {
	for _, start := range []bool{false, true} {
		name, text := "Backlog", "Fix export. Do not start yet."
		if start {
			name, text = "Todo", "/start\nFix export."
		}
		t.Run(name, func(t *testing.T) {
			f := draftProject(t)
			task, j := handoff(t, f, text)
			owner := f.asAgent(j)
			path := "/tasks/" + task.ID
			if code, _ := f.move(owner, task.ID, "Todo"); code != 403 {
				t.Fatalf("unready work: %d", code)
			}
			if resp, _ := owner.do("PATCH", path, map[string]string{"status": "in_progress"}); resp.StatusCode != 403 {
				t.Fatal("skipped clarification")
			}
			if !strings.Contains(j.Prompt, "/start") || !strings.Contains(j.Prompt, "Backlog") {
				t.Fatal("no clarification policy")
			}
			spec := exportSpec
			if resp, _ := owner.do("PATCH", path, map[string]string{"description": spec + "\n## Open questions\nWhich format?", "status": "todo"}); resp.StatusCode != 403 {
				t.Fatal("started with open questions")
			}
			if resp, data := owner.do("PATCH", path, map[string]string{"description": spec}); resp.StatusCode != 200 {
				t.Fatal(string(data))
			}
			if !start {
				if resp, _ := owner.do("PATCH", path, map[string]string{"status": "todo"}); resp.StatusCode != 403 {
					t.Fatal("started without consent")
				}
			}
			if code, data := f.move(owner, task.ID, name); code != 200 {
				t.Fatalf("move %d %s", code, data)
			}
			got := f.task(task.ID)
			if start && got.State != "In Progress" {
				t.Fatalf("Todo did not start: %+v", got)
			}
			if !start && got.State != "Backlog" {
				t.Fatalf("not in Backlog: %+v", got)
			}
			if !start {
				if code, _ := f.move(owner, task.ID, "Todo"); code != 403 {
					t.Fatal("Backlog bypassed consent")
				}
				if resp, _ := f.c.do("POST", path+"/room/messages", map[string]string{"text": "/start"}); resp.StatusCode != 204 {
					t.Fatalf("approval: %d", resp.StatusCode)
				}
				if code, data := f.move(owner, task.ID, "Todo"); code != 200 {
					t.Fatalf("room approval %d %s", code, data)
				}
			}
		})
	}
}

const exportSpec = "## What to build\nFix export.\n\n## Acceptance criteria\nAC1. Empty boards export headers."

func TestDraftBacklogRequiresClarification(t *testing.T) {
	f := draftProject(t)
	task, j := handoff(t, f, "Fix export.")
	owner := f.asAgent(j)
	if code, _ := f.move(owner, task.ID, "Backlog"); code != 403 {
		t.Errorf("unchanged source: %d", code)
	}
	if code := owner.status("PATCH", "/tasks/"+task.ID, map[string]string{"description": exportSpec + "\n## Open questions\nWhich format?", "stateId": f.states["Backlog"]}); code != 403 {
		t.Errorf("open questions: %d", code)
	}
	if got := f.task(task.ID); got.State != "Draft" {
		t.Fatalf("unexpected move: %+v", got)
	}
}

func TestDraftReopen(t *testing.T) {
	for _, via := range []string{"direct", "Backlog"} {
		t.Run(via, func(t *testing.T) {
			f := draftProject(t)
			task, j := handoff(t, f, "Fix export.")
			if code, body := f.deliver(j, "waiting", "Which format?"); code != 200 {
				t.Fatal(body)
			}
			f.complete(j, "", "owner-session")
			if code, body := f.move(f.c, task.ID, "Canceled"); code != 200 {
				t.Fatal(body)
			}
			f.say("Check the canceled issue.")
			bot := f.asAgent(f.mustClaim("turn"))
			if via == "Backlog" {
				if code := f.c.status("PATCH", "/tasks/"+task.ID, map[string]string{"description": exportSpec, "stateId": f.states[via]}); code != 200 {
					t.Fatalf("reopen: %d", code)
				}
			}
			if code, _ := f.move(bot, task.ID, "Todo"); code != 403 {
				t.Fatalf("bot started canceled work: %d", code)
			}
			if via == "direct" {
				if code, _ := f.move(f.c, task.ID, "Todo"); code != 403 {
					t.Fatalf("unready work: %d", code)
				}
				if code, body := f.move(f.c, task.ID, "Draft"); code != 200 {
					t.Fatal(body)
				}
			}
		})
	}
}

func TestDraftFullEdit(t *testing.T) {
	f := draftProject(t)
	task, _ := handoff(t, f, "Fix export.")
	path := "/tasks/" + task.ID
	form := map[string]any{"title": "Updated title", "description": "Fix export.", "status": "backlog", "stateId": task.StateID, "priority": 1, "projectId": f.projectID, "assigneeId": nil, "estimate": nil, "dueDate": nil, "labelIds": []string{}}
	save := func(state string) {
		t.Helper()
		form["stateId"] = f.states[state]
		resp, data := f.c.do("PATCH", path, form)
		if resp.StatusCode != 200 {
			t.Fatalf("save %s: %d %s", state, resp.StatusCode, data)
		}
	}
	save("Draft")
	form["description"] = exportSpec
	save("Backlog")
	save("Backlog")
	other := f.c.mustCreate("/projects", map[string]string{"key": "ALT", "name": "Other"})
	for _, project := range []any{nil, other} {
		if code := f.c.status("PATCH", path, map[string]any{"projectId": project}); code != 403 {
			t.Fatalf("project change: %d", code)
		}
	}
	form["status"] = "todo"
	save("Todo")
	if got := f.task(task.ID); got.State != "In Progress" {
		t.Fatalf("authorized move: %+v", got)
	}
}

func TestDraftArchivedOwnerRetry(t *testing.T) {
	f := draftProject(t)
	ownerID := f.c.mustCreate("/agents", map[string]string{"name": "Clarifier", "runtimeId": f.runtimeID})
	if code := f.c.status("PATCH", "/projects/"+f.projectID, map[string]string{"ownerAgentId": ownerID}); code != 200 {
		t.Fatalf("set owner: %d", code)
	}
	change := func(action string) {
		t.Helper()
		if code := f.c.status("POST", "/agents/"+ownerID+"/"+action, nil); code != 200 {
			t.Fatalf("%s owner: %d", action, code)
		}
	}
	change("archive")
	path := "/projects/" + f.projectID + "/channel/messages/export"
	send := func() {
		t.Helper()
		if code := f.c.status("POST", path, map[string]string{"text": "Export fails."}); code != 200 {
			t.Fatalf("receipt: %d", code)
		}
	}
	send()
	source := f.lastOf("message")
	botJob := f.mustClaim("turn")
	bot := f.asAgent(botJob)
	input := map[string]any{"title": "Export", "projectId": f.projectID, "sourceSeq": source.Seq}
	if resp, body := bot.do("POST", "/tasks", input); resp.StatusCode != http.StatusConflict || !strings.Contains(string(body), "owner") {
		t.Errorf("archived owner: %d %s", resp.StatusCode, body)
	}
	if ev := f.lastOf("action"); ev != nil {
		t.Fatalf("false handoff: %+v", ev)
	}
	if f.claim() != nil {
		t.Fatal("unexpected owner job")
	}
	change("restore")
	send()
	for range 2 {
		if id := bot.mustCreate("/tasks", input); f.task(id).Identifier != "ENG-1" {
			t.Fatal("retry created an extra issue")
		}
	}
	if code, body := f.deliver(botJob, "handled", "See ENG-1."); code != 200 {
		t.Fatal(body)
	}
	f.complete(botJob, "", "bot")
	owner := f.mustClaim("turn")
	if owner.Env["COTASK_ROLE"] != "owner" || !strings.Contains(owner.Prompt, "Export fails.") {
		t.Fatalf("wrong owner prompt: %s", owner.Prompt)
	}
	if code, body := f.deliver(owner, "waiting", "Which format?"); code != 200 {
		t.Fatal(body)
	}
	f.complete(owner, "", "owner")
	send()
	actions := 0
	for _, ev := range f.channel() {
		if ev.Payload["action"] == "handoff" {
			actions++
		}
	}
	if actions != 1 || f.claim() != nil {
		t.Fatalf("expected one handoff, got %d", actions)
	}
}

func TestDraftReplayPreservesDismissedAssignment(t *testing.T) {
	f := draftProject(t)
	f.say("Fix export.")
	source := f.lastOf("message")
	bot := f.asAgent(f.mustClaim("turn"))
	input := map[string]any{"projectId": f.projectID, "title": "Fix export", "sourceSeq": source.Seq}
	id := bot.mustCreate("/tasks", input)
	if code := bot.status("PATCH", "/tasks/"+id, map[string]any{"assigneeId": source.Payload["userId"]}); code != 200 {
		t.Fatalf("assign: %d", code)
	}
	if rows := inbox(f.c, ""); len(rows) != 1 || rows[0].Type != "assigned" {
		t.Fatalf("assignment: %+v", rows)
	}
	f.c.status("POST", "/notifications/read-all", nil)
	f.c.status("POST", "/notifications/archive-read", nil)
	if len(inbox(f.c, "")) != 0 {
		t.Fatal("assignment was not dismissed")
	}
	if got := bot.mustCreate("/tasks", input); got != id {
		t.Fatal("duplicate issue")
	}
	if rows := inbox(f.c, ""); len(rows) != 0 {
		t.Fatalf("replay restored dismissed assignment: %+v", rows)
	}
}

func TestDraftSplitPartialRetry(t *testing.T) {
	f := draftProject(t)
	f.say("Fix export on iOS. Fix export on Android.")
	seq := f.lastOf("message").Seq
	j := f.mustClaim("turn")
	bot := f.asAgent(j)
	post := func(n int, text string, code int) taskView {
		t.Helper()
		resp, data := bot.do("POST", "/tasks", map[string]any{"projectId": f.projectID, "title": "Fix export", "sourceSeq": seq, "part": n, "sourceText": text})
		if resp.StatusCode != code {
			t.Fatalf("part %d: %d %s", n, resp.StatusCode, data)
		}
		var task taskView
		if code == 201 {
			bot.mustJSON(data, &task)
		}
		return task
	}
	a := post(1, "Fix export on iOS.", 201)
	post(2, "Invented request", 400)
	b := post(2, "Fix export on Android.", 201)
	if a.ID == b.ID || post(2, "Fix export on Android.", 201).ID != b.ID || post(1, "Fix export on iOS.", 201).ID != a.ID {
		t.Fatal("lost part binding")
	}
	post(3, "Fix export on Android.", 409)
	if !strings.Contains(j.Prompt, "independently verifiable") {
		t.Fatal("missing split guidance")
	}
	for id, want := range map[string]string{a.ID: "Fix export on iOS.", b.ID: "Fix export on Android."} {
		_, data := f.c.do("GET", "/tasks/"+id, nil)
		var task struct{ Description string }
		f.c.mustJSON(data, &task)
		if task.Description != want {
			t.Fatalf("description: %q", task.Description)
		}
	}
}
