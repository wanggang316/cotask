package httpapi_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/engine"
)

// botStatus returns the status of the bot as the list of the projects and
// the bot endpoint show it. They must agree.
func (f *roomFixture) botStatus() string {
	f.t.Helper()
	_, data := f.c.do(http.MethodGet, "/projects", nil)
	var projects []struct{ ID, BotStatus string }
	f.c.mustJSON(data, &projects)
	inList := "<missing>"
	for _, p := range projects {
		if p.ID == f.projectID {
			inList = p.BotStatus
		}
	}
	_, data = f.c.do(http.MethodGet, "/projects/"+f.projectID+"/bot", nil)
	var b struct{ Status string }
	f.c.mustJSON(data, &b)
	if b.Status != inList {
		f.t.Fatalf("the list says %q, the bot says %q", inList, b.Status)
	}
	return inList
}

func (f *roomFixture) wantBotStatus(want string) {
	f.t.Helper()
	if got := f.botStatus(); got != want {
		f.t.Fatalf("bot status: got %q, want %q", got, want)
	}
}

func (f *roomFixture) fail(j *claimedJob, reason string) {
	f.t.Helper()
	resp, data := f.c.do(http.MethodPost, "/daemon/tasks/"+j.ID+"/fail", map[string]any{
		"error": reason, "failureReason": "agent_error",
	})
	if resp.StatusCode != http.StatusNoContent {
		f.t.Fatalf("fail: %d %s", resp.StatusCode, data)
	}
}

func (f *roomFixture) restartDaemon() {
	f.t.Helper()
	resp, data := f.c.do(http.MethodPost, "/daemon/register", map[string]any{
		"daemonId": "dmn-1", "deviceName": "Mac", "cliVersion": "0.0.1",
		"runtimes": []map[string]string{{"provider": "claude", "version": "1.0", "name": "claude"}},
	})
	if resp.StatusCode != http.StatusOK {
		f.t.Fatalf("register: %d %s", resp.StatusCode, data)
	}
}

func TestTheProjectListShowsTheStatusOfTheBot(t *testing.T) {
	f := newTableFixture(t)
	f.wantBotStatus("idle")

	// A person writes: a turn runs.
	f.say("Should we ship the export this week?")
	f.wantBotStatus("working")
	j := f.mustClaim("turn")
	f.wantBotStatus("working")

	// The bot asks; while its process runs it still works.
	agent := &client{t: t, base: f.c.base, token: j.Env["COTASK_TURN_TOKEN"]}
	if resp, data := agent.do(http.MethodPost, "/deliver", map[string]any{
		"verdict": "waiting", "body": "Ship now or wait?", "options": []string{"Ship now", "Wait"},
	}); resp.StatusCode != http.StatusOK {
		t.Fatalf("ask: %d %s", resp.StatusCode, data)
	}
	f.wantBotStatus("working")
	f.complete(j, "", "sess-bot")
	f.wantBotStatus("needs_input")

	// The answer starts a turn; both attempts fail.
	f.say("Wait")
	f.wantBotStatus("working")
	f.fail(f.mustClaim("turn"), "boom")
	f.wantBotStatus("working") // the retry runs
	f.fail(f.mustClaim("turn"), "boom")
	f.wantBotStatus("error")

	// The next turn clears the error, and a reply makes the bot idle.
	f.say("Try again.")
	f.wantBotStatus("working")
	j = f.mustClaim("turn")
	if code, body := f.deliver(j, "handled", "Done."); code != http.StatusOK {
		t.Fatalf("deliver: %d %s", code, body)
	}
	f.complete(j, "", "sess-bot")
	f.wantBotStatus("idle")
}

func TestAProjectWithoutABotHasNoBotStatus(t *testing.T) {
	f := newRoomFixture(t)
	if resp, data := f.c.do(http.MethodPatch, "/projects/"+f.projectID, map[string]any{"botAgentId": ""}); resp.StatusCode != http.StatusOK {
		t.Fatalf("remove the bot: %d %s", resp.StatusCode, data)
	}
	_, data := f.c.do(http.MethodGet, "/projects/"+f.projectID, nil)
	if strings.Contains(string(data), "botStatus") {
		t.Fatalf("a project without a bot has no bot status: %s", data)
	}
}

func TestADaemonRestartEndsTheTurnOfTheBot(t *testing.T) {
	f := newTableFixture(t)
	f.say("Plan the export.")
	first := f.mustClaim("turn")

	// The daemon restarts while the turn runs: the turn is failed at once,
	// and the bot retries with a new turn.
	f.restartDaemon()
	_, data := f.c.do(http.MethodGet, "/projects/"+f.projectID+"/bot", nil)
	var b struct{ Status, JobID string }
	f.c.mustJSON(data, &b)
	if b.JobID == "" || b.JobID == first.ID {
		t.Fatalf("the bot must not work on the turn of the old daemon: %+v", b)
	}
	retry := f.mustClaim("turn")
	if retry.ID != b.JobID {
		t.Fatalf("the retry is the job of the bot: %s != %s", retry.ID, b.JobID)
	}

	// A second restart uses the last attempt: the bot shows the error.
	f.restartDaemon()
	f.wantBotStatus("error")
	if ev := f.lastOf("bot_status"); ev == nil || !strings.Contains(ev.Payload["text"].(string), "daemon restarted") {
		t.Fatalf("the channel tells why the bot stopped: %+v", ev)
	}
	if j := f.claim(); j != nil {
		t.Fatalf("no turn runs after the last attempt: %+v", j)
	}
}

func TestTheProjectsStreamPushesTheStatusOfTheBot(t *testing.T) {
	f := newTableFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet,
		f.c.base+"/projects/stream?token="+f.c.token+"&team="+f.c.team, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream: %d", resp.StatusCode)
	}

	type update struct{ ProjectID, BotStatus string }
	updates := make(chan update, 16)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		event := ""
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: ") && event == "bot_status":
				var u update
				if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &u) == nil {
					updates <- u
				}
			}
		}
		close(updates)
	}()

	wait := func(want string) {
		t.Helper()
		for {
			select {
			case u, ok := <-updates:
				if !ok {
					t.Fatalf("the stream ended before %q", want)
				}
				if u.ProjectID == f.projectID && u.BotStatus == want {
					return
				}
			case <-ctx.Done():
				t.Fatalf("no %q on the stream", want)
			}
		}
	}

	f.say("Hello")
	wait("working")
	j := f.mustClaim("turn")
	f.deliver(j, "handled", "Hi.")
	f.complete(j, "", "sess-bot")
	wait("idle")
}

func TestTheProjectsStreamNeedsALogin(t *testing.T) {
	f := newTableFixture(t)
	resp, err := http.Get(f.c.base + "/projects/stream?team=" + f.c.team)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("stream without a token: %d", resp.StatusCode)
	}
}

func TestExpiredHeartbeatEndsBotTurn(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	f.say("Plan the release.")
	job := f.mustClaim("turn")
	f.say("Include the pending follow-up.")
	sweep := func() {
		t.Helper()
		if err := engine.New(st).SweepBots(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	sweep()
	f.wantBotStatus("working")
	if _, err := st.DB().Exec("UPDATE runtimes SET last_seen_at = ? WHERE id = ?", time.Now().UTC().Add(-2*time.Minute).Format(time.RFC3339Nano), f.runtimeID); err != nil {
		t.Fatal(err)
	}
	sweep()
	f.wantBotStatus("error")
	if got := f.jobStatus(job); got != "failed" {
		t.Fatalf("expired turn: %s", got)
	}
	f.complete(job, "late output", "")
	sweep()
	f.wantBotStatus("error")
}

func TestCancellingAgentJobsClearsBotStatus(t *testing.T) {
	f := newTableFixture(t)
	f.say("Plan the release.")
	job := f.mustClaim("turn")
	f.say("Include the pending follow-up.")
	if code := f.c.status(http.MethodPost, "/agents/"+f.agentID+"/cancel-jobs", nil); code != http.StatusOK {
		t.Fatalf("cancel jobs: %d", code)
	}
	f.wantBotStatus("idle")
	f.complete(job, "late output", "")
	f.wantBotStatus("idle")
	f.say("Continue.")
	next := f.mustClaim("turn")
	if !strings.Contains(next.Prompt, "Include the pending follow-up.") {
		t.Fatal("the next turn lost the pending message")
	}
}
