package httpapi_test

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/gump/cotask/server/internal/models"
)

// accessFixture adds to a role fixture a machine for each user and, for
// each user, a private agent and an agent shared with the team. The owner
// has a second team with an agent of its own.
type accessFixture struct {
	*roleFixture
	agents     map[models.Role]map[string]string // role -> visibility -> agent
	otherAgent string                            // an agent of the owner in another team
	skill      string
}

func newAccessFixture(t *testing.T) *accessFixture {
	t.Helper()
	f := &accessFixture{roleFixture: newRoleFixture(t), agents: map[models.Role]map[string]string{}}
	for _, role := range roles {
		c := f.as[role]
		_, data := c.do(http.MethodPost, "/daemon/register", map[string]any{
			"daemonId": "dmn-" + string(role), "deviceName": "Mac", "cliVersion": "0.0.1",
			"runtimes": []map[string]string{{"provider": "codex", "version": "1.0", "name": "codex"}},
		})
		var reg struct {
			Runtimes []struct{ ID string } `json:"runtimes"`
		}
		c.mustJSON(data, &reg)
		f.agents[role] = map[string]string{}
		for _, vis := range []string{models.AgentPrivate, models.AgentTeam} {
			f.agents[role][vis] = c.mustCreate("/agents", map[string]any{
				"name": string(role) + " " + vis, "runtimeId": reg.Runtimes[0].ID, "visibility": vis,
			})
		}
	}
	owner := f.as[models.RoleOwner]
	two := owner.createTeam("Two", "two")
	owner.team = two.ID
	_, data := owner.do(http.MethodGet, "/agents", nil)
	var agents []struct{ ID string }
	owner.mustJSON(data, &agents)
	if len(agents) == 0 {
		t.Fatalf("the new team has no default agent: %s", data)
	}
	f.otherAgent = agents[0].ID
	owner.team = f.team

	_, data = owner.do(http.MethodGet, "/skills", nil)
	var skills []struct{ ID string }
	owner.mustJSON(data, &skills)
	f.skill = skills[0].ID
	return f
}

// bindings are the endpoints that bind an agent to the work of a team.
var bindings = []struct {
	name string
	bind func(f *accessFixture, c *client, agent string) int
}{
	{"the handler of a state", func(f *accessFixture, c *client, agent string) int {
		return c.status(http.MethodPatch, "/states/"+f.newState(),
			map[string]string{"handler": "agent", "agentId": agent, "skillId": f.skill})
	}},
	{"the owner of a project", func(f *accessFixture, c *client, agent string) int {
		return c.status(http.MethodPatch, "/projects/"+f.newProject(f.as[models.RoleOwner]),
			map[string]string{"ownerAgentId": agent})
	}},
	{"the standard table", func(f *accessFixture, c *client, agent string) int {
		return c.status(http.MethodPost, "/projects/"+f.newProject(f.as[models.RoleOwner])+"/table/install",
			map[string]string{"agentId": agent})
	}},
	{"the workflow templates", func(f *accessFixture, c *client, agent string) int {
		return c.status(http.MethodPost, "/projects/"+f.newProject(f.as[models.RoleOwner])+"/workflows/install-templates",
			map[string]string{"agentId": agent})
	}},
	{"a role of a workflow", func(f *accessFixture, c *client, agent string) int {
		owner := f.as[models.RoleOwner]
		project := f.newProject(owner)
		if code := owner.status(http.MethodPost, "/projects/"+project+"/workflows/install-templates", map[string]string{"agentId": ""}); code != http.StatusOK {
			f.t.Fatalf("install the templates: %d", code)
		}
		_, data := owner.do(http.MethodGet, "/projects/"+project+"/workflows", nil)
		var list []models.ProjectWorkflow
		owner.mustJSON(data, &list)
		return c.status(http.MethodPost, "/projects/"+project+"/workflows/"+list[0].WorkflowID,
			map[string]any{"roleAgents": map[string]string{"coder": agent}})
	}},
}

// TestAgentBindingMatrix: the owner of an agent binds it; an owner or an
// admin binds an agent that is shared with the team; an agent of another
// team is not found. Only owners and admins change the settings of a
// project.
func TestAgentBindingMatrix(t *testing.T) {
	f := newAccessFixture(t)
	for _, b := range bindings {
		for _, caller := range roles {
			for _, of := range roles {
				for _, vis := range []string{models.AgentPrivate, models.AgentTeam} {
					want := http.StatusForbidden
					if caller != models.RoleMember && (caller == of || vis == models.AgentTeam) {
						want = http.StatusOK
					}
					if got := b.bind(f, f.as[caller], f.agents[of][vis]); got != want {
						t.Errorf("%s: %s binds a %s agent of %s: %d, want %d", b.name, caller, vis, of, got, want)
					}
				}
			}
			want := http.StatusNotFound
			if caller == models.RoleMember {
				want = http.StatusForbidden
			}
			if got := b.bind(f, f.as[caller], f.otherAgent); got != want {
				t.Errorf("%s: %s binds an agent of another team: %d, want %d", b.name, caller, got, want)
			}
		}
	}
}

// TestABoundAgentStaysWhenAnotherFieldChanges: an admin who may not bind a
// private agent of another user can still change the rest of a state or a
// project that uses it.
func TestABoundAgentStaysWhenAnotherFieldChanges(t *testing.T) {
	f := newAccessFixture(t)
	owner, admin := f.as[models.RoleOwner], f.as[models.RoleAdmin]
	private := f.agents[models.RoleOwner][models.AgentPrivate]
	state := f.newState()
	if code := owner.status(http.MethodPatch, "/states/"+state, map[string]string{"handler": "agent", "agentId": private, "skillId": f.skill}); code != http.StatusOK {
		t.Fatalf("the owner binds its agent: %d", code)
	}
	if code := admin.status(http.MethodPatch, "/states/"+state, map[string]string{"handler": "agent", "agentId": private, "name": "Renamed"}); code != http.StatusOK {
		t.Fatalf("the admin renames the state: %d", code)
	}
	if code := owner.status(http.MethodPatch, "/projects/"+f.project, map[string]string{"ownerAgentId": private}); code != http.StatusOK {
		t.Fatalf("the owner makes its agent the owner: %d", code)
	}
	if code := admin.status(http.MethodPatch, "/projects/"+f.project, map[string]any{"ownerAgentId": private, "ownerMayMerge": false}); code != http.StatusOK {
		t.Fatalf("the admin changes the owner settings: %d", code)
	}
}

// TestAgentManagementMatrix: the owner of an agent, and the owners and
// admins of the team, manage it; another member does not; an agent of
// another team is not found.
func TestAgentManagementMatrix(t *testing.T) {
	f := newAccessFixture(t)
	endpoints := []struct {
		name, method, path string
		body               any
	}{
		{"read", http.MethodGet, "", nil},
		{"edit", http.MethodPatch, "", map[string]string{"description": "changed"}},
		{"read the env", http.MethodGet, "/env", nil},
		{"set the env", http.MethodPut, "/env", map[string]any{"env": map[string]string{"K": "v"}}},
		{"see the jobs", http.MethodGet, "/jobs", nil},
		{"see the usage", http.MethodGet, "/usage", nil},
		{"cancel the jobs", http.MethodPost, "/cancel-jobs", nil},
		{"archive", http.MethodPost, "/archive", nil},
		{"restore", http.MethodPost, "/restore", nil},
	}
	for _, e := range endpoints {
		for _, caller := range roles {
			for _, of := range roles {
				for _, vis := range []string{models.AgentPrivate, models.AgentTeam} {
					want := http.StatusOK
					if caller == models.RoleMember && of != models.RoleMember {
						want = http.StatusForbidden
					}
					path := "/agents/" + f.agents[of][vis] + e.path
					if got := f.as[caller].status(e.method, path, e.body); got != want {
						t.Errorf("%s: %s, a %s agent of %s: %d, want %d", e.name, caller, vis, of, got, want)
					}
				}
			}
			if got := f.as[caller].status(e.method, "/agents/"+f.otherAgent+e.path, e.body); got != http.StatusNotFound {
				t.Errorf("%s: %s, an agent of another team: %d, want 404", e.name, caller, got)
			}
		}
	}
}

// TestAgentListAndPickers: a member lists its own agents; an owner or an
// admin lists every agent of the team, and canBind tells which it may bind.
func TestAgentListAndPickers(t *testing.T) {
	f := newAccessFixture(t)
	list := func(c *client) map[string]bool {
		t.Helper()
		_, data := c.do(http.MethodGet, "/agents", nil)
		var agents []struct {
			ID      string
			OwnerID string
			CanBind bool
		}
		c.mustJSON(data, &agents)
		out := map[string]bool{}
		for _, a := range agents {
			out[a.ID] = a.CanBind
		}
		return out
	}
	member := list(f.as[models.RoleMember])
	if len(member) != 3 { // the default agent and the two of the fixture
		t.Errorf("the member lists %d agents, want its 3", len(member))
	}
	for id := range member {
		if id == f.agents[models.RoleOwner][models.AgentTeam] {
			t.Error("the member lists an agent of the owner")
		}
	}
	admin := list(f.as[models.RoleAdmin])
	for of, byVis := range f.agents {
		for vis, id := range byVis {
			canBind, listed := admin[id]
			want := of == models.RoleAdmin || vis == models.AgentTeam
			if !listed || canBind != want {
				t.Errorf("the admin and a %s agent of %s: listed %v, canBind %v; want canBind %v", vis, of, listed, canBind, want)
			}
		}
	}
	if _, listed := admin[f.otherAgent]; listed {
		t.Error("the admin lists an agent of another team")
	}
	if code := f.as[models.RoleOwner].status(http.MethodPatch, "/agents/"+f.agents[models.RoleOwner][models.AgentPrivate],
		map[string]string{"visibility": "public"}); code != http.StatusBadRequest {
		t.Errorf("an unknown visibility: %d, want 400", code)
	}
}

// TestAnAdminCannotMoveAnAgentToItsOwnMachine: the runtime of an agent is
// a runtime of its owner, whoever edits the agent.
func TestAnAdminCannotMoveAnAgentToItsOwnMachine(t *testing.T) {
	f := newAccessFixture(t)
	admin := f.as[models.RoleAdmin]
	_, data := admin.do(http.MethodGet, "/runtimes", nil)
	var rts []struct{ ID string }
	admin.mustJSON(data, &rts)
	agent := f.agents[models.RoleMember][models.AgentPrivate]
	if code := admin.status(http.MethodPatch, "/agents/"+agent, map[string]string{"runtimeId": rts[0].ID}); code != http.StatusBadRequest {
		t.Fatalf("an admin moves the agent of a member to its runtime: %d, want 400", code)
	}
	// Runtimes are the user's only, whatever the role.
	_, data = f.as[models.RoleOwner].do(http.MethodGet, "/runtimes", nil)
	var mine []struct{ ID string }
	f.as[models.RoleOwner].mustJSON(data, &mine)
	for _, rt := range mine {
		if rt.ID == rts[0].ID {
			t.Fatal("the owner of the team lists a runtime of the admin")
		}
	}
	if code := f.as[models.RoleOwner].status(http.MethodDelete, "/machines/dmn-admin", nil); code == http.StatusNoContent {
		// The owner has no machine dmn-admin; the admin's machine stays.
		_, data = admin.do(http.MethodGet, "/runtimes", nil)
		var after []struct{ ID string }
		admin.mustJSON(data, &after)
		if len(after) != len(rts) {
			t.Fatal(fmt.Sprintf("the owner of the team disconnected the machine of the admin: %s", data))
		}
	}
}

// TestOnlyTheOwnerOfAnAgentSharesIt: the visibility is the consent of the
// owner. An owner or an admin of the team, who may edit the agent, cannot
// share a private agent of another user and then bind it.
func TestOnlyTheOwnerOfAnAgentSharesIt(t *testing.T) {
	f := newAccessFixture(t)
	private := f.agents[models.RoleMember][models.AgentPrivate]
	for _, caller := range []models.Role{models.RoleOwner, models.RoleAdmin} {
		for _, vis := range []string{models.AgentTeam, models.AgentPrivate} {
			if code := f.as[caller].status(http.MethodPatch, "/agents/"+private, map[string]string{"visibility": vis}); code != http.StatusForbidden {
				t.Errorf("%s sets the visibility of a member's agent to %s: %d, want 403", caller, vis, code)
			}
		}
		if got := bindings[1].bind(f, f.as[caller], private); got != http.StatusForbidden {
			t.Errorf("%s binds the member's private agent: %d, want 403", caller, got)
		}
		// The other fields stay editable for an owner or an admin.
		if code := f.as[caller].status(http.MethodPatch, "/agents/"+private, map[string]string{"description": "by " + string(caller)}); code != http.StatusOK {
			t.Errorf("%s edits the description of a member's agent: %d, want 200", caller, code)
		}
	}
	_, data := f.as[models.RoleOwner].do(http.MethodGet, "/agents/"+private, nil)
	var ag struct{ Visibility string }
	f.as[models.RoleOwner].mustJSON(data, &ag)
	if ag.Visibility != models.AgentPrivate {
		t.Fatalf("the visibility after the refused changes: %q", ag.Visibility)
	}

	// The owner of the agent shares it; then an admin binds it.
	if code := f.as[models.RoleMember].status(http.MethodPatch, "/agents/"+private, map[string]string{"visibility": models.AgentTeam}); code != http.StatusOK {
		t.Fatalf("the owner shares its agent: %d", code)
	}
	if got := bindings[1].bind(f, f.as[models.RoleAdmin], private); got != http.StatusOK {
		t.Fatalf("the admin binds the shared agent: %d, want 200", got)
	}
}
