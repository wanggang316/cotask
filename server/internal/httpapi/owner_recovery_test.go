package httpapi_test

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gump/cotask/server/internal/auth"
	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/db"
	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/httpapi"
	"github.com/gump/cotask/server/internal/store"
)

func restartableTable(t *testing.T) (*roomFixture, *store.Store, func() *store.Store) {
	var st *store.Store
	path := filepath.Join(t.TempDir(), "restart.db")
	cfg := config.Config{UploadDir: t.TempDir()}
	var closeServer func()
	open := func() *httptest.Server {
		if closeServer != nil {
			closeServer()
		}
		database, err := db.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		st = store.New(database)
		srv := httptest.NewServer(httpapi.New(st, auth.NewIssuer("test-secret"), cfg).Router())
		closeServer = func() {
			srv.Close()
			database.Close()
		}
		return srv
	}
	f := newTableFixtureOn(t, open())
	t.Cleanup(func() { closeServer() })
	return f, st, func() *store.Store {
		f.c.base = open().URL + "/api"
		return st
	}
}

func TestOwnerTransferRestartBeforeReconcile(t *testing.T) {
	const first = "Unfinished request"
	const followUp = "Second request"
	for _, tc := range []struct {
		name    string
		replied bool
		input   string
		want    string
	}{
		{"unanswered", false, "", first},
		{"repliedWithFollowUp", true, followUp, followUp},
		{"repliedWithoutFollowUp", true, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, st, reopen := restartableTable(t)
			dest := f.c.mustCreate("/projects", map[string]string{"name": "Owner only", "key": "DST"})
			if code := f.c.status("PATCH", "/projects/"+dest, map[string]string{"ownerAgentId": f.agentID}); code != 200 {
				t.Fatal(code)
			}
			id := f.c.mustCreate("/tasks", map[string]string{"title": "Transfer", "projectId": f.projectID})
			post := func(text string) {
				t.Helper()
				if code := f.c.status("POST", "/tasks/"+id+"/room/messages", map[string]string{"text": text}); code != 204 {
					t.Fatal(code)
				}
			}
			post(first)
			old := f.mustClaim("turn")
			if tc.replied {
				if code, body := f.deliver(old, "waiting", "Which format?"); code != 200 {
					t.Fatal(code, body)
				}
				// The daemon has not yet completed the turn. Any new input must wait.
				if tc.input != "" {
					post(tc.input)
				}
				if f.claim() != nil {
					t.Fatal("overlapping turns before transfer")
				}
			}
			// Stop at the store commit, before the HTTP handler can emit events or reconcile.
			if _, _, err := st.UpdateTask(t.Context(), id, "", map[string]any{"project_id": dest}, nil); err != nil {
				t.Fatal(err)
			}
			st = reopen()
			e := engine.New(st)
			sweep := func() {
				t.Helper()
				for range 2 {
					if err := e.Sweep(t.Context()); err != nil {
						t.Fatal(err)
					}
				}
			}
			sweep()
			if code, _ := f.deliver(old, "handled", "late"); code != 409 {
				t.Fatal(code)
			}
			wantTurns := 0
			if tc.want != "" {
				wantTurns = 1
				fresh := f.mustClaim("turn")
				if fresh.ID == old.ID || fresh.PriorSessionID != "" || !strings.Contains(fresh.Prompt, tc.want) {
					t.Fatal("expected a fresh turn with the unfinished request")
				}
				if tc.replied && strings.Contains(fresh.Prompt, first) {
					t.Fatal("replayed the answered request")
				}
				sweep()
				finishOwnerJob(t, f, fresh, "handled")
			} else if f.claim() != nil {
				t.Fatal("completed input woke another turn")
			}
			sweep()
			var count int
			if err := st.DB().QueryRow("SELECT count(*) FROM agent_tasks WHERE role='owner' AND room_task_id=? AND id!=?", id, old.ID).Scan(&count); err != nil || count != wantTurns {
				t.Fatal("replacement turns", count, err)
			}
		})
	}
}

func TestDraftRestart(t *testing.T) {
	f, _, reopen := restartableTable(t)
	restart := func() {
		reopen()
		f.restartDaemon()
	}
	f.c.mustCreate("/projects/"+f.projectID+"/states", map[string]string{"name": "Draft", "category": "backlog"})
	f.say("First request")
	seq := f.lastOf("message").Seq
	restart()
	bot := f.mustClaim("turn")
	if !strings.Contains(bot.Prompt, "First request") {
		t.Fatal("lost receipt")
	}
	task := f.asAgent(bot).mustCreate("/tasks", map[string]any{"title": "Export", "projectId": f.projectID, "sourceSeq": seq})
	// Creation and handoff commit together. The bot has not delivered yet.
	f.say("Still pending")
	restart()
	owner := f.mustClaim("turn")
	if !strings.Contains(owner.Prompt, "First request") || strings.Contains(owner.Prompt, "Still pending") {
		t.Fatal("room input crossed issues")
	}
	follow := f.mustClaim("turn")
	if !strings.Contains(follow.Prompt, "Still pending") || strings.Contains(follow.Prompt, "First request") {
		t.Fatal("replayed handed-off input or lost pending input")
	}
	finishOwnerJob(t, f, follow, "handled")
	if code := f.c.status("POST", "/tasks/"+task+"/room/messages", map[string]string{"text": "More detail"}); code != 204 {
		t.Fatal(code)
	}
	restart()
	retry := f.mustClaim("turn")
	if !strings.Contains(retry.Prompt, "First request") || !strings.Contains(retry.Prompt, "More detail") {
		t.Fatal("lost owner input")
	}
	if code, _ := f.deliver(owner, "handled", "stale"); code != 409 {
		t.Fatalf("stale delivery: %d", code)
	}
	if code, body := f.deliver(retry, "waiting", "Which format?"); code != 200 {
		t.Fatal(body)
	}
	if code, _ := f.deliver(retry, "handled", "repeat"); code != 409 {
		t.Fatalf("duplicate delivery: %d", code)
	}
	restart()
	checkWork(t, f, "waiting")
	if f.claim() != nil {
		t.Fatal("completed work ran again")
	}
	_, data := f.c.do("GET", "/tasks", nil)
	var tasks []taskView
	f.c.mustJSON(data, &tasks)
	if len(tasks) != 1 || tasks[0].ID != task {
		t.Fatal("duplicate issue")
	}
}

func TestOwnerTurnIsolation(t *testing.T) {
	f := draftProject(t)
	tasks := queueDrafts(t, f, 2)
	a := f.mustClaim("turn")
	actor := f.asAgent(a)
	b := f.mustClaim("turn")
	if code := actor.status("POST", "/tasks/"+b.ID+"/cancel", nil); code != 403 {
		t.Errorf("cross-room cancel: %d", code)
	}
	if code := actor.status("GET", "/tasks/"+b.ID+"/messages", nil); code != 403 {
		t.Errorf("cross-room job output: %d", code)
	}
	if code := actor.status("POST", "/tasks/"+tasks[1].ID+"/room/messages", map[string]string{"text": "Wrong room"}); code != 403 {
		t.Errorf("cross-room write: %d", code)
	}
	if code := actor.status("PATCH", "/tasks/"+tasks[1].Identifier, map[string]string{"description": "Wrong task"}); code != 403 {
		t.Errorf("cross-task update: %d", code)
	}
	if code := actor.status("GET", "/tasks", nil); code != 403 {
		t.Errorf("owner listed unrelated issues: %d", code)
	}
	if code := actor.status("POST", "/tasks", map[string]string{"title": "Wrong parent", "parentId": tasks[1].ID}); code != 403 {
		t.Errorf("cross-task subtask: %d", code)
	}
	resp, data := actor.do("GET", "/tasks?search=ENG", nil)
	var visible []taskView
	actor.mustJSON(data, &visible)
	if resp.StatusCode != 200 || len(visible) != 1 || visible[0].ID != tasks[0].ID {
		t.Fatalf("owner search: %s", data)
	}
	finishOwnerJob(t, f, a, "handled")
	if code := actor.status("PATCH", "/tasks/"+tasks[0].ID, map[string]string{"description": "Late edit"}); code != 401 {
		t.Errorf("stale owner: %d", code)
	}
}

func TestDraftRestartAfterHeartbeatExpiry(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	f.c.mustCreate("/projects/"+f.projectID+"/states", map[string]string{"name": "Draft", "category": "backlog"})
	f.say("Original receipt")
	bot := f.mustClaim("turn")
	f.say("Accepted follow-up")
	if code, body := f.ackInputs(bot, f.inputs(bot)[0].ID); code != 204 {
		t.Fatal(body)
	}
	expireRuntimeHeartbeat(t, st, f.runtimeID)
	sweep := func() {
		if err := engine.New(st).SweepBots(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	sweep()
	sweep()
	f.wantBotStatus("error")
	if f.claim() != nil {
		t.Fatal("queued a job on an offline machine")
	}
	f.restartDaemon()
	sweep()
	retry := f.mustClaim("turn")
	if !strings.Contains(retry.Prompt, "Original receipt") || !strings.Contains(retry.Prompt, "Accepted follow-up") {
		t.Fatal("lost receipt on restart")
	}
	finishOwnerJob(t, f, retry, "handled")
	sweep()
	if f.claim() != nil {
		t.Fatal("replayed a delivered turn")
	}
}

func TestOwnerReadsOnlyRoomAndReceiptFiles(t *testing.T) {
	f := draftProject(t)
	file := func(path string) string {
		resp, body := uploadTo(t, f.c, path, "spec.txt", "text/plain", []byte("spec"))
		if resp.StatusCode != 201 {
			t.Fatal(string(body))
		}
		var att struct{ ID string }
		f.c.mustJSON(body, &att)
		return att.ID
	}
	channel := "/projects/" + f.projectID + "/channel"
	source, otherSource := file(channel+"/files"), file(channel+"/files")
	if code := f.c.status("POST", channel+"/messages", map[string]any{"text": "Read it", "fileIds": []string{source}}); code != 204 {
		t.Fatal(code)
	}
	bot := f.mustClaim("turn")
	task := f.asAgent(bot).mustCreate("/tasks", map[string]any{"projectId": f.projectID, "title": "Read it", "sourceSeq": f.lastOf("message").Seq})
	finishOwnerJob(t, f, bot, "handled")
	owner := f.asAgent(f.mustClaim("turn"))
	other := f.c.mustCreate("/tasks", map[string]string{"title": "Other", "projectId": f.projectID})
	ownFile, otherFile := file("/tasks/"+task+"/attachments"), file("/tasks/"+other+"/attachments")
	for _, id := range []string{ownFile, source} {
		if resp, data := owner.do("GET", "/attachments/"+id+"/content", nil); resp.StatusCode != 200 || string(data) != "spec" {
			t.Fatalf("missing own file: %d", resp.StatusCode)
		}
	}
	for _, path := range []string{"/agents/" + f.agentID + "/jobs", channel, "/attachments/" + otherFile + "/content", "/attachments/" + otherSource + "/content"} {
		if code := owner.status("GET", path, nil); code != 403 {
			t.Errorf("unexpected read %s: %d", path, code)
		}
	}
}

func TestOwnerStartsDirectChildAndCreatesFollowUp(t *testing.T) {
	f := newTableFixture(t)
	parent := f.c.mustCreate("/tasks", map[string]string{"title": "Parent", "projectId": f.projectID})
	f.c.do("POST", "/tasks/"+parent+"/room/messages", map[string]string{"text": "Split the work"})
	first := f.mustClaim("turn")
	actor := f.asAgent(first)
	a := actor.mustCreate("/tasks", map[string]string{"title": "First", "parentId": parent})
	b := actor.mustCreate("/tasks", map[string]string{"title": "Second", "parentId": parent, "description": "## Blocked by\n" + f.task(a).Identifier})
	finishOwnerJob(t, f, first, "handled")
	if code, body := f.move(f.c, a, "Done"); code != 200 {
		t.Fatal(body)
	}
	owner := f.asAgent(f.mustClaim("turn"))
	resp, data := owner.do("GET", "/tasks?search="+f.task(b).Identifier, nil)
	var visible []taskView
	f.c.mustJSON(data, &visible)
	if resp.StatusCode != 200 || len(visible) != 1 || visible[0].ID != b {
		t.Errorf("child lookup: %s", data)
	}
	if code := owner.status("POST", "/tasks/"+b+"/room/messages", map[string]string{"text": "Wrong room"}); code != 403 {
		t.Errorf("child comment: %d", code)
	}
	if code := owner.status("PATCH", "/tasks/"+b, map[string]string{"stateId": f.states["Todo"], "title": "Changed"}); code != 403 {
		t.Errorf("child edit: %d", code)
	}
	if code, _ := f.move(owner, b, "Done"); code != 403 {
		t.Errorf("child completion: %d", code)
	}
	if code, body := f.move(owner, b, "Todo"); code != 200 || f.task(b).State != "In Progress" {
		t.Fatalf("start child: %d %s", code, body)
	}
	_, data = f.c.do("GET", "/tasks/"+b+"/room/events", nil)
	var events []channelEvent
	f.c.mustJSON(data, &events)
	started := false
	for _, ev := range events {
		if ev.Type == "state_changed" && ev.Payload["to"] == "Todo" && ev.Payload["by"] == "owner" {
			started = true
		}
	}
	if !started {
		t.Fatal("missing owner transition to Todo")
	}
	other := f.c.mustCreate("/projects", map[string]string{"name": "Other", "key": "OTH"})
	_, data = owner.do("GET", "/projects", nil)
	var projects []struct{ ID string }
	f.c.mustJSON(data, &projects)
	if len(projects) != 1 || projects[0].ID != f.projectID {
		t.Fatal("owner project lookup outside scope")
	}
	for _, input := range []map[string]string{
		{"title": "Outside", "projectId": other, "parentId": parent},
		{"title": "Outside", "projectId": other},
		{"title": "Skip backlog", "projectId": f.projectID, "stateId": f.states["Todo"]},
	} {
		if code := owner.status("POST", "/tasks", input); code != 403 {
			t.Errorf("unexpected creation: %d", code)
		}
	}
	resp, data = owner.do("POST", "/tasks", map[string]string{"title": "Follow-up", "projectId": f.projectID, "description": "Found during " + f.task(parent).Identifier})
	if resp.StatusCode != 201 {
		t.Fatal(string(data))
	}
	var follow struct {
		ParentID         *string
		State, ProjectID string
	}
	f.c.mustJSON(data, &follow)
	if follow.ParentID != nil || follow.State != "Backlog" || follow.ProjectID != f.projectID {
		t.Fatalf("wrong follow-up: %s", data)
	}
}

func TestOwnerReplacementAfterHeartbeatExpiry(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	f.c.mustCreate("/projects/"+f.projectID+"/states", map[string]string{"name": "Draft", "category": "backlog"})
	issues := queueDrafts(t, f, 4)
	jobs := []*claimedJob{f.mustClaim("turn"), f.mustClaim("turn"), f.mustClaim("turn")}
	if code := f.c.status("POST", "/tasks/"+issues[1].ID+"/room/messages", map[string]string{"text": "Extra B"}); code != 204 {
		t.Fatal(code)
	}
	expire := func() {
		t.Helper()
		expireRuntimeHeartbeat(t, st, f.runtimeID)
		if err := engine.New(st).Sweep(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	expire()
	for i, j := range jobs {
		if f.jobStatus(j) != "failed" {
			t.Errorf("claim %d still active", i)
		}
		if code, _ := f.deliver(j, "handled", "late"); code != 409 {
			t.Errorf("late delivery: %d", code)
		}
		if code := f.asAgent(j).status("PATCH", "/tasks/"+issues[i].ID, map[string]string{"title": "late"}); code != 401 {
			t.Errorf("late edit: %d", code)
		}
	}
	replaceOwnerRuntime(t, f, f.projectID)
	if err := engine.New(st).Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	var active []*claimedJob
	for range 4 {
		if len(active) == 3 {
			if f.claim() != nil {
				t.Fatal("exceeded replacement capacity")
			}
			finishOwnerJob(t, f, active[0], "handled")
			active = active[1:]
		}
		job := f.mustClaim("turn")
		active = append(active, job)
		key := job.Env["COTASK_TASK_IDENTIFIER"]
		if seen[key] {
			t.Fatalf("duplicate %s", key)
		}
		seen[key] = true
		if key == issues[1].Identifier && !strings.Contains(job.Prompt, "Extra B") {
			t.Fatal("lost follow-up")
		}
	}
	for _, issue := range issues {
		if !seen[issue.Identifier] {
			t.Fatalf("lost %s", issue.Identifier)
		}
	}
	expire()
	for _, job := range active {
		key := job.Env["COTASK_TASK_IDENTIFIER"]
		if key != issues[3].Identifier && f.room(key).Owner.Ask == nil {
			t.Fatal("retry limit reset")
		}
	}
}

func TestDraftExpiryAfterReplyPreservesUnreadInput(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	f.c.mustCreate("/projects/"+f.projectID+"/states", map[string]string{"name": "Draft", "category": "backlog"})
	f.say("First request")
	bot := f.mustClaim("turn")
	f.say("Already accepted")
	if code, body := f.ackInputs(bot, f.inputs(bot)[0].ID); code != 204 {
		t.Fatal(body)
	}
	if code, body := f.deliver(bot, "handled", "Answered both"); code != 200 {
		t.Fatal(body)
	}
	f.say("Unread second request")
	expireRuntimeHeartbeat(t, st, f.runtimeID)
	sweep := func() {
		if err := engine.New(st).SweepBots(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	sweep()
	if f.claim() != nil {
		t.Fatal("work queued offline")
	}
	f.restartDaemon()
	sweep()
	next := f.mustClaim("turn")
	if !strings.Contains(next.Prompt, "Unread second request") || strings.Contains(next.Prompt, "First request") || strings.Contains(next.Prompt, "Already accepted") {
		t.Fatal("wrong input after reply")
	}
	finishOwnerJob(t, f, next, "handled")
	sweep()
	if f.claim() != nil {
		t.Fatal("duplicate work")
	}
}

func TestOwnerExpiryWithoutWorkflow(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	id := f.c.mustCreate("/projects", map[string]string{"name": "Owners only", "key": "OWN"})
	if code := f.c.status("PATCH", "/projects/"+id, map[string]string{"ownerAgentId": f.agentID}); code != 200 {
		t.Fatal(code)
	}
	task := f.c.mustCreate("/tasks", map[string]string{"title": "Clarify", "projectId": id})
	if code := f.c.status("POST", "/tasks/"+task+"/room/messages", map[string]string{"text": "Original input"}); code != 204 {
		t.Fatal(code)
	}
	job := f.mustClaim("turn")
	expireRuntimeHeartbeat(t, st, f.runtimeID)
	if err := engine.New(st).Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.jobStatus(job) != "failed" {
		t.Fatal("owner claim survived expiry without workflows")
	}
}

func expireRuntimeHeartbeat(t *testing.T, st *store.Store, id string) {
	t.Helper()
	if _, err := st.DB().Exec("UPDATE runtimes SET last_seen_at='2000-01-01T00:00:00Z' WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
}

func TestOwnerCannotAcquireDestinationProject(t *testing.T) {
	f := newTableFixture(t)
	dest := f.c.mustCreate("/projects", map[string]string{"name": "Destination", "key": "DST"})
	if code := f.c.status("PATCH", "/projects/"+dest, map[string]string{"ownerAgentId": f.agentID}); code != 200 {
		t.Fatal(code)
	}
	task := f.c.mustCreate("/tasks", map[string]string{"title": "Original", "projectId": f.projectID})
	path := "/tasks/" + task
	f.c.do("POST", path+"/room/messages", map[string]string{"text": "Clarify"})
	job := f.mustClaim("turn")
	owner := f.asAgent(job)
	move := map[string]string{"projectId": dest}
	create := map[string]string{"projectId": dest, "title": "Follow-up"}
	if code := owner.status("PATCH", path, move); code != 403 {
		t.Errorf("owner transfer: %d", code)
	}
	if code := owner.status("POST", "/tasks", create); code != 403 {
		t.Errorf("owner created destination task: %d", code)
	}
	if code := owner.status("PATCH", path, map[string]any{"projectId": nil}); code != 403 {
		t.Errorf("owner detached task: %d", code)
	}
	if code := f.c.status("PATCH", path, move); code != 200 {
		t.Fatalf("human transfer: %d", code)
	}
	if f.jobStatus(job) != "cancelled" {
		t.Error("old job still active")
	}
	if code := owner.status("POST", "/tasks", create); code != 401 {
		t.Errorf("old token after transfer: %d", code)
	}
	if code, _ := f.deliver(job, "handled", "late"); code != 409 {
		t.Errorf("late reply: %d", code)
	}
	next := f.mustClaim("turn")
	if next.ID == job.ID || next.PriorSessionID != "" || !strings.Contains(next.Prompt, "Clarify") {
		t.Fatal("the destination needs a fresh turn with the unfinished request")
	}
}

func replaceOwnerRuntime(t *testing.T, f *roomFixture, project string) {
	t.Helper()
	_, data := f.c.do("POST", "/daemon/register", map[string]any{"daemonId": "replacement", "deviceName": "New", "cliVersion": "1.0", "runtimes": []map[string]string{{"provider": "claude", "name": "New", "version": "1.0"}}})
	var reg struct{ Runtimes []struct{ ID string } }
	f.c.mustJSON(data, &reg)
	f.runtimeID = reg.Runtimes[0].ID
	id := f.c.mustCreate("/agents", map[string]string{"name": "Replacement", "runtimeId": f.runtimeID})
	if code := f.c.status("PATCH", "/projects/"+project, map[string]string{"ownerAgentId": id}); code != 200 {
		t.Fatal(code)
	}
}

func TestOwnerTerminalTasksReleaseCapacityWithoutWorkflow(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	project := f.c.mustCreate("/projects", map[string]string{"name": "Owners only", "key": "OWN"})
	if code := f.c.status("PATCH", "/projects/"+project, map[string]string{"ownerAgentId": f.agentID}); code != 200 {
		t.Fatal(code)
	}
	var ids []string
	for _, title := range []string{"First", "Second", "Third", "Fourth", "Queued"} {
		id := f.c.mustCreate("/tasks", map[string]string{"title": title, "projectId": project})
		ids = append(ids, id)
		if code := f.c.status("POST", "/tasks/"+id+"/room/messages", map[string]string{"text": title}); code != 204 {
			t.Fatal(code)
		}
	}
	jobs := []*claimedJob{f.mustClaim("turn"), f.mustClaim("turn"), f.mustClaim("turn")}
	if f.claim() != nil {
		t.Fatal("over capacity")
	}
	expireRuntimeHeartbeat(t, st, f.runtimeID)
	for i, status := range []string{"done", "canceled", "done", "", "canceled"} {
		if status == "" {
			continue
		}
		if code := f.c.status("PATCH", "/tasks/"+ids[i], map[string]any{"status": status, "force": true, "closeReason": "test close"}); code != 200 {
			t.Fatal(code)
		}
		var got string
		if err := st.DB().QueryRow("SELECT status FROM agent_tasks WHERE room_task_id=? AND role='owner'", ids[i]).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != "cancelled" {
			t.Errorf("job %d after close: %s", i, got)
		}
	}
	replaceOwnerRuntime(t, f, project)
	if err := engine.New(st).Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	next := f.mustClaim("turn")
	if !strings.Contains(next.Prompt, "Fourth") || f.claim() != nil {
		t.Fatal("only the fourth task should run")
	}
	for i, job := range jobs {
		if code := f.asAgent(job).status("GET", "/tasks/"+ids[i], nil); code != 401 {
			t.Errorf("old token: %d", code)
		}
		if code, _ := f.deliver(job, "handled", "late"); code != 409 {
			t.Errorf("late reply: %d", code)
		}
	}
}

func TestOwnerRetiredOnTerminalCategoryChange(t *testing.T) {
	f := newTableFixture(t)
	state := f.c.mustCreate("/projects/"+f.projectID+"/states", map[string]string{"name": "Pending", "category": "backlog"})
	id := f.c.mustCreate("/tasks", map[string]string{"title": "Pending task", "projectId": f.projectID, "stateId": state})
	f.c.do("POST", "/tasks/"+id+"/room/messages", map[string]string{"text": "Clarify"})
	job := f.mustClaim("turn")
	if code := f.c.status("PATCH", "/states/"+state, map[string]any{"category": "canceled"}); code != 409 {
		t.Fatalf("expected 409 for unforced terminal category change with active owner, got %d", code)
	}
	if code := f.c.status("PATCH", "/states/"+state, map[string]any{"category": "canceled", "force": true, "closeReason": "retiring pending state"}); code != 200 {
		t.Fatal(code)
	}
	if f.jobStatus(job) != "cancelled" {
		t.Fatal("owner survived terminal category change")
	}
	if code, _ := f.deliver(job, "handled", "late"); code != 409 {
		t.Errorf("late reply: %d", code)
	}
}

func TestOwnerSweepRetiresPreviouslyClosedTask(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	project := f.c.mustCreate("/projects", map[string]string{"name": "Owners only", "key": "OWN"})
	if code := f.c.status("PATCH", "/projects/"+project, map[string]string{"ownerAgentId": f.agentID}); code != 200 {
		t.Fatal(code)
	}
	id := f.c.mustCreate("/tasks", map[string]string{"title": "Closed", "projectId": project})
	f.c.do("POST", "/tasks/"+id+"/room/messages", map[string]string{"text": "Clarify"})
	job := f.mustClaim("turn")
	// Simulate a database that already had a stranded claim before the upgrade.
	if _, err := st.DB().Exec("UPDATE tasks SET status='done', state_id=(SELECT id FROM project_states WHERE project_id=? AND category='done') WHERE id=?", project, id); err != nil {
		t.Fatal(err)
	}
	if err := engine.New(st).Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	if f.jobStatus(job) != "cancelled" {
		t.Fatal("sweep left the old claim active")
	}
	if code, _ := f.deliver(job, "handled", "late"); code != 409 {
		t.Errorf("late reply: %d", code)
	}
}

// The first read runs after the router has authorized the request.
type delayedOwnerBody struct {
	*strings.Reader
	beforeRead func()
}

func (b *delayedOwnerBody) Read(p []byte) (int, error) {
	if b.beforeRead != nil {
		b.beforeRead()
		b.beforeRead = nil
	}
	return b.Reader.Read(p)
}

func TestOwnerWriteRechecksTurn(t *testing.T) {
	for _, change := range []string{"transfer", "reply", "replacement", "create", "message", "link"} {
		t.Run(change, func(t *testing.T) {
			srv, _ := newTestServerAndStore(t, config.Config{})
			f := newTableFixtureOn(t, srv)
			dest := f.c.mustCreate("/projects", map[string]string{"name": "Destination", "key": "DST"})
			id := f.c.mustCreate("/tasks", map[string]string{"title": "Original", "projectId": f.projectID, "description": "Original text"})
			path := "/tasks/" + id
			f.c.do("POST", path+"/room/messages", map[string]string{"text": "Start"})
			job := f.mustClaim("turn")
			owner := f.asAgent(job)
			method, target, body := "PATCH", path, `{"description":"Late edit"}`
			switch change {
			case "message":
				method, target, body = "POST", path+"/room/messages", `{"text":"late"}`
			case "link":
				method, target, body = "POST", path+"/pull-requests", `{"url":"https://github.com/example/example/pull/1"}`
			case "create":
				method, target, body = "POST", "/tasks", `{"title":"Late follow-up","projectId":"`+f.projectID+`"}`
			}
			input := &delayedOwnerBody{Reader: strings.NewReader(body), beforeRead: func() {
				switch change {
				case "transfer":
					if code := f.c.status("PATCH", path, map[string]string{"projectId": dest}); code != 200 {
						t.Fatal(code)
					}
				case "reply", "create", "message", "link":
					if code, _ := f.deliver(job, "handled", "Done"); code != 200 {
						t.Fatal(code)
					}
				case "replacement":
					f.fail(job, "interrupted")
					f.mustClaim("turn")
				}
			}}
			req := httptest.NewRequest(method, "/api"+target, input)
			req.Header.Set("Authorization", "Bearer "+owner.token)
			req.Header.Set("X-Cotask-Turn-Token", owner.turn)
			req.Header.Set("Content-Type", "application/json")
			resp := httptest.NewRecorder()
			srv.Config.Handler.ServeHTTP(resp, req)
			if input.beforeRead != nil || resp.Code != 403 {
				t.Errorf("expected stale write rejection, got %d", resp.Code)
			}
			_, data := f.c.do("GET", path, nil)
			var got struct{ Description, ProjectID string }
			f.c.mustJSON(data, &got)
			if got.Description != "Original text" || (change == "transfer" && got.ProjectID != dest) {
				t.Errorf("unexpected task: %+v", got)
			}
		})
	}
}

func TestDraftExpiryAtRetryLimit(t *testing.T) {
	for _, tc := range []struct {
		name             string
		handoff, pending bool
	}{
		{"handoff and unread input", true, true},
		{"handoff only", true, false},
		{"failed request only", false, false},
		{"failed request and unread input", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, st := newTestServerAndStore(t, config.Config{})
			f := newTableFixtureOn(t, srv)
			f.c.mustCreate("/projects/"+f.projectID+"/states", map[string]string{"name": "Draft", "category": "backlog"})
			f.say("Request Alpha")
			seq := f.lastOf("message").Seq
			f.fail(f.mustClaim("turn"), "interrupted")
			retry := f.mustClaim("turn")
			want := 0
			if tc.handoff {
				f.asAgent(retry).mustCreate("/tasks", map[string]any{"title": "Export", "projectId": f.projectID, "sourceSeq": seq})
				finishOwnerJob(t, f, f.mustClaim("turn"), "handled")
				want = 1
			}
			if tc.pending {
				f.say("Request Beta")
			}
			expireRuntimeHeartbeat(t, st, f.runtimeID)
			sweep := func() {
				t.Helper()
				if err := engine.New(st).SweepBots(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			sweep()
			if f.claim() != nil {
				t.Fatal("work queued offline")
			}
			f.restartDaemon()
			sweep()
			if tc.pending {
				next := f.mustClaim("turn")
				if !strings.Contains(next.Prompt, "Request Beta") || strings.Contains(next.Prompt, "Request Alpha") {
					t.Fatal("expected only the unread request")
				}
				finishOwnerJob(t, f, next, "handled")
			}
			sweep()
			if f.claim() != nil {
				t.Fatal("unexpected extra turn")
			}
			handoffs := 0
			for _, event := range f.channel() {
				if event.Payload["action"] == "handoff" {
					handoffs++
				}
			}
			if !tc.pending && f.botStatus() != engine.StatusError {
				t.Fatal("lost failure at the attempt limit")
			}
			if handoffs != want {
				t.Fatalf("handoffs: %d", handoffs)
			}
		})
	}
}

func TestOwnerRegrantDoesNotRestoreEdits(t *testing.T) {
	f := newTableFixture(t)
	id := f.c.mustCreate("/tasks", map[string]string{"title": "Original", "projectId": f.projectID})
	f.c.do("POST", "/tasks/"+id+"/room/messages", map[string]string{"text": "Clarify"})
	job := f.mustClaim("turn")
	for _, agent := range []string{"", f.agentID} {
		if code := f.c.status("PATCH", "/projects/"+f.projectID, map[string]string{"ownerAgentId": agent}); code != 200 {
			t.Fatal(code)
		}
		if code := f.asAgent(job).status("PATCH", "/tasks/"+id, map[string]string{"title": "Old turn"}); code != 401 {
			t.Errorf("old edit after binding %q: %d", agent, code)
		}
	}
	if code, _ := f.deliver(job, "waiting", "Stale"); code != 409 {
		t.Fatalf("old delivery: %d", code)
	}
	f.c.do("POST", "/tasks/"+id+"/room/messages", map[string]string{"text": "Follow-up"})
	fresh := f.mustClaim("turn")
	if fresh.ID == job.ID || fresh.PriorSessionID != "" || !strings.Contains(fresh.Prompt, "Clarify") || !strings.Contains(fresh.Prompt, "Follow-up") {
		t.Fatal("wrong replacement input")
	}
	finishOwnerJob(t, f, fresh, "handled")
}
