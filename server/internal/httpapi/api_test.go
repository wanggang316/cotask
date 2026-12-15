package httpapi_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/gump/cotask/server/internal/auth"
	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/db"
	"github.com/gump/cotask/server/internal/httpapi"
	"github.com/gump/cotask/server/internal/store"
)

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	return newTestServerWith(t, config.Config{})
}

// newTestServerWith starts a server with the given configuration. The CORS
// origin and the upload directory are set for the test.
func newTestServerWith(t *testing.T, cfg config.Config) *httptest.Server {
	t.Helper()
	srv, _ := newTestServerAndStore(t, cfg)
	return srv
}

// newTestServerAndStore starts a server and returns its store too, for a
// test that needs data that the API cannot make, such as a second user.
func newTestServerAndStore(t *testing.T, cfg config.Config) (*httptest.Server, *store.Store) {
	t.Helper()
	srv, st, _ := newTestServerStoreAndAPI(t, cfg)
	return srv, st
}

// newTestServerStoreAndAPI also returns the API, for a test that runs what
// the server runs beside the requests, such as the sweeper.
func newTestServerStoreAndAPI(t *testing.T, cfg config.Config) (*httptest.Server, *store.Store, *httpapi.API) {
	t.Helper()
	cfg.CORSOrigin, cfg.UploadDir = "*", t.TempDir()
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	st := store.New(database)
	api := httpapi.New(st, auth.NewIssuer("test-secret"), cfg)
	srv := httptest.NewServer(api.Router())
	t.Cleanup(srv.Close)
	return srv, st, api
}

type client struct {
	t     *testing.T
	base  string
	token string
	turn  string // the token of a turn, as the CLI sends it for an agent
	team  string // the team of the requests, sent as X-Cotask-Team
}

// useFirstTeam makes the first team of the user the team of the requests.
func (c *client) useFirstTeam() {
	c.t.Helper()
	resp, data := c.do(http.MethodGet, "/teams", nil)
	var teams []struct{ ID string }
	c.mustJSON(data, &teams)
	if resp.StatusCode != http.StatusOK || len(teams) == 0 {
		c.t.Fatalf("teams: %d %s", resp.StatusCode, data)
	}
	c.team = teams[0].ID
}

func (c *client) do(method, path string, body any) (*http.Response, []byte) {
	c.t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.base+path, rdr)
	if err != nil {
		c.t.Fatalf("request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.turn != "" {
		req.Header.Set("X-Cotask-Turn-Token", c.turn)
	}
	if c.team != "" {
		req.Header.Set("X-Cotask-Team", c.team)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatalf("do: %v", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp, data
}

func (c *client) mustJSON(data []byte, dst any) {
	c.t.Helper()
	if err := json.Unmarshal(data, dst); err != nil {
		c.t.Fatalf("unmarshal %s: %v", data, err)
	}
}

func TestFullFlow(t *testing.T) {
	srv := newTestServer(t)
	c := &client{t: t, base: srv.URL + "/api"}

	// status -> uninitialized
	resp, data := c.do(http.MethodGet, "/auth/status", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("status code %d", resp.StatusCode)
	}
	var status struct{ Initialized bool }
	c.mustJSON(data, &status)
	if status.Initialized {
		t.Fatal("expected uninitialized instance")
	}

	// register
	resp, data = c.do(http.MethodPost, "/auth/register", map[string]string{
		"email": "g@example.com", "password": "secret123", "name": "Gump",
	})
	if resp.StatusCode != 200 {
		t.Fatalf("register: %d %s", resp.StatusCode, data)
	}
	var authResp struct {
		Token string
		User  struct{ Email string }
	}
	c.mustJSON(data, &authResp)
	if authResp.Token == "" || authResp.User.Email != "g@example.com" {
		t.Fatalf("bad auth response: %s", data)
	}
	c.token = authResp.Token
	c.useFirstTeam()

	// the default policy (allowlist, empty) refuses a second user
	if resp, _ = c.do(http.MethodPost, "/auth/register", map[string]string{"email": "x@y.z", "password": "secret123"}); resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on second register, got %d", resp.StatusCode)
	}

	// unauthenticated request rejected
	noauth := &client{t: t, base: srv.URL + "/api"}
	if resp, _ = noauth.do(http.MethodGet, "/tasks", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", resp.StatusCode)
	}

	// create project
	resp, data = c.do(http.MethodPost, "/projects", map[string]string{"name": "Engineering", "key": "ENG"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create project: %d %s", resp.StatusCode, data)
	}
	var project struct{ ID, Key string }
	c.mustJSON(data, &project)

	// create tasks: two in project, one inbox
	mk := func(body map[string]any) (id, identifier, statusStr string) {
		resp, data := c.do(http.MethodPost, "/tasks", body)
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create task: %d %s", resp.StatusCode, data)
		}
		var task struct{ ID, Identifier, Status string }
		c.mustJSON(data, &task)
		return task.ID, task.Identifier, task.Status
	}
	id1, ident1, _ := mk(map[string]any{"title": "Set up CI", "status": "todo", "priority": 3, "projectId": project.ID})
	_, ident2, _ := mk(map[string]any{"title": "Write docs", "status": "backlog", "priority": 1, "projectId": project.ID})
	_, ident3, _ := mk(map[string]any{"title": "Buy milk"})

	if ident1 != "ENG-1" || ident2 != "ENG-2" || ident3 != "TASK-1" {
		t.Fatalf("unexpected identifiers: %s %s %s", ident1, ident2, ident3)
	}

	// filter by status
	listIdents := func(query string) []string {
		_, data := c.do(http.MethodGet, "/tasks"+query, nil)
		var tasks []struct{ Identifier string }
		c.mustJSON(data, &tasks)
		out := make([]string, len(tasks))
		for i, tk := range tasks {
			out[i] = tk.Identifier
		}
		return out
	}
	if got := listIdents("?status=todo"); len(got) != 1 || got[0] != "ENG-1" {
		t.Fatalf("status filter: %v", got)
	}
	if got := listIdents("?noProject=true"); len(got) != 1 || got[0] != "TASK-1" {
		t.Fatalf("noProject filter: %v", got)
	}
	if got := listIdents("?projectId=" + project.ID); len(got) != 2 {
		t.Fatalf("project filter: %v", got)
	}
	if got := listIdents("?search=milk"); len(got) != 1 || got[0] != "TASK-1" {
		t.Fatalf("search filter: %v", got)
	}

	// transition to done sets completedAt
	resp, data = c.do(http.MethodPatch, "/tasks/"+id1, map[string]any{"status": "done"})
	if resp.StatusCode != 200 {
		t.Fatalf("update: %d %s", resp.StatusCode, data)
	}
	var updated struct {
		Status      string
		CompletedAt *string
	}
	c.mustJSON(data, &updated)
	if updated.Status != "done" || updated.CompletedAt == nil {
		t.Fatalf("expected done+completedAt, got %s", data)
	}

	// clearing projectId via explicit null
	_, data = c.do(http.MethodPatch, "/tasks/"+id1, map[string]any{"projectId": nil})
	var cleared struct{ ProjectID *string }
	c.mustJSON(data, &cleared)
	if cleared.ProjectID != nil {
		t.Fatalf("expected null projectId, got %v", *cleared.ProjectID)
	}
}

// restartTestServer closes the HTTP server and reopens its SQLite file.
func restartTestServer(t *testing.T, srv *httptest.Server, st *store.Store, c *client) (*httptest.Server, *store.Store, *httpapi.API) {
	t.Helper()
	var path string
	if err := st.DB().QueryRow("SELECT file FROM pragma_database_list WHERE name='main'").Scan(&path); err != nil {
		t.Fatal(err)
	}
	srv.Close()
	if err := st.DB().Close(); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	st = store.New(d)
	api := httpapi.New(st, auth.NewIssuer("test-secret"), config.Config{UploadDir: t.TempDir(), CORSOrigin: "*"})
	srv = httptest.NewServer(api.Router())
	t.Cleanup(srv.Close)
	c.base = srv.URL + "/api"
	return srv, st, api
}
