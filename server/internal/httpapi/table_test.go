package httpapi_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// newTableFixture is a room fixture whose project has the standard state
// table, with the default agent as every handler and as the owner.
func newTableFixture(t *testing.T) *roomFixture {
	t.Helper()
	return newTableFixtureOn(t, newTestServer(t))
}

func newTableFixtureOn(t *testing.T, srv *httptest.Server) *roomFixture {
	t.Helper()
	f := newRoomFixtureOn(t, srv)
	resp, data := f.c.do(http.MethodPost, "/projects/"+f.projectID+"/table/install", map[string]string{"agentId": f.agentID})
	if resp.StatusCode != 200 {
		t.Fatalf("install the table: %d %s", resp.StatusCode, data)
	}
	return f
}

// asAgent returns a client that acts as the agent of a turn: the login of
// the person, with the token of the turn.
func (f *roomFixture) asAgent(j *claimedJob) *client {
	return &client{t: f.t, base: f.c.base, token: f.c.token, turn: j.Env["COTASK_TURN_TOKEN"]}
}

func (f *roomFixture) move(c *client, taskID, state string) (int, string) {
	f.t.Helper()
	resp, data := c.do(http.MethodPatch, "/tasks/"+taskID, map[string]string{"stateId": f.states[state]})
	return resp.StatusCode, string(data)
}

type roomView struct {
	Status, Detail string
	Owner          *struct {
		AgentName string
		Working   bool
		Ask       *struct{ Status, Text string }
	}
	Roles []struct{ Role, AgentName, Label string }
}

func (f *roomFixture) room(taskID string) roomView {
	f.t.Helper()
	_, data := f.c.do(http.MethodGet, "/tasks/"+taskID+"/room", nil)
	var r roomView
	f.c.mustJSON(data, &r)
	return r
}

func TestStandardTableIsInstalledOnce(t *testing.T) {
	f := newTableFixture(t)
	_, data := f.c.do(http.MethodGet, "/projects/"+f.projectID+"/states", nil)
	var states []struct {
		ID, Name, Handler             string
		AgentID, SkillID, NextStateID *string
	}
	f.c.mustJSON(data, &states)
	byName := map[string]int{}
	for i, s := range states {
		byName[s.Name] = i
	}
	todo, reviewed := states[byName["Todo"]], states[byName["Reviewed"]]
	if todo.Handler != "agent" || todo.AgentID == nil || *todo.AgentID != f.agentID || todo.NextStateID == nil || *todo.NextStateID != f.states["In Review"] {
		t.Fatalf("the line of Todo: %+v", todo)
	}
	if reviewed.Handler != "owner" || reviewed.AgentID != nil || reviewed.SkillID == nil {
		t.Fatalf("the line of Reviewed: %+v", reviewed)
	}
	if states[byName["Done"]].Handler != "" {
		t.Fatal("a done state has no handler")
	}
	// The table replaces the workflows of the library.
	_, data = f.c.do(http.MethodGet, "/projects/"+f.projectID+"/workflows", nil)
	if strings.TrimSpace(string(data)) != "[]" {
		t.Fatalf("the project must have no library workflow: %s", data)
	}
	_, data = f.c.do(http.MethodGet, "/projects/"+f.projectID, nil)
	var project struct {
		OwnerAgentID  *string
		OwnerMayMerge bool
	}
	f.c.mustJSON(data, &project)
	if project.OwnerAgentID == nil || *project.OwnerAgentID != f.agentID || !project.OwnerMayMerge {
		t.Fatalf("the owner of the project: %+v", project)
	}
}

func TestTableRunsATaskFromBacklogToDoneWithTheOwner(t *testing.T) {
	f := newTableFixture(t)
	c := f.c

	_, data := c.do(http.MethodPost, "/tasks", map[string]any{"title": "Export the board", "projectId": f.projectID})
	var created taskView
	c.mustJSON(data, &created)
	id := created.ID
	if created.State != "Backlog" || created.RoomStatus != "idle" {
		t.Fatalf("after create: %+v", created)
	}
	if j := f.claim(); j != nil {
		t.Fatalf("a task that nobody discusses costs no turn, got %+v", j)
	}

	// The person writes; the owner makes the request clear.
	c.do(http.MethodPost, "/tasks/"+id+"/room/messages", map[string]string{"text": "I need a CSV export of the board."})
	owner := f.mustClaim("turn")
	if !strings.Contains(owner.Prompt, "You are the owner") || !strings.Contains(owner.Prompt, "I need a CSV export of the board.") || owner.Env["COTASK_ROLE"] != "owner" {
		t.Fatalf("owner turn: %+v", owner)
	}
	if r := f.room(id); r.Status != "working" || r.Owner == nil || !r.Owner.Working {
		t.Fatalf("room during the owner turn: %+v", r)
	}
	agent := f.asAgent(owner)
	agent.do(http.MethodPatch, "/tasks/"+id, map[string]string{"description": "Goal: export.\nAC1: a CSV file with every task."})
	if code, body := f.move(agent, id, "Todo"); code != 200 {
		t.Fatalf("the owner moves the task: %d %s", code, body)
	}
	if code, body := f.deliver(owner, "handled", "The spec is saved and the work started."); code != 200 {
		t.Fatalf("owner reply: %d %s", code, body)
	}
	f.complete(owner, "", "sess-owner")

	// The handler of Todo builds.
	if got := f.task(id); got.State != "In Progress" || got.RoomStatus != "working" {
		t.Fatalf("after the move to Todo: %+v", got)
	}
	ws := f.mustClaim("workspace")
	f.complete(ws, `{"path":"/tmp/ws/ENG-1"}`, "")
	build := f.mustClaim("turn")
	for _, want := range []string{"AC1: a CSV file", "## Your instructions (Implement)", "cotask deliver --verdict <done|blocked>"} {
		if !strings.Contains(build.Prompt, want) {
			t.Fatalf("the build prompt needs %q:\n%s", want, build.Prompt)
		}
	}
	f.deliver(build, "done", "## Changes\nAdded the export. PR https://example.test/pr/1\n")
	f.complete(build, "", "sess-agent")

	// The handler of In Review sends it back once.
	review := f.mustClaim("turn")
	if !strings.Contains(review.Prompt, "## Your instructions (Review)") || !strings.Contains(review.Prompt, "<done|changes|blocked>") {
		t.Fatalf("review prompt:\n%s", review.Prompt)
	}
	f.deliver(review, "changes", "## Standards\n1. No test for an empty board.\n")
	f.complete(review, "", "sess-agent")
	if got := f.task(id); got.State != "In Progress" {
		t.Fatalf("after the review with changes: %+v", got)
	}
	fix := f.mustClaim("turn")
	if !strings.Contains(fix.Prompt, "No test for an empty board.") || fix.PriorSessionID != "sess-agent" {
		t.Fatalf("fix turn: %+v", fix)
	}
	f.deliver(fix, "done", "## Changes\nAdded the test.\n")
	f.complete(fix, "", "sess-agent")
	again := f.mustClaim("turn")
	f.deliver(again, "done", "## Standards\nNone.\n")
	f.complete(again, "", "sess-agent")

	// The owner accepts in Reviewed.
	if got := f.task(id); got.State != "Reviewed" || got.RoomStatus != "working" {
		t.Fatalf("in Reviewed: %+v", got)
	}
	accept := f.mustClaim("turn")
	if accept.Env["COTASK_ROLE"] != "owner" || accept.PriorSessionID != "sess-owner" || !strings.Contains(accept.Prompt, "(Accept)") {
		t.Fatalf("acceptance turn: %+v", accept)
	}
	if strings.Contains(accept.Prompt, "You are the owner") {
		t.Fatal("a continued session does not get the introduction again")
	}
	if code, body := f.move(f.asAgent(accept), id, "Merging"); code != 200 {
		t.Fatalf("the owner approves: %d %s", code, body)
	}
	f.deliver(accept, "handled", "Approved.")
	f.complete(accept, "", "sess-owner")

	land := f.mustClaim("turn")
	if !strings.Contains(land.Prompt, "## Your instructions (Land)") {
		t.Fatalf("land prompt:\n%s", land.Prompt)
	}
	f.deliver(land, "done", "## Merge\nMerged PR 1.\n")
	f.complete(land, "", "sess-agent")
	if got := f.task(id); got.State != "Done" || got.RoomStatus != "done" {
		t.Fatalf("at the end: %+v", got)
	}
	if cleanup := f.mustClaim("workspace"); cleanup.Workspace.Op != "cleanup" {
		t.Fatalf("cleanup job: %+v", cleanup.Workspace)
	}

	// The timeline names who moved the task.
	_, data = c.do(http.MethodGet, "/tasks/"+id+"/room/events", nil)
	var events []struct {
		Type    string
		Payload struct{ By, To, Text string }
	}
	c.mustJSON(data, &events)
	movedBy := map[string]string{}
	ownerSpoke := false
	for _, ev := range events {
		if ev.Type == "state_changed" && ev.Payload.To != "" {
			movedBy[ev.Payload.To] = ev.Payload.By
		}
		if ev.Type == "message" && ev.Payload.By == "owner" && ev.Payload.Text == "Approved." {
			ownerSpoke = true
		}
	}
	if movedBy["Todo"] != "owner" || movedBy["Merging"] != "owner" || movedBy["In Review"] != "workflow" || !ownerSpoke {
		t.Fatalf("who moved the task: %v, owner message: %v", movedBy, ownerSpoke)
	}
}

func TestProjectCanKeepTheApprovalForThePerson(t *testing.T) {
	f := newTableFixture(t)
	c := f.c
	if resp, data := c.do(http.MethodPatch, "/projects/"+f.projectID, map[string]any{"ownerMayMerge": false}); resp.StatusCode != 200 {
		t.Fatalf("update the project: %d %s", resp.StatusCode, data)
	}
	_, data := c.do(http.MethodPost, "/tasks", map[string]any{"title": "Export", "projectId": f.projectID, "stateId": f.states["Reviewed"]})
	var created taskView
	c.mustJSON(data, &created)
	c.do(http.MethodPost, "/tasks/"+created.ID+"/room/messages", map[string]string{"text": "Please accept this."})

	owner := f.mustClaim("turn")
	if !strings.Contains(owner.Prompt, "only the person moves a task out of a state that you handle") {
		t.Fatalf("the owner must know the rule:\n%s", owner.Prompt)
	}
	if code, body := f.move(f.asAgent(owner), created.ID, "Merging"); code != http.StatusForbidden {
		t.Fatalf("the owner must not approve: %d %s", code, body)
	}
	f.deliver(owner, "escalate", "The work is ready. Please approve the merge.")
	f.complete(owner, "", "sess-owner")
	r := f.room(created.ID)
	if r.Status != "needs_input" || r.Owner == nil || r.Owner.Ask == nil || r.Owner.Ask.Status != "escalate" {
		t.Fatalf("room after the escalation: %+v", r)
	}
	// The person can.
	if code, body := f.move(c, created.ID, "Merging"); code != 200 {
		t.Fatalf("the person approves: %d %s", code, body)
	}
}

func TestSubtaskOfTheOwnerTellsTheParentWhenItIsDone(t *testing.T) {
	f := newTableFixture(t)
	c := f.c
	_, data := c.do(http.MethodPost, "/tasks", map[string]any{"title": "Export", "projectId": f.projectID})
	var parent taskView
	c.mustJSON(data, &parent)
	c.do(http.MethodPost, "/tasks/"+parent.ID+"/room/messages", map[string]string{"text": "Split this."})
	owner := f.mustClaim("turn")

	resp, data := f.asAgent(owner).do(http.MethodPost, "/tasks", map[string]any{"title": "Export header", "parentId": parent.Identifier})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create the sub-task: %d %s", resp.StatusCode, data)
	}
	var child struct {
		ID, Identifier string
		ParentID       *string
		ProjectID      *string
	}
	c.mustJSON(data, &child)
	if child.ParentID == nil || *child.ParentID != parent.ID || child.ProjectID == nil || *child.ProjectID != f.projectID {
		t.Fatalf("the sub-task: %+v", child)
	}
	f.deliver(owner, "handled", "I split the task.")
	f.complete(owner, "", "sess-owner")

	_, data = c.do(http.MethodGet, "/tasks?parentId="+parent.ID, nil)
	var children []struct{ Identifier string }
	c.mustJSON(data, &children)
	if len(children) != 1 || children[0].Identifier != child.Identifier {
		t.Fatalf("the sub-tasks of the parent: %s", data)
	}

	// The person finishes the sub-task: the owner of the parent wakes.
	if code, body := f.move(c, child.ID, "Done"); code != 200 {
		t.Fatalf("finish the sub-task: %d %s", code, body)
	}
	wake := f.mustClaim("turn")
	if wake.Env["COTASK_TASK_IDENTIFIER"] != parent.Identifier || !strings.Contains(wake.Prompt, child.Identifier) || !strings.Contains(wake.Prompt, "is now <<COTASK_TEXT_") || !strings.Contains(wake.Prompt, "\nDone\n") {
		t.Fatalf("the owner of the parent must wake:\n%s", wake.Prompt)
	}
}

func TestSkillsAndStateLineRules(t *testing.T) {
	f := newTableFixture(t)
	c := f.c

	_, data := c.do(http.MethodGet, "/skills", nil)
	var list []struct {
		ID, Slug, Name string
		Builtin        bool
	}
	c.mustJSON(data, &list)
	bySlug := map[string]string{}
	for _, sk := range list {
		bySlug[sk.Slug] = sk.ID
	}
	for _, slug := range []string{"implement", "review", "land", "clarify", "accept", "owner"} {
		if bySlug[slug] == "" {
			t.Fatalf("the skill %s is missing: %s", slug, data)
		}
	}

	resp, data := c.do(http.MethodPost, "/skills", map[string]string{"name": "Security review", "content": "Look for injection."})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create a skill: %d %s", resp.StatusCode, data)
	}
	var sk struct{ ID, Slug string }
	c.mustJSON(data, &sk)
	if sk.Slug != "security-review" {
		t.Fatalf("slug: %s", sk.Slug)
	}
	if resp, _ := c.do(http.MethodPost, "/skills", map[string]string{"name": "security review"}); resp.StatusCode != http.StatusConflict {
		t.Fatalf("a second skill with the name: %d", resp.StatusCode)
	}
	if resp, _ := c.do(http.MethodPatch, "/skills/"+sk.ID, map[string]string{"content": "Look for injection and secrets."}); resp.StatusCode != 200 {
		t.Fatalf("edit a skill: %d", resp.StatusCode)
	}

	review := f.states["In Review"]
	patch := func(body map[string]any) int {
		resp, _ := c.do(http.MethodPatch, "/states/"+review, body)
		return resp.StatusCode
	}
	if code := patch(map[string]any{"skillId": sk.ID}); code != 200 {
		t.Fatalf("use the skill in a state: %d", code)
	}
	if resp, _ := c.do(http.MethodDelete, "/skills/"+sk.ID, nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("delete a skill that a state uses: %d", resp.StatusCode)
	}
	if resp, _ := c.do(http.MethodDelete, "/skills/"+bySlug["owner"], nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("delete a built-in skill: %d", resp.StatusCode)
	}
	for name, body := range map[string]map[string]any{
		"an agent handler without an agent": {"agentId": ""},
		"an unknown handler":                {"handler": "robot"},
		"a state that goes to itself":       {"nextStateId": review},
		"a next state of another project":   {"nextStateId": "nope"},
		"an unknown skill":                  {"skillId": "nope"},
	} {
		if code := patch(body); code != http.StatusBadRequest {
			t.Fatalf("%s: %d", name, code)
		}
	}
	if resp, _ := c.do(http.MethodPatch, "/states/"+f.states["Done"], map[string]any{"handler": "owner", "skillId": sk.ID}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("a handler on a done state: %d", resp.StatusCode)
	}
	// A state without a handler is a gate for a person.
	if code := patch(map[string]any{"handler": ""}); code != 200 {
		t.Fatalf("remove the handler: %d", code)
	}
	if resp, _ := c.do(http.MethodDelete, "/skills/"+sk.ID, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete a skill that no state uses: %d", resp.StatusCode)
	}
}

func TestOwnerAnswersWhileAHandlerOfTheSameAgentWorks(t *testing.T) {
	f := newTableFixture(t)
	c := f.c
	_, data := c.do(http.MethodPost, "/tasks", map[string]any{"title": "Export", "projectId": f.projectID, "stateId": f.states["Todo"]})
	var task taskView
	c.mustJSON(data, &task)
	f.complete(f.mustClaim("workspace"), `{"path":"/tmp/ws/ENG-1"}`, "")
	build := f.mustClaim("turn") // the handler runs; the agent has a limit of one turn

	c.do(http.MethodPost, "/tasks/"+task.ID+"/room/messages", map[string]string{"text": "Use a semicolon as the separator."})
	owner := f.mustClaim("turn")
	if owner.Env["COTASK_ROLE"] != "owner" || !strings.Contains(owner.Prompt, "semicolon") {
		t.Fatalf("the owner must run beside the handler: %+v", owner)
	}
	f.deliver(owner, "handled", "I told the implementer.")
	f.complete(owner, "", "sess-owner")

	// A second handler turn still waits for the limit of the agent.
	_, data = c.do(http.MethodPost, "/tasks", map[string]any{"title": "Second", "projectId": f.projectID, "stateId": f.states["Todo"]})
	f.complete(f.mustClaim("workspace"), `{"path":"/tmp/ws/ENG-2"}`, "")
	if j := f.claim(); j != nil {
		t.Fatalf("the agent has a limit of one handler turn, got %+v", j)
	}
	f.deliver(build, "done", "## Changes\nDone.\n")
	f.complete(build, "", "sess")
}
