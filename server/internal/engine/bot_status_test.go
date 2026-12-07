package engine

import "testing"

func TestBotStatus(t *testing.T) {
	ask := &BotAsk{Status: BotWaiting, Text: "Which one?"}
	for _, c := range []struct {
		name string
		st   *BotState
		want string
	}{
		{"no state", nil, StatusIdle},
		{"nothing to do", &BotState{}, StatusIdle},
		{"limited waits for time, not for a person", &BotState{Limited: true}, StatusIdle},
		{"a turn runs", &BotState{JobID: "j1"}, StatusWorking},
		{"a running turn wins over an old ask", &BotState{JobID: "j1", Ask: ask}, StatusWorking},
		{"a running turn wins over an old failure", &BotState{JobID: "j1", Failed: "boom"}, StatusWorking},
		{"an ask", &BotState{Ask: ask}, StatusNeedsInput},
		{"a pause", &BotState{Paused: "streak"}, StatusNeedsInput},
		{"a failure", &BotState{Failed: "the turn failed"}, StatusError},
		{"a failure wins over a pause", &BotState{Failed: "boom", Paused: "streak"}, StatusError},
	} {
		if got := c.st.Status(); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
