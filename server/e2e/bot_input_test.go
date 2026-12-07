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
