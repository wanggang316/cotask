package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
)

type agentView struct {
	ID, Name, Instructions, Model, Status, RuntimeID string
	MaxConcurrentTasks, RunningTasks, QueuedTasks    int
	EnvKeys                                          []string
	ArchivedAt                                       *string
}

func (f *roomFixture) agent(id string) agentView {
	f.t.Helper()
	_, data := f.c.do(http.MethodGet, "/agents/"+id, nil)
	var a agentView
	f.c.mustJSON(data, &a)
	return a
}

func (f *roomFixture) newTask(title, state string) taskView {
	f.t.Helper()
	resp, data := f.c.do(http.MethodPost, "/tasks", map[string]any{"title": title, "projectId": f.projectID, "stateId": f.states[state]})
	if resp.StatusCode != http.StatusCreated {
		f.t.Fatalf("create task: %d %s", resp.StatusCode, data)
	}
	var t taskView
	f.c.mustJSON(data, &t)
	return t
}

func TestAgentCreateUpdateAndValidation(t *testing.T) {
	f := newRoomFixture(t)
	c := f.c

	for name, body := range map[string]map[string]any{
		"no name":         {"runtimeId": f.runtimeID},
		"no runtime":      {"name": "Reviewer"},
		"unknown runtime": {"name": "Reviewer", "runtimeId": "nope"},
		"concurrency 0":   {"name": "Reviewer", "runtimeId": f.runtimeID, "maxConcurrentTasks": 0},
	} {
		if resp, data := c.do(http.MethodPost, "/agents", body); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: want 400, got %d %s", name, resp.StatusCode, data)
		}
	}

	resp, data := c.do(http.MethodPost, "/agents", map[string]any{
		"name": "Reviewer", "runtimeId": f.runtimeID, "instructions": "Review with care.", "model": "opus", "customArgs": []string{"--verbose"},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, data)
	}
	var created agentView
	c.mustJSON(data, &created)
	if created.Name != "Reviewer" || created.MaxConcurrentTasks != 1 || created.Status != "idle" || created.Model != "opus" {
		t.Fatalf("created agent: %s", data)
	}

	// An update changes only the fields it carries.
	resp, data = c.do(http.MethodPatch, "/agents/"+created.ID, map[string]any{"maxConcurrentTasks": 3})
	var updated agentView
	c.mustJSON(data, &updated)
	if resp.StatusCode != 200 || updated.MaxConcurrentTasks != 3 || updated.Instructions != "Review with care." {
		t.Fatalf("update: %d %s", resp.StatusCode, data)
	}
	if resp, _ := c.do(http.MethodPatch, "/agents/"+created.ID, map[string]any{"name": " "}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("empty name: %d", resp.StatusCode)
	}

	_, data = c.do(http.MethodGet, "/agents", nil)
	var list []agentView
	c.mustJSON(data, &list)
	if len(list) != 2 {
		t.Fatalf("the runtime now has two agents: %s", data)
	}
}

func TestAgentEnvIsHiddenAndReachesItsTurns(t *testing.T) {
	f := newRoomFixture(t)
	c := f.c

	if resp, _ := c.do(http.MethodPut, "/agents/"+f.agentID+"/env", map[string]any{"env": map[string]string{"COTASK_API": "x"}}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("a reserved name: %d", resp.StatusCode)
	}
	if resp, _ := c.do(http.MethodPut, "/agents/"+f.agentID+"/env", map[string]any{"env": map[string]string{"BAD NAME": "x"}}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("an invalid name: %d", resp.StatusCode)
	}
	resp, data := c.do(http.MethodPut, "/agents/"+f.agentID+"/env", map[string]any{
		"env": map[string]string{"GH_TOKEN": "secret-value", "ANTHROPIC_MODEL": "opus"},
	})
	if resp.StatusCode != 200 {
		t.Fatalf("set env: %d %s", resp.StatusCode, data)
	}
	// The agent carries the names, never a value.
	if strings.Contains(string(data), "secret-value") {
		t.Fatalf("a value leaked into the agent: %s", data)
	}
	if got := strings.Join(f.agent(f.agentID).EnvKeys, ","); got != "ANTHROPIC_MODEL,GH_TOKEN" {
		t.Fatalf("env keys: %q", got)
	}
	_, data = c.do(http.MethodGet, "/agents", nil)
	if strings.Contains(string(data), "secret-value") {
		t.Fatalf("a value leaked into the list: %s", data)
	}
	_, data = c.do(http.MethodGet, "/agents/"+f.agentID+"/env", nil)
	var env struct{ Env map[string]string }
	c.mustJSON(data, &env)
	if env.Env["GH_TOKEN"] != "secret-value" {
		t.Fatalf("env endpoint: %s", data)
	}

	f.newTask("Uses the env", "Todo")
	f.complete(f.mustClaim("workspace"), `{"path":"/tmp/ws/ENG-1"}`, "")
	turn := f.mustClaim("turn")
	if turn.Env["GH_TOKEN"] != "secret-value" || turn.Env["COTASK_TASK_IDENTIFIER"] != "ENG-1" {
		t.Fatalf("turn env: %v", turn.Env)
	}
}

func TestAgentConcurrencyHoldsTurnsButNotWorkspaceJobs(t *testing.T) {
	f := newRoomFixture(t)
	c := f.c

	f.newTask("First", "Todo")
	f.complete(f.mustClaim("workspace"), `{"path":"/tmp/ws/ENG-1"}`, "")
	first := f.mustClaim("turn")

	// The agent runs one turn. The workspace of a second task does not wait
	// for it; the turn of the second task does.
	f.newTask("Second", "Todo")
	f.complete(f.mustClaim("workspace"), `{"path":"/tmp/ws/ENG-2"}`, "")
	if j := f.claim(); j != nil {
		t.Fatalf("the agent is at its limit of one turn, got %+v", j)
	}
	if a := f.agent(f.agentID); a.Status != "working" || a.RunningTasks != 1 || a.QueuedTasks != 1 {
		t.Fatalf("agent while working: %+v", a)
	}
	// Each room says what happens: the first works, the second waits and says why.
	_, data := c.do(http.MethodGet, "/tasks?search=First", nil)
	if !strings.Contains(string(data), `"roomDetail":"implementer is working"`) {
		t.Fatalf("detail of a working room: %s", data)
	}
	_, data = c.do(http.MethodGet, "/tasks?search=Second", nil)
	var second2 []taskView
	c.mustJSON(data, &second2)
	_, data = c.do(http.MethodGet, "/tasks/"+second2[0].ID+"/room", nil)
	if !strings.Contains(string(data), "its limit") {
		t.Fatalf("a queued turn must say why it waits: %s", data)
	}

	c.do(http.MethodPatch, "/agents/"+f.agentID, map[string]any{"maxConcurrentTasks": 2})
	second := f.mustClaim("turn")
	if second.Env["COTASK_TASK_IDENTIFIER"] != "ENG-2" {
		t.Fatalf("second turn: %v", second.Env)
	}
	if j := f.claim(); j != nil {
		t.Fatalf("no third job exists, got %+v", j)
	}
	f.complete(first, "", "s1")
	f.complete(second, "", "s2")
}

func TestArchiveCancelsJobsAndBlocksNewWork(t *testing.T) {
	f := newRoomFixture(t)
	c := f.c

	task := f.newTask("Archived under it", "Todo")
	f.complete(f.mustClaim("workspace"), `{"path":"/tmp/ws/ENG-1"}`, "")
	turn := f.mustClaim("turn")

	resp, data := c.do(http.MethodPost, "/agents/"+f.agentID+"/archive", nil)
	var archived agentView
	c.mustJSON(data, &archived)
	if resp.StatusCode != 200 || archived.Status != "archived" || archived.ArchivedAt == nil {
		t.Fatalf("archive: %d %s", resp.StatusCode, data)
	}
	_, data = c.do(http.MethodGet, "/daemon/tasks/"+turn.ID+"/status", nil)
	if !strings.Contains(string(data), "cancelled") {
		t.Fatalf("the running turn must be cancelled: %s", data)
	}
	// The run that waited for the turn asks for a person.
	if got := f.task(task.ID); got.RoomStatus != "needs_input" {
		t.Fatalf("room after archive: %+v", got)
	}

	_, data = c.do(http.MethodGet, "/agents", nil)
	if strings.Contains(string(data), f.agentID) {
		t.Fatalf("the list must hide an archived agent: %s", data)
	}
	_, data = c.do(http.MethodGet, "/agents?includeArchived=true", nil)
	if !strings.Contains(string(data), f.agentID) {
		t.Fatalf("includeArchived must show it: %s", data)
	}

	// A retry does not start a turn on an archived agent.
	c.do(http.MethodPost, "/tasks/"+task.ID+"/room/resolve", map[string]string{"action": "retry"})
	if j := f.claim(); j != nil {
		t.Fatalf("an archived agent must not get a job: %+v", j)
	}
	_, data = c.do(http.MethodGet, "/tasks/"+task.ID+"/room", nil)
	if !strings.Contains(string(data), "is archived") {
		t.Fatalf("the room must say why: %s", data)
	}

	c.do(http.MethodPost, "/agents/"+f.agentID+"/restore", nil)
	c.do(http.MethodPost, "/tasks/"+task.ID+"/room/resolve", map[string]string{"action": "retry"})
	f.mustClaim("turn")
}

func TestDaemonRestartFailsItsOrphanJobs(t *testing.T) {
	f := newRoomFixture(t)
	c := f.c

	f.newTask("Survives a restart", "Todo")
	f.complete(f.mustClaim("workspace"), `{"path":"/tmp/ws/ENG-1"}`, "")
	lost := f.mustClaim("turn")

	// The daemon restarts: it registers again and no longer runs the turn.
	c.do(http.MethodPost, "/daemon/register", map[string]any{
		"daemonId": "dmn-1", "deviceName": "Mac", "cliVersion": "0.0.1",
		"runtimes": []map[string]string{{"provider": "claude", "version": "1.0", "name": "claude"}},
	})
	_, data := c.do(http.MethodGet, "/daemon/tasks/"+lost.ID+"/status", nil)
	if !strings.Contains(string(data), "failed") {
		t.Fatalf("the orphan turn must fail: %s", data)
	}
	// The engine starts the turn again; the agent is free for it.
	again := f.mustClaim("turn")
	if again.ID == lost.ID || !strings.Contains(again.Prompt, "ended without the delivery") {
		t.Fatalf("the turn must run again: %+v", again)
	}
}

// A daemon that finds an agent CLI after its start adds the runtime. Its
// running jobs continue.
func TestDaemonAddRuntimesKeepsItsRunningJobs(t *testing.T) {
	f := newRoomFixture(t)
	c := f.c

	f.newTask("Keeps running", "Todo")
	f.complete(f.mustClaim("workspace"), `{"path":"/tmp/ws/ENG-1"}`, "")
	running := f.mustClaim("turn")

	resp, data := c.do(http.MethodPost, "/daemon/runtimes", map[string]any{
		"daemonId": "dmn-1", "deviceName": "Mac", "cliVersion": "0.0.1",
		"runtimes": []map[string]string{{"provider": "codex", "version": "0.9.0", "name": "Codex"}},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("add runtimes: %d %s", resp.StatusCode, data)
	}
	var reg struct {
		Runtimes []struct{ ID, Provider, Status string } `json:"runtimes"`
	}
	c.mustJSON(data, &reg)
	if len(reg.Runtimes) != 1 || reg.Runtimes[0].Provider != "codex" || reg.Runtimes[0].Status != "online" ||
		reg.Runtimes[0].ID == f.runtimeID {
		t.Fatalf("runtimes: %s", data)
	}

	_, data = c.do(http.MethodGet, "/daemon/tasks/"+running.ID+"/status", nil)
	if strings.Contains(string(data), "failed") {
		t.Fatalf("the running turn must continue: %s", data)
	}
	// The new runtime gets a default agent, as at registration.
	_, data = c.do(http.MethodGet, "/agents", nil)
	if !strings.Contains(string(data), reg.Runtimes[0].ID) {
		t.Fatalf("the new runtime must have an agent: %s", data)
	}
}

func TestAgentJobsAndUsage(t *testing.T) {
	f := newRoomFixture(t)
	c := f.c

	f.newTask("Counted", "Todo")
	f.complete(f.mustClaim("workspace"), `{"path":"/tmp/ws/ENG-1"}`, "")
	turn := f.mustClaim("turn")
	c.do(http.MethodPost, "/daemon/tasks/"+turn.ID+"/complete", map[string]any{
		"output": "", "sessionId": "s", "workDir": "/tmp/ws/ENG-1",
		"usage": []map[string]any{{"provider": "claude", "model": "opus", "inputTokens": 1200, "outputTokens": 300}},
	})

	_, data := c.do(http.MethodGet, "/agents/"+f.agentID+"/jobs", nil)
	var jobs []struct {
		ID, Kind, Status, Role, TaskIdentifier string
		InputTokens                            int
		Team                                   *struct{ ID, Slug string }
	}
	c.mustJSON(data, &jobs)
	// Newest first: the second turn that the engine queued, then the first.
	if len(jobs) != 2 || jobs[1].ID != turn.ID || jobs[1].Status != "completed" ||
		jobs[1].Role != "implementer" || jobs[1].TaskIdentifier != "ENG-1" || jobs[1].InputTokens != 1200 {
		t.Fatalf("jobs: %s", data)
	}
	// A job names the team of its task, for the link to its room.
	if tm := jobs[1].Team; tm == nil || tm.ID != c.team || tm.Slug == "" {
		t.Fatalf("the team of the job: %s", data)
	}

	_, data = c.do(http.MethodGet, "/agents/"+f.agentID+"/usage", nil)
	var usage struct{ Days, Turns, Completed, InputTokens, OutputTokens int }
	c.mustJSON(data, &usage)
	if usage.Days != 30 || usage.Turns != 2 || usage.Completed != 1 || usage.InputTokens != 1200 || usage.OutputTokens != 300 {
		t.Fatalf("usage: %s", data)
	}

	resp, data := c.do(http.MethodPost, "/agents/"+f.agentID+"/cancel-jobs", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("cancel jobs: %d %s", resp.StatusCode, data)
	}
	if a := f.agent(f.agentID); a.QueuedTasks != 0 || a.RunningTasks != 0 {
		t.Fatalf("after cancel: %+v", a)
	}
}
