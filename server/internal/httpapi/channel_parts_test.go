package httpapi_test

import (
	"context"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/config"
)

func TestChannelRepeatedExcerpt(t *testing.T) {
	for _, order := range [][]int{{1, 2}, {2, 1}} {
		f := draftProject(t)
		excerpts := []string{"Remove the sample ‘Fix search.’ from Help.", "Fix search."}
		f.say(excerpts[0] + " " + excerpts[1])
		seq := f.lastOf("message").Seq
		bot := f.asAgent(f.mustClaim("turn"))
		ids := map[int]string{}
		for range 2 {
			for _, part := range order {
				text := excerpts[part-1]
				id := bot.mustCreate("/tasks", map[string]any{"title": text, "projectId": f.projectID, "sourceSeq": seq, "part": part, "sourceText": text})
				if earlier := ids[part]; earlier != "" && earlier != id {
					t.Fatalf("part %d changed its destination", part)
				}
				ids[part] = id
			}
		}
		parts := channelPartsFor(t, f, seq)
		if ids[1] == ids[2] || len(parts) != 2 || parts[0].SourceText != excerpts[0] || parts[1].SourceText != excerpts[1] {
			t.Fatalf("order %v: %+v", order, parts)
		}
	}
}

func TestChannelPendingBeyondPage(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	project := "/projects/" + f.projectID
	f.c.mustCreate(project+"/states", map[string]string{"name": "Draft", "category": "backlog"})
	task := f.c.mustCreate("/tasks", map[string]string{"projectId": f.projectID, "title": "Export"})
	f.say("Yes, go ahead.")
	seq := f.lastOf("message").Seq
	bot := f.asAgent(f.mustClaim("turn"))
	path := project + "/channel/routes"
	if code := bot.status("POST", path, map[string]any{"sourceSeq": seq, "candidates": []string{"ENG-1"}, "ask": true}); code != 200 {
		t.Fatal(code)
	}
	if _, err := st.DB().Exec(`WITH RECURSIVE n(i) AS (VALUES(1) UNION ALL SELECT i+1 FROM n WHERE i<501)
 INSERT INTO project_events(project_id,seq,type,created_at)
 SELECT ?,i+100,'notice','2026-01-01T00:00:00Z' FROM n`, f.projectID); err != nil {
		t.Fatal(err)
	}
	events := f.channel()
	if len(events) != 501 || events[0].Seq != seq || events[0].Payload["text"] != "Yes, go ahead." || events[500].Seq != 601 {
		t.Fatalf("expected the source and 500 recent events, got %d", len(events))
	}
	parts := channelPartsFor(t, f, seq)
	if len(parts) != 1 || parts[0].Handling != "pending" || len(parts[0].Candidates) != 1 || parts[0].Candidates[0].ID != task {
		t.Fatalf("lost options: %+v", parts)
	}
	if code := f.c.status("POST", path, map[string]any{"sourceSeq": seq, "target": task}); code != 200 {
		t.Fatal(code)
	}
	parts = channelPartsFor(t, f, seq)
	if len(parts) != 1 || parts[0].Handling != "forwarded" || parts[0].Identifier != "ENG-1" || len(parts[0].Candidates) != 0 {
		t.Fatalf("lost result: %+v", parts)
	}
}

func TestChannelDraftChangeWhileBotIdle(t *testing.T) {
	f := draftProject(t)
	task, job := handoff(t, f, "Fix export.")
	if f.bot().Working {
		t.Fatal("expected idle bot")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changes := streamEvents(t, ctx, f.c.base+"/projects/"+f.projectID+"/channel/stream?token="+f.c.token+"&team="+f.c.team, "changed")
	owner := f.asAgent(job)
	if code := owner.status("PATCH", "/tasks/"+task.ID, map[string]string{"description": exportSpec}); code != 200 {
		t.Fatal(code)
	}
	if code, body := f.move(owner, task.ID, "Backlog"); code != 200 {
		t.Fatal(body)
	}
	select {
	case data := <-changes:
		if len(data) == 0 {
			t.Fatal("stream closed")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("missing channel update after the owner moved the Draft")
	}
	source := int64(f.lastOf("action").Payload["sourceSeq"].(float64))
	parts := channelPartsFor(t, f, source)
	if len(parts) != 1 || parts[0].Handling != "backlog" || parts[0].Identifier != task.Identifier {
		t.Fatalf("stale channel: %+v", parts)
	}
	if f.bot().Working {
		t.Fatal("refresh woke the bot")
	}
}

func TestChannelOwnerClearedBetweenParts(t *testing.T) {
	f := draftProject(t)
	setOwner := func(id string) {
		t.Helper()
		if code := f.c.status("PATCH", "/projects/"+f.projectID, map[string]string{"ownerAgentId": id}); code != 200 {
			t.Fatalf("set owner: %d", code)
		}
	}
	f.say("Fix export. Fix search.")
	seq := f.lastOf("message").Seq
	bot := f.asAgent(f.mustClaim("turn"))
	first := map[string]any{"projectId": f.projectID, "title": "Export", "sourceSeq": seq, "part": 1, "sourceText": "Fix export."}
	second := map[string]any{"projectId": f.projectID, "title": "Search", "sourceSeq": seq, "part": 2, "sourceText": "Fix search."}
	id := bot.mustCreate("/tasks", first)
	action := f.lastOf("action").Seq
	setOwner("")
	if code := bot.status("POST", "/tasks", second); code != 409 {
		t.Fatalf("missing owner: %d", code)
	}
	if bot.mustCreate("/tasks", first) != id || f.lastOf("action").Seq != action || f.c.status("GET", "/tasks/ENG-2", nil) != 404 {
		t.Fatal("changed the binding or created an extra handoff while the owner was absent")
	}
	parts := channelPartsFor(t, f, seq)
	if len(parts) != 2 || parts[0].Identifier != "ENG-1" || parts[1].Handling != "failed" || parts[1].Identifier != "" || parts[1].SourceText != "Fix search." {
		t.Fatalf("partial failure: %+v", parts)
	}
	f.say("Fix login.")
	other := f.lastOf("message").Seq
	if code := bot.status("POST", "/tasks", map[string]any{"projectId": f.projectID, "title": "Login", "sourceSeq": other}); code != 400 || len(channelPartsFor(t, f, other)) != 0 {
		t.Fatalf("unrelated intake without an owner: %d", code)
	}
	setOwner(f.agentID)
	recovered := bot.mustCreate("/tasks", second)
	if bot.mustCreate("/tasks", second) != recovered {
		t.Fatal("retry changed the second binding")
	}
	parts = channelPartsFor(t, f, seq)
	if len(parts) != 2 || parts[0].Identifier != "ENG-1" || parts[1].Identifier != "ENG-2" || parts[1].Handling != "handed_off" {
		t.Fatalf("after recovery: %+v", parts)
	}
}
