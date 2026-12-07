package httpapi_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

type botOutputLine struct {
	Seq        int
	Kind, Text string
}

type botOutput struct {
	JobID string
	Lines []botOutputLine
}

// streamEvents subscribes to an SSE stream and sends the data of each event
// of the given name.
func streamEvents(t *testing.T, ctx context.Context, url, name string) <-chan []byte {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		t.Fatalf("stream: %d", resp.StatusCode)
	}
	out := make(chan []byte, 16)
	go func() {
		defer resp.Body.Close()
		defer close(out)
		sc := bufio.NewScanner(resp.Body)
		event := ""
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: ") && event == name:
				out <- []byte(strings.TrimPrefix(line, "data: "))
			}
		}
	}()
	return out
}

func (f *roomFixture) botOutput() botOutput {
	f.t.Helper()
	resp, data := f.c.do(http.MethodGet, "/projects/"+f.projectID+"/bot/output", nil)
	if resp.StatusCode != http.StatusOK {
		f.t.Fatalf("bot output: %d %s", resp.StatusCode, data)
	}
	var out botOutput
	f.c.mustJSON(data, &out)
	return out
}

func (f *roomFixture) postOutput(j *claimedJob, msgs ...map[string]any) {
	f.t.Helper()
	resp, data := f.c.do(http.MethodPost, "/daemon/tasks/"+j.ID+"/messages", map[string]any{"messages": msgs})
	if resp.StatusCode != http.StatusNoContent {
		f.t.Fatalf("messages: %d %s", resp.StatusCode, data)
	}
}

func TestTheChannelStreamsTheOutputOfATurnOfTheBot(t *testing.T) {
	f := newTableFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	events := streamEvents(t, ctx,
		f.c.base+"/projects/"+f.projectID+"/channel/stream?token="+f.c.token+"&team="+f.c.team, "bot_output")

	f.say("What is open?")
	j := f.mustClaim("turn")
	if out := f.botOutput(); out.JobID != j.ID || len(out.Lines) != 0 {
		t.Fatalf("a new turn has no output yet: %+v", out)
	}

	f.postOutput(j,
		map[string]any{"seq": 1, "type": "thinking", "content": "The person wants the open tasks."},
		map[string]any{"seq": 2, "type": "text", "content": "Let me look at the tasks."},
		map[string]any{"seq": 3, "type": "tool_use", "tool": "Bash",
			"input": map[string]string{"command": "cotask task list --status todo", "description": "List the open tasks"}},
		map[string]any{"seq": 4, "type": "tool_result", "tool": "Bash", "output": "COT-1 ..."},
		map[string]any{"seq": 5, "type": "tool_use", "tool": "shell",
			"input": map[string]string{"command": "/bin/zsh -lc 'cotask room COT-1'"}},
	)
	want := []botOutputLine{
		{2, "text", "Let me look at the tasks."},
		{3, "step", "Bash: List the open tasks"},
		{5, "step", "shell: cotask room COT-1"},
	}
	select {
	case data, ok := <-events:
		if !ok {
			t.Fatal("the stream ended")
		}
		var got botOutput
		if err := json.Unmarshal(data, &got); err != nil {
			t.Fatalf("bot_output: %v %s", err, data)
		}
		if got.JobID != j.ID || !reflect.DeepEqual(got.Lines, want) {
			t.Fatalf("bot_output: got %+v, want %+v", got, want)
		}
	case <-ctx.Done():
		t.Fatal("no bot_output on the channel stream")
	}
	// A client that opens the channel now gets the same bubble.
	if out := f.botOutput(); out.JobID != j.ID || !reflect.DeepEqual(out.Lines, want) {
		t.Fatalf("bot output: got %+v, want %+v", out, want)
	}

	// The reply ends the turn: the output is gone, and the channel keeps
	// only the final reply.
	if code, body := f.deliver(j, "handled", "Two tasks are open."); code != http.StatusOK {
		t.Fatalf("deliver: %d %s", code, body)
	}
	f.complete(j, "", "sess-bot")
	if out := f.botOutput(); out.JobID != "" || len(out.Lines) != 0 {
		t.Fatalf("no output after the turn: %+v", out)
	}
	for _, ev := range f.channel() {
		raw, _ := json.Marshal(ev.Payload)
		if strings.Contains(string(raw), "Let me look") || strings.Contains(string(raw), "List the open tasks") {
			t.Fatalf("the history keeps the intermediate output: %+v", ev)
		}
	}
	if ev := f.lastOf("message"); ev == nil || ev.Payload["by"] != "bot" || ev.Payload["text"] != "Two tasks are open." {
		t.Fatalf("the final reply is the last message: %+v", ev)
	}
}

func TestTheOutputOfOtherJobsStaysOutOfTheChannel(t *testing.T) {
	f := newRoomFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	events := streamEvents(t, ctx,
		f.c.base+"/projects/"+f.projectID+"/channel/stream?token="+f.c.token+"&team="+f.c.team, "bot_output")

	if resp, data := f.c.do(http.MethodPost, "/tasks", map[string]any{
		"title": "Add CSV export", "projectId": f.projectID, "stateId": f.states["Todo"],
	}); resp.StatusCode != http.StatusCreated {
		t.Fatalf("create task: %d %s", resp.StatusCode, data)
	}
	f.complete(f.mustClaim("workspace"), `{"path":"/tmp/ws/ENG-1"}`, "")
	j := f.mustClaim("turn")
	f.postOutput(j, map[string]any{"seq": 1, "type": "text", "content": "Working on the room."})
	select {
	case data, ok := <-events:
		if ok {
			t.Fatalf("a job of a room sends no bot_output: %s", data)
		}
	case <-ctx.Done():
	}
}

func TestStopBotTurn(t *testing.T) {
	f := newTableFixture(t)
	f.say("Work in steps")
	j := f.mustClaim("turn")
	f.postOutput(j, map[string]any{"seq": 1, "type": "text", "content": "Checking tasks."})
	stop := func() {
		t.Helper()
		resp, body := f.c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/stop", map[string]string{"jobId": j.ID})
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("stop: %d %s", resp.StatusCode, body)
		}
	}
	stop()
	stop()
	if out := f.botOutput(); out.JobID != "" {
		t.Fatalf("still working: %+v", out)
	}
	ev := f.lastOf("message")
	if ev == nil || ev.Payload["status"] != "stopped" || ev.Payload["text"] != "Checking tasks." {
		t.Fatalf("stopped output: %+v", ev)
	}
	if code, _ := f.deliver(j, "handled", "Late reply"); code == http.StatusOK {
		t.Fatal("stopped turn delivered a reply")
	}
	f.say("Continue")
	next := f.mustClaim("turn")
	if !strings.Contains(next.Prompt, "The previous turn was stopped.") {
		t.Fatal("missing stop note")
	}
	stop()
	if out := f.botOutput(); out.JobID != next.ID {
		t.Fatal("stale stop cancelled the next turn")
	}
	if code, body := f.deliver(next, "handled", "Done"); code != http.StatusOK {
		t.Fatalf("deliver: %d %s", code, body)
	}
	resp, _ := f.c.do(http.MethodPost, "/projects/"+f.projectID+"/bot/stop", map[string]string{"jobId": next.ID})
	if ev := f.lastOf("message"); resp.StatusCode != http.StatusNoContent || ev.Payload["text"] != "Done" {
		t.Fatalf("stop after delivery changed the reply: %+v", ev)
	}
}
