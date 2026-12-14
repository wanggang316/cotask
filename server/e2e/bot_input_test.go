//go:build e2e

package e2e

import (
	"testing"
	"time"
)

func TestRunningBotReadsChannelInputOnStdin(t *testing.T) {
	w := newWorldWith(t, true, "claude")
	path := "/projects/" + w.projectID
	say := func(text string) {
		t.Helper()
		if status := w.call("POST", path+"/channel/messages", map[string]string{"text": text}, nil); status >= 300 {
			t.Fatalf("post %q: HTTP %d", text, status)
		}
	}
	say("Draft a plan")
	w.eventually("the running process has read the first message", 12*time.Second, func() bool {
		var output struct{ Lines []struct{ Text string } }
		w.call("GET", path+"/bot/output", nil, &output)
		return len(output.Lines) > 0 && output.Lines[0].Text == "Reading the plan."
	})
	say("Include Friday")
	w.eventually("the same process answers the follow-up", 12*time.Second, func() bool {
		var bot struct{ Working bool }
		w.call("GET", path+"/bot", nil, &bot)
		if bot.Working {
			return false
		}
		var events []event
		w.call("GET", path+"/channel", nil, &events)
		turns, answered := 0, false
		for _, ev := range events {
			if ev.Type == "turn_started" {
				turns++
			}
			if ev.Type == "message" && ev.Payload["text"] == "The plan includes Friday." {
				answered = true
			}
		}
		return turns == 1 && answered
	})
}

func TestDraftFromChannel(t *testing.T) {
	w := newTableWorld(t)
	path := "/projects/" + w.projectID
	if code := w.call("POST", path+"/states", map[string]string{"name": "Draft", "category": "backlog"}, nil); code != 201 {
		t.Fatalf("add Draft: %d", code)
	}
	send := func(id, text string) {
		t.Helper()
		if code := w.call("POST", path+"/channel/messages/"+id, map[string]string{"text": text}, nil); code != 200 {
			t.Fatalf("receipt: %d", code)
		}
	}
	send("status", "What is the project status?")
	w.eventually("the bot answers without an issue", 12*time.Second, func() bool {
		var events []event
		w.call("GET", path+"/channel", nil, &events)
		for _, e := range events {
			if e.Type == "message" && e.Payload["by"] == "bot" && e.Payload["text"] == "No open tasks." {
				return true
			}
		}
		return false
	})
	var tasks []task
	w.call("GET", "/tasks", nil, &tasks)
	if len(tasks) != 0 {
		t.Fatalf("status created tasks: %+v", tasks)
	}
	send("export", "Export fails on empty boards.")
	send("export", "Export fails on empty boards.")
	w.eventually("the owner saves the clarified Draft in Backlog", 15*time.Second, func() bool {
		w.call("GET", "/tasks", nil, &tasks)
		return len(tasks) == 1 && tasks[0].State == "Backlog" && w.ownerSaid(tasks[0].ID, "Ready for approval.")
	})
	if w.movedBy(tasks[0].ID, "Backlog") != "owner" {
		t.Fatal("expected an owner move")
	}
	send("csv", "Use CSV for ENG-1.")
	w.eventually("the bot routes the original input through the CLI", 15*time.Second, func() bool {
		var events []event
		w.call("GET", "/tasks/"+tasks[0].ID+"/room/events", nil, &events)
		for _, e := range events {
			if e.Type == "message" && e.Payload["by"] == "user" && e.Payload["text"] == "Use CSV for ENG-1." {
				return true
			}
		}
		return false
	})
}
