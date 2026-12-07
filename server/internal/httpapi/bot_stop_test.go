package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

func (f *roomFixture) stopBot(jobID string) (int, string) {
	f.t.Helper()
	resp, data := f.c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/stop", map[string]string{"jobId": jobID})
	return resp.StatusCode, string(data)
}

func (f *roomFixture) jobStatus(j *claimedJob) string {
	f.t.Helper()
	_, data := f.c.do(http.MethodGet, "/daemon/tasks/"+j.ID+"/status", nil)
	var s struct{ Status string }
	f.c.mustJSON(data, &s)
	return s.Status
}

func (f *roomFixture) messages() []channelEvent {
	var out []channelEvent
	for _, ev := range f.channel() {
		if ev.Type == "message" {
			out = append(out, ev)
		}
	}
	return out
}

func TestAPersonStopsTheTurnOfTheBot(t *testing.T) {
	f := newTableFixture(t)
	f.say("We need a CSV export. Plan it.")
	j := f.mustClaim("turn")
	bot := f.asAgent(j)

	// The daemon reports the session and the directory of the turn when the
	// agent starts. It is the first turn: the server gave no directory.
	resp, data := f.c.do(http.MethodPost, "/daemon/tasks/"+j.ID+"/session", map[string]string{
		"sessionId": "sess-bot", "workDir": "/tmp/bot-dir",
	})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("session: %d %s", resp.StatusCode, data)
	}

	// The bot writes before the stop: the write stays.
	resp, data = bot.do(http.MethodPost, "/tasks", map[string]any{"title": "CSV export", "projectId": f.projectID})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("the bot creates a task: %d %s", resp.StatusCode, data)
	}
	var task taskView
	bot.mustJSON(data, &task)
	f.postOutput(j,
		map[string]any{"seq": 1, "type": "text", "content": "I created ENG-1."},
		map[string]any{"seq": 2, "type": "tool_use", "tool": "Bash", "input": map[string]string{"command": "cotask task list"}},
		map[string]any{"seq": 3, "type": "thinking", "content": "Now the spec."},
		map[string]any{"seq": 4, "type": "text", "content": "Next I write the spec"},
	)

	if code, body := f.stopBot(j.ID); code != http.StatusNoContent {
		t.Fatalf("stop: %d %s", code, body)
	}
	f.wantBotStatus("idle")
	if b := f.bot(); b.Working {
		t.Fatalf("the turn is stopped: %+v", b)
	}
	if out := f.botOutput(); out.JobID != "" || len(out.Lines) != 0 {
		t.Fatalf("no bubble after the stop: %+v", out)
	}
	if st := f.jobStatus(j); st != "cancelled" {
		t.Fatalf("the daemon learns that the job ended: %s", st)
	}

	// The output so far stays in the channel, marked as stopped.
	msgs := f.messages()
	last := msgs[len(msgs)-1]
	if last.Payload["by"] != "bot" || last.Payload["status"] != "stopped" ||
		last.Payload["text"] != "I created ENG-1.\n\nBash: cotask task list\n\nNext I write the spec" || last.Payload["jobId"] != j.ID {
		t.Fatalf("the stopped output: %+v", last)
	}
	if last.Author != "" {
		t.Fatalf("the stopped output is of the bot, not of a person: %q", last.Author)
	}
	// The writes of the turn stay.
	if got := f.task(task.ID); got.ID != task.ID {
		t.Fatalf("the task of the stopped turn: %+v", got)
	}
	if ev := f.lastOf("action"); ev == nil || !strings.Contains(ev.Payload["text"].(string), "created ENG-1") {
		t.Fatalf("the action of the stopped turn stays: %+v", ev)
	}

	// The agent cannot act or reply after the stop.
	if resp, _ := bot.do(http.MethodGet, "/tasks", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the token of a stopped turn: %d", resp.StatusCode)
	}
	if code, _ := f.deliver(j, "handled", "late reply"); code != http.StatusConflict {
		t.Fatalf("a reply after the stop: %d", code)
	}
	// The process ends late; its report changes nothing.
	f.complete(j, "late output", "sess-bot")
	if got := f.messages(); len(got) != len(msgs) {
		t.Fatalf("the end of a stopped job writes nothing: %+v", got[len(msgs):])
	}
	f.wantBotStatus("idle")
	if code, _ := f.stopBot(j.ID); code != http.StatusNoContent {
		t.Fatalf("a second stop: %d", code)
	}
	if j := f.claim(); j != nil {
		t.Fatalf("a stop starts no turn by itself: %+v", j)
	}

	// The next turn continues the session in its directory and knows that
	// the last turn was stopped.
	f.say("Go on")
	next := f.mustClaim("turn")
	if next.PriorSessionID != "sess-bot" || next.WorkDir != "/tmp/bot-dir" {
		t.Fatalf("the next turn continues the session: %+v", next)
	}
	for _, want := range []string{"The previous turn was stopped.", "Go on"} {
		if !strings.Contains(next.Prompt, want) {
			t.Fatalf("the next prompt misses %q:\n%s", want, next.Prompt)
		}
	}
}

func TestStoppingTheBotKeepsItsTaskMove(t *testing.T) {
	f := newTableFixture(t)
	f.say("Start the export task")
	j := f.mustClaim("turn")
	bot := f.asAgent(j)
	resp, data := bot.do(http.MethodPost, "/tasks", map[string]string{"title": "Export", "projectId": f.projectID})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, data)
	}
	var task taskView
	bot.mustJSON(data, &task)
	if code, body := f.move(bot, task.ID, "Todo"); code != http.StatusOK {
		t.Fatalf("move: %d %s", code, body)
	}
	before := f.task(task.ID)
	if before.State != "In Progress" {
		t.Fatalf("the workflow did not start: %+v", before)
	}
	if code, body := f.stopBot(j.ID); code != http.StatusNoContent {
		t.Fatalf("stop: %d %s", code, body)
	}
	if got := f.task(task.ID); got.State != before.State || got.RoomStatus != before.RoomStatus {
		t.Fatalf("task after stop: %+v", got)
	}
}

func TestAStopAfterTheReplyChangesNothing(t *testing.T) {
	f := newTableFixture(t)
	f.say("What is open?")
	j := f.mustClaim("turn")
	if code, body := f.deliver(j, "handled", "Nothing is open."); code != http.StatusOK {
		t.Fatalf("deliver: %d %s", code, body)
	}
	if code, _ := f.stopBot(j.ID); code != http.StatusNoContent {
		t.Fatalf("a stop after the reply: %d", code)
	}
	if st := f.jobStatus(j); st == "cancelled" {
		t.Fatal("a stop after the reply does not cancel the job")
	}
	f.complete(j, "", "sess-bot")
	msgs := f.messages()
	if last := msgs[len(msgs)-1]; last.Payload["status"] != "handled" || last.Payload["text"] != "Nothing is open." {
		t.Fatalf("the reply stays: %+v", last)
	}
}

func TestAStopNamesTheRunningTurn(t *testing.T) {
	f := newTableFixture(t)
	if code, _ := f.stopBot("nothing"); code != http.StatusNoContent {
		t.Fatalf("a stop without a turn: %d", code)
	}
	f.say("What is open?")
	j := f.mustClaim("turn")
	if code, _ := f.stopBot(""); code != http.StatusBadRequest {
		t.Fatalf("a stop without a job: %d", code)
	}
	if code, _ := f.stopBot("another-job"); code != http.StatusNoContent {
		t.Fatalf("a stop of another turn: %d", code)
	}
	if b := f.bot(); !b.Working {
		t.Fatalf("a refused stop keeps the turn: %+v", b)
	}
	// The bot cannot stop itself.
	if resp, _ := f.asAgent(j).do(http.MethodPost, "/projects/"+f.projectID+"/bot/stop", map[string]string{"jobId": j.ID}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("the bot stops its turn: %d", resp.StatusCode)
	}
}

func TestAMessageDuringAStoppedTurnStartsTheNextTurn(t *testing.T) {
	f := newTableFixture(t)
	f.say("Plan the week")
	j := f.mustClaim("turn")
	f.say("No, plan the month")
	if code, body := f.stopBot(j.ID); code != http.StatusNoContent {
		t.Fatalf("stop: %d %s", code, body)
	}
	next := f.mustClaim("turn")
	if !strings.Contains(next.Prompt, "No, plan the month") || !strings.Contains(next.Prompt, "The previous turn was stopped.") {
		t.Fatalf("the next turn reads the new message and the stop:\n%s", next.Prompt)
	}
	f.wantBotStatus("working")
}

func TestOutputAfterTheStopStaysOutOfTheChannel(t *testing.T) {
	f := newTableFixture(t)
	f.say("What is open?")
	j := f.mustClaim("turn")
	if code, body := f.stopBot(j.ID); code != http.StatusNoContent {
		t.Fatalf("stop: %d %s", code, body)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	events := streamEvents(t, ctx,
		f.c.base+"/projects/"+f.projectID+"/channel/stream?token="+f.c.token+"&team="+f.c.team, "bot_output")
	// The daemon sends what the agent wrote before the process ended.
	f.postOutput(j, map[string]any{"seq": 1, "type": "text", "content": "late"})
	select {
	case data, ok := <-events:
		if ok {
			t.Fatalf("the output of a stopped turn makes no bubble: %s", data)
		}
	case <-ctx.Done():
	}
}

// The reply and the stop race: exactly one of them ends the turn.
func TestTheReplyAndTheStopEndTheTurnOnce(t *testing.T) {
	f := newTableFixture(t)
	for i := 0; i < 5; i++ {
		f.say("Round " + itoa(int64(i)))
		j := f.mustClaim("turn")
		before := len(f.messages())
		var wg sync.WaitGroup
		var stopCode, deliverCode int
		wg.Add(2)
		go func() { defer wg.Done(); stopCode, _ = f.stopBot(j.ID) }()
		go func() { defer wg.Done(); deliverCode, _ = f.deliver(j, "handled", "Done.") }()
		wg.Wait()
		msgs := f.messages()
		if len(msgs) != before+1 {
			t.Fatalf("round %d: one message ends the turn, got %d", i, len(msgs)-before)
		}
		last := msgs[len(msgs)-1]
		switch {
		case stopCode == http.StatusNoContent && deliverCode == http.StatusConflict:
			if last.Payload["status"] != "stopped" {
				t.Fatalf("round %d: the stop won, the last message: %+v", i, last)
			}
		case stopCode == http.StatusNoContent && deliverCode == http.StatusOK:
			if last.Payload["status"] != "handled" {
				t.Fatalf("round %d: the reply won, the last message: %+v", i, last)
			}
		default:
			t.Fatalf("round %d: stop %d, deliver %d", i, stopCode, deliverCode)
		}
		f.complete(j, "", "sess-bot")
		f.wantBotStatus("idle")
	}
}
