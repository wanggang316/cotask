package httpapi_test

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/gump/cotask/server/internal/config"
)

const hookSecret = "hook-secret"

// hook sends a webhook event as GitHub does, signed with the secret.
func hook(t *testing.T, base, event, secret string, payload any) int {
	t.Helper()
	body, _ := json.Marshal(payload)
	req, _ := http.NewRequest(http.MethodPost, base+"/github/webhook", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Event", event)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	req.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

type prView struct {
	ID, Repo, URL, Title, State, HeadRef, Checks string
	Number, Additions                            int
	Live                                         bool
	FailedChecks                                 []string
}

// prEvent is an event of a pull request of the installation 900.
func prEvent(action, state string, merged bool, sha string) map[string]any {
	return map[string]any{
		"action":       action,
		"installation": map[string]any{"id": 900},
		"repository":   map[string]any{"full_name": "acme/app"},
		"pull_request": map[string]any{
			"number": 7, "html_url": "https://github.com/acme/app/pull/7", "title": "Add the export",
			"body": "", "state": state, "merged": merged, "draft": false, "additions": 40, "deletions": 2,
			"head": map[string]any{"ref": "cotask/eng-1", "sha": sha},
			"base": map[string]any{"ref": "main"},
		},
	}
}

// installState returns the state of the install URL of the team of c.
func installState(t *testing.T, c *client) string {
	t.Helper()
	_, data := c.do(http.MethodGet, "/github", nil)
	var v githubView
	c.mustJSON(data, &v)
	u, err := url.Parse(v.InstallURL)
	if err != nil || u.Query().Get("state") == "" {
		t.Fatalf("install URL without a state: %q", v.InstallURL)
	}
	return u.Query().Get("state")
}

// setup sends the browser to the setup URL, as GitHub does after an
// installation, with a state and the code of the person. It returns the
// page of the redirect.
func setup(t *testing.T, c *client, installation int, state, code string) string {
	t.Helper()
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	q := url.Values{"installation_id": {strconv.Itoa(installation)}, "setup_action": {"install"}, "state": {state}}
	if code != "" {
		q.Set("code", code)
	}
	resp, err := noFollow.Get(c.base + "/github/setup?" + q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		t.Fatalf("setup: %d", resp.StatusCode)
	}
	return resp.Header.Get("Location")
}

// claim gives an installation to the team of c: the person can access it on
// GitHub.
func claim(t *testing.T, c *client, installation int) {
	t.Helper()
	if page := setup(t, c, installation, installState(t, c), strconv.Itoa(installation)); strings.Contains(page, "github_error") {
		t.Fatalf("claim %d: %s", installation, page)
	}
}

// fakeGitHub answers the OAuth and API calls of the setup URL. The code of
// a person is the list of the installations that the person can access,
// separated by commas; "bad" is a code that GitHub refuses.
func fakeGitHub(t *testing.T) string {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login/oauth/access_token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		if r.Form.Get("client_id") != "client-id" || r.Form.Get("client_secret") != "client-secret" || r.Form.Get("code") == "bad" {
			json.NewEncoder(w).Encode(map[string]string{"error": "bad_verification_code"})
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"access_token": "token:" + r.Form.Get("code")})
	})
	mux.HandleFunc("GET /user/installations", func(w http.ResponseWriter, r *http.Request) {
		ids, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer token:")
		if !ok {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		list := []map[string]any{}
		for _, id := range strings.Split(ids, ",") {
			n, _ := strconv.Atoi(id)
			list = append(list, map[string]any{
				"id": n, "repository_selection": "all",
				"account": map[string]any{"login": "acct-" + id, "type": "User"},
			})
		}
		json.NewEncoder(w).Encode(map[string]any{"total_count": len(list), "installations": list})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

// githubConfig is a server with the App, its webhook and its OAuth client,
// against a fake GitHub.
func githubConfig(t *testing.T) config.Config {
	gh := fakeGitHub(t)
	return config.Config{
		GitHubSecret: hookSecret, GitHubApp: "cotask-test",
		GitHubClientID: "client-id", GitHubClientSecret: "client-secret", GitHubURL: gh, GitHubAPIURL: gh,
	}
}

func TestPullRequestIsLinkedKeptCurrentAndEndsTheTask(t *testing.T) {
	f := newTableFixture(t)
	// The fixture has no secret: the webhook is closed.
	if code := hook(t, f.c.base, "pull_request", hookSecret, prEvent("opened", "open", false, "sha1")); code != http.StatusServiceUnavailable {
		t.Fatalf("a webhook without a secret on the server: %d", code)
	}

	f = newTableFixtureOn(t, newTestServerWith(t, githubConfig(t)))
	c := f.c
	_, data := c.do(http.MethodPost, "/tasks", map[string]any{"title": "Add the export", "projectId": f.projectID, "stateId": f.states["Todo"]})
	var task taskView
	c.mustJSON(data, &task)
	prs := func() []prView {
		_, data := c.do(http.MethodGet, "/tasks/"+task.ID, nil)
		var t struct{ PullRequests []prView }
		c.mustJSON(data, &t)
		return t.PullRequests
	}

	// The builder names its pull request in its result: the task has the link.
	f.complete(f.mustClaim("workspace"), `{"path":"/tmp/ws/ENG-1"}`, "")
	build := f.mustClaim("turn")
	f.deliver(build, "done", "## Changes\nPR: https://github.com/acme/app/pull/7\n")
	f.complete(build, "", "sess")
	if got := prs(); len(got) != 1 || got[0].Number != 7 || got[0].Repo != "acme/app" || got[0].Live || got[0].State != "open" {
		t.Fatalf("link from the result: %+v", got)
	}

	if code := hook(t, c.base, "pull_request", "wrong-secret", prEvent("opened", "open", false, "sha1")); code != http.StatusUnauthorized {
		t.Fatalf("a wrong signature: %d", code)
	}
	// An event of an installation that no team claimed, or an event
	// without an installation, changes nothing.
	unnamed := prEvent("opened", "open", false, "sha1")
	delete(unnamed, "installation")
	for _, ev := range []map[string]any{prEvent("opened", "open", false, "sha1"), unnamed} {
		if code := hook(t, c.base, "pull_request", hookSecret, ev); code != 200 {
			t.Fatalf("webhook: %d", code)
		}
		if got := prs(); len(got) != 1 || got[0].Live {
			t.Fatalf("an event of no team: %+v", got)
		}
	}

	// The webhook of the installation of the team gives the live state.
	claim(t, c, 900)
	if code := hook(t, c.base, "pull_request", hookSecret, prEvent("opened", "open", false, "sha1")); code != 200 {
		t.Fatalf("webhook: %d", code)
	}
	got := prs()
	if len(got) != 1 || !got[0].Live || got[0].Title != "Add the export" || got[0].HeadRef != "cotask/eng-1" || got[0].Additions != 40 || got[0].Checks != "" {
		t.Fatalf("after the webhook: %+v", got)
	}

	// Let the review pass so that no agent works when the checks fail.
	review := f.mustClaim("turn")
	f.deliver(review, "done", "## Standards\nNone.\n")
	f.complete(review, "", "sess")
	accept := f.mustClaim("turn") // the owner, in Reviewed
	f.deliver(accept, "escalate", "Please look at this before the merge.")
	f.complete(accept, "", "sess-owner")

	check := func(name, status, conclusion string) {
		t.Helper()
		code := hook(t, c.base, "check_run", hookSecret, map[string]any{
			"installation": map[string]any{"id": 900},
			"repository":   map[string]any{"full_name": "acme/app"},
			"check_run":    map[string]any{"name": name, "head_sha": "sha1", "status": status, "conclusion": conclusion},
		})
		if code != 200 {
			t.Fatalf("check webhook: %d", code)
		}
	}
	check("test", "in_progress", "")
	if got := prs(); got[0].Checks != "pending" {
		t.Fatalf("a running check: %+v", got[0])
	}
	check("test", "completed", "failure")
	check("lint", "completed", "success")
	if got := prs(); got[0].Checks != "failure" || strings.Join(got[0].FailedChecks, ",") != "test" {
		t.Fatalf("a failed check: %+v", got[0])
	}
	// Failed checks wake the owner.
	wake := f.mustClaim("turn")
	if wake.Env["COTASK_ROLE"] != "owner" || !strings.Contains(wake.Prompt, "The checks of the pull request <<COTASK_TEXT_") || !strings.Contains(wake.Prompt, "\nhttps://github.com/acme/app/pull/7\n") {
		t.Fatalf("the owner must wake for the failed checks:\n%s", wake.Prompt)
	}
	f.deliver(wake, "handled", "I saw the failed check.")
	f.complete(wake, "", "sess-owner")

	// A new commit has its own checks.
	hook(t, c.base, "pull_request", hookSecret, prEvent("synchronize", "open", false, "sha2"))
	if got := prs(); got[0].Checks != "" {
		t.Fatalf("checks of a new head: %+v", got[0])
	}

	// A person merges on GitHub: the task is done.
	if code := hook(t, c.base, "pull_request", hookSecret, prEvent("closed", "closed", true, "sha2")); code != 200 {
		t.Fatalf("merge webhook: %d", code)
	}
	if got := prs(); got[0].State != "merged" {
		t.Fatalf("after the merge: %+v", got[0])
	}
	if done := f.task(task.ID); done.State != "Done" || done.RoomStatus != "done" {
		t.Fatalf("the task of a merged pull request: %+v", done)
	}
	_, data = c.do(http.MethodGet, "/tasks/"+task.ID+"/room/events", nil)
	for _, want := range []string{`"action":"linked"`, `"action":"checks_failed"`, `"action":"merged"`, `"by":"github"`} {
		if !strings.Contains(string(data), want) {
			t.Fatalf("the timeline needs %s: %s", want, data)
		}
	}
}

func TestPullRequestOfNoTaskIsIgnoredAndALinkCanBeMadeByHand(t *testing.T) {
	f := newTableFixtureOn(t, newTestServerWith(t, githubConfig(t)))
	c := f.c
	claim(t, c, 900)
	ev := prEvent("opened", "open", false, "sha1")
	ev["pull_request"].(map[string]any)["head"] = map[string]any{"ref": "feature/other", "sha": "sha1"}
	if code := hook(t, c.base, "pull_request", hookSecret, ev); code != 200 {
		t.Fatalf("a pull request of no task: %d", code)
	}

	_, data := c.do(http.MethodPost, "/tasks", map[string]any{"title": "Export", "projectId": f.projectID})
	var task taskView
	c.mustJSON(data, &task)
	if resp, _ := c.do(http.MethodPost, "/tasks/"+task.ID+"/pull-requests", map[string]string{"url": "not a link"}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("a link that is not a pull request: %d", resp.StatusCode)
	}
	resp, data := c.do(http.MethodPost, "/tasks/"+task.ID+"/pull-requests", map[string]string{"url": "https://github.com/acme/app/pull/9"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("link by hand: %d %s", resp.StatusCode, data)
	}
	var pr prView
	c.mustJSON(data, &pr)

	// A title that names the task links the pull request too.
	ev = prEvent("opened", "open", false, "sha1")
	p := ev["pull_request"].(map[string]any)
	p["number"], p["html_url"], p["title"] = 11, "https://github.com/acme/app/pull/11", "Fix the header (ENG-1)"
	p["head"] = map[string]any{"ref": "fix/header", "sha": "sha9"}
	hook(t, c.base, "pull_request", hookSecret, ev)
	_, data = c.do(http.MethodGet, "/tasks/"+task.ID+"/pull-requests", nil)
	var list []prView
	c.mustJSON(data, &list)
	if len(list) != 2 {
		t.Fatalf("pull requests of the task: %s", data)
	}

	if resp, _ := c.do(http.MethodDelete, "/pull-requests/"+pr.ID, nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("remove a link: %d", resp.StatusCode)
	}
}

type installationView struct {
	ID                   int64
	Account, AccountType string
	AllRepos, Suspended  bool
	Repos                []string
	ManageURL            string
}

type githubView struct {
	AppSlug, InstallURL string
	Webhook, Verify     bool
	Installations       []installationView
}

func TestInstallationsOfTheAppAreKeptFromItsEvents(t *testing.T) {
	// A server without the App: the page has nothing to install.
	bare := newTableFixture(t)
	var none githubView
	_, data := bare.c.do(http.MethodGet, "/github", nil)
	bare.c.mustJSON(data, &none)
	if none.AppSlug != "" || none.InstallURL != "" || none.Webhook || none.Verify || len(none.Installations) != 0 {
		t.Fatalf("a server without the App: %s", data)
	}
	// A server without the OAuth client of the App cannot verify an
	// installation: it gives no install URL.
	noClient := newTableFixtureOn(t, newTestServerWith(t, config.Config{GitHubSecret: hookSecret, GitHubApp: "cotask-test"}))
	_, data = noClient.c.do(http.MethodGet, "/github", nil)
	noClient.c.mustJSON(data, &none)
	if none.AppSlug != "cotask-test" || none.InstallURL != "" || none.Verify {
		t.Fatalf("a server without the OAuth client: %s", data)
	}

	cfg := githubConfig(t)
	cfg.AppURL = "https://cotask.example"
	f := newTableFixtureOn(t, newTestServerWith(t, cfg))
	c := f.c
	view := func() githubView {
		t.Helper()
		resp, data := c.do(http.MethodGet, "/github", nil)
		if resp.StatusCode != 200 {
			t.Fatalf("github: %d %s", resp.StatusCode, data)
		}
		var v githubView
		c.mustJSON(data, &v)
		return v
	}
	send := func(event string, payload map[string]any) {
		t.Helper()
		if code := hook(t, c.base, event, hookSecret, payload); code != 200 {
			t.Fatalf("%s webhook: %d", event, code)
		}
	}
	// Also an instance with one team signs the team in the install URL.
	if v := view(); v.AppSlug != "cotask-test" || !strings.HasPrefix(v.InstallURL, "https://github.com/apps/cotask-test/installations/new?state=") ||
		!v.Webhook || !v.Verify || len(v.Installations) != 0 {
		t.Fatalf("before an installation: %+v", v)
	}

	// The event of an installation comes first: no team has it yet.
	acme := map[string]any{
		"id": 501, "repository_selection": "selected",
		"account": map[string]any{"login": "acme", "type": "Organization", "avatar_url": "https://avatars.example/acme"},
	}
	send("installation", map[string]any{
		"action": "created", "installation": acme,
		"repositories": []map[string]any{{"full_name": "acme/app"}},
	})
	if v := view(); len(v.Installations) != 0 {
		t.Fatalf("an installation that no team claimed: %+v", v)
	}
	// GitHub sends the browser to the setup URL; the server verifies the
	// installation and gives it to the team.
	if page := setup(t, c, 501, installState(t, c), "501"); page != "https://cotask.example/t/default/settings?tab=integrations" {
		t.Fatalf("setup: %s", page)
	}
	v := view()
	if len(v.Installations) != 1 || v.Installations[0].Account != "acct-501" || strings.Join(v.Installations[0].Repos, ",") != "acme/app" {
		t.Fatalf("after the setup, the account that GitHub gave and the repositories of the event: %+v", v)
	}
	// The next event of the installation keeps it current.
	send("installation", map[string]any{"action": "new_permissions_accepted", "installation": acme})
	v = view()
	in := v.Installations[0]
	if in.ID != 501 || in.Account != "acme" || in.AccountType != "Organization" || in.AllRepos || in.Suspended ||
		strings.Join(in.Repos, ",") != "acme/app" || in.ManageURL != "https://github.com/organizations/acme/settings/installations/501" {
		t.Fatalf("the installation: %+v", in)
	}

	send("installation_repositories", map[string]any{
		"action": "added", "installation": acme,
		"repositories_added": []map[string]any{{"full_name": "acme/web"}},
	})
	send("installation_repositories", map[string]any{
		"action": "removed", "installation": acme,
		"repositories_removed": []map[string]any{{"full_name": "acme/app"}},
	})
	if in := view().Installations[0]; strings.Join(in.Repos, ",") != "acme/web" {
		t.Fatalf("after a change of the repositories: %+v", in)
	}

	send("installation", map[string]any{"action": "suspend", "installation": acme})
	if in := view().Installations[0]; !in.Suspended || in.Account != "acme" || len(in.Repos) != 1 {
		t.Fatalf("after suspend: %+v", in)
	}
	send("installation", map[string]any{"action": "unsuspend", "installation": acme})
	if in := view().Installations[0]; in.Suspended {
		t.Fatalf("after unsuspend: %+v", in)
	}

	// An event of a repository names its installation: the server learns a
	// repository whose event it did not get.
	ev := prEvent("opened", "open", false, "sha1")
	ev["installation"] = map[string]any{"id": 501}
	ev["repository"] = map[string]any{"full_name": "acme/tool", "owner": map[string]any{"login": "acme", "type": "Organization"}}
	send("pull_request", ev)
	if in := view().Installations[0]; strings.Join(in.Repos, ",") != "acme/tool,acme/web" {
		t.Fatalf("a repository from an event of a repository: %+v", in)
	}

	// The setup URL can come before the event of the installation: the
	// account is what GitHub said to the server.
	claim(t, c, 777)
	v = view() // by account: acct-777, acme
	if len(v.Installations) != 2 || v.Installations[0].ID != 777 || v.Installations[0].Account != "acct-777" || !v.Installations[0].AllRepos ||
		v.Installations[0].ManageURL != "https://github.com/settings/installations/777" {
		t.Fatalf("an installation before its event: %+v", v)
	}

	send("installation", map[string]any{"action": "deleted", "installation": acme})
	if v := view(); len(v.Installations) != 1 || v.Installations[0].ID != 777 {
		t.Fatalf("after the removal: %+v", v)
	}
}

// TestSetupClaimsOnlyAnInstallationThatGitHubVerifies: a member with a valid
// state cannot take an installation that the member cannot access on GitHub,
// such as the next id, or one of another team.
func TestSetupClaimsOnlyAnInstallationThatGitHubVerifies(t *testing.T) {
	srv, st := newTestServerAndStore(t, githubConfig(t))
	base := srv.URL + "/api"
	a := &client{t: t, base: base}
	_, data := a.do(http.MethodPost, "/auth/register", map[string]string{"email": "a@example.com", "password": "secret123", "name": "A"})
	var reg struct{ Token string }
	a.mustJSON(data, &reg)
	a.token = reg.Token
	a.useFirstTeam()
	b := addUser(t, st, base, "b@example.com")
	b.team = b.createTeam("B Team", "b-team").ID

	rows := func(id int) int {
		t.Helper()
		var n int
		if err := st.DB().QueryRow(`SELECT COUNT(*) FROM github_installations WHERE id = ?`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	refused := func(what string, page string) {
		t.Helper()
		if !strings.Contains(page, "github_error=") {
			t.Fatalf("%s: the setup did not refuse: %s", what, page)
		}
	}
	installs := func(c *client) []installationView {
		t.Helper()
		_, data := c.do(http.MethodGet, "/github", nil)
		var v githubView
		c.mustJSON(data, &v)
		return v.Installations
	}
	stateA := installState(t, a)

	// A future id: the person of A cannot access it on GitHub.
	refused("an unknown id", setup(t, a, 1001, stateA, "1000"))
	// No code (the App does not ask for the authorization of the person),
	// a code that GitHub refuses, or a state that the server did not sign.
	refused("no code", setup(t, a, 1001, stateA, ""))
	refused("a bad code", setup(t, a, 1001, stateA, "bad"))
	team, _, _ := strings.Cut(stateA, ".")
	refused("a forged state", setup(t, a, 1001, team+".forged", "1001"))
	refused("no state", setup(t, a, 1001, "", "1001"))
	if n := rows(1001); n != 0 {
		t.Fatalf("a refused claim made %d rows", n)
	}

	// B installs the App as 1001: the installation goes to B, and its
	// events go to B.
	claim(t, b, 1001)
	if got := installs(b); len(got) != 1 || got[0].ID != 1001 {
		t.Fatalf("the installation of B: %+v", got)
	}
	// A cannot take it, also when the person of A can access it.
	refused("an id of another team", setup(t, a, 1001, stateA, "1001"))
	if got := installs(a); len(got) != 0 {
		t.Fatalf("A has an installation of B: %+v", got)
	}
	if got := installs(b); len(got) != 1 {
		t.Fatalf("B lost its installation: %+v", got)
	}
	// A claim of its own installation again (an update) works.
	claim(t, b, 1001)
}
