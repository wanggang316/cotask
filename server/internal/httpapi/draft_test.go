package httpapi_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/gump/cotask/server/internal/config"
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
	post(2, "iOS. Fix export", 409)
	post(1, "Fix export", 409)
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

func TestChannelFollowUp(t *testing.T) {
	for _, mode := range []string{"unique", "ambiguous approval", "new issue"} {
		t.Run(mode, func(t *testing.T) {
			f := draftProject(t)
			create := func(title string) string {
				return f.c.mustCreate("/tasks", map[string]string{"title": title, "projectId": f.projectID, "stateId": f.states["Backlog"]})
			}
			a, b := create("Export iOS"), create("Export Android")
			text := "Yes, go ahead."
			if mode == "unique" {
				text = "For ENG-1 use CSV."
			}
			f.say(text)
			seq := f.lastOf("message").Seq
			j := f.mustClaim("turn")
			bot := f.asAgent(j)
			path := "/projects/" + f.projectID + "/channel/routes"
			post := func(c *client, body map[string]any, code int) {
				t.Helper()
				body["sourceSeq"] = seq
				resp, data := c.do("POST", path, body)
				if resp.StatusCode != code {
					t.Fatalf("%d %s", resp.StatusCode, data)
				}
			}
			count := func(id string) int {
				_, data := f.c.do("GET", "/tasks/"+id+"/room/events", nil)
				var events []eventView
				f.c.mustJSON(data, &events)
				n := 0
				for _, ev := range events {
					if ev.Type == "message" && ev.Payload["text"] == text && ev.Payload["by"] == "user" && ev.Payload["sourceSeq"] == float64(seq) {
						if ev.Payload["sourceProject"] != f.projectID {
							t.Fatalf("missing source project: %v", ev.Payload)
						}
						n++
					}
				}
				return n
			}
			post(bot, map[string]any{"candidates": []string{"ENG-1", "OTHER-9"}}, 404)
			keys := []string{"ENG-1"}
			if mode != "unique" {
				keys = append(keys, "ENG-2")
			}
			for range 2 {
				post(bot, map[string]any{"candidates": keys}, 200)
			}
			if mode != "unique" {
				_, data := f.c.do("GET", "/projects/"+f.projectID+"/channel", nil)
				var events []struct {
					Seq   int64
					Parts []struct {
						Handling, SourceText string
						Candidates           []struct{ ID string }
					}
				}
				f.c.mustJSON(data, &events)
				found := false
				for _, e := range events {
					if e.Seq == seq && len(e.Parts) == 1 {
						part := e.Parts[0]
						found = part.SourceText == text && part.Handling == "pending" && len(part.Candidates) == 2 && part.Candidates[0].ID == a && part.Candidates[1].ID == b
					}
				}
				if !found {
					t.Fatalf("missing choices: %s", data)
				}
				if count(a)+count(b) != 0 {
					t.Fatal("approval reached a room before selection")
				}
				post(bot, map[string]any{"candidates": []string{"ENG-1"}}, 200)
				if count(a) != 0 {
					t.Fatal("retry selected a destination")
				}
				post(f.c, map[string]any{"target": "unlisted"}, 403)
				if code := bot.status("POST", "/tasks", map[string]any{"projectId": f.projectID, "sourceSeq": seq, "title": "Bypass"}); code != 409 {
					t.Fatalf("pending bypass: %d", code)
				}
				target := a
				if mode == "new issue" {
					target = "new"
				}
				for range 2 {
					post(f.c, map[string]any{"target": target}, 200)
				}
				post(f.c, map[string]any{"target": b}, 409)
				if mode == "new issue" {
					if count(a)+count(b) != 0 || count(f.task("ENG-3").ID) != 1 {
						t.Fatal("new issue route")
					}
					return
				}
			}
			if count(a) != 1 || count(b) != 0 {
				t.Fatal("wrong room or duplicate delivery")
			}
			if !strings.Contains(j.Prompt, "Similar wording alone") || !strings.Contains(j.Prompt, "--candidate") {
				t.Fatal("missing routing policy")
			}
		})
	}
}

func TestChannelChoiceAuthorization(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	f.c.mustCreate("/projects/"+f.projectID+"/states", map[string]string{"name": "Draft", "category": "backlog"})
	other := addUser(t, st, f.c.base, "other@example.com")
	other.team = f.c.team
	if _, err := st.DB().Exec(`INSERT INTO members(team_id,user_id,role,created_at) SELECT ?,id,'member','2026-01-01T00:00:00Z' FROM users WHERE email='other@example.com'`, other.team); err != nil {
		t.Fatal(err)
	}
	task := f.c.mustCreate("/tasks", map[string]string{"projectId": f.projectID, "title": "Export"})
	f.say("Do not /start")
	seq := f.lastOf("message").Seq
	bot := f.asAgent(f.mustClaim("turn"))
	path := "/projects/" + f.projectID + "/channel/routes"
	input := map[string]any{"sourceSeq": seq, "ask": true, "candidates": []string{"ENG-1"}, "sourceText": "/start"}
	if code := bot.status("POST", path, input); code != 400 {
		t.Fatalf("manufactured approval: %d", code)
	}
	delete(input, "sourceText")
	if code := bot.status("POST", path, input); code != 200 {
		t.Fatalf("ask: %d", code)
	}
	choice := map[string]any{"sourceSeq": seq, "target": task}
	for _, c := range []*client{other, bot} {
		if code := c.status("POST", path, choice); code != 403 {
			t.Fatalf("other actor chose a task: %d", code)
		}
	}
	if code := f.c.status("DELETE", "/tasks/"+task, nil); code != 204 {
		t.Fatalf("delete: %d", code)
	}
	_, data := f.c.do("GET", "/projects/"+f.projectID+"/channel", nil)
	if !strings.Contains(string(data), `"candidates":[]`) {
		t.Fatalf("stale candidate: %s", data)
	}
	if code := f.c.status("POST", path, choice); code != 404 {
		t.Fatalf("stale route: %d", code)
	}
}

func TestChannelMixedPartialRetry(t *testing.T) {
	f := draftProject(t)
	project := "/projects/" + f.projectID
	id := f.c.mustCreate("/tasks", map[string]string{"title": "Export", "projectId": f.projectID, "stateId": f.states["Backlog"]})
	owner := f.c.mustCreate("/agents", map[string]string{"name": "Clarifier", "runtimeId": f.runtimeID})
	if code := f.c.status("PATCH", project, map[string]string{"ownerAgentId": owner}); code != 200 {
		t.Fatal(code)
	}
	if code := f.c.status("POST", "/agents/"+owner+"/archive", nil); code != 200 {
		t.Fatal(code)
	}
	f.say("Use CSV for ENG-1. Fix search.")
	seq := f.lastOf("message").Seq
	bot := f.asAgent(f.mustClaim("turn"))
	follow := map[string]any{"sourceSeq": seq, "part": 1, "sourceText": "Use CSV for ENG-1.", "candidates": []string{"ENG-1"}}
	draft := map[string]any{"sourceSeq": seq, "part": 2, "sourceText": "Fix search.", "projectId": f.projectID, "title": "Search"}
	for attempt := range 2 {
		if code := bot.status("POST", project+"/channel/routes", follow); code != 200 {
			t.Fatalf("follow-up: %d", code)
		}
		if attempt == 0 {
			if code := bot.status("POST", "/tasks", draft); code != 409 {
				t.Fatalf("unavailable owner: %d", code)
			}
			parts := channelPartsFor(t, f, seq)
			if len(parts) != 2 || parts[0].Identifier != "ENG-1" || parts[1].SourceText != "Fix search." || parts[1].Handling != "failed" || parts[1].Identifier != "" {
				t.Fatalf("partial failure: %+v", parts)
			}
			if f.lastOf("action").Payload["action"] != "route" || f.c.status("GET", "/tasks/ENG-2", nil) != 404 {
				t.Fatal("failed handoff left a task or action")
			}
			if code := f.c.status("POST", project+"/channel/routes", map[string]any{"sourceSeq": seq, "part": 2, "target": "new"}); code != 403 {
				t.Fatalf("failed part accepted a choice: %d", code)
			}
			if code := f.c.status("POST", "/agents/"+owner+"/restore", nil); code != 200 {
				t.Fatal(code)
			}
		} else if got := f.task(bot.mustCreate("/tasks", draft)); got.Identifier != "ENG-2" {
			t.Fatalf("retry: %+v", got)
		}
	}
	_, data := f.c.do("GET", "/tasks/"+id+"/room/events", nil)
	var events []eventView
	f.c.mustJSON(data, &events)
	n := 0
	for _, ev := range events {
		if ev.Type == "message" && ev.Payload["sourceSeq"] == float64(seq) {
			n++
			if ev.Payload["text"] != "Use CSV for ENG-1." {
				t.Fatal("unrelated text reached the room")
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d forwarded messages", n)
	}
	parts := channelPartsFor(t, f, seq)
	if len(parts) != 2 || parts[0].Identifier != "ENG-1" || parts[0].Handling != "forwarded" || parts[1].Identifier != "ENG-2" || parts[1].Handling != "handed_off" {
		t.Fatalf("missing destinations: %+v", parts)
	}
}

type channelPartView struct {
	Part                             int
	Identifier, Handling, SourceText string
	Candidates                       []struct{ ID string }
}

func channelPartsFor(t *testing.T, f *roomFixture, seq int64) []channelPartView {
	t.Helper()
	_, data := f.c.do("GET", "/projects/"+f.projectID+"/channel", nil)
	var events []struct {
		Seq   int64
		Parts []channelPartView
	}
	f.c.mustJSON(data, &events)
	for _, event := range events {
		if event.Seq == seq {
			return event.Parts
		}
	}
	t.Fatalf("missing channel source %d", seq)
	return nil
}
