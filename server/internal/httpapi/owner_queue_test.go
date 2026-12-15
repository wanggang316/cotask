package httpapi_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gump/cotask/server/internal/config"
)

func queueDrafts(t *testing.T, f *roomFixture, count int) []taskView {
	t.Helper()
	var tasks []taskView
	for i := range count {
		f.say(fmt.Sprintf("Problem %c", 'A'+i))
	}
	bot := f.mustClaim("turn")
	for _, ev := range f.channel() {
		if ev.Type != "message" {
			continue
		}
		resp, data := f.asAgent(bot).do("POST", "/tasks", map[string]any{"projectId": f.projectID, "title": ev.Payload["text"], "sourceSeq": ev.Seq})
		if resp.StatusCode != 201 {
			t.Fatal(string(data))
		}
		var task taskView
		f.c.mustJSON(data, &task)
		tasks = append(tasks, task)
	}
	for _, input := range f.inputs(bot) {
		if code, body := f.ackInputs(bot, input.ID); code != 204 {
			t.Fatal(body)
		}
	}
	finishOwnerJob(t, f, bot, "handled")
	return tasks
}

func finishOwnerJob(t *testing.T, f *roomFixture, j *claimedJob, status string) {
	t.Helper()
	if code, body := f.deliver(j, status, status); code != 200 {
		t.Fatal(body)
	}
	f.complete(j, "", j.ID)
}

func checkWork(t *testing.T, f *roomFixture, want ...string) {
	t.Helper()
	_, data := f.c.do("GET", "/projects/"+f.projectID+"/bot", nil)
	var bot struct{ OwnerWork map[int64]string }
	f.c.mustJSON(data, &bot)
	i := 0
	for _, ev := range f.channel() {
		if ev.Payload["action"] != "handoff" {
			continue
		}
		seq := int64(ev.Payload["sourceSeq"].(float64))
		if i >= len(want) || bot.OwnerWork[seq] != want[i] {
			t.Fatalf("source %d: got %s, want %v", seq, data, want)
		}
		i++
	}
	if i != len(want) {
		t.Fatalf("got %d handoffs", i)
	}
}

func TestProjectOwnerQueue(t *testing.T) {
	f := draftProject(t)
	queueDrafts(t, f, 4)
	a, b, c := f.mustClaim("turn"), f.mustClaim("turn"), f.mustClaim("turn")
	for i, j := range []*claimedJob{a, b, c} {
		if !strings.Contains(j.Prompt, fmt.Sprintf("Problem %c", 'A'+i)) {
			t.Fatal("wrong owner order")
		}
	}
	if j := f.claim(); j != nil {
		t.Fatal("fourth owner ran over capacity")
	}
	checkWork(t, f, "active", "active", "active", "queued")
	if code, body := f.deliver(b, "waiting", "Which format?"); code != 200 {
		t.Fatal(body)
	}
	d := f.mustClaim("turn")
	if !strings.Contains(d.Prompt, "Problem D") {
		t.Fatal("wrong fourth job")
	}
	checkWork(t, f, "active", "waiting", "active", "active")
}

func TestParallelOwnerOrder(t *testing.T) {
	f := draftProject(t)
	tasks := queueDrafts(t, f, 3)
	a, b, c := f.mustClaim("turn"), f.mustClaim("turn"), f.mustClaim("turn")
	finishOwnerJob(t, f, b, "waiting")
	finishOwnerJob(t, f, c, "handled")
	checkWork(t, f, "active", "waiting", "")
	finishOwnerJob(t, f, a, "handled")
	checkWork(t, f, "", "waiting", "")
	say := func(text string) {
		resp, data := f.c.do("POST", "/tasks/"+tasks[1].ID+"/room/messages", map[string]string{"text": text})
		if resp.StatusCode != 204 {
			t.Fatal(string(data))
		}
	}
	say("Resume B")
	next := f.mustClaim("turn")
	if next.PriorSessionID != b.ID || !strings.Contains(next.Prompt, "Resume B") {
		t.Fatal("wrong session")
	}
	say("first addition")
	say("second addition")
	if f.claim() != nil {
		t.Fatal("concurrent turn in B")
	}
	finishOwnerJob(t, f, next, "handled")
	last := f.mustClaim("turn")
	first := strings.Index(last.Prompt, "first addition")
	if last.PriorSessionID != next.ID || first < 0 || first >= strings.Index(last.Prompt, "second addition") {
		t.Fatal("wrong input order")
	}
	finishOwnerJob(t, f, last, "handled")
	if f.claim() != nil {
		t.Fatal("unexpected wake")
	}
}

func TestOwnerFailureAndProjectIsolation(t *testing.T) {
	f := draftProject(t)
	queueDrafts(t, f, 4)
	j := f.mustClaim("turn")
	f.mustClaim("turn")
	f.mustClaim("turn")
	other := f.c.mustCreate("/projects", map[string]string{"name": "Other", "key": "OTH"})
	if code := f.c.status("POST", "/projects/"+other+"/table/install", map[string]string{"agentId": f.agentID}); code != 200 {
		t.Fatal(code)
	}
	id := f.c.mustCreate("/tasks", map[string]string{"projectId": other, "title": "Separate"})
	if code := f.c.status("POST", "/tasks/"+id+"/room/messages", map[string]string{"text": "Other project"}); code != 204 {
		t.Fatal(code)
	}
	if job := f.mustClaim("turn"); !strings.Contains(job.Prompt, "Other project") {
		t.Fatal("another project lost its slot")
	}
	f.fail(j, "interrupted")
	finishOwnerJob(t, f, f.mustClaim("turn"), "handled") // D precedes the retry of A.
	retry := f.mustClaim("turn")
	if !strings.Contains(retry.Prompt, "Problem A") {
		t.Fatal("wrong retry")
	}
	f.fail(retry, "unavailable")
	checkWork(t, f, "failed", "active", "active", "")
}

func TestOwnerWorkPerSourcePart(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	f.c.mustCreate("/projects/"+f.projectID+"/states", map[string]string{"name": "Draft", "category": "backlog"})
	issues := queueDrafts(t, f, 2)
	// Model two independent issues from a single receipt without a routing dependency.
	var seq int64
	if err := st.DB().QueryRow("SELECT source_seq FROM channel_parts WHERE task_id=?", issues[0].ID).Scan(&seq); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec("UPDATE channel_parts SET source_seq=?,part=2 WHERE task_id=?", seq, issues[1].ID); err != nil {
		t.Fatal(err)
	}
	first := f.mustClaim("turn")
	check := func(a, b string) {
		t.Helper()
		_, data := f.c.do("GET", "/projects/"+f.projectID+"/bot", nil)
		var bot struct{ OwnerWork map[string]string }
		f.c.mustJSON(data, &bot)
		if bot.OwnerWork[fmt.Sprint(seq)] != a || bot.OwnerWork[fmt.Sprintf("%d:2", seq)] != b {
			t.Fatalf("part status: %v, want %q and %q", bot.OwnerWork, a, b)
		}
	}
	check("active", "queued")
	finishOwnerJob(t, f, first, "waiting")
	second := f.mustClaim("turn")
	check("waiting", "active")
	finishOwnerJob(t, f, second, "handled")
	check("waiting", "")
}

func TestOwnerQueueFractionalSeconds(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	f.c.mustCreate("/projects/"+f.projectID+"/states", map[string]string{"name": "Draft", "category": "backlog"})
	issues := queueDrafts(t, f, 2)
	for i, stamp := range []string{"2026-01-01T00:00:00.1Z", "2026-01-01T00:00:00.101Z"} {
		if _, err := st.DB().Exec("UPDATE agent_tasks SET created_at=? WHERE room_task_id=? AND role='owner'", stamp, issues[i].ID); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(f.mustClaim("turn").Prompt, "Problem A") {
		t.Fatal("a later fractional timestamp jumped the queue")
	}
}
