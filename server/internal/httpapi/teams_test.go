package httpapi_test

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/gump/cotask/server/internal/auth"
	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/store"
)

type teamView struct {
	ID, Name, Slug, Role string
}

// addUser makes a user in the store (the default sign-up policy refuses a
// second user) and returns a client logged in as that user.
func addUser(t *testing.T, st *store.Store, base, email string) *client {
	t.Helper()
	hash, err := auth.HashPassword("secret123")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser(context.Background(), email, email, hash); err != nil {
		t.Fatal(err)
	}
	c := &client{t: t, base: base}
	resp, data := c.do(http.MethodPost, "/auth/login", map[string]string{"email": email, "password": "secret123"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login %s: %d %s", email, resp.StatusCode, data)
	}
	var a struct{ Token string }
	c.mustJSON(data, &a)
	c.token = a.Token
	return c
}

func (c *client) createTeam(name, slug string) teamView {
	c.t.Helper()
	resp, data := c.do(http.MethodPost, "/teams", map[string]string{"name": name, "slug": slug})
	if resp.StatusCode != http.StatusCreated {
		c.t.Fatalf("create team %s: %d %s", name, resp.StatusCode, data)
	}
	var team teamView
	c.mustJSON(data, &team)
	return team
}

// mustCreate posts and returns the id of the created resource.
func (c *client) mustCreate(path string, body any) string {
	c.t.Helper()
	resp, data := c.do(http.MethodPost, path, body)
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		c.t.Fatalf("POST %s: %d %s", path, resp.StatusCode, data)
	}
	var v struct{ ID string }
	c.mustJSON(data, &v)
	return v.ID
}

func (c *client) status(method, path string, body any) int {
	c.t.Helper()
	resp, _ := c.do(method, path, body)
	return resp.StatusCode
}

// TestTeamsAreCreatedListedAndHaveTheBuiltInSkills covers the endpoints of
// teams.
func TestTeamsAreCreatedListedAndHaveTheBuiltInSkills(t *testing.T) {
	srv := newTestServer(t)
	a := &client{t: t, base: srv.URL + "/api"}
	_, data := a.do(http.MethodPost, "/auth/register", map[string]string{"email": "a@example.com", "password": "secret123", "name": "A"})
	var reg struct{ Token string }
	a.mustJSON(data, &reg)
	a.token = reg.Token

	// The first user owns the first team.
	_, data = a.do(http.MethodGet, "/teams", nil)
	var teams []teamView
	a.mustJSON(data, &teams)
	if len(teams) != 1 || teams[0].Role != "owner" || teams[0].Slug != "default" {
		t.Fatalf("teams after the registration: %s", data)
	}
	first := teams[0]

	second := a.createTeam("Acme Labs", "")
	if second.Slug != "acme-labs" || second.Role != "owner" {
		t.Fatalf("a new team: %+v", second)
	}
	if code := a.status(http.MethodPost, "/teams", map[string]string{"name": "Other", "slug": "acme-labs"}); code != http.StatusConflict {
		t.Fatalf("a slug that another team has: %d", code)
	}
	if code := a.status(http.MethodPost, "/teams", map[string]string{"name": "Bad", "slug": "Not a slug!"}); code != http.StatusBadRequest {
		t.Fatalf("an invalid slug: %d", code)
	}
	if code := a.status(http.MethodPost, "/teams", map[string]string{"name": " "}); code != http.StatusBadRequest {
		t.Fatalf("a team without a name: %d", code)
	}
	if again := a.createTeam("Acme Labs", ""); again.Slug != "acme-labs-2" {
		t.Fatalf("a second team with the same name: %+v", again)
	}

	// By id or by slug.
	for _, ref := range []string{second.ID, second.Slug} {
		resp, data := a.do(http.MethodGet, "/teams/"+ref, nil)
		var got teamView
		a.mustJSON(data, &got)
		if resp.StatusCode != http.StatusOK || got.ID != second.ID || got.Role != "owner" {
			t.Fatalf("team %s: %d %s", ref, resp.StatusCode, data)
		}
	}
	_, data = a.do(http.MethodGet, "/teams/"+second.Slug+"/members", nil)
	var members []struct{ UserID, Email, Role string }
	a.mustJSON(data, &members)
	if len(members) != 1 || members[0].Email != "a@example.com" || members[0].Role != "owner" {
		t.Fatalf("members: %s", data)
	}

	// A new team has the skills that ship with cotask, as the first one.
	skills := func(team string) []string {
		t.Helper()
		a.team = team
		_, data := a.do(http.MethodGet, "/skills", nil)
		var list []struct {
			Slug    string
			Builtin bool
		}
		a.mustJSON(data, &list)
		var out []string
		for _, s := range list {
			if s.Builtin {
				out = append(out, s.Slug)
			}
		}
		return out
	}
	want := strings.Join(skills(first.ID), ",")
	if got := strings.Join(skills(second.Slug), ","); want == "" || got != want {
		t.Fatalf("built-in skills of a new team: %q, want %q", got, want)
	}
}

// TestTeamIsolation: a user of one team gets 404 for each kind of resource of
// another team, through the lists and the id routes.
func TestTeamIsolation(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{GitHubSecret: hookSecret, GitHubApp: "cotask-test"})
	base := srv.URL + "/api"

	a := &client{t: t, base: base}
	_, data := a.do(http.MethodPost, "/auth/register", map[string]string{"email": "a@example.com", "password": "secret123", "name": "A"})
	var reg struct{ Token string }
	a.mustJSON(data, &reg)
	a.token = reg.Token
	a.useFirstTeam()
	teamA := a.team

	b := addUser(t, st, base, "b@example.com")
	teamB := b.createTeam("B Team", "b-team")
	b.team = teamB.ID

	// A request selects a team it is a member of.
	if code := (&client{t: t, base: base, token: a.token, team: teamB.ID}).status(http.MethodGet, "/projects", nil); code != http.StatusNotFound {
		t.Fatalf("a request for a team of another user: %d", code)
	}
	if code := (&client{t: t, base: base, token: a.token, team: "b-team"}).status(http.MethodGet, "/projects", nil); code != http.StatusNotFound {
		t.Fatalf("a request for a team of another user, by slug: %d", code)
	}
	if code := a.status(http.MethodGet, "/teams/"+teamB.ID, nil); code != http.StatusNotFound {
		t.Fatalf("a team of another user: %d", code)
	}
	if code := a.status(http.MethodGet, "/teams/"+teamB.ID+"/members", nil); code != http.StatusNotFound {
		t.Fatalf("the members of a team of another user: %d", code)
	}

	// Both teams have a project ENG: the key is unique in a team.
	projectA := a.mustCreate("/projects", map[string]string{"name": "Engine", "key": "ENG"})
	projectB := b.mustCreate("/projects", map[string]string{"name": "Engine", "key": "ENG"})
	_, data = b.do(http.MethodGet, "/projects/"+projectB+"/states", nil)
	var statesB []struct{ ID, Name string }
	b.mustJSON(data, &statesB)
	stateB := statesB[0].ID
	labelB := b.mustCreate("/labels", map[string]string{"name": "bug"})
	a.mustCreate("/labels", map[string]string{"name": "bug"})
	skillB := b.mustCreate("/skills", map[string]string{"name": "Secret skill"})
	workflowB := b.mustCreate("/workflows", map[string]any{"slug": "hotfix", "yaml": "name: hotfix\non: {states: [Todo]}\nsteps:\n  - {note: hi}\n"})
	taskB := b.mustCreate("/tasks", map[string]any{"title": "B's task", "projectId": projectB, "labelIds": []string{labelB}})
	taskA := a.mustCreate("/tasks", map[string]any{"title": "A's task", "projectId": projectA})
	resp, data := upload(t, b, taskB, "secret.txt", "text/plain", []byte("secret"))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload: %d %s", resp.StatusCode, data)
	}
	var att struct{ ID string }
	b.mustJSON(data, &att)
	prB := b.mustCreate("/tasks/"+taskB+"/pull-requests", map[string]string{"url": "https://github.com/b/app/pull/1"})
	claim(t, b, 4242)

	// The identifier ENG-1 is the task of the team of the request.
	for _, c := range []*client{a, b} {
		_, data := c.do(http.MethodGet, "/tasks/ENG-1", nil)
		var got taskView
		c.mustJSON(data, &got)
		if want := map[*client]string{a: taskA, b: taskB}[c]; got.ID != want {
			t.Fatalf("ENG-1 of the team: %s, want %s", got.ID, want)
		}
	}

	// The lists of A have nothing of team B.
	for _, path := range []string{"/projects?includeArchived=true", "/states", "/labels", "/skills", "/workflows", "/tasks", "/users", "/github"} {
		resp, data := a.do(http.MethodGet, path, nil)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, resp.StatusCode, data)
		}
		for _, id := range []string{projectB, stateB, labelB, skillB, workflowB, taskB, "b@example.com", "4242"} {
			if bytes.Contains(data, []byte(id)) {
				t.Errorf("GET %s shows %s of team B: %s", path, id, data)
			}
		}
	}
	if _, data := a.do(http.MethodGet, "/states?projectId="+projectB, nil); strings.TrimSpace(string(data)) != "[]" {
		t.Errorf("states of a project of team B: %s", data)
	}

	// Each id route of a resource of team B is not found.
	routes := []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/projects/" + projectB, nil},
		{http.MethodPatch, "/projects/" + projectB, map[string]string{"name": "x"}},
		{http.MethodDelete, "/projects/" + projectB, nil},
		{http.MethodGet, "/projects/" + projectB + "/states", nil},
		{http.MethodPost, "/projects/" + projectB + "/states", map[string]string{"name": "QA", "category": "in_progress"}},
		{http.MethodGet, "/projects/" + projectB + "/workflows", nil},
		{http.MethodPost, "/projects/" + projectB + "/workflows/" + workflowB, map[string]any{}},
		{http.MethodPost, "/projects/" + projectB + "/workflows/install-templates", map[string]any{}},
		{http.MethodPost, "/projects/" + projectB + "/table/install", map[string]any{}},
		{http.MethodGet, "/projects/" + projectB + "/repos", nil},
		{http.MethodPatch, "/states/" + stateB, map[string]string{"name": "x"}},
		{http.MethodDelete, "/states/" + stateB, nil},
		{http.MethodDelete, "/labels/" + labelB, nil},
		{http.MethodGet, "/skills/" + skillB, nil},
		{http.MethodPatch, "/skills/" + skillB, map[string]string{"name": "x"}},
		{http.MethodDelete, "/skills/" + skillB, nil},
		{http.MethodGet, "/workflows/" + workflowB, nil},
		{http.MethodPost, "/workflows/" + workflowB, map[string]any{"yaml": "name: hotfix\non: {states: [Todo]}\nsteps:\n  - {note: x}\n"}},
		{http.MethodDelete, "/workflows/" + workflowB, nil},
		{http.MethodGet, "/tasks/" + taskB, nil},
		{http.MethodPatch, "/tasks/" + taskB, map[string]string{"title": "x"}},
		{http.MethodDelete, "/tasks/" + taskB, nil},
		{http.MethodGet, "/tasks/" + taskB + "/attachments", nil},
		{http.MethodGet, "/tasks/" + taskB + "/pull-requests", nil},
		{http.MethodPost, "/tasks/" + taskB + "/pull-requests", map[string]string{"url": "https://github.com/b/app/pull/2"}},
		{http.MethodGet, "/tasks/" + taskB + "/room", nil},
		{http.MethodGet, "/tasks/" + taskB + "/room/events", nil},
		{http.MethodPost, "/tasks/" + taskB + "/room/messages", map[string]string{"text": "hi"}},
		{http.MethodPost, "/tasks/" + taskB + "/room/resolve", map[string]string{"action": "accept"}},
		{http.MethodDelete, "/attachments/" + att.ID, nil},
		{http.MethodDelete, "/pull-requests/" + prB, nil},
	}
	for _, r := range routes {
		if code := a.status(r.method, r.path, r.body); code != http.StatusNotFound {
			t.Errorf("%s %s of team B: %d, want 404", r.method, r.path, code)
		}
	}
	if resp, _ := upload(t, a, taskB, "x.txt", "text/plain", []byte("x")); resp.StatusCode != http.StatusNotFound {
		t.Errorf("upload to a task of team B: %d", resp.StatusCode)
	}
	if resp, err := http.Get(base + "/attachments/" + att.ID + "/content?token=" + a.token + "&team=" + teamA); err != nil || resp.StatusCode != http.StatusNotFound {
		t.Errorf("content of a file of team B: %v %v", resp.StatusCode, err)
	}
	if code := streamStatus(t, base+"/tasks/"+taskB+"/room/stream?token="+a.token+"&team="+teamA); code != http.StatusNotFound {
		t.Errorf("the room stream of a task of team B: %d", code)
	}
	if code := streamStatus(t, base+"/tasks/"+taskA+"/room/stream?token="+a.token+"&team="+teamA); code != http.StatusOK {
		t.Errorf("the room stream of a task of team A: %d", code)
	}

	// A body cannot name a resource of team B either.
	if code := a.status(http.MethodPost, "/tasks", map[string]any{"title": "x", "projectId": projectB}); code != http.StatusNotFound {
		t.Errorf("a task in a project of team B: %d", code)
	}
	if code := a.status(http.MethodPost, "/tasks", map[string]any{"title": "x", "parentId": taskB}); code != http.StatusBadRequest {
		t.Errorf("a sub-task of a task of team B: %d", code)
	}
	if code := a.status(http.MethodPatch, "/tasks/"+taskA, map[string]any{"projectId": projectB}); code != http.StatusBadRequest {
		t.Errorf("a move to a project of team B: %d", code)
	}
	_, data = a.do(http.MethodPatch, "/tasks/"+taskA, map[string]any{"labelIds": []string{labelB}})
	if bytes.Contains(data, []byte(labelB)) {
		t.Errorf("a label of team B on a task of team A: %s", data)
	}
	_, data = a.do(http.MethodGet, "/projects/"+projectA+"/states", nil)
	var statesA []struct{ ID string }
	a.mustJSON(data, &statesA)
	if code := a.status(http.MethodPatch, "/states/"+statesA[0].ID, map[string]string{"handler": "owner", "skillId": skillB}); code != http.StatusBadRequest {
		t.Errorf("a skill of team B in a state of team A: %d", code)
	}
	if code := a.status(http.MethodPost, "/projects/"+projectA+"/workflows/"+workflowB, map[string]any{}); code != http.StatusNotFound {
		t.Errorf("a workflow of team B in a project of team A: %d", code)
	}

	// Team B still has all of it.
	for _, path := range []string{"/projects/" + projectB, "/tasks/" + taskB, "/skills/" + skillB, "/workflows/" + workflowB} {
		if code := b.status(http.MethodGet, path, nil); code != http.StatusOK {
			t.Errorf("GET %s by team B: %d", path, code)
		}
	}
	if _, data := b.do(http.MethodGet, "/users", nil); !bytes.Contains(data, []byte("b@example.com")) || bytes.Contains(data, []byte("a@example.com")) {
		t.Errorf("users of team B: %s", data)
	}
}

// streamStatus opens an event stream and returns its status code.
func streamStatus(t *testing.T, url string) int {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// TestTurnTokenTeamOverridesTheHeader: an agent works in the team of the
// task of its turn, whatever team the header names.
func TestTurnTokenTeamOverridesTheHeader(t *testing.T) {
	f := newTableFixture(t)
	c := f.c
	other := c.createTeam("Other", "other")
	otherProject := (&client{t: t, base: c.base, token: c.token, team: other.ID}).mustCreate("/projects", map[string]string{"name": "Other", "key": "OTH"})

	taskID := c.mustCreate("/tasks", map[string]any{"title": "Export", "projectId": f.projectID})
	c.do(http.MethodPost, "/tasks/"+taskID+"/room/messages", map[string]string{"text": "Please start."})
	owner := f.mustClaim("turn")

	agent := f.asAgent(owner)
	agent.team = other.ID
	resp, data := agent.do(http.MethodGet, "/tasks/"+taskID, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the task of the turn, with the header of another team: %d %s", resp.StatusCode, data)
	}
	_, data = agent.do(http.MethodGet, "/projects", nil)
	if !bytes.Contains(data, []byte(f.projectID)) || bytes.Contains(data, []byte(otherProject)) {
		t.Fatalf("the projects of the agent are of the team of its task: %s", data)
	}
	sub := agent.mustCreate("/tasks", map[string]any{"title": "A sub-task", "parentId": taskID})
	if code := c.status(http.MethodGet, "/tasks/"+sub, nil); code != http.StatusOK {
		t.Fatalf("a sub-task of the agent is in the team of its turn: %d", code)
	}
	if code := agent.status(http.MethodGet, "/projects/"+otherProject, nil); code != http.StatusNotFound {
		t.Fatalf("a project of the team of the header: %d", code)
	}
}

// TestTeamScopedRequestWithoutATeamIsABadRequest covers the rule that a
// team-scoped request must select its team, also when the user has only one.
func TestTeamScopedRequestWithoutATeamIsABadRequest(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{})
	base := srv.URL + "/api"
	a := &client{t: t, base: base}
	_, data := a.do(http.MethodPost, "/auth/register", map[string]string{"email": "a@example.com", "password": "secret123", "name": "A"})
	var reg struct{ Token string }
	a.mustJSON(data, &reg)
	a.token = reg.Token

	// One team: a request without a team is refused, a user route is not.
	noHeader := &client{t: t, base: base, token: a.token}
	if code := noHeader.status(http.MethodGet, "/projects", nil); code != http.StatusBadRequest {
		t.Fatalf("a request without a team, one team: %d", code)
	}
	if code := noHeader.status(http.MethodPost, "/projects", map[string]string{"name": "Engine", "key": "ENG"}); code != http.StatusBadRequest {
		t.Fatalf("a create without a team, one team: %d", code)
	}
	if code := noHeader.status(http.MethodGet, "/runtimes", nil); code != http.StatusOK {
		t.Fatalf("a user route without a team: %d", code)
	}
	a.useFirstTeam()
	project := a.mustCreate("/projects", map[string]string{"name": "Engine", "key": "ENG"})
	if code := noHeader.status(http.MethodGet, "/projects/"+project, nil); code != http.StatusBadRequest {
		t.Fatalf("a project without a team: %d", code)
	}

	// The slug selects the team as well as the id.
	var teams []teamView
	_, data = a.do(http.MethodGet, "/teams", nil)
	a.mustJSON(data, &teams)
	bySlug := &client{t: t, base: base, token: a.token, team: teams[0].Slug}
	if code := bySlug.status(http.MethodGet, "/projects/"+project, nil); code != http.StatusOK {
		t.Fatalf("a request with the slug of the team: %d", code)
	}

	// A header for a team of another user is not found.
	b := addUser(t, st, base, "b@example.com")
	if code := b.status(http.MethodGet, "/projects", nil); code != http.StatusBadRequest {
		t.Fatalf("a request without a team, no team: %d", code)
	}
	other := b.createTeam("B Team", "b-team")
	if code := (&client{t: t, base: base, token: a.token, team: other.ID}).status(http.MethodGet, "/projects", nil); code != http.StatusNotFound {
		t.Fatalf("a header for a team of another user: %d", code)
	}
}
