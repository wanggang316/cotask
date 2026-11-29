package httpapi_test

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/models"
)

type joinLinkJSON struct {
	ID, Code, Role string
	UseCount       int
	MaxUses        *int
	DisabledAt     *time.Time
}

func (c *client) createJoinLink(team string, body map[string]any) joinLinkJSON {
	c.t.Helper()
	resp, data := c.do(http.MethodPost, "/teams/"+team+"/join-links", body)
	if resp.StatusCode != http.StatusCreated {
		c.t.Fatalf("create join link: %d %s", resp.StatusCode, data)
	}
	var l joinLinkJSON
	c.mustJSON(data, &l)
	return l
}

// TestSignupPolicyMatrix registers a second user under each policy, with an
// allowed and a refused email, with and without a valid join code.
func TestSignupPolicyMatrix(t *testing.T) {
	policies := map[config.SignupMode]config.SignupPolicy{
		config.SignupOpen:      {Mode: config.SignupOpen},
		config.SignupAllowlist: {Mode: config.SignupAllowlist, Emails: []string{"ada@example.com"}, Domains: []string{"corp.example"}},
		config.SignupClosed:    {Mode: config.SignupClosed},
	}
	emails := map[bool]string{true: "Ada@Example.com", false: "eve@elsewhere.example"}
	for mode, policy := range policies {
		for allowed, email := range emails {
			for _, withCode := range []bool{false, true} {
				name := fmt.Sprintf("%s/allowed=%v/code=%v", mode, allowed, withCode)
				t.Run(name, func(t *testing.T) {
					srv, _ := newTestServerAndStore(t, config.Config{Signup: policy})
					base := srv.URL + "/api"
					owner := &client{t: t, base: base}
					// The first user of an empty instance can always sign up.
					resp, data := owner.do(http.MethodPost, "/auth/register", map[string]string{"email": "o@example.com", "password": "secret123", "name": "O"})
					if resp.StatusCode != http.StatusOK {
						t.Fatalf("first user: %d %s", resp.StatusCode, data)
					}
					var reg struct{ Token string }
					owner.mustJSON(data, &reg)
					owner.token = reg.Token
					owner.useFirstTeam()

					body := map[string]string{"email": email, "password": "secret123", "name": "N"}
					if withCode {
						body["joinCode"] = owner.createJoinLink(owner.team, map[string]any{"role": "member"}).Code
					}
					resp, data = (&client{t: t, base: base}).do(http.MethodPost, "/auth/register", body)
					want := withCode || mode == config.SignupOpen || (mode == config.SignupAllowlist && allowed)
					if got := resp.StatusCode == http.StatusOK; got != want {
						t.Fatalf("register: %d %s; want success %v", resp.StatusCode, data, want)
					}
					if !want {
						if resp.StatusCode != http.StatusForbidden {
							t.Fatalf("a refused sign-up: %d", resp.StatusCode)
						}
						return
					}
					user := &client{t: t, base: base}
					user.mustJSON(data, &reg)
					user.token = reg.Token
					_, data = user.do(http.MethodGet, "/teams", nil)
					var teams []teamView
					user.mustJSON(data, &teams)
					// With a code the user is a member of the team of the link;
					// without one, of no team.
					if withCode && (len(teams) != 1 || teams[0].ID != owner.team || teams[0].Role != "member") {
						t.Fatalf("teams with a code: %s", data)
					}
					if !withCode && len(teams) != 0 {
						t.Fatalf("teams without a code: %s", data)
					}
				})
			}
		}
	}
}

// TestRegisterWithAnInvalidCodeFails refuses a code that is not valid, even
// when the policy allows the email, and makes no user.
func TestRegisterWithAnInvalidCodeFails(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{Signup: config.SignupPolicy{Mode: config.SignupOpen}})
	base := srv.URL + "/api"
	owner := &client{t: t, base: base}
	owner.do(http.MethodPost, "/auth/register", map[string]string{"email": "o@example.com", "password": "secret123"})
	anon := &client{t: t, base: base}
	resp, _ := anon.do(http.MethodPost, "/auth/register", map[string]string{"email": "x@example.com", "password": "secret123", "joinCode": "nope"})
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("an invalid code: %d", resp.StatusCode)
	}
	if n, _ := st.CountUsers(t.Context()); n != 1 {
		t.Fatalf("users: %d", n)
	}
	resp, _ = anon.do(http.MethodPost, "/auth/register", map[string]string{"email": "O@example.com", "password": "secret123"})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("a taken email: %d", resp.StatusCode)
	}
	_, data := anon.do(http.MethodGet, "/auth/status", nil)
	var status struct{ Signup string }
	anon.mustJSON(data, &status)
	if status.Signup != "open" {
		t.Fatalf("status: %s", data)
	}
}

// TestJoinLinksAreManagedByOwnersAndAdmins covers the routes of join links
// and the roles that can use them.
func TestJoinLinksAreManagedByOwnersAndAdmins(t *testing.T) {
	f := newRoleFixture(t)
	links := "/teams/" + f.team + "/join-links"
	owner, admin, member := f.as[models.RoleOwner], f.as[models.RoleAdmin], f.as[models.RoleMember]

	adminLink := admin.createJoinLink(f.team, map[string]any{"role": "admin", "maxUses": 2})
	if adminLink.Role != "admin" || adminLink.MaxUses == nil || *adminLink.MaxUses != 2 {
		t.Fatalf("link of the admin: %+v", adminLink)
	}
	if l := owner.createJoinLink(f.team, map[string]any{}); l.Role != "member" {
		t.Fatalf("the default role: %+v", l)
	}
	for name, c := range map[string]struct {
		as   *client
		body map[string]any
		want int
	}{
		"owner role by the owner": {owner, map[string]any{"role": "owner"}, http.StatusBadRequest},
		"owner role by an admin":  {admin, map[string]any{"role": "owner"}, http.StatusBadRequest},
		"a past expiry":           {owner, map[string]any{"expiresAt": time.Now().Add(-time.Hour)}, http.StatusBadRequest},
		"zero uses":               {owner, map[string]any{"maxUses": 0}, http.StatusBadRequest},
		"a member":                {member, map[string]any{"role": "member"}, http.StatusForbidden},
	} {
		if code := c.as.status(http.MethodPost, links, c.body); code != c.want {
			t.Errorf("%s: got %d, want %d", name, code, c.want)
		}
	}
	if code := member.status(http.MethodGet, links, nil); code != http.StatusForbidden {
		t.Fatalf("a member lists: %d", code)
	}
	resp, data := admin.do(http.MethodGet, links, nil)
	var list []joinLinkJSON
	admin.mustJSON(data, &list)
	if resp.StatusCode != http.StatusOK || len(list) != 2 {
		t.Fatalf("list: %d %s", resp.StatusCode, data)
	}

	// A link of the team is not found from another team.
	other := owner.createTeam("Other", "other")
	if code := owner.status(http.MethodPost, "/teams/"+other.ID+"/join-links/"+adminLink.ID+"/disable", nil); code != http.StatusNotFound {
		t.Fatalf("disable from another team: %d", code)
	}
	if code := member.status(http.MethodPost, links+"/"+adminLink.ID+"/disable", nil); code != http.StatusForbidden {
		t.Fatalf("a member disables: %d", code)
	}
	resp, data = admin.do(http.MethodPost, links+"/"+adminLink.ID+"/disable", nil)
	var disabled joinLinkJSON
	admin.mustJSON(data, &disabled)
	if resp.StatusCode != http.StatusOK || disabled.DisabledAt == nil {
		t.Fatalf("disable: %d %s", resp.StatusCode, data)
	}
	if code := (&client{t: t, base: owner.base}).status(http.MethodGet, "/join/"+adminLink.Code, nil); code != http.StatusNotFound {
		t.Fatalf("a disabled link: %d", code)
	}
}

// TestJoiningWithALink shows a link to a visitor and lets a signed-in user
// join with it.
func TestJoiningWithALink(t *testing.T) {
	f := newRoleFixture(t)
	owner := f.as[models.RoleOwner]
	link := owner.createJoinLink(f.team, map[string]any{"role": "admin", "maxUses": 1})

	anon := &client{t: t, base: owner.base}
	resp, data := anon.do(http.MethodGet, "/join/"+link.Code, nil)
	var view struct{ TeamName, Role string }
	anon.mustJSON(data, &view)
	if resp.StatusCode != http.StatusOK || view.TeamName != "Default" || view.Role != "admin" {
		t.Fatalf("view: %d %s", resp.StatusCode, data)
	}
	if code := anon.status(http.MethodGet, "/join/unknown", nil); code != http.StatusNotFound {
		t.Fatalf("an unknown link: %d", code)
	}
	if code := anon.status(http.MethodPost, "/join/"+link.Code, nil); code != http.StatusUnauthorized {
		t.Fatalf("join signed out: %d", code)
	}

	// An existing member joins again: nothing changes and no use counts.
	member := f.as[models.RoleMember]
	resp, data = member.do(http.MethodPost, "/join/"+link.Code, nil)
	var team teamView
	member.mustJSON(data, &team)
	if resp.StatusCode != http.StatusOK || team.ID != f.team || team.Role != "member" {
		t.Fatalf("a member joins: %d %s", resp.StatusCode, data)
	}

	target := addUser(t, f.st, owner.base, "joiner@example.com")
	resp, data = target.do(http.MethodPost, "/join/"+link.Code, nil)
	target.mustJSON(data, &team)
	if resp.StatusCode != http.StatusOK || team.ID != f.team || team.Role != "admin" || team.Slug == "" {
		t.Fatalf("join: %d %s", resp.StatusCode, data)
	}
	// The link is used up now.
	late := addUser(t, f.st, owner.base, "late@example.com")
	if code := late.status(http.MethodPost, "/join/"+link.Code, nil); code != http.StatusNotFound {
		t.Fatalf("a used-up link: %d", code)
	}
	if code := anon.status(http.MethodGet, "/join/"+link.Code, nil); code != http.StatusNotFound {
		t.Fatalf("view a used-up link: %d", code)
	}
}
