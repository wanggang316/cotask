package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
)

type botInput struct {
	ID   string
	Text string
}

// inputs reads, as the daemon does, the messages of people that the running
// turn did not get yet.
func (f *roomFixture) inputs(j *claimedJob) []botInput {
	f.t.Helper()
	resp, data := f.c.do(http.MethodGet, "/daemon/tasks/"+j.ID+"/input", nil)
	if resp.StatusCode != http.StatusOK {
		f.t.Fatalf("input: %d %s", resp.StatusCode, data)
	}
	var out struct{ Inputs []botInput }
	f.c.mustJSON(data, &out)
	return out.Inputs
}

// ackInputs tells, as the daemon does, that the agent accepted the inputs.
func (f *roomFixture) ackInputs(j *claimedJob, ids ...string) (int, string) {
	f.t.Helper()
	resp, data := f.c.do(http.MethodPost, "/daemon/tasks/"+j.ID+"/input/ack", map[string]any{"ids": ids})
	return resp.StatusCode, string(data)
}

func TestAMessageDuringTheTurnReachesTheRunningBot(t *testing.T) {
	f := newTableFixture(t)
	f.say("Plan the week")
	j := f.mustClaim("turn")
	if !j.AcceptsInput {
		t.Fatalf("a turn of the bot on claude accepts input: %+v", j)
	}
	if in := f.inputs(j); len(in) != 0 {
		t.Fatalf("the message that started the turn is in its prompt: %+v", in)
	}

	f.say("No, plan the month")
	in := f.inputs(j)
	if len(in) != 1 || in[0].ID == "" || !strings.Contains(in[0].Text, "No, plan the month") ||
		!strings.Contains(in[0].Text, "Gump") || !strings.Contains(in[0].Text, "COTASK_TEXT_") {
		t.Fatalf("the new message of the person: %+v", in)
	}
	if again := f.inputs(j); len(again) != 1 || again[0].ID != in[0].ID {
		t.Fatalf("an input stays until it is acknowledged: %+v", again)
	}
	if code, body := f.ackInputs(j, in[0].ID); code != http.StatusNoContent {
		t.Fatalf("ack: %d %s", code, body)
	}
	if code, body := f.ackInputs(j, in[0].ID); code != http.StatusNoContent {
		t.Fatalf("a second ack of the same input: %d %s", code, body)
	}
	if got := f.inputs(j); len(got) != 0 {
		t.Fatalf("an acknowledged input is not given again: %+v", got)
	}
	f.wantBotStatus("working")

	if code, body := f.deliver(j, "handled", "I planned the month."); code != http.StatusOK {
		t.Fatalf("deliver: %d %s", code, body)
	}
	f.complete(j, "", "sess-bot")
	// The running turn read the message: it wakes no other turn.
	if next := f.claim(); next != nil {
		t.Fatalf("a delivered message starts no turn: %+v", next)
	}
	f.wantBotStatus("idle")

	// A later turn does not read it again.
	f.say("Thanks")
	next := f.mustClaim("turn")
	if strings.Contains(next.Prompt, "No, plan the month") || !strings.Contains(next.Prompt, "Thanks") {
		t.Fatalf("the next prompt:\n%s", next.Prompt)
	}
}

func TestAMessageThatTheTurnDidNotAcceptWaitsForTheNextTurn(t *testing.T) {
	f := newTableFixture(t)
	f.say("Plan the week")
	j := f.mustClaim("turn")
	f.say("No, plan the month")
	if in := f.inputs(j); len(in) != 1 {
		t.Fatalf("inputs: %+v", in)
	}
	// The agent ended before it accepted the input.
	if code, body := f.deliver(j, "handled", "I planned the week."); code != http.StatusOK {
		t.Fatalf("deliver: %d %s", code, body)
	}
	f.complete(j, "", "sess-bot")
	next := f.mustClaim("turn")
	if !strings.Contains(next.Prompt, "No, plan the month") {
		t.Fatalf("the next turn reads the message:\n%s", next.Prompt)
	}
}

func TestAnAckAfterTheTurnEndedIsRefusedAndTheMessageWaits(t *testing.T) {
	f := newTableFixture(t)
	f.say("Plan the week")
	j := f.mustClaim("turn")
	f.say("No, plan the month")
	in := f.inputs(j)
	if len(in) != 1 {
		t.Fatalf("inputs: %+v", in)
	}
	if code, body := f.deliver(j, "handled", "I planned the week."); code != http.StatusOK {
		t.Fatalf("deliver: %d %s", code, body)
	}
	f.complete(j, "", "sess-bot")
	// The ack arrives late: the server keeps the message for the next turn.
	if code, body := f.ackInputs(j, in[0].ID); code != http.StatusConflict {
		t.Fatalf("a late ack: %d %s", code, body)
	}
	if got := f.inputs(j); len(got) != 0 {
		t.Fatalf("an ended turn gets no input: %+v", got)
	}
	next := f.mustClaim("turn")
	if !strings.Contains(next.Prompt, "No, plan the month") {
		t.Fatalf("the next turn reads the message:\n%s", next.Prompt)
	}
}

func TestAnInputAfterTheReplyLetsTheBotReplyAgain(t *testing.T) {
	f := newTableFixture(t)
	f.say("What is open?")
	j := f.mustClaim("turn")
	if code, body := f.deliver(j, "handled", "Nothing is open."); code != http.StatusOK {
		t.Fatalf("deliver: %d %s", code, body)
	}
	// The process still runs: a new message reaches it.
	f.say("And what is done?")
	in := f.inputs(j)
	if len(in) != 1 {
		t.Fatalf("inputs after the reply: %+v", in)
	}
	if code, body := f.ackInputs(j, in[0].ID); code != http.StatusNoContent {
		t.Fatalf("ack: %d %s", code, body)
	}
	if code, body := f.deliver(j, "handled", "ENG-1 is done."); code != http.StatusOK {
		t.Fatalf("the reply to the input: %d %s", code, body)
	}
	if code, _ := f.deliver(j, "handled", "Again."); code != http.StatusConflict {
		t.Fatalf("one reply for each input: %d", code)
	}
	f.complete(j, "", "sess-bot")
	msgs := f.messages()
	if last := msgs[len(msgs)-1]; last.Payload["text"] != "ENG-1 is done." {
		t.Fatalf("the last reply: %+v", last)
	}
	if next := f.claim(); next != nil {
		t.Fatalf("no turn after the replies: %+v", next)
	}
}

func TestAFailedTurnRereadsTheInputsThatItAccepted(t *testing.T) {
	f := newTableFixture(t)
	f.say("Plan the week")
	j := f.mustClaim("turn")
	f.say("No, plan the month")
	in := f.inputs(j)
	if code, body := f.ackInputs(j, in[0].ID); code != http.StatusNoContent {
		t.Fatalf("ack: %d %s", code, body)
	}
	f.fail(j, "the agent crashed")
	retry := f.mustClaim("turn")
	for _, want := range []string{"Plan the week", "No, plan the month"} {
		if !strings.Contains(retry.Prompt, want) {
			t.Fatalf("the retry misses %q:\n%s", want, retry.Prompt)
		}
	}
}

func TestOnlyMessagesOfPeopleAreInputs(t *testing.T) {
	f := newTableFixture(t)
	f.say("Plan the week")
	j := f.mustClaim("turn")
	if code, _ := f.ackInputs(j, "999"); code != http.StatusUnprocessableEntity {
		t.Fatalf("an ack of no message: %d", code)
	}
	if code, _ := f.ackInputs(j, "abc"); code != http.StatusBadRequest {
		t.Fatalf("an ack of a bad id: %d", code)
	}
	// The turn event of the running turn is not an input.
	turn := f.lastOf("turn_started")
	if code, _ := f.ackInputs(j, itoa(turn.Seq)); code != http.StatusUnprocessableEntity {
		t.Fatalf("an ack of an event that is not a message of a person: %d", code)
	}
}

func TestATurnOfATaskAcceptsNoInput(t *testing.T) {
	f := newTableFixture(t)
	f.newTask("Export", "Todo")
	f.complete(f.mustClaim("workspace"), `{"path":"/tmp/ws/ENG-1"}`, "")
	j := f.mustClaim("turn")
	// Handler turns on streaming providers accept live steering inputs once steered,
	// and have zero inputs and refuse unknown acks when unsteered.
	if in := f.inputs(j); len(in) != 0 {
		t.Fatalf("inputs of an unsteered task turn: %+v", in)
	}
	if code, _ := f.ackInputs(j, "1"); code != http.StatusConflict {
		t.Fatalf("an ack for an unsteered task turn: %d", code)
	}
}
