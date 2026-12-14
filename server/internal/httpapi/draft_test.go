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
	if !strings.Contains(j.Prompt, "--source-seq") || !strings.Contains(j.Prompt, text) {
		t.Fatal("missing intake instructions or input")
	}
	bot := f.asAgent(j)
	if resp, _ := bot.do("POST", "/tasks", map[string]any{"projectId": f.projectID, "title": "Skip intake", "status": "todo"}); resp.StatusCode != 403 {
		t.Fatalf("bot bypassed Draft: %d", resp.StatusCode)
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
