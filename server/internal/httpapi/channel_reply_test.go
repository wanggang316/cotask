package httpapi_test

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

func (f *roomFixture) reply(id, project string, seq int64, text string, want int) {
	f.t.Helper()
	resp, data := f.c.do("POST", "/projects/"+f.projectID+"/channel/messages/"+id, map[string]any{"text": text, "replyTo": map[string]any{"projectId": project, "seq": seq}})
	if resp.StatusCode != want {
		f.t.Fatalf("reply: %d %s", resp.StatusCode, data)
	}
}

func TestPendingChannelReply(t *testing.T) {
	f := draftProject(t)
	f.say("Export")
	source := f.lastOf("message").Seq
	bot := f.mustClaim("turn")
	f.reply("foreign", "other", source, "wrong project", 400)
	f.reply("unknown", f.projectID, source+100, "missing", 400)
	for range 2 {
		f.reply("answer", f.projectID, source, "CSV only", 200)
	}
	answer := f.lastOf("message").Seq
	agent := f.asAgent(bot)
	create := func(seq int64) int {
		resp, _ := agent.do("POST", "/tasks", map[string]any{"projectId": f.projectID, "title": "Export", "sourceSeq": seq})
		return resp.StatusCode
	}
	if create(answer) != 400 || create(source) != 201 {
		t.Fatal("wrong handoff")
	}
	if code, body := f.deliver(bot, "handled", "Created"); code != 200 {
		t.Fatal(body)
	}
	f.complete(bot, "", "bot")
	owner := f.mustClaim("turn")
	if owner.Env["COTASK_ROLE"] != "owner" || strings.Count(owner.Prompt, "CSV only") != 1 || f.claim() != nil {
		t.Fatal(owner.Prompt)
	}
}

func TestOwnerRelayDuringBotTurn(t *testing.T) {
	f := draftProject(t)
	_, owner := handoff(t, f, "Export fails")
	f.say("Search fails")
	bot := f.mustClaim("turn")
	second := f.lastOf("message").Seq
	for range 2 {
		if code, body := f.deliver(owner, "waiting", "Which format?"); code != 200 {
			t.Fatal(body)
		}
	}
	question := f.lastOf("message")
	if question.Payload["quote"] != "Export fails" || question.Payload["identifier"] != "ENG-1" || question.Payload["text"] != "Which format?" {
		t.Fatalf("question: %+v", question)
	}
	f.complete(owner, "", "owner")
	if resp, data := f.asAgent(bot).do("POST", "/tasks", map[string]any{"projectId": f.projectID, "title": "Search", "sourceSeq": second}); resp.StatusCode != 201 {
		t.Fatal(string(data))
	}
	other := f.mustClaim("turn")
	if code, body := f.deliver(other, "escalate", "Need logs"); code != 200 {
		t.Fatal(body)
	}
	f.complete(other, "", "other")
	if f.lastOf("message").Payload["identifier"] != "ENG-2" {
		t.Fatal("missing blocker")
	}
	for range 2 {
		f.reply("format", f.projectID, question.Seq, "CSV", 200)
	}
	f.reply("more", f.projectID, int64(question.Payload["sourceSeq"].(float64)), "UTF-8", 200)
	if len(f.inputs(bot)) != 0 {
		t.Fatal("steered bot")
	}
	next := f.mustClaim("turn")
	if !strings.Contains(next.Prompt, "ENG-1") || strings.Count(next.Prompt, "CSV") != 1 {
		t.Fatal(next.Prompt)
	}
	if code, body := f.deliver(next, "handled", "Saved"); code != 200 {
		t.Fatal(body)
	}
	f.complete(next, "", "owner")
	if f.lastOf("message").Payload["text"] != "Saved" {
		t.Fatal("missing result")
	}
	again := f.mustClaim("turn")
	if !strings.Contains(again.Prompt, "ENG-1") || !strings.Contains(again.Prompt, "UTF-8") {
		t.Fatal(again.Prompt)
	}
	if code, body := f.deliver(bot, "handled", "OK"); code != 200 {
		t.Fatal(body)
	}
	f.complete(bot, "", "bot")
	n := 0
	for _, e := range f.channel() {
		if e.Payload["by"] == "owner" {
			n++
		}
	}
	if n != 3 || f.claim() != nil {
		t.Fatalf("posts %d or unexpected turn", n)
	}
}

func TestOwnerRelayRecovery(t *testing.T) {
	for _, mode := range []string{"reconnect", "revoked", "restored", "unlinked", "moved"} {
		t.Run(mode, func(t *testing.T) {
			srv, st, api := newTestServerStoreAndAPI(t, config.Config{})
			f := newTableFixtureOn(t, srv)
			f.states["Draft"] = f.c.mustCreate("/projects/"+f.projectID+"/states", map[string]string{"name": "Draft", "category": "backlog"})
			var destination roomFixture
			if mode == "moved" {
				destination = *f
				destination.projectID = f.c.mustCreate("/projects", map[string]string{"name": "Other", "key": "OTH"})
				if code := f.c.status("POST", "/projects/"+destination.projectID+"/table/install", map[string]string{"agentId": f.agentID}); code != 200 {
					t.Fatal(code)
				}
			}
			task, owner := handoff(t, f, "Export")
			exec := func(sql string, args ...any) {
				t.Helper()
				if _, err := st.DB().Exec(sql, args...); err != nil {
					t.Fatal(err)
				}
			}
			exec(`CREATE TRIGGER fail_post BEFORE INSERT ON project_events WHEN json_extract(NEW.payload,'$.by')='owner'
        BEGIN SELECT RAISE(ABORT,'offline'); END`)
			before := f.lastOf("message").Seq
			if code, body := f.deliver(owner, "escalate", "Need access"); code != 200 {
				t.Fatal(body)
			}
			f.complete(owner, "", "owner")
			if f.lastOf("message").Seq != before {
				t.Fatal("post should have failed")
			}
			exec("DROP TRIGGER fail_post")
			switch mode {
			case "revoked", "restored", "unlinked":
				if mode == "unlinked" {
					// A channel receipt can disappear before the owner is revoked.
					exec("DELETE FROM channel_parts WHERE task_id=?", task.ID)
				}
				setOwner := func(id string) {
					if code := f.c.status("PATCH", "/projects/"+f.projectID, map[string]string{"ownerAgentId": id}); code != 200 {
						t.Fatal(code)
					}
				}
				setOwner("")
				var pending int
				if err := st.DB().QueryRow("SELECT count(*) FROM owner_relays WHERE task_id=?", task.ID).Scan(&pending); err != nil || pending != 0 {
					t.Fatalf("pending after revocation: %d, %v", pending, err)
				}
				if mode == "unlinked" {
					return
				}
				if mode == "restored" {
					setOwner(f.agentID)
				}
			case "moved":
				// An old turn can finish after the move, before the next sweep.
				if code := f.c.status("POST", "/tasks/"+task.ID+"/room/messages", map[string]string{"text": "Still in A"}); code != 204 {
					t.Fatal(code)
				}
				late := f.mustClaim("turn")
				exec("UPDATE channel_parts SET handling='started' WHERE task_id=?", task.ID)
				if resp, body := f.c.do("PATCH", "/tasks/"+task.ID, map[string]string{"projectId": destination.projectID}); resp.StatusCode != 200 {
					t.Fatal(string(body))
				}
				f.reply("invalid", f.projectID, 1, "private", 403)
				if code, body := f.deliver(late, "escalate", "Late A blocker"); code != 409 {
					t.Fatal(body)
				}
				var status string
				if err := st.DB().QueryRow("SELECT status FROM agent_tasks WHERE id=?", late.ID).Scan(&status); err != nil {
					t.Fatal(err)
				}
				if status != "cancelled" {
					f.complete(late, "", "owner")
				}
				// The unfinished request belongs to a fresh destination turn.
				resumed := f.mustClaim("turn")
				if resumed.ID == late.ID || resumed.PriorSessionID != "" || !strings.Contains(resumed.Prompt, "Still in A") {
					t.Fatal(resumed.Prompt)
				}
				if code, b := f.deliver(resumed, "handled", "Resumed in B"); code != 200 {
					t.Fatal(b)
				}
				f.complete(resumed, "", "destination")
			}
			posts := 0
			for range 2 {
				if err := store.New(st.DB()).RelayOwners(t.Context(), "", func(project string) {
					if project != f.projectID {
						t.Fatal(project)
					}
					posts++
				}); err != nil {
					t.Fatal(err)
				}
				if err := api.SweepBotsForTest(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			want := 0
			if mode == "reconnect" {
				want = 1
			}
			_, data := f.c.do("GET", "/projects/"+f.projectID+"/channel?after="+strconv.FormatInt(before, 10), nil)
			var history []channelEvent
			f.c.mustJSON(data, &history)
			if posts != want || len(history) != want || f.claim() != nil {
				t.Fatalf("posts %d, history %+v or unexpected work", posts, history)
			}
			if mode == "moved" {
				if got := destination.channel(); len(got) != 0 {
					t.Fatalf("old delivery in destination: %+v", got)
				}
				if code := f.c.status("POST", "/tasks/"+task.ID+"/room/messages", map[string]string{"text": "New request"}); code != 204 {
					t.Fatal(code)
				}
				next := f.mustClaim("turn")
				if code, body := f.deliver(next, "escalate", "New blocker"); code != 200 {
					t.Fatal(body)
				}
				f.complete(next, "", "other-owner")
				if err := api.SweepBotsForTest(t.Context()); err != nil {
					t.Fatal(err)
				}
				notice := destination.lastOf("notice")
				if notice == nil || !strings.Contains(notice.Payload["text"].(string), "New blocker") {
					t.Fatalf("missing destination notice: %+v", destination.channel())
				}
				bot := f.mustClaim("turn")
				if bot.Env["COTASK_ROLE"] != "bot" || !strings.Contains(bot.Prompt, "New blocker") || strings.Contains(bot.Prompt, "Need access") {
					t.Fatal(bot.Prompt)
				}
				if f.lastOf("message").Seq != before || f.lastOf("notice") != nil {
					t.Fatal("delivery in original channel")
				}
			}
			if mode == "restored" {
				f.reply("fresh", f.projectID, 1, "New request", 200)
				next := f.mustClaim("turn")
				if code, body := f.deliver(next, "waiting", "Fresh question"); code != 200 {
					t.Fatal(body)
				}
				if got := f.lastOf("message").Payload["text"]; got != "Fresh question" {
					t.Fatal(got)
				}
			}
		})
	}
}

func TestRemovedMemberCannotSendPendingReply(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	f.states["Draft"] = f.c.mustCreate("/projects/"+f.projectID+"/states", map[string]string{"name": "Draft", "category": "backlog"})
	member := addUser(t, st, f.c.base, "guest@example.com")
	id := userID(member)
	if err := st.AddMember(t.Context(), f.c.team, id, models.RoleMember); err != nil {
		t.Fatal(err)
	}
	member.team = f.c.team
	f.say("Export")
	source := f.lastOf("message").Seq
	bot := f.mustClaim("turn")
	guest := *f
	guest.c = member
	guest.reply("early", f.projectID, source, "Withdrawn input", 200)
	if code := f.c.status("DELETE", "/teams/"+f.c.team+"/members/"+id, nil); code != 204 {
		t.Fatal(code)
	}
	// A request may pass the team middleware just before removal.
	_, err := st.ReplyChannel(t.Context(), f.projectID, id, source, 0, engine.ChannelPost(engine.Person(id), "Late input", nil, "late"))
	if !errors.Is(err, store.ErrForbidden) {
		t.Fatalf("removed sender: %v", err)
	}
	f.asAgent(bot).mustCreate("/tasks", map[string]any{"projectId": f.projectID, "title": "Export", "sourceSeq": source})
	if code, body := f.deliver(bot, "handled", "Created"); code != 200 {
		t.Fatal(body)
	}
	f.complete(bot, "", "bot")
	owner := f.mustClaim("turn")
	if strings.Contains(owner.Prompt, "Withdrawn input") || strings.Contains(owner.Prompt, "Late input") {
		t.Fatal(owner.Prompt)
	}
}

func TestOwnerQuestionKeepsSourcePart(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	f.states["Draft"] = f.c.mustCreate("/projects/"+f.projectID+"/states", map[string]string{"name": "Draft", "category": "backlog"})
	task, owner := handoff(t, f, "Export")
	// Model a non-first part without depending on the split intake API.
	if _, err := st.DB().Exec("UPDATE channel_parts SET part=2 WHERE task_id=?; UPDATE room_events SET payload=json_set(payload,'$.part',2) WHERE seq=1", task.ID); err != nil {
		t.Fatal(err)
	}
	if code, b := f.deliver(owner, "waiting", "Format?"); code != 200 {
		t.Fatal(b)
	}
	f.complete(owner, "", "owner")
	q := f.lastOf("message")
	if q.Payload["part"] != float64(2) {
		t.Fatal(q)
	}
	f.reply("format", f.projectID, q.Seq, "CSV", 200)
	if j := f.mustClaim("turn"); !strings.Contains(j.Prompt, "CSV") {
		t.Fatal(j.Prompt)
	}
}

func TestRevokedOwnerTurn(t *testing.T) {
	for _, when := range []string{"during", "after"} {
		t.Run(when, func(t *testing.T) {
			srv, st := newTestServerAndStore(t, config.Config{})
			f := newTableFixtureOn(t, srv)
			f.states["Draft"] = f.c.mustCreate("/projects/"+f.projectID+"/states", map[string]string{"name": "Draft", "category": "backlog"})
			_, owner := handoff(t, f, "Export")
			before := f.lastOf("message").Seq
			setOwner := func(id string) {
				if code := f.c.status("PATCH", "/projects/"+f.projectID, map[string]string{"ownerAgentId": id}); code != 200 {
					t.Fatal(code)
				}
			}
			setOwner("")
			if when == "during" {
				// A revoked token cannot commit even before a sweep.
				if _, err := engine.New(st).Deliver(t.Context(), owner.Env["COTASK_TURN_TOKEN"], "waiting", "Revoked"); !errors.Is(err, engine.ErrNotExpecting) {
					t.Fatal(err)
				}
				var pending int
				if err := st.DB().QueryRow("SELECT count(*) FROM owner_relays").Scan(&pending); err != nil || pending != 0 {
					t.Errorf("pending %d: %v", pending, err)
				}
			}
			setOwner(f.agentID)
			if when == "after" {
				if code, b := f.deliver(owner, "waiting", "Revoked"); code != 409 {
					t.Fatal(b)
				}
			}
			for range 2 {
				if err := st.RelayOwners(t.Context(), "", func(string) {}); err != nil {
					t.Fatal(err)
				}
			}
			if got := f.lastOf("message"); got.Seq != before {
				t.Fatal(got)
			}
			f.reply("fresh", f.projectID, 1, "CSV", 200)
			f.complete(owner, "", "old")
			next := f.mustClaim("turn")
			if !strings.Contains(next.Prompt, "CSV") {
				t.Fatal(next.Prompt)
			}
			if next.PriorSessionID != "" {
				t.Fatal("reused revoked session")
			}
			if code, b := f.deliver(next, "waiting", "Fresh"); code != 200 {
				t.Fatal(b)
			}
			if got := f.lastOf("message"); got.Payload["text"] != "Fresh" {
				t.Fatal(got)
			}
		})
	}
}

func TestFirstBindingDuringOwnerTurn(t *testing.T) {
	srv, st, api := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	f.states["Draft"] = f.c.mustCreate("/projects/"+f.projectID+"/states", map[string]string{"name": "Draft", "category": "backlog"})
	task, owner := handoff(t, f, "Export")
	// Model an ordinary room input at the turn's read cursor. The only
	// channel input arrives after that cursor, while the owner is working.
	if _, err := st.DB().Exec("UPDATE room_events SET payload=json_remove(payload,'$.sourceSeq','$.sourceProject','$.part') WHERE task_id=? AND seq=1", task.ID); err != nil {
		t.Fatal(err)
	}
	f.reply("later", f.projectID, 1, "Later channel input", 200)
	if code, b := f.deliver(owner, "escalate", "Earlier blocker"); code != 200 {
		t.Fatal(b)
	}
	for range 2 {
		if err := api.SweepBotsForTest(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	notices := 0
	for _, e := range f.channel() {
		if e.Payload["by"] == "owner" {
			t.Fatal("quoted unread channel input")
		}
		if e.Type == "notice" && strings.Contains(e.Payload["text"].(string), "Earlier blocker") {
			notices++
		}
	}
	if notices != 1 {
		t.Fatalf("got %d bot notices, want one", notices)
	}
	if bot := f.mustClaim("turn"); bot.Env["COTASK_ROLE"] != "bot" || !strings.Contains(bot.Prompt, "Earlier blocker") {
		t.Fatal(bot.Prompt)
	}
}

func TestDelayedSplitReply(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	f.states["Draft"] = f.c.mustCreate("/projects/"+f.projectID+"/states", map[string]string{"name": "Draft", "category": "backlog"})
	task, _ := handoff(t, f, "Index. Search.")
	// Only part 2 exists when a pending reply reaches the server.
	if _, err := st.DB().Exec("UPDATE channel_parts SET part=2 WHERE task_id=?", task.ID); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		f.reply("unselected", f.projectID, 1, "Do not guess", 400)
		resp, b := f.c.do("POST", "/projects/"+f.projectID+"/channel/messages/delayed", map[string]any{
			"text": "Index only", "replyTo": map[string]any{"projectId": f.projectID, "seq": 1, "part": 1},
		})
		if resp.StatusCode != 200 {
			t.Fatal(string(b))
		}
	}
	var n int
	if err := st.DB().QueryRow("SELECT count(*) FROM room_events WHERE task_id=? AND json_extract(payload,'$.replyTo')=1", task.ID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("misrouted replies %d: %v", n, err)
	}
	if got := f.lastOf("message"); got.Payload["part"] != float64(1) || got.Payload["text"] != "Index only" {
		t.Fatal(got)
	}
}

func TestOwnerDeliveryReplay(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	f.states["Draft"] = f.c.mustCreate("/projects/"+f.projectID+"/states", map[string]string{"name": "Draft", "category": "backlog"})
	task, j := handoff(t, f, "Export")
	body := "See https://github.com/example/export/pull/11"
	if code, b := f.deliver(j, "waiting", body); code != 200 {
		t.Fatal(b)
	}
	snapshot := func() string { return deliverySnapshot(t, st, task.ID) }
	replay := engine.New(st)
	replay.OnChange = func(id string) { t.Errorf("retry notified task %q", id) }
	if _, err := replay.Deliver(t.Context(), j.Env["COTASK_TURN_TOKEN"], "waiting", body); err != nil {
		t.Fatal(err)
	}
	before := snapshot()
	if !strings.Contains(before, "pull/11") {
		t.Fatal(before)
	}
	check := func(verdict, text string, want int) {
		t.Helper()
		if code, b := f.deliver(j, verdict, text); code != want {
			t.Errorf("got %d want %d: %s", code, want, b)
		}
		if got := snapshot(); got != before {
			t.Fatalf("delivery changed state: %s -> %s", before, got)
		}
	}
	check("waiting", "See https://github.com/example/export/pull/12", 409)
	check("handled", body, 409)
	check("invalid", body, 409)
	check(" waiting ", " \n"+body+"  ", 200)
	for _, id := range []string{"", f.agentID} {
		if code := f.c.status("PATCH", "/projects/"+f.projectID, map[string]string{"ownerAgentId": id}); code != 200 {
			t.Fatal(code)
		}
		before = snapshot()
		check("waiting", body, 409)
	}
}

func TestOwnerSeesQuotedQuestion(t *testing.T) {
	f := draftProject(t)
	_, owner := handoff(t, f, "Export")
	ask := func(j *claimedJob, text string) int64 {
		if code, b := f.deliver(j, "waiting", text); code != 200 {
			t.Fatal(b)
		}
		f.complete(j, "", "session")
		return f.lastOf("message").Seq
	}
	first := ask(owner, "Include archived items?")
	f.reply("more", f.projectID, first, "What else?", 200)
	second := ask(f.mustClaim("turn"), "Enable compression?")
	for _, tc := range []struct {
		id    string
		seq   int64
		quote string
	}{{"one", first, "Include archived items?"}, {"two", second, "Enable compression?"}} {
		f.reply(tc.id, f.projectID, tc.seq, "Yes", 200)
		j := f.mustClaim("turn")
		if !strings.Contains(j.Prompt, "Quoted channel message:") || !strings.Contains(j.Prompt, tc.quote) || !strings.Contains(j.Prompt, "COTASK_TEXT_") || !strings.Contains(j.Prompt, "Yes") {
			t.Error(j.Prompt)
		}
		if code, b := f.deliver(j, "handled", "Recorded"); code != 200 {
			t.Fatal(b)
		}
		f.complete(j, "", "session")
	}
}

func TestMovedOwnerReplay(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	f.states["Draft"] = f.c.mustCreate("/projects/"+f.projectID+"/states", map[string]string{"name": "Draft", "category": "backlog"})
	task, j := handoff(t, f, "Export")
	if code, b := f.deliver(j, "waiting", "Question in A"); code != 200 {
		t.Fatal(b)
	}
	before := f.lastOf("message").Seq
	dest := *f
	dest.projectID = f.c.mustCreate("/projects", map[string]string{"name": "Other", "key": "OTH"})
	if code := f.c.status("POST", "/projects/"+dest.projectID+"/table/install", map[string]string{"agentId": f.agentID}); code != 200 {
		t.Fatal(code)
	}
	if _, err := st.DB().Exec("UPDATE channel_parts SET handling='started' WHERE task_id=?", task.ID); err != nil {
		t.Fatal(err)
	}
	if code := f.c.status("PATCH", "/tasks/"+task.ID, map[string]string{"projectId": dest.projectID}); code != 200 {
		t.Fatal(code)
	}
	if code, b := f.deliver(j, "waiting", "Question in A"); code != 409 {
		t.Fatal(code, b)
	}
	if f.lastOf("message").Seq != before || len(dest.channel()) != 0 {
		t.Fatal("stale replay published after move")
	}
}

func deliverySnapshot(t *testing.T, st *store.Store, taskID string) string {
	var state string
	err := st.DB().QueryRow(`SELECT json_array(t.updated_at,t.state_id,t.project_id,
          (SELECT json_group_array(json_array(url,updated_at)) FROM pull_requests WHERE task_id=t.id),
          (SELECT count(*) FROM room_events WHERE task_id=t.id),
          (SELECT count(*) FROM project_events),
          (SELECT count(*) FROM agent_tasks)) FROM tasks t WHERE t.id=?`, taskID).Scan(&state)
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func TestOwnerTransferHistory(t *testing.T) {
	for _, mode := range []string{"late", "replay", "queued"} {
		t.Run(mode, func(t *testing.T) {
			srv, st := newTestServerAndStore(t, config.Config{})
			f := newTableFixtureOn(t, srv)
			f.states["Draft"] = f.c.mustCreate("/projects/"+f.projectID+"/states", map[string]string{"name": "Draft", "category": "backlog"})
			task, j := handoff(t, f, "Export")
			exec := func(q string, args ...any) {
				t.Helper()
				if _, err := st.DB().Exec(q, args...); err != nil {
					t.Fatal(err)
				}
			}
			dest := f.c.mustCreate("/projects", map[string]string{"name": "Other", "key": "OTH"})
			if code := f.c.status("POST", "/projects/"+dest+"/table/install", map[string]string{"agentId": f.agentID}); code != 200 {
				t.Fatal(code)
			}
			exec("UPDATE channel_parts SET handling='started' WHERE task_id=?", task.ID)
			move := func(project string) {
				t.Helper()
				if code := f.c.status("PATCH", "/tasks/"+task.ID, map[string]string{"projectId": project}); code != 200 {
					t.Fatal(code)
				}
			}
			if mode == "queued" {
				exec(`CREATE TRIGGER fail_transfer BEFORE INSERT ON project_events WHEN json_extract(NEW.payload,'$.by')='owner'
 BEGIN SELECT RAISE(ABORT,'offline'); END`)
			}
			const body = "See https://github.com/example/export/pull/42"
			if mode != "late" {
				if code, b := f.deliver(j, "waiting", body); code != 200 {
					t.Fatal(code, b)
				}
				move(f.projectID) // A no-op must preserve the current turn.
				before := deliverySnapshot(t, st, task.ID)
				if code, b := f.deliver(j, "waiting", body); code != 200 || deliverySnapshot(t, st, task.ID) != before {
					t.Fatal(code, b)
				}
			}
			if mode == "queued" {
				var n int
				if err := st.DB().QueryRow("SELECT count(*) FROM owner_relays WHERE task_id=?", task.ID).Scan(&n); err != nil || n != 1 {
					t.Fatal(n, err)
				}
				exec("DROP TRIGGER fail_transfer")
			}
			reject := func() {
				t.Helper()
				before := deliverySnapshot(t, st, task.ID)
				if code, b := f.deliver(j, "waiting", body); code != 409 {
					t.Error(code, b)
				}
				if deliverySnapshot(t, st, task.ID) != before {
					t.Error("stale delivery changed state")
				}
			}
			for _, project := range []string{dest, f.projectID} {
				move(project)
				reject()
				srv, st, _ = restartTestServer(t, srv, st, f.c)
				reject()
				// Do not sweep in B. A pending post must not revive on return.
				var n int
				if err := st.DB().QueryRow("SELECT count(*) FROM owner_relays WHERE task_id=?", task.ID).Scan(&n); err != nil || n != 0 {
					t.Error("pending after transfer", n, err)
				}
			}
			for range 2 {
				if err := st.RelayOwners(t.Context(), "", func(string) { t.Error("published old post") }); err != nil {
					t.Fatal(err)
				}
			}
			// An unfinished request resumes in a new turn. A completed
			// request needs new input before the owner runs again.
			want := "Export"
			if mode != "late" {
				want = "CSV"
				f.reply("fresh", f.projectID, 1, want, 200)
			}
			f.complete(j, "", "old")
			fresh := f.mustClaim("turn")
			if fresh.PriorSessionID != "" || !strings.Contains(fresh.Prompt, want) {
				t.Fatal("expected new session with fresh input")
			}
			if code, b := f.deliver(fresh, "waiting", "Fresh"); code != 200 {
				t.Fatal(code, b)
			}
			before := deliverySnapshot(t, st, task.ID)
			if code, b := f.deliver(fresh, "waiting", "Fresh"); code != 200 || deliverySnapshot(t, st, task.ID) != before {
				t.Fatal(code, b)
			}
			if f.lastOf("message").Payload["text"] != "Fresh" {
				t.Fatal("missing fresh post")
			}
		})
	}
}

func TestOwnerTransferNotice(t *testing.T) {
	for _, mode := range []string{"sweep", "restart", "failure"} {
		t.Run(mode, func(t *testing.T) {
			srv, st, api := newTestServerStoreAndAPI(t, config.Config{})
			f := newTableFixtureOn(t, srv)
			id := f.c.mustCreate("/tasks", map[string]string{"projectId": f.projectID, "title": "Export", "stateId": f.states["Backlog"]})
			dest := f.c.mustCreate("/projects", map[string]string{"name": "Other", "key": "OTH"})
			if code := f.c.status("POST", "/projects/"+dest+"/table/install", map[string]string{"agentId": f.agentID}); code != 200 {
				t.Fatal(code)
			}
			escalate := func(text string) {
				t.Helper()
				if code := f.c.status("POST", "/tasks/"+id+"/room/messages", map[string]string{"text": "Need help"}); code != 204 {
					t.Fatal(code)
				}
				j := f.mustClaim("turn")
				if mode == "failure" {
					f.fail(j, text)
					f.fail(f.mustClaim("turn"), text)
					return
				}
				if code, b := f.deliver(j, "escalate", text); code != 200 {
					t.Fatal(code, b)
				}
				f.complete(j, "", "session")
			}
			sweep := func() {
				t.Helper()
				for range 2 {
					if err := api.SweepBotsForTest(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
			}
			escalate("Old blocker")
			for _, project := range []string{dest, f.projectID} {
				if code := f.c.status("PATCH", "/tasks/"+id, map[string]string{"projectId": project}); code != 200 {
					t.Fatal(code)
				}
			}
			if mode != "sweep" {
				_, _, api = restartTestServer(t, srv, st, f.c)
			}
			sweep()
			if events := f.channel(); len(events) != 0 {
				t.Errorf("stale channel events: %v", events)
			}
			if job := f.claim(); job != nil {
				t.Fatalf("unexpected %s turn, includes old text: %t", job.Env["COTASK_ROLE"], strings.Contains(job.Prompt, "Old blocker"))
			}
			escalate("Current blocker")
			sweep()
			wantText := "Current blocker"
			if mode == "failure" {
				wantText = "the agent turn failed"
			}
			notices := 0
			for _, e := range f.channel() {
				if e.Type == "notice" {
					notices++
					text := e.Payload["text"].(string)
					if !strings.Contains(text, wantText) || strings.Contains(text, "Old blocker") {
						t.Error(text)
					}
				}
			}
			if notices != 1 {
				t.Fatalf("got %d notices, want one", notices)
			}
			bot := f.mustClaim("turn")
			if bot.Env["COTASK_ROLE"] != "bot" || strings.Contains(bot.Prompt, "Old blocker") || !strings.Contains(bot.Prompt, wantText) {
				t.Error(bot.Prompt)
			}
		})
	}
}
