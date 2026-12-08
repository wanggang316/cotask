package httpapi_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/gump/cotask/server/internal/models"
)

// TestATeamKeepsAnOwner refuses with 409 each change that leaves the team
// without an owner.
func TestATeamKeepsAnOwner(t *testing.T) {
	f := newRoleFixture(t)
	owner, team := f.as[models.RoleOwner], "/teams/"+f.team
	me := f.ids[models.RoleOwner]

	for name, code := range map[string]int{
		"demote":  owner.status(http.MethodPatch, team+"/members/"+me, map[string]string{"role": "admin"}),
		"remove":  owner.status(http.MethodDelete, team+"/members/"+me, nil),
		"leave":   owner.status(http.MethodPost, team+"/leave", nil),
		"bad":     owner.status(http.MethodPatch, team+"/members/"+f.ids[models.RoleMember], map[string]string{"role": "guest"}),
		"unknown": owner.status(http.MethodPatch, team+"/members/nobody", map[string]string{"role": "admin"}),
	} {
		want := map[string]int{"demote": 409, "remove": 409, "leave": 409, "bad": 400, "unknown": 404}[name]
		if code != want {
			t.Errorf("%s: got %d, want %d", name, code, want)
		}
	}

	// With a second owner, the first one can leave.
	f.setTarget(models.RoleOwner)
	if code := owner.status(http.MethodPatch, team+"/members/"+me, map[string]string{"role": "admin"}); code != http.StatusOK {
		t.Fatalf("demote with a second owner: %d", code)
	}
	if code := owner.status(http.MethodPost, team+"/leave", nil); code != http.StatusNoContent {
		t.Fatalf("leave as admin: %d", code)
	}
	if code := owner.status(http.MethodGet, team, nil); code != http.StatusNotFound {
		t.Fatalf("the team after leaving: %d", code)
	}

	// Everyone can leave.
	m := f.as[models.RoleMember]
	if code := m.status(http.MethodPost, team+"/leave", nil); code != http.StatusNoContent {
		t.Fatalf("leave as member: %d", code)
	}
	if code := m.status(http.MethodGet, "/projects", nil); code != http.StatusNotFound {
		t.Fatalf("the data of the team after leaving: %d", code)
	}
}

// TestTheTeamCanBeRenamed changes the name and the slug of a team.
func TestTheTeamCanBeRenamed(t *testing.T) {
	f := newRoleFixture(t)
	owner := f.as[models.RoleOwner]
	other := owner.createTeam("Other", "other")
	resp, data := owner.do(http.MethodPatch, "/teams/"+f.team, map[string]string{"name": "Acme", "slug": "acme"})
	var got teamView
	owner.mustJSON(data, &got)
	if resp.StatusCode != http.StatusOK || got.Name != "Acme" || got.Slug != "acme" || got.Role != "owner" {
		t.Fatalf("rename: %d %s", resp.StatusCode, data)
	}
	if code := owner.status(http.MethodPatch, "/teams/"+f.team, map[string]string{"slug": other.Slug}); code != http.StatusConflict {
		t.Fatalf("a slug of another team: %d", code)
	}
	if code := owner.status(http.MethodPatch, "/teams/"+f.team, map[string]string{"slug": "No!"}); code != http.StatusBadRequest {
		t.Fatalf("an invalid slug: %d", code)
	}
	if code := owner.status(http.MethodPatch, "/teams/"+f.team, map[string]string{"name": " "}); code != http.StatusBadRequest {
		t.Fatalf("an empty name: %d", code)
	}
}

// TestRemovingAMemberReleasesItsAgents removes a member whose agents work in
// the team, and in a team of its own.
func TestRemovingAMemberReleasesItsAgents(t *testing.T) {
	f := newRoleFixture(t)
	ctx := context.Background()
	owner, m := f.as[models.RoleOwner], f.as[models.RoleMember]
	mID := f.ids[models.RoleMember]
	// An admin can bind its agents to the projects of the team.
	if _, err := f.st.SetMemberRole(ctx, f.team, mID, models.RoleAdmin, nil); err != nil {
		t.Fatal(err)
	}

	_, data := m.do(http.MethodPost, "/daemon/register", map[string]any{
		"daemonId": "dmn-m", "deviceName": "Laptop", "cliVersion": "0.0.1",
		"runtimes": []map[string]string{{"provider": "claude", "version": "1.0", "name": "claude"}},
	})
	var reg struct {
		Runtimes []struct{ ID string } `json:"runtimes"`
	}
	m.mustJSON(data, &reg)
	ownAgent := func() string {
		t.Helper()
		_, data := m.do(http.MethodGet, "/agents", nil)
		var agents []struct{ ID, OwnerID string }
		m.mustJSON(data, &agents)
		for _, a := range agents {
			if a.OwnerID == mID {
				return a.ID
			}
		}
		t.Fatalf("the member has no agent in the team: %s", data)
		return ""
	}
	only := ownAgent()
	shared := m.mustCreate("/agents", map[string]any{"name": "Shared", "runtimeId": reg.Runtimes[0].ID})

	// The team: the agent is the owner and the handler of the project; the
	// other agent has a role of a workflow in another project.
	mustOK := func(c *client, method, path string, body any) {
		t.Helper()
		if resp, data := c.do(method, path, body); resp.StatusCode >= 300 {
			t.Fatalf("%s %s: %d %s", method, path, resp.StatusCode, data)
		}
	}
	mustOK(m, http.MethodPost, "/projects/"+f.project+"/table/install", map[string]string{"agentId": only})
	mustOK(m, http.MethodPatch, "/projects/"+f.project, map[string]string{"ownerAgentId": only})
	other := f.newProject(owner)
	mustOK(m, http.MethodPost, "/projects/"+other+"/workflows/install-templates", map[string]string{"agentId": shared})

	// A team of the member has an agent of its own on the same machine. An
	// agent of the first team does not exist there.
	mine := m.createTeam("Mine", "")
	m.team = mine.ID
	minePrj := f.newProject(m)
	if code := m.status(http.MethodPost, "/projects/"+minePrj+"/table/install", map[string]string{"agentId": shared}); code != http.StatusNotFound {
		t.Fatalf("bind an agent of another team: %d, want 404", code)
	}
	mineAgent := ownAgent()
	mustOK(m, http.MethodPost, "/projects/"+minePrj+"/table/install", map[string]string{"agentId": mineAgent})
	m.team = f.team

	// A task in Todo gets a job of the agent; it is assigned to the member.
	_, data = owner.do(http.MethodGet, "/projects/"+f.project+"/states", nil)
	var states []struct {
		ID, Name string
		AgentID  *string
	}
	owner.mustJSON(data, &states)
	var todo string
	for _, s := range states {
		if s.Name == "Todo" {
			todo = s.ID
		}
	}
	task := owner.mustCreate("/tasks", map[string]any{"title": "work", "projectId": f.project, "stateId": todo, "assigneeId": mID})
	// The daemon of the member claims the job of the agent.
	job := claimJob(t, m, reg.Runtimes[0].ID)

	mustOK(m, http.MethodPatch, "/projects/"+other, map[string]string{"botAgentId": shared})
	channel := &roomFixture{t: t, c: owner, projectID: other}
	channel.say("Plan the release.")
	botJob := claimJob(t, m, reg.Runtimes[0].ID)
	channel.wantBotStatus("working")

	if _, err := f.st.SetMemberRole(ctx, f.team, mID, models.RoleMember, nil); err != nil {
		t.Fatal(err)
	}
	if code := owner.status(http.MethodDelete, "/teams/"+f.team+"/members/"+mID, nil); code != http.StatusNoContent {
		t.Fatalf("remove: %d", code)
	}

	if got := jobStatus(t, m, botJob); got != "cancelled" {
		t.Errorf("bot job after removal: %s", got)
	}
	if b := channel.bot(); b.Working || b.AgentID != nil {
		t.Fatalf("bot after removal: %+v", b)
	}
	_, data = owner.do(http.MethodGet, "/projects/"+other, nil)
	var project models.Project
	owner.mustJSON(data, &project)
	if project.BotStatus != "" {
		t.Fatalf("project dot after removal: %q", project.BotStatus)
	}

	archived := func(c *client, agent string) bool {
		_, data := c.do(http.MethodGet, "/agents/"+agent, nil)
		var a agentView
		c.mustJSON(data, &a)
		return a.ArchivedAt != nil
	}
	m.team = mine.ID
	if archived(m, mineAgent) {
		t.Fatal("the agent of the other team of the member is archived")
	}
	m.team = f.team
	// The owner of the team still sees the agents of the member, archived.
	if !archived(owner, only) || !archived(owner, shared) {
		t.Fatalf("archived: %v, %v; want both", archived(owner, only), archived(owner, shared))
	}
	if st := jobStatus(t, m, job); st != "cancelled" {
		t.Fatalf("the job after the removal: %s", st)
	}

	// The team does not use the agents of the member any more.
	_, data = owner.do(http.MethodGet, "/projects/"+f.project, nil)
	var p struct{ OwnerAgentID *string }
	owner.mustJSON(data, &p)
	if p.OwnerAgentID != nil {
		t.Errorf("the owner of the project: %v", *p.OwnerAgentID)
	}
	_, data = owner.do(http.MethodGet, "/projects/"+f.project+"/states", nil)
	owner.mustJSON(data, &states)
	for _, s := range states {
		if s.AgentID != nil {
			t.Errorf("the state %s keeps the agent %s", s.Name, *s.AgentID)
		}
	}
	_, data = owner.do(http.MethodGet, "/projects/"+other+"/workflows", nil)
	var bindings []models.ProjectWorkflow
	owner.mustJSON(data, &bindings)
	for _, b := range bindings {
		for role, agent := range b.RoleAgents {
			if agent == shared {
				t.Errorf("the workflow %s keeps the agent in the role %s", b.Slug, role)
			}
		}
	}

	// The task stays assigned.
	_, data = owner.do(http.MethodGet, "/tasks/"+task, nil)
	var tv struct{ AssigneeID *string }
	owner.mustJSON(data, &tv)
	if tv.AssigneeID == nil || *tv.AssigneeID != mID {
		t.Errorf("the assignee after the removal: %s", data)
	}

	// The machine and the other team of the member do not change.
	_, data = m.do(http.MethodGet, "/runtimes", nil)
	var runtimes []struct{ ID string }
	m.mustJSON(data, &runtimes)
	if len(runtimes) != 1 {
		t.Errorf("runtimes of the member: %s", data)
	}
	m.team = mine.ID
	_, data = m.do(http.MethodGet, "/projects/"+minePrj+"/states", nil)
	m.mustJSON(data, &states)
	kept := false
	for _, s := range states {
		kept = kept || (s.AgentID != nil && *s.AgentID == mineAgent)
	}
	if !kept {
		t.Errorf("the team of the member lost its agent: %s", data)
	}
	m.team = f.team
	if code := m.status(http.MethodGet, "/projects", nil); code != http.StatusNotFound {
		t.Errorf("the removed member reads the team: %d", code)
	}
}

// TestDeletingATeamRemovesItsData deletes a team and cancels the jobs of its
// tasks.
func TestDeletingATeamRemovesItsData(t *testing.T) {
	f := newRoleFixture(t)
	owner := f.as[models.RoleOwner]
	if resp, data := owner.do(http.MethodPost, "/projects/"+f.project+"/table/install", map[string]string{"agentId": f.agentID}); resp.StatusCode != 200 {
		t.Fatalf("install: %d %s", resp.StatusCode, data)
	}
	_, data := owner.do(http.MethodGet, "/projects/"+f.project+"/states", nil)
	var states []struct{ ID, Name string }
	owner.mustJSON(data, &states)
	for _, s := range states {
		if s.Name == "Todo" {
			owner.mustCreate("/tasks", map[string]any{"title": "work", "projectId": f.project, "stateId": s.ID})
		}
	}
	job := claimJob(t, owner, f.runtimeID)
	// The owner keeps a team, so that the requests without a team still work.
	owner.createTeam("Next", "")
	if code := owner.status(http.MethodDelete, "/teams/"+f.team, nil); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	if code := owner.status(http.MethodGet, "/teams/"+f.team, nil); code != http.StatusNotFound {
		t.Fatalf("the deleted team: %d", code)
	}
	if st := jobStatus(t, owner, job); st != "cancelled" {
		t.Fatalf("the job of a task of the deleted team: %s", st)
	}
}

// claimJob claims the next job of the runtime, as a daemon does.
func claimJob(t *testing.T, c *client, runtimeID string) string {
	t.Helper()
	resp, data := c.do(http.MethodPost, "/daemon/runtimes/"+runtimeID+"/tasks/claim", nil)
	var out struct{ Task *struct{ ID string } }
	c.mustJSON(data, &out)
	if resp.StatusCode != http.StatusOK || out.Task == nil {
		t.Fatalf("claim: %d %s", resp.StatusCode, data)
	}
	return out.Task.ID
}

// jobStatus is the status of a job, as a daemon sees it.
func jobStatus(t *testing.T, c *client, jobID string) string {
	t.Helper()
	_, data := c.do(http.MethodGet, "/daemon/tasks/"+jobID+"/status", nil)
	var out struct{ Status string }
	c.mustJSON(data, &out)
	return out.Status
}
