package httpapi_test

import (
	"testing"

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
