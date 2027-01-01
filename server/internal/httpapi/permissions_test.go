package httpapi_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

var roles = []models.Role{models.RoleOwner, models.RoleAdmin, models.RoleMember}

// roleFixture is a team with an owner, an admin and a member, and a fourth
// user, the target, whose role and membership a test changes.
type roleFixture struct {
	t         *testing.T
	st        *store.Store
	team      string
	as        map[models.Role]*client
	ids       map[models.Role]string
	target    string
	agentID   string // an agent of the owner
	runtimeID string // the runtime of that agent
	project   string // a project of the owner
	n         int
}

func userID(c *client) string {
	c.t.Helper()
	_, data := c.do(http.MethodGet, "/auth/me", nil)
	var u struct{ ID string }
	c.mustJSON(data, &u)
	return u.ID
}

func newRoleFixture(t *testing.T) *roleFixture {
	t.Helper()
	srv, st := newTestServerAndStore(t, githubConfig(t))
	base := srv.URL + "/api"
	owner := &client{t: t, base: base}
	_, data := owner.do(http.MethodPost, "/auth/register", map[string]string{"email": "o@example.com", "password": "secret123", "name": "O"})
	var reg struct{ Token string }
	owner.mustJSON(data, &reg)
	owner.token = reg.Token
	owner.useFirstTeam()

	f := &roleFixture{t: t, st: st, team: owner.team,
		as:  map[models.Role]*client{models.RoleOwner: owner},
		ids: map[models.Role]string{models.RoleOwner: userID(owner)}}
	for _, role := range []models.Role{models.RoleAdmin, models.RoleMember} {
		c := addUser(t, st, base, string(role)+"@example.com")
		id := userID(c)
		if err := st.AddMember(context.Background(), f.team, id, role); err != nil {
			t.Fatal(err)
		}
		c.team = f.team
		f.as[role], f.ids[role] = c, id
	}
	f.target = userID(addUser(t, st, base, "target@example.com"))

	_, data = owner.do(http.MethodPost, "/daemon/register", map[string]any{
		"daemonId": "dmn-1", "deviceName": "Mac", "cliVersion": "0.0.1",
		"runtimes": []map[string]string{{"provider": "claude", "version": "1.0", "name": "claude"}},
	})
	var reg2 struct {
		Runtimes []struct{ ID string } `json:"runtimes"`
	}
	owner.mustJSON(data, &reg2)
	f.runtimeID = reg2.Runtimes[0].ID
	_, data = owner.do(http.MethodGet, "/agents", nil)
	var agents []struct{ ID string }
	owner.mustJSON(data, &agents)
	f.agentID = agents[0].ID
	// The owners and admins of the team can bind the agent.
	if code := owner.status(http.MethodPatch, "/agents/"+f.agentID, map[string]string{"visibility": "team"}); code != http.StatusOK {
		t.Fatalf("share the agent with the team: %d", code)
	}
	// Register dmn-1 for admin too so admin passes caller daemon ownership when setting its own repo.
	_, _ = f.as[models.RoleAdmin].do(http.MethodPost, "/daemon/register", map[string]any{
		"daemonId": "dmn-1", "deviceName": "AdminMac", "cliVersion": "0.0.1",
		"runtimes": []map[string]string{{"provider": "opencode", "version": "1.0", "name": "opencode"}},
	})
	f.project = f.newProject(owner)
	return f
}

func (f *roleFixture) next() int { f.n++; return f.n }

func (f *roleFixture) newProject(c *client) string {
	n := f.next()
	return c.mustCreate("/projects", map[string]string{"name": fmt.Sprintf("P%d", n), "key": fmt.Sprintf("P%d", n)})
}

func (f *roleFixture) newTask(c *client) string {
	return c.mustCreate("/tasks", map[string]any{"title": "a task", "projectId": f.project})
}

func (f *roleFixture) newSkill(c *client) string {
	return c.mustCreate("/skills", map[string]string{"name": fmt.Sprintf("Skill %d", f.next())})
}

func (f *roleFixture) newState() string {
	return f.as[models.RoleOwner].mustCreate("/projects/"+f.project+"/states",
		map[string]string{"name": fmt.Sprintf("S%d", f.next()), "category": "in_progress"})
}

// setTarget makes the target a member of the team with the role.
func (f *roleFixture) setTarget(role models.Role) {
	f.t.Helper()
	ctx := context.Background()
	if _, err := f.st.MemberRole(ctx, f.team, f.target); err != nil {
		if err := f.st.AddMember(ctx, f.team, f.target, role); err != nil {
			f.t.Fatal(err)
		}
		return
	}
	if _, err := f.st.SetMemberRole(ctx, f.team, f.target, role, nil); err != nil {
		f.t.Fatal(err)
	}
}

// matrixCase is one action of the permission matrix. run does the action as
// the client and returns the status. ok is the status when the role may do
// the action; a role that may not gets 403.
type matrixCase struct {
	name    string
	allowed []models.Role
	ok      int
	run     func(f *roleFixture, c *client) int
}

var (
	ownerOnly = []models.Role{models.RoleOwner}
	admins    = []models.Role{models.RoleOwner, models.RoleAdmin}
	everyone  = roles
)

var matrix = []matrixCase{
	// Delete the team; make someone owner; change or remove an owner.
	{"delete the team", ownerOnly, http.StatusNoContent, func(f *roleFixture, c *client) int {
		team := f.as[models.RoleOwner].createTeam(fmt.Sprintf("Team %d", f.next()), "")
		for _, role := range []models.Role{models.RoleAdmin, models.RoleMember} {
			if err := f.st.AddMember(context.Background(), team.ID, f.ids[role], role); err != nil {
				f.t.Fatal(err)
			}
		}
		return c.status(http.MethodDelete, "/teams/"+team.ID, nil)
	}},
	{"make a member owner", ownerOnly, http.StatusOK, func(f *roleFixture, c *client) int {
		f.setTarget(models.RoleMember)
		return c.status(http.MethodPatch, "/teams/"+f.team+"/members/"+f.target, map[string]string{"role": "owner"})
	}},
	{"change the role of an owner", ownerOnly, http.StatusOK, func(f *roleFixture, c *client) int {
		f.setTarget(models.RoleOwner)
		return c.status(http.MethodPatch, "/teams/"+f.team+"/members/"+f.target, map[string]string{"role": "admin"})
	}},
	{"remove an owner", ownerOnly, http.StatusNoContent, func(f *roleFixture, c *client) int {
		f.setTarget(models.RoleOwner)
		return c.status(http.MethodDelete, "/teams/"+f.team+"/members/"+f.target, nil)
	}},

	// Manage members, team settings, GitHub and Lark.
	{"make a member admin", admins, http.StatusOK, func(f *roleFixture, c *client) int {
		f.setTarget(models.RoleMember)
		return c.status(http.MethodPatch, "/teams/"+f.team+"/members/"+f.target, map[string]string{"role": "admin"})
	}},
	{"make an admin member", admins, http.StatusOK, func(f *roleFixture, c *client) int {
		f.setTarget(models.RoleAdmin)
		return c.status(http.MethodPatch, "/teams/"+f.team+"/members/"+f.target, map[string]string{"role": "member"})
	}},
	{"remove a member", admins, http.StatusNoContent, func(f *roleFixture, c *client) int {
		f.setTarget(models.RoleMember)
		return c.status(http.MethodDelete, "/teams/"+f.team+"/members/"+f.target, nil)
	}},
	{"change the team", admins, http.StatusOK, func(f *roleFixture, c *client) int {
		return c.status(http.MethodPatch, "/teams/"+f.team, map[string]string{"name": fmt.Sprintf("Team %d", f.next())})
	}},
	// The handler validates the body after the role: an empty body is 400.
	{"add a Lark binding", admins, http.StatusBadRequest, func(f *roleFixture, c *client) int {
		return c.status(http.MethodPost, "/integrations/lark/bindings", map[string]string{})
	}},
	{"remove a Lark binding", admins, http.StatusNotFound, func(f *roleFixture, c *client) int {
		return c.status(http.MethodDelete, "/integrations/lark/bindings/none", nil)
	}},
	// A member sees the installations, but not the URL that installs the App.
	{"install the GitHub App", admins, http.StatusOK, func(f *roleFixture, c *client) int {
		_, data := c.do(http.MethodGet, "/github", nil)
		var v struct{ InstallURL string }
		c.mustJSON(data, &v)
		if v.InstallURL == "" {
			return http.StatusForbidden
		}
		return http.StatusOK
	}},

	// Project settings: state table, workflows, owner agent, repositories.
	{"add a state", admins, http.StatusCreated, func(f *roleFixture, c *client) int {
		return c.status(http.MethodPost, "/projects/"+f.project+"/states",
			map[string]string{"name": fmt.Sprintf("S%d", f.next()), "category": "in_progress"})
	}},
	{"change a state", admins, http.StatusOK, func(f *roleFixture, c *client) int {
		return c.status(http.MethodPatch, "/states/"+f.newState(), map[string]string{"name": fmt.Sprintf("S%d", f.next())})
	}},
	{"delete a state", admins, http.StatusNoContent, func(f *roleFixture, c *client) int {
		return c.status(http.MethodDelete, "/states/"+f.newState(), nil)
	}},
	{"install the state table", admins, http.StatusOK, func(f *roleFixture, c *client) int {
		return c.status(http.MethodPost, "/projects/"+f.newProject(f.as[models.RoleOwner])+"/table/install", map[string]string{"agentId": f.agentID})
	}},
	{"install the workflows", admins, http.StatusOK, func(f *roleFixture, c *client) int {
		return c.status(http.MethodPost, "/projects/"+f.newProject(f.as[models.RoleOwner])+"/workflows/install-templates", map[string]string{"agentId": f.agentID})
	}},
	{"delete a workflow", admins, http.StatusNotFound, func(f *roleFixture, c *client) int {
		return c.status(http.MethodDelete, "/workflows/none", nil)
	}},
	{"set the owner settings", admins, http.StatusOK, func(f *roleFixture, c *client) int {
		return c.status(http.MethodPatch, "/projects/"+f.project, map[string]any{"ownerMayMerge": false})
	}},
	{"set a repository", admins, http.StatusOK, func(f *roleFixture, c *client) int {
		return c.status(http.MethodPost, "/projects/"+f.project+"/repos", map[string]string{"daemonId": "dmn-1", "root": "/tmp/repo"})
	}},
	{"read the project settings", everyone, http.StatusOK, func(f *roleFixture, c *client) int {
		return c.status(http.MethodGet, "/projects/"+f.project+"/states", nil)
	}},

	// Create a project.
	{"create a project", everyone, http.StatusCreated, func(f *roleFixture, c *client) int {
		n := f.next()
		return c.status(http.MethodPost, "/projects", map[string]string{"name": fmt.Sprintf("N%d", n), "key": fmt.Sprintf("N%d", n)})
	}},

	// Create, edit, move tasks; write in rooms; upload files.
	{"create a task", everyone, http.StatusCreated, func(f *roleFixture, c *client) int {
		return c.status(http.MethodPost, "/tasks", map[string]any{"title": "x", "projectId": f.project})
	}},
	{"edit a task of another", everyone, http.StatusOK, func(f *roleFixture, c *client) int {
		return c.status(http.MethodPatch, "/tasks/"+f.newTask(f.as[models.RoleOwner]), map[string]string{"title": "y"})
	}},
	{"move a task of another", everyone, http.StatusOK, func(f *roleFixture, c *client) int {
		return c.status(http.MethodPatch, "/tasks/"+f.newTask(f.as[models.RoleOwner]), map[string]string{"status": "todo"})
	}},
	{"write in a room", everyone, http.StatusNoContent, func(f *roleFixture, c *client) int {
		return c.status(http.MethodPost, "/tasks/"+f.newTask(f.as[models.RoleOwner])+"/room/messages", map[string]string{"text": "hi"})
	}},
	{"upload a file", everyone, http.StatusCreated, func(f *roleFixture, c *client) int {
		resp, _ := upload(f.t, c, f.newTask(f.as[models.RoleOwner]), "a.txt", "text/plain", []byte("a"))
		return resp.StatusCode
	}},

	// Delete a task or a project: only its creator, or an owner or admin.
	{"delete a task of another", admins, http.StatusNoContent, func(f *roleFixture, c *client) int {
		return c.status(http.MethodDelete, "/tasks/"+f.newTask(f.as[models.RoleOwner]), nil)
	}},
	{"delete an own task", everyone, http.StatusNoContent, func(f *roleFixture, c *client) int {
		return c.status(http.MethodDelete, "/tasks/"+f.newTask(c), nil)
	}},
	{"delete a project of another", admins, http.StatusNoContent, func(f *roleFixture, c *client) int {
		return c.status(http.MethodDelete, "/projects/"+f.newProject(f.as[models.RoleOwner]), nil)
	}},
	{"delete an own project", everyone, http.StatusNoContent, func(f *roleFixture, c *client) int {
		return c.status(http.MethodDelete, "/projects/"+f.newProject(c), nil)
	}},
	{"rename a project of another", admins, http.StatusOK, func(f *roleFixture, c *client) int {
		return c.status(http.MethodPatch, "/projects/"+f.newProject(f.as[models.RoleOwner]), map[string]string{"name": "Renamed"})
	}},
	{"rename an own project", everyone, http.StatusOK, func(f *roleFixture, c *client) int {
		return c.status(http.MethodPatch, "/projects/"+f.newProject(c), map[string]string{"name": "Renamed"})
	}},

	// Skills: edit and delete.
	{"edit a skill of another", admins, http.StatusOK, func(f *roleFixture, c *client) int {
		return c.status(http.MethodPatch, "/skills/"+f.newSkill(f.as[models.RoleOwner]), map[string]string{"content": "x"})
	}},
	{"edit a built-in skill", admins, http.StatusOK, func(f *roleFixture, c *client) int {
		return c.status(http.MethodPatch, "/skills/implement", map[string]string{"content": "x"})
	}},
	{"delete a skill of another", admins, http.StatusNoContent, func(f *roleFixture, c *client) int {
		return c.status(http.MethodDelete, "/skills/"+f.newSkill(f.as[models.RoleOwner]), nil)
	}},
	{"edit an own skill", everyone, http.StatusOK, func(f *roleFixture, c *client) int {
		return c.status(http.MethodPatch, "/skills/"+f.newSkill(c), map[string]string{"content": "x"})
	}},
	{"delete an own skill", everyone, http.StatusNoContent, func(f *roleFixture, c *client) int {
		return c.status(http.MethodDelete, "/skills/"+f.newSkill(c), nil)
	}},
}

// TestPermissionMatrix runs each action of the matrix as each role.
func TestPermissionMatrix(t *testing.T) {
	f := newRoleFixture(t)
	for _, tc := range matrix {
		for _, role := range roles {
			allowed := false
			for _, r := range tc.allowed {
				allowed = allowed || r == role
			}
			want := http.StatusForbidden
			if allowed {
				want = tc.ok
			}
			if got := tc.run(f, f.as[role]); got != want {
				t.Errorf("%s as %s: got %d, want %d", tc.name, role, got, want)
			}
		}
	}
}

// TestTasksProjectsAndSkillsRecordTheirCreator checks createdBy in the API.
func TestTasksProjectsAndSkillsRecordTheirCreator(t *testing.T) {
	f := newRoleFixture(t)
	c := f.as[models.RoleMember]
	for _, path := range []string{
		"/tasks/" + f.newTask(c),
		"/projects/" + f.newProject(c),
		"/skills/" + f.newSkill(c),
	} {
		_, data := c.do(http.MethodGet, path, nil)
		var v struct{ CreatedBy *string }
		c.mustJSON(data, &v)
		if v.CreatedBy == nil || *v.CreatedBy != f.ids[models.RoleMember] {
			t.Errorf("%s: createdBy %s", path, data)
		}
	}
}
