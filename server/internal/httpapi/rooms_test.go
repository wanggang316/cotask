package httpapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gump/cotask/server/internal/models"
)

// roomFixture is a server with one user, one daemon with a claude runtime,
// and a project that has the template workflows with every role bound to the
// default agent.
type roomFixture struct {
	t         *testing.T
	c         *client
	projectID string
	runtimeID string
	agentID   string
	states    map[string]string // name -> id
}

func newRoomFixture(t *testing.T) *roomFixture {
	t.Helper()
	return newRoomFixtureOn(t, newTestServer(t))
}

func newRoomFixtureOn(t *testing.T, srv *httptest.Server) *roomFixture {
	t.Helper()
	c := &client{t: t, base: srv.URL + "/api"}
	f := &roomFixture{t: t, c: c}

	_, data := c.do(http.MethodPost, "/auth/register", map[string]string{
		"email": "g@example.com", "password": "secret123", "name": "Gump",
	})
	var auth struct{ Token string }
	c.mustJSON(data, &auth)
	c.token = auth.Token
	c.useFirstTeam()

	_, data = c.do(http.MethodPost, "/daemon/register", map[string]any{
		"daemonId": "dmn-1", "deviceName": "Mac", "cliVersion": "0.0.1",
		"runtimes": []map[string]string{{"provider": "claude", "version": "1.0", "name": "claude"}},
	})
	var reg struct {
		Runtimes []struct{ ID string } `json:"runtimes"`
	}
	c.mustJSON(data, &reg)
	f.runtimeID = reg.Runtimes[0].ID

	_, data = c.do(http.MethodGet, "/agents", nil)
	var agents []struct{ ID string }
	c.mustJSON(data, &agents)
	f.agentID = agents[0].ID

	_, data = c.do(http.MethodPost, "/projects", map[string]string{"name": "Engineering", "key": "ENG"})
	var project struct{ ID string }
	c.mustJSON(data, &project)
	f.projectID = project.ID

	resp, data := c.do(http.MethodPost, "/projects/"+f.projectID+"/workflows/install-templates", map[string]string{"agentId": f.agentID})
	if resp.StatusCode != 200 {
		t.Fatalf("install templates: %d %s", resp.StatusCode, data)
	}
	f.loadStates()
	return f
}

func (f *roomFixture) loadStates() {
	f.t.Helper()
	_, data := f.c.do(http.MethodGet, "/projects/"+f.projectID+"/states", nil)
	var states []struct{ ID, Name, Category string }
	f.c.mustJSON(data, &states)
	f.states = map[string]string{}
	var names []string
	for _, s := range states {
		f.states[s.Name] = s.ID
		names = append(names, s.Name)
	}
	want := "Backlog,Todo,In Progress,In Review,Reviewed,Merging,Done,Canceled"
	if got := strings.Join(names, ","); got != want {
		f.t.Fatalf("states in board order:\n got %s\nwant %s", got, want)
	}
}

type taskView struct {
	ID, Identifier, Status, State, RoomStatus, RoomDetail string
	StateID                                               *string
}

func (f *roomFixture) task(id string) taskView {
	f.t.Helper()
	_, data := f.c.do(http.MethodGet, "/tasks/"+id, nil)
	var t taskView
	f.c.mustJSON(data, &t)
	return t
}

type claimedJob struct {
	ID, Kind, Role, Prompt, WorkDir, PriorSessionID, Script, DeadlineAt, ScanMode string
	AcceptsInput, ReadOnly, Scratch, IsPrecheck                                   bool
	TimeoutSec                                                                    int
	Env                                                                           map[string]string
	ProjectResources                                                              []models.WorkspaceResource
	Workspace                                                                     *struct {
		Op, Name, TaskID, StorageKey, Root, URL, Base, Path, Branch, ExecutionMode string
		SparsePaths                                                                []string
		Resources                                                                  []models.WorkspaceResource
	}
}

// claim takes the next job as the daemon does. It returns nil when the queue
// is empty.
func (f *roomFixture) claim() *claimedJob {
	f.t.Helper()
	resp, data := f.c.do(http.MethodPost, "/daemon/runtimes/"+f.runtimeID+"/tasks/claim", nil)
	if resp.StatusCode != 200 {
		f.t.Fatalf("claim: %d %s", resp.StatusCode, data)
	}
	var out struct {
		Task *claimedJob `json:"task"`
	}
	f.c.mustJSON(data, &out)
	return out.Task
}

func (f *roomFixture) mustClaim(kind string) *claimedJob {
	f.t.Helper()
	j := f.claim()
	if j == nil || j.Kind != kind {
		f.t.Fatalf("want a %s job, got %+v", kind, j)
	}
	return j
}

func (f *roomFixture) complete(j *claimedJob, output, sessionID string) {
	f.t.Helper()
	if j != nil && j.Kind == "workspace" && j.Workspace != nil && j.Workspace.Op == "provision" && j.Workspace.StorageKey != "" {
		var obj map[string]any
		if json.Unmarshal([]byte(output), &obj) == nil {
			if _, has := obj["storageKey"]; !has {
				obj["storageKey"] = j.Workspace.StorageKey
				if b, err := json.Marshal(obj); err == nil {
					output = string(b)
				}
			}
		}
	}
	resp, data := f.c.do(http.MethodPost, "/daemon/tasks/"+j.ID+"/complete", map[string]any{
		"output": output, "sessionId": sessionID, "workDir": j.WorkDir, "usage": []any{},
	})
	if resp.StatusCode != http.StatusNoContent {
		f.t.Fatalf("complete: %d %s", resp.StatusCode, data)
	}
}

// deliver posts a delivery with the turn token of the job, as `cotask
// deliver` does inside the agent's process.
func (f *roomFixture) deliver(j *claimedJob, verdict, body string) (int, string) {
	f.t.Helper()
	agent := &client{t: f.t, base: f.c.base, token: j.Env["COTASK_TURN_TOKEN"]}
	resp, data := agent.do(http.MethodPost, "/deliver", map[string]string{"verdict": verdict, "body": body})
	return resp.StatusCode, string(data)
}

const testHandoff = "## PR\nhttps://example.test/pr/1\n## Verification\ngo test ok.\n## Adjacent issues\nNone.\n"

func TestRoomRunsATaskFromTodoToDone(t *testing.T) {
	f := newRoomFixture(t)
	c := f.c

	resp, data := c.do(http.MethodPost, "/tasks", map[string]any{
		"title": "Add CSV export", "description": "Export the list as CSV.", "projectId": f.projectID, "stateId": f.states["Todo"],
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create task: %d %s", resp.StatusCode, data)
	}
	var created taskView
	c.mustJSON(data, &created)
	// implement starts at once and moves the task.
	if created.State != "In Progress" || created.Status != "in_progress" || created.RoomStatus != "working" {
		t.Fatalf("after create: %+v", created)
	}
	id := created.ID

	ws := f.mustClaim("workspace")
	if ws.Workspace == nil || ws.Workspace.Op != "provision" || ws.Workspace.Name != "ENG-1" || ws.Workspace.Root != "" {
		t.Fatalf("workspace job: %+v", ws.Workspace)
	}
	f.complete(ws, `{"path":"/tmp/ws/ENG-1"}`, "")

	turn := f.mustClaim("turn")
	if turn.WorkDir != "/tmp/ws/ENG-1" || !strings.Contains(turn.Prompt, "Export the list as CSV.") || !strings.Contains(turn.Prompt, "cotask deliver --verdict <done|blocked>") {
		t.Fatalf("implement turn: %+v", turn)
	}
	if turn.Env["COTASK_TASK_IDENTIFIER"] != "ENG-1" || turn.Env["COTASK_TURN_TOKEN"] == "" {
		t.Fatalf("turn env: %v", turn.Env)
	}
	// The turn runs in the team of its task, so that a cotask command of the
	// agent acts in that team.
	var team teamView
	_, data = c.do(http.MethodGet, "/teams/"+c.team, nil)
	c.mustJSON(data, &team)
	if team.Slug == "" || turn.Env["COTASK_TEAM"] != team.Slug || ws.Env["COTASK_TEAM"] != team.Slug {
		t.Fatalf("COTASK_TEAM of the jobs: turn %q, workspace %q, team %q", turn.Env["COTASK_TEAM"], ws.Env["COTASK_TEAM"], team.Slug)
	}

	// A user token is not a turn token, and a turn token is not a user token.
	if resp, _ := c.do(http.MethodPost, "/deliver", map[string]string{"verdict": "done", "body": testHandoff}); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("deliver with a user token: %d", resp.StatusCode)
	}
	asAgent := &client{t: t, base: c.base, token: turn.Env["COTASK_TURN_TOKEN"]}
	if resp, _ := asAgent.do(http.MethodGet, "/tasks", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a turn token must not open the API: %d", resp.StatusCode)
	}

	// The detail of a turn lists every entry, the first one included, also
	// when an older daemon numbered it 0.
	c.do(http.MethodPost, "/daemon/tasks/"+turn.ID+"/messages", map[string]any{
		"messages": []map[string]any{{"seq": 0, "type": "text", "content": "Reading the task."}, {"seq": 1, "type": "text", "content": "Done."}},
	})
	_, data = c.do(http.MethodGet, "/tasks/"+turn.ID+"/messages", nil)
	var timeline []struct{ Seq int }
	c.mustJSON(data, &timeline)
	if len(timeline) != 2 {
		t.Fatalf("turn timeline: %s", data)
	}

	if code, body := f.deliver(turn, "done", testHandoff); code != 200 {
		t.Fatalf("deliver: %d %s", code, body)
	}
	f.complete(turn, "done", "sess-impl")
	if got := f.task(id); got.State != "In Review" {
		t.Fatalf("after handoff: %+v", got)
	}

	review := f.mustClaim("turn")
	if review.PriorSessionID != "" || !strings.Contains(review.Prompt, "You are an unattended reviewer") {
		t.Fatalf("review turn: %+v", review)
	}
	if code, body := f.deliver(review, "clean", "## Standards\nNone.\n## Spec\nAC1 met.\n"); code != 200 {
		t.Fatalf("deliver review: %d %s", code, body)
	}
	f.complete(review, "", "sess-review")

	// Reviewed is a gate: no workflow, the room waits for the person.
	got := f.task(id)
	if got.State != "Reviewed" || got.RoomStatus != "needs_input" {
		t.Fatalf("at the gate: %+v", got)
	}
	if j := f.claim(); j != nil {
		t.Fatalf("no job may be queued at the gate, got %+v", j)
	}

	_, data = c.do(http.MethodGet, "/tasks/"+id+"/room", nil)
	var room struct {
		Status string
		Run    *struct{ ID string }
		Roles  []struct{ Role, AgentID, AgentName string }
	}
	c.mustJSON(data, &room)
	if room.Status != "needs_input" || room.Run != nil || len(room.Roles) != 4 || room.Roles[0].AgentName == "" {
		t.Fatalf("room: %s", data)
	}

	_, data = c.do(http.MethodGet, "/tasks/"+id+"/room/events", nil)
	var events []struct {
		Seq  int64
		Type string
	}
	c.mustJSON(data, &events)
	var types []string
	for i, ev := range events {
		if ev.Seq != int64(i+1) {
			t.Fatalf("event seq must be dense: %s", data)
		}
		types = append(types, ev.Type)
	}
	joined := strings.Join(types, " ")
	for _, want := range []string{"run_started", "state_changed", "workspace", "turn_started", "delivery", "run_finished"} {
		if !strings.Contains(joined, want) {
			t.Errorf("timeline misses %s: %s", want, joined)
		}
	}

	// The person approves: Merging starts the merge workflow.
	resp, data = c.do(http.MethodPatch, "/tasks/"+id, map[string]any{"stateId": f.states["Merging"]})
	if resp.StatusCode != 200 {
		t.Fatalf("move to Merging: %d %s", resp.StatusCode, data)
	}
	merge := f.mustClaim("turn")
	if !strings.Contains(merge.Prompt, "You land the change") {
		t.Fatalf("merge turn: %s", merge.Prompt)
	}
	if code, body := f.deliver(merge, "merged", "## PR\nhttps://example.test/pr/1\n## Merge\nMerged with rebase.\n"); code != 200 {
		t.Fatalf("deliver land: %d %s", code, body)
	}
	f.complete(merge, "", "sess-merge")

	got = f.task(id)
	if got.State != "Done" || got.Status != "done" || got.RoomStatus != "done" {
		t.Fatalf("after merge: %+v", got)
	}
	cleanup := f.mustClaim("workspace")
	if cleanup.Workspace.Op != "cleanup" || cleanup.Workspace.Path != "/tmp/ws/ENG-1" {
		t.Fatalf("cleanup job: %+v", cleanup.Workspace)
	}
}

func TestRoomMessageStartsTheDraftDispatcher(t *testing.T) {
	f := newRoomFixture(t)
	c := f.c

	_, data := c.do(http.MethodPost, "/tasks", map[string]any{"title": "Bulk edit priority", "projectId": f.projectID})
	var task taskView
	c.mustJSON(data, &task)
	if task.State != "Backlog" || task.RoomStatus != "idle" {
		t.Fatalf("a new backlog task: %+v", task)
	}
	if j := f.claim(); j != nil {
		t.Fatalf("a backlog task that nobody discusses must not start an agent: %+v", j)
	}

	resp, data := c.do(http.MethodPost, "/tasks/"+task.ID+"/room/messages", map[string]string{"text": "Select several issues and set the priority."})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("post message: %d %s", resp.StatusCode, data)
	}
	f.complete(f.mustClaim("workspace"), `{"path":"/tmp/ws/ENG-1"}`, "")
	turn := f.mustClaim("turn")
	if !strings.Contains(turn.Prompt, "Select several issues and set the priority.") {
		t.Fatalf("dispatcher prompt: %s", turn.Prompt)
	}
	if code, body := f.deliver(turn, "question", "List view only, or the board too?"); code != 200 {
		t.Fatalf("deliver: %d %s", code, body)
	}
	f.complete(turn, "", "sess-dispatch")
	if got := f.task(task.ID); got.RoomStatus != "needs_input" {
		t.Fatalf("after a question: %+v", got)
	}

	// The person moves the task to Todo: draft is interrupted, implement starts.
	c.do(http.MethodPatch, "/tasks/"+task.ID, map[string]any{"stateId": f.states["Todo"]})
	impl := f.mustClaim("turn")
	if !strings.Contains(impl.Prompt, "You are an unattended coding agent") || impl.PriorSessionID != "" {
		t.Fatalf("implement turn after draft: %+v", impl)
	}
}

func TestIncompleteDeliveryAndResolve(t *testing.T) {
	f := newRoomFixture(t)
	c := f.c
	_, data := c.do(http.MethodPost, "/tasks", map[string]any{"title": "T", "projectId": f.projectID, "stateId": f.states["Todo"]})
	var task taskView
	c.mustJSON(data, &task)
	f.complete(f.mustClaim("workspace"), `{"path":"/tmp/ws/ENG-1"}`, "")
	turn := f.mustClaim("turn")

	if code, _ := f.deliver(turn, "done", "## Changes\nOnly this.\n"); code != 200 {
		t.Fatalf("an incomplete delivery is recorded, not refused: %d", code)
	}
	_, data = c.do(http.MethodGet, "/tasks/"+task.ID+"/room", nil)
	var room struct {
		Run *struct {
			Status    string
			Attention *struct {
				Kind     string
				Actions  []string
				Verdicts []string
			}
		}
	}
	c.mustJSON(data, &room)
	if room.Run == nil || room.Run.Attention == nil || room.Run.Attention.Kind != "incomplete_delivery" ||
		strings.Join(room.Run.Attention.Actions, ",") != "accept,retry,skip,cancel" ||
		strings.Join(room.Run.Attention.Verdicts, ",") != "done,blocked" {
		t.Fatalf("room attention: %s", data)
	}

	if resp, _ := c.do(http.MethodPost, "/tasks/"+task.ID+"/room/resolve", map[string]string{"action": "explode"}); resp.StatusCode != http.StatusConflict {
		t.Fatalf("unknown action: %d", resp.StatusCode)
	}
	resp, data := c.do(http.MethodPost, "/tasks/"+task.ID+"/room/resolve", map[string]string{"action": "accept"})
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("accept: %d %s", resp.StatusCode, data)
	}
	if got := f.task(task.ID); got.State != "In Review" {
		t.Fatalf("after accept: %+v", got)
	}
}

func TestStateRules(t *testing.T) {
	f := newRoomFixture(t)
	c := f.c

	// A client that knows only status moves the task to the first state of
	// that category.
	_, data := c.do(http.MethodPost, "/tasks", map[string]any{"title": "Legacy", "projectId": f.projectID, "status": "backlog"})
	var task taskView
	c.mustJSON(data, &task)
	c.do(http.MethodPatch, "/tasks/"+task.ID, map[string]any{"stateId": f.states["Reviewed"]})
	if got := f.task(task.ID); got.State != "Reviewed" || got.Status != "in_progress" {
		t.Fatalf("explicit state: %+v", got)
	}
	// Reviewed already has the category in_progress: the state stays.
	c.do(http.MethodPatch, "/tasks/"+task.ID, map[string]any{"status": "in_progress"})
	if got := f.task(task.ID); got.State != "Reviewed" {
		t.Fatalf("a status of the same category must keep the state: %+v", got)
	}
	c.do(http.MethodPatch, "/tasks/"+task.ID, map[string]any{"status": "canceled", "force": true, "closeReason": "test legacy status"})
	if got := f.task(task.ID); got.State != "Canceled" || got.Status != "canceled" {
		t.Fatalf("legacy status: %+v", got)
	}

	// A state of another project is refused.
	_, data = c.do(http.MethodPost, "/projects", map[string]string{"name": "Ops", "key": "OPS"})
	var other struct{ ID string }
	c.mustJSON(data, &other)
	_, data = c.do(http.MethodGet, "/projects/"+other.ID+"/states", nil)
	var otherStates []struct{ ID, Name string }
	c.mustJSON(data, &otherStates)
	if len(otherStates) != 5 {
		t.Fatalf("a new project has five states: %s", data)
	}
	if resp, _ := c.do(http.MethodPatch, "/tasks/"+task.ID, map[string]any{"stateId": otherStates[0].ID}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("foreign state: %d", resp.StatusCode)
	}
	// Moving the task to the other project keeps the state by name.
	c.do(http.MethodPatch, "/tasks/"+task.ID, map[string]any{"projectId": other.ID})
	if got := f.task(task.ID); got.State != "Canceled" || got.StateID == nil || *got.StateID == f.states["Canceled"] {
		t.Fatalf("after a project change: %+v", got)
	}

	// A state that an enabled workflow names keeps its name and stays.
	if resp, data := c.do(http.MethodPatch, "/states/"+f.states["In Review"], map[string]any{"name": "Review"}); resp.StatusCode != http.StatusConflict || !strings.Contains(string(data), "implement") {
		t.Fatalf("rename of a workflow state: %d %s", resp.StatusCode, data)
	}
	if resp, _ := c.do(http.MethodDelete, "/states/"+f.states["Merging"], nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("delete of a workflow state: %d", resp.StatusCode)
	}
	if resp, _ := c.do(http.MethodPatch, "/states/"+f.states["In Review"], map[string]any{"position": 3.5}); resp.StatusCode != 200 {
		t.Fatalf("a move of a workflow state is fine: %d", resp.StatusCode)
	}

	// States: create, rename, refuse to delete one that is in use.
	resp, data := c.do(http.MethodPost, "/projects/"+f.projectID+"/states", map[string]any{"name": "QA", "category": "in_progress"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create state: %d %s", resp.StatusCode, data)
	}
	var qa struct{ ID string }
	c.mustJSON(data, &qa)
	if resp, _ := c.do(http.MethodPost, "/projects/"+f.projectID+"/states", map[string]any{"name": "qa", "category": "todo"}); resp.StatusCode != http.StatusConflict {
		t.Fatalf("duplicate state name: %d", resp.StatusCode)
	}
	_, data = c.do(http.MethodPost, "/tasks", map[string]any{"title": "In QA", "projectId": f.projectID, "stateId": qa.ID})
	var inQA taskView
	c.mustJSON(data, &inQA)
	if resp, _ := c.do(http.MethodDelete, "/states/"+qa.ID, nil); resp.StatusCode != http.StatusConflict {
		t.Fatalf("delete a state with tasks: %d", resp.StatusCode)
	}
	// A change of category changes the status of its tasks.
	c.do(http.MethodPatch, "/states/"+qa.ID, map[string]any{"category": "done"})
	if got := f.task(inQA.ID); got.Status != "done" {
		t.Fatalf("category change: %+v", got)
	}
}

func TestWorkflowValidationAndBindingRules(t *testing.T) {
	f := newRoomFixture(t)
	c := f.c

	_, data := c.do(http.MethodPost, "/workflows/validate", map[string]any{
		"yaml": "name: x\non: {states: [Todo]}\nsteps:\n  - {launch: ghost, prompt: hi}\n",
	})
	var res struct {
		Valid  bool
		Issues []struct{ Code string }
	}
	c.mustJSON(data, &res)
	if res.Valid || len(res.Issues) == 0 || res.Issues[0].Code != "ROLE_UNKNOWN" {
		t.Fatalf("validate: %s", data)
	}

	// A second workflow on Todo conflicts with implement.
	yaml := "name: hotfix\non: {states: [Todo]}\nsteps:\n  - {note: hi}\n"
	resp, data := c.do(http.MethodPost, "/workflows", map[string]any{"slug": "hotfix", "yaml": yaml})
	if resp.StatusCode != 200 {
		t.Fatalf("save workflow: %d %s", resp.StatusCode, data)
	}
	var wf struct {
		ID      string
		Version int
	}
	c.mustJSON(data, &wf)
	if wf.Version != 1 {
		t.Fatalf("first version: %s", data)
	}
	if resp, _ := c.do(http.MethodPost, "/projects/"+f.projectID+"/workflows/"+wf.ID, map[string]any{}); resp.StatusCode != http.StatusConflict {
		t.Fatalf("two workflows on one state: %d", resp.StatusCode)
	}

	// The same content is not a new version; a change is.
	_, data = c.do(http.MethodPost, "/workflows/"+wf.ID, map[string]any{"yaml": yaml})
	c.mustJSON(data, &wf)
	if wf.Version != 1 {
		t.Fatalf("same content must keep the version: %s", data)
	}
	_, data = c.do(http.MethodPost, "/workflows/"+wf.ID, map[string]any{"yaml": strings.Replace(yaml, "[Todo]", "[Nowhere]", 1)})
	c.mustJSON(data, &wf)
	if wf.Version != 2 {
		t.Fatalf("changed content must add a version: %s", data)
	}
	// Nowhere is not a state of the project.
	if resp, _ := c.do(http.MethodPost, "/projects/"+f.projectID+"/workflows/"+wf.ID, map[string]any{}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown trigger state: %d", resp.StatusCode)
	}
	// An invalid definition is refused with its issues.
	if resp, _ := c.do(http.MethodPost, "/workflows", map[string]any{"slug": "bad", "yaml": "name: bad\nsteps: []\n"}); resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("invalid workflow: %d", resp.StatusCode)
	}
}

func TestWorkerQuestionWithoutOwnerExposesPendingQuestionsAndNotifies(t *testing.T) {
	f := newRoomFixture(t)
	c := f.c

	resp, data := c.do(http.MethodPost, "/tasks", map[string]any{
		"title": "CSV quoting", "description": "Export rows.", "projectId": f.projectID, "stateId": f.states["Todo"],
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create task: %d %s", resp.StatusCode, data)
	}
	var created taskView
	c.mustJSON(data, &created)
	f.complete(f.mustClaim("workspace"), `{"path":"/tmp/ws/ENG-1"}`, "")

	turn := f.mustClaim("turn")
	if code, body := f.deliver(turn, "question", "Should empty fields be quoted?"); code != http.StatusOK {
		t.Fatalf("deliver question: %d %s", code, body)
	}
	f.complete(turn, "", "sess-worker-1")

	_, data = c.do(http.MethodGet, "/tasks/"+created.ID+"/room", nil)
	var room struct {
		Status                 string `json:"status"`
		Detail                 string `json:"detail"`
		PendingWorkerQuestions []struct {
			ID       string `json:"id"`
			Role     string `json:"role"`
			StepID   string `json:"stepId"`
			Question string `json:"question"`
			AskedAt  string `json:"askedAt"`
		} `json:"pendingWorkerQuestions"`
	}
	c.mustJSON(data, &room)
	if room.Status != "needs_input" {
		t.Fatalf("room status = %q, want needs_input (room=%s)", room.Status, data)
	}
	if len(room.PendingWorkerQuestions) != 1 {
		t.Fatalf("pendingWorkerQuestions = %+v, want 1 (room=%s)", room.PendingWorkerQuestions, data)
	}
	q := room.PendingWorkerQuestions[0]
	if q.ID == "" || q.Role == "" || q.StepID == "" || q.Question != "Should empty fields be quoted?" || q.AskedAt == "" {
		t.Fatalf("unexpected pending worker question payload: %+v", q)
	}

	// Verify a needs_input notification was created in the subscriber inbox.
	_, notifData := c.do(http.MethodGet, "/notifications", nil)
	var notifs []struct {
		TaskID string `json:"taskId"`
		Type   string `json:"type"`
		Text   string `json:"text"`
	}
	c.mustJSON(notifData, &notifs)
	found := false
	for _, n := range notifs {
		if n.TaskID == created.ID && n.Type == "needs_input" && strings.Contains(n.Text, "Should empty fields be quoted?") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected needs_input notification for worker question, got %s", notifData)
	}

	// Answering via reply-worker with questionId resumes the worker and clears pendingWorkerQuestions.
	resp, data = c.do(http.MethodPost, "/tasks/"+created.ID+"/room/reply-worker", map[string]any{
		"questionId": q.ID,
		"answer":     "Leave empty fields unquoted.",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reply-worker: %d %s", resp.StatusCode, data)
	}
	resumed := f.mustClaim("turn")
	if resumed.PriorSessionID != "sess-worker-1" || !strings.Contains(resumed.Prompt, "Leave empty fields unquoted.") {
		t.Fatalf("resumed turn = prior=%q prompt=%s", resumed.PriorSessionID, resumed.Prompt)
	}

	_, data = c.do(http.MethodGet, "/tasks/"+created.ID+"/room", nil)
	room.PendingWorkerQuestions = nil
	c.mustJSON(data, &room)
	if room.Status != "working" || len(room.PendingWorkerQuestions) != 0 {
		t.Fatalf("after reply-worker: status=%q pending=%+v", room.Status, room.PendingWorkerQuestions)
	}
}
