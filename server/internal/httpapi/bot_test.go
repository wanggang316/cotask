package httpapi_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

type channelEvent struct {
	Seq     int64
	Type    string
	Author  string
	Payload map[string]any
}

func (f *roomFixture) channel() []channelEvent {
	f.t.Helper()
	resp, data := f.c.do(http.MethodGet, "/projects/"+f.projectID+"/channel", nil)
	if resp.StatusCode != http.StatusOK {
		f.t.Fatalf("channel: %d %s", resp.StatusCode, data)
	}
	var out []channelEvent
	f.c.mustJSON(data, &out)
	return out
}

func (f *roomFixture) lastOf(typ string) *channelEvent {
	evs := f.channel()
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Type == typ {
			return &evs[i]
		}
	}
	return nil
}

func (f *roomFixture) say(text string) {
	f.t.Helper()
	resp, data := f.c.do(http.MethodPost, "/projects/"+f.projectID+"/channel/messages", map[string]string{"text": text})
	if resp.StatusCode != http.StatusNoContent {
		f.t.Fatalf("say: %d %s", resp.StatusCode, data)
	}
}

type botView struct {
	AgentID   *string
	AgentName string
	Working   bool
	Paused    string
	Ask       *struct {
		Status, Text string
		Options      []string
		Recommended  int
	}
}

func (f *roomFixture) bot() botView {
	f.t.Helper()
	_, data := f.c.do(http.MethodGet, "/projects/"+f.projectID+"/bot", nil)
	var b botView
	f.c.mustJSON(data, &b)
	return b
}

func TestTheTableMakesItsAgentTheBot(t *testing.T) {
	f := newTableFixture(t)
	if b := f.bot(); b.AgentID == nil || *b.AgentID != f.agentID || b.Working {
		t.Fatalf("bot after the table install: %+v", b)
	}
	// Nobody wrote: the bot costs no turn.
	if j := f.claim(); j != nil {
		t.Fatalf("an empty channel costs no turn, got %+v", j)
	}
}

func TestTheBotCreatesTasksAndAnswersInTheChannel(t *testing.T) {
	f := newTableFixture(t)
	c := f.c

	f.say("We need a CSV export of the board. Plan it.")
	j := f.mustClaim("turn")
	for _, want := range []string{"You are the bot of the project **<<COTASK_TEXT_", "\nEngineering\n", "## Your job",
		"\nGump\n", "wrote in the channel.", "We need a CSV export of the board.", "COTASK_TEXT_", "cotask deliver --verdict <handled|waiting|escalate|quiet>"} {
		if !strings.Contains(j.Prompt, want) {
			t.Fatalf("the prompt of the bot misses %q:\n%s", want, j.Prompt)
		}
	}
	if j.Env["COTASK_ROLE"] != "bot" || j.Env["COTASK_TEAM"] == "" || j.Env["COTASK_PROJECT"] != "ENG" {
		t.Fatalf("env of the bot turn: %+v", j.Env)
	}
	if b := f.bot(); !b.Working {
		t.Fatalf("the bot works: %+v", b)
	}

	bot := &client{t: t, base: c.base, token: c.token, turn: j.Env["COTASK_TURN_TOKEN"]}

	// It creates a task of its project. The channel tells it.
	resp, data := bot.do(http.MethodPost, "/tasks", map[string]any{"title": "CSV export", "projectId": f.projectID, "description": "Goal: export."})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("the bot creates a task: %d %s", resp.StatusCode, data)
	}
	var task taskView
	bot.mustJSON(data, &task)
	if ev := f.lastOf("action"); ev == nil || !strings.Contains(ev.Payload["text"].(string), "created ENG-1: CSV export") || ev.Author != "Gump" {
		t.Fatalf("the action in the channel: %+v", ev)
	}

	// It moves the task from Backlog to Todo: the handler starts.
	if code, body := f.move(bot, task.ID, "Todo"); code != http.StatusOK {
		t.Fatalf("the bot starts the task: %d %s", code, body)
	}

	// It comments on the task: the channel shows the words apart from the sentence.
	if resp, data := bot.do(http.MethodPost, "/tasks/"+task.ID+"/room/messages", map[string]string{"text": "Owner: the export needs a header row.\nThanks."}); resp.StatusCode >= 300 {
		t.Fatalf("the bot comments on the task: %d %s", resp.StatusCode, data)
	}
	if ev := f.lastOf("action"); ev == nil || ev.Payload["text"] != "commented on ENG-1" || ev.Payload["identifier"] != "ENG-1" ||
		ev.Payload["quote"] != "Owner: the export needs a header row.\nThanks." {
		t.Fatalf("the comment in the channel: %+v", ev)
	}

	// Another project is not its project.
	_, data = c.do(http.MethodPost, "/projects", map[string]string{"name": "Other", "key": "OTH"})
	var other struct{ ID string }
	c.mustJSON(data, &other)
	_, data = c.do(http.MethodPost, "/tasks", map[string]any{"title": "Secret", "projectId": other.ID})
	var secret taskView
	c.mustJSON(data, &secret)
	if resp, data := bot.do(http.MethodPost, "/tasks", map[string]any{"title": "x", "projectId": other.ID}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("a task in another project: %d %s", resp.StatusCode, data)
	}
	if resp, _ := bot.do(http.MethodGet, "/tasks/"+secret.ID, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("a task of another project is not found: %d", resp.StatusCode)
	}
	if resp, _ := bot.do(http.MethodPatch, "/tasks/"+secret.ID, map[string]string{"title": "y"}); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("a change of a task of another project: %d", resp.StatusCode)
	}
	_, data = bot.do(http.MethodGet, "/tasks", nil)
	var listed []taskView
	bot.mustJSON(data, &listed)
	if len(listed) != 1 || listed[0].ID != task.ID {
		t.Fatalf("the bot lists the tasks of its project only: %+v", listed)
	}

	// Destructive and foreign actions are refused.
	if resp, _ := bot.do(http.MethodDelete, "/tasks/"+task.ID, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("delete: %d", resp.StatusCode)
	}
	if resp, _ := bot.do(http.MethodGet, "/agents/"+f.agentID+"/env", nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("env of an agent: %d", resp.StatusCode)
	}
	if resp, _ := bot.do(http.MethodPatch, "/projects/"+f.projectID, map[string]string{"botAgentId": ""}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("the bot changes the bot: %d", resp.StatusCode)
	}
	if resp, _ := bot.do(http.MethodPost, "/projects/"+f.projectID+"/channel/messages", map[string]string{"text": "hi"}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("the bot writes in the channel without deliver: %d", resp.StatusCode)
	}

	// A change of the settings is a proposal.
	resp, data = bot.do(http.MethodPatch, "/states/"+f.states["In Review"], map[string]string{"handler": "owner"})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("a change of the table: %d %s", resp.StatusCode, data)
	}
	var proposed struct {
		Status   string
		Proposal int64
	}
	bot.mustJSON(data, &proposed)
	ev := f.lastOf("proposal")
	if ev == nil || ev.Payload["status"] != "pending" || !strings.Contains(ev.Payload["summary"].(string), "change the state In Review: handler owner") {
		t.Fatalf("the proposal: %+v", ev)
	}

	// The reply ends the turn in the channel.
	if code, body := f.deliver(j, "handled", "I created ENG-1 and started it. I propose that the owner reviews."); code != http.StatusOK {
		t.Fatalf("bot reply: %d %s", code, body)
	}
	if m := f.lastOf("message"); m == nil || m.Payload["by"] != "bot" || !strings.Contains(m.Payload["text"].(string), "I created ENG-1") {
		t.Fatalf("the reply of the bot: %+v", m)
	}
	if code, _ := f.deliver(j, "handled", "again"); code != http.StatusConflict {
		t.Fatalf("a second reply: %d", code)
	}
	f.complete(j, "", "sess-bot")
	if b := f.bot(); b.Working {
		t.Fatalf("the turn ended: %+v", b)
	}
	// The token works only during the turn.
	if resp, _ := bot.do(http.MethodGet, "/tasks", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a token of an ended turn: %d", resp.StatusCode)
	}

	// A person applies the proposal, with the role of that person.
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/channel/proposals/"+itoa(proposed.Proposal)+"/apply", nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("apply: %d %s", resp.StatusCode, data)
	}
	_, data = c.do(http.MethodGet, "/projects/"+f.projectID+"/states", nil)
	var states []struct{ Name, Handler string }
	c.mustJSON(data, &states)
	for _, s := range states {
		if s.Name == "In Review" && s.Handler != "owner" {
			t.Fatalf("the proposal was not applied: %+v", s)
		}
	}
	if resp, _ := c.do(http.MethodPost, "/projects/"+f.projectID+"/channel/proposals/"+itoa(proposed.Proposal)+"/apply", nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("a second apply: %d", resp.StatusCode)
	}
}

func TestTheBotAsksWithOptionsAndResumesItsSession(t *testing.T) {
	f := newTableFixture(t)
	f.say("Should we ship the export this week?")
	j := f.mustClaim("turn")
	agent := &client{t: t, base: f.c.base, token: j.Env["COTASK_TURN_TOKEN"]}
	resp, data := agent.do(http.MethodPost, "/deliver", map[string]any{
		"verdict": "escalate", "body": "Ship now or wait for the review?",
		"options": []string{"Ship now", "Wait"}, "recommended": 1,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("escalate: %d %s", resp.StatusCode, data)
	}
	f.complete(j, "", "sess-bot")
	b := f.bot()
	if b.Ask == nil || b.Ask.Status != "escalate" || len(b.Ask.Options) != 2 || b.Ask.Recommended != 1 {
		t.Fatalf("the ask of the bot: %+v", b)
	}

	f.say("Wait")
	next := f.mustClaim("turn")
	if next.PriorSessionID != "sess-bot" || strings.Contains(next.Prompt, "## Your job") || !strings.Contains(next.Prompt, "Wait") {
		t.Fatalf("the next turn continues the session: %+v", next)
	}
	if b := f.bot(); b.Ask != nil {
		t.Fatalf("a new turn clears the ask: %+v", b.Ask)
	}
	if code, body := f.deliver(next, "quiet", "nothing to do"); code != http.StatusOK {
		t.Fatalf("quiet: %d %s", code, body)
	}
	if ev := f.lastOf("quiet"); ev == nil {
		t.Fatal("a quiet turn leaves a line in the channel")
	}
}

func TestATaskOfTheBotThatEndsWakesTheBot(t *testing.T) {
	f := newTableFixture(t)
	c := f.c
	f.say("Create a task for the export.")
	j := f.mustClaim("turn")
	bot := f.asAgent(j)
	_, data := bot.do(http.MethodPost, "/tasks", map[string]any{"title": "CSV export", "projectId": f.projectID})
	var task taskView
	bot.mustJSON(data, &task)
	f.deliver(j, "handled", "Created ENG-1.")

	// A person cancels the task before the turn ends.
	if code, body := f.move(c, task.ID, "Canceled"); code != http.StatusOK {
		t.Fatalf("cancel: %d %s", code, body)
	}
	f.complete(j, "", "sess-bot")

	next := f.mustClaim("turn")
	if !strings.Contains(next.Prompt, "The task ENG-1 (CSV export) that you created is now Canceled.") {
		t.Fatalf("the notice wakes the bot:\n%s", next.Prompt)
	}
	if ev := f.lastOf("notice"); ev == nil {
		t.Fatal("the notice is in the channel")
	}
}

func TestTheBotDoesNotMoveATaskOutOfAnOwnerState(t *testing.T) {
	f := newTableFixture(t)
	c := f.c
	_, data := c.do(http.MethodPost, "/tasks", map[string]any{"title": "Export", "projectId": f.projectID, "stateId": f.states["Reviewed"]})
	var task taskView
	c.mustJSON(data, &task)
	for f.claim() != nil {
	}
	f.say("Merge ENG-1.")
	var j *claimedJob
	for {
		j = f.mustClaim("turn")
		if j.Env["COTASK_ROLE"] == "bot" {
			break
		}
	}
	bot := f.asAgent(j)
	if got := f.task(task.ID); got.State != "Reviewed" {
		t.Fatalf("the task starts in Reviewed: %+v", got)
	}
	if code, body := f.move(bot, task.ID, "Merging"); code != http.StatusForbidden {
		t.Fatalf("the bot moves out of Reviewed: %d %s", code, body)
	}
	// It tells the owner in the room instead.
	resp, data := bot.do(http.MethodPost, "/tasks/"+task.ID+"/room/messages", map[string]string{"text": "Please check the merge."})
	if resp.StatusCode >= 300 {
		t.Fatalf("the bot writes in the room: %d %s", resp.StatusCode, data)
	}
	_, data = c.do(http.MethodGet, "/tasks/"+task.ID+"/room/events", nil)
	var events []struct {
		Type    string
		Payload json.RawMessage
	}
	c.mustJSON(data, &events)
	found := false
	for _, ev := range events {
		if ev.Type == "message" && strings.Contains(string(ev.Payload), `"by":"bot"`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("the message of the bot in the room: %+v", events)
	}
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestTheBotPausesAfterTurnsThatNoPersonAskedFor(t *testing.T) {
	f := newTableFixture(t)
	c := f.c
	f.say("Keep creating tasks.")
	j := f.mustClaim("turn")
	for i := 0; i <= 5; i++ {
		bot := f.asAgent(j)
		_, data := bot.do(http.MethodPost, "/tasks", map[string]any{"title": "Task", "projectId": f.projectID})
		var task taskView
		bot.mustJSON(data, &task)
		f.deliver(j, "handled", "Created a task.")
		if code, body := f.move(c, task.ID, "Canceled"); code != http.StatusOK {
			t.Fatalf("cancel: %d %s", code, body)
		}
		f.complete(j, "", "sess-bot")
		if i == 5 {
			break
		}
		j = f.mustClaim("turn")
	}
	if j := f.claim(); j != nil {
		t.Fatalf("the sixth turn without a person must not start: %+v", j)
	}
	if b := f.bot(); b.Paused == "" {
		t.Fatalf("the bot pauses: %+v", b)
	}
	if ev := f.lastOf("bot_status"); ev == nil || ev.Payload["status"] != "paused" {
		t.Fatalf("the pause is in the channel: %+v", ev)
	}
	// A person continues it.
	f.say("Go on.")
	if j := f.mustClaim("turn"); !strings.Contains(j.Prompt, "Go on.") {
		t.Fatalf("the turn after the pause:\n%s", j.Prompt)
	}
}

func TestTheBotRunsSchedulesSetsWakeupsAndProposesSchedules(t *testing.T) {
	f := newTableFixture(t)
	c := f.c

	daily := func(project, name string) string {
		resp, data := c.do(http.MethodPost, "/schedules", map[string]any{
			"projectId": project, "name": name, "instructions": "Report.",
			"triggers": []map[string]string{{"cron": "0 9 * * *", "timezone": "UTC"}},
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create a schedule: %d %s", resp.StatusCode, data)
		}
		var sc struct{ ID string }
		c.mustJSON(data, &sc)
		return sc.ID
	}
	own := daily(f.projectID, "Daily triage")
	_, data := c.do(http.MethodPost, "/projects", map[string]string{"name": "Other", "key": "OTH"})
	var other struct{ ID string }
	c.mustJSON(data, &other)
	foreign := daily(other.ID, "Other report")
	_, data = c.do(http.MethodPost, "/tasks", map[string]any{"title": "Secret", "projectId": other.ID})
	var secret taskView
	c.mustJSON(data, &secret)

	f.say("Remind the owner later, and set up a weekly report.")
	j := f.mustClaim("turn")
	for _, want := range []string{"cotask schedule create --project ENG", "cotask task wakeup create", "Recurring work is a schedule."} {
		if !strings.Contains(j.Prompt, want) {
			t.Fatalf("the prompt of the bot misses %q", want)
		}
	}
	bot := &client{t: t, base: c.base, token: c.token, turn: j.Env["COTASK_TURN_TOKEN"]}

	// It reads the schedules of its project only.
	_, data = bot.do(http.MethodGet, "/schedules", nil)
	var listed []struct{ ID string }
	bot.mustJSON(data, &listed)
	if len(listed) != 1 || listed[0].ID != own {
		t.Fatalf("the bot lists the schedules of its project only: %+v", listed)
	}
	if resp, _ := bot.do(http.MethodGet, "/schedules/"+foreign, nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("a schedule of another project: %d", resp.StatusCode)
	}
	if resp, _ := bot.do(http.MethodPost, "/schedules/"+foreign+"/run", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("a run of a schedule of another project: %d", resp.StatusCode)
	}

	// It runs a schedule of its project now.
	if resp, data := bot.do(http.MethodPost, "/schedules/"+own+"/run", nil); resp.StatusCode != http.StatusCreated {
		t.Fatalf("the bot runs a schedule: %d %s", resp.StatusCode, data)
	}
	if ev := f.lastOf("action"); ev == nil || !strings.Contains(ev.Payload["text"].(string), "ran the schedule Daily triage now: ENG-") {
		t.Fatalf("the run in the channel: %+v", ev)
	}

	// A new schedule and a pause are proposals; an archive is refused.
	resp, data := bot.do(http.MethodPost, "/schedules", map[string]any{
		"projectId": f.projectID, "name": "Weekly report", "mode": "run_only", "instructions": "Report the week.",
		"triggers": []map[string]string{{"cron": "0 9 * * 1", "timezone": "Asia/Shanghai"}},
	})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("the bot creates a schedule: %d %s", resp.StatusCode, data)
	}
	var proposed struct{ Proposal int64 }
	bot.mustJSON(data, &proposed)
	if ev := f.lastOf("proposal"); ev == nil || ev.Payload["summary"] != `create the schedule "Weekly report" that wakes the bot, at 0 9 * * 1 (Asia/Shanghai)` {
		t.Fatalf("the proposal of a schedule: %+v", ev)
	}
	if resp, _ := bot.do(http.MethodPost, "/schedules", map[string]any{"projectId": other.ID, "name": "x"}); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("a schedule in another project: %d", resp.StatusCode)
	}
	if resp, data := bot.do(http.MethodPatch, "/schedules/"+own, map[string]string{"status": "paused"}); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("the bot pauses a schedule: %d %s", resp.StatusCode, data)
	}
	if ev := f.lastOf("proposal"); ev == nil || ev.Payload["summary"] != "pause the schedule Daily triage" {
		t.Fatalf("the proposal of a pause: %+v", ev)
	}
	if resp, _ := bot.do(http.MethodDelete, "/schedules/"+own, nil); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("the bot archives a schedule: %d", resp.StatusCode)
	}

	// It sets and cancels a wakeup of a task of its project.
	_, data = bot.do(http.MethodPost, "/tasks", map[string]any{"title": "CSV export", "projectId": f.projectID})
	var task taskView
	bot.mustJSON(data, &task)
	at := time.Now().Add(2 * time.Hour).UTC()
	resp, data = bot.do(http.MethodPost, "/tasks/"+task.ID+"/wakeups", map[string]any{"at": at, "instruction": "Check the progress."})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("the bot sets a wakeup: %d %s", resp.StatusCode, data)
	}
	var wk struct{ ID, CreatedRole string }
	bot.mustJSON(data, &wk)
	if wk.CreatedRole != "bot" {
		t.Fatalf("the wakeup was set by the bot: %+v", wk)
	}
	if ev := f.lastOf("action"); ev == nil || !strings.Contains(ev.Payload["text"].(string), "set a wakeup of "+task.Identifier+" at "+at.Format("2006-01-02 15:04")+" UTC: Check the progress.") {
		t.Fatalf("the wakeup in the channel: %+v", ev)
	}
	if resp, data := bot.do(http.MethodDelete, "/tasks/"+task.ID+"/wakeups/"+wk.ID, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("the bot cancels a wakeup: %d %s", resp.StatusCode, data)
	}
	if ev := f.lastOf("action"); ev == nil || ev.Payload["text"] != "canceled a wakeup of "+task.Identifier {
		t.Fatalf("the cancel in the channel: %+v", ev)
	}
	if resp, _ := bot.do(http.MethodPost, "/tasks/"+secret.ID+"/wakeups", map[string]any{"at": at, "instruction": "x"}); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("a wakeup of a task of another project: %d", resp.StatusCode)
	}

	// A person applies the proposal of the schedule: the schedule exists,
	// and the person created it.
	if code, body := f.deliver(j, "handled", "I proposed a weekly report."); code != http.StatusOK {
		t.Fatalf("bot reply: %d %s", code, body)
	}
	f.complete(j, "", "sess-bot")
	resp, data = c.do(http.MethodPost, "/projects/"+f.projectID+"/channel/proposals/"+itoa(proposed.Proposal)+"/apply", nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("apply: %d %s", resp.StatusCode, data)
	}
	_, data = c.do(http.MethodGet, "/schedules?projectId="+f.projectID, nil)
	var all []struct{ Name, Mode string }
	c.mustJSON(data, &all)
	found := false
	for _, s := range all {
		found = found || (s.Name == "Weekly report" && s.Mode == "run_only")
	}
	if !found {
		t.Fatalf("the applied schedule: %+v", all)
	}
}

func TestChannelMessageReceipt(t *testing.T) {
	f := newTableFixture(t)
	path := "/projects/" + f.projectID + "/channel/messages/first"
	check := func(method, text string) *channelEvent {
		t.Helper()
		var body any
		if method == http.MethodPost {
			body = map[string]string{"text": text}
		}
		resp, data := f.c.do(method, path, body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %s", method, resp.StatusCode, data)
		}
		var receipt struct {
			Accepted bool
			Event    *channelEvent
		}
		f.c.mustJSON(data, &receipt)
		if receipt.Accepted != (receipt.Event != nil) {
			t.Fatal("inconsistent receipt")
		}
		return receipt.Event
	}
	if check(http.MethodGet, "") != nil {
		t.Fatal("unexpected receipt")
	}
	first := check(http.MethodPost, "original")
	if first == nil || first.Payload["clientId"] != "first" {
		t.Fatalf("missing message: %+v", first)
	}
	j := f.mustClaim("turn")
	if code, data := f.deliver(j, "handled", "Done."); code != http.StatusOK {
		t.Fatalf("delivery: %d %s", code, data)
	}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		got := check(method, "late edit")
		if got == nil || got.Seq != first.Seq || got.Payload["text"] != "original" {
			t.Fatalf("wrong receipt: %+v", got)
		}
	}
	if j := f.claim(); j != nil {
		t.Fatal("retry woke the bot again")
	}
}
