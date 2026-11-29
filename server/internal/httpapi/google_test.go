package httpapi_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/gump/cotask/server/internal/auth/googletest"
	"github.com/gump/cotask/server/internal/config"
)

const googleWebID, googleIOSID = "web.apps.googleusercontent.com", "ios.apps.googleusercontent.com"

type googleFixture struct {
	t      *testing.T
	iss    *googletest.Issuer
	base   string
	owner  *client // the first user, with a password
	public *client
}

// newGoogleFixture starts a server that accepts Google tokens of a fake
// issuer, under the policy, with a first user o@example.com.
func newGoogleFixture(t *testing.T, policy config.SignupPolicy) *googleFixture {
	t.Helper()
	iss := googletest.New(t)
	srv := newTestServerWith(t, config.Config{
		Signup:          policy,
		GoogleClientIDs: []string{googleWebID, googleIOSID},
		GoogleJWKSURL:   iss.URL,
	})
	f := &googleFixture{t: t, iss: iss, base: srv.URL + "/api"}
	f.public = &client{t: t, base: f.base}
	f.owner = f.register("o@example.com", "")
	return f
}

func (f *googleFixture) register(email, joinCode string) *client {
	f.t.Helper()
	resp, data := f.public.do(http.MethodPost, "/auth/register",
		map[string]string{"email": email, "password": "secret123", "name": "O", "joinCode": joinCode})
	if resp.StatusCode != http.StatusOK {
		f.t.Fatalf("register: %d %s", resp.StatusCode, data)
	}
	c := &client{t: f.t, base: f.base}
	var reg struct{ Token string }
	c.mustJSON(data, &reg)
	c.token = reg.Token
	return c
}

type googleResult struct {
	Token           string
	User            struct{ ID, Email, Name, AvatarURL string }
	PasswordRemoved bool
}

// google posts a token of the claims and returns the status and the result.
func (f *googleFixture) google(claims jwt.MapClaims, joinCode string) (int, googleResult) {
	f.t.Helper()
	body := map[string]string{"idToken": f.iss.Sign(f.t, claims)}
	if joinCode != "" {
		body["joinCode"] = joinCode
	}
	resp, data := f.public.do(http.MethodPost, "/auth/google", body)
	var res googleResult
	if resp.StatusCode == http.StatusOK {
		f.public.mustJSON(data, &res)
	}
	return resp.StatusCode, res
}

func TestGoogleSignInRefusesTokensThatAreNotValid(t *testing.T) {
	f := newGoogleFixture(t, config.SignupPolicy{Mode: config.SignupOpen})
	cases := map[string]func(jwt.MapClaims){
		"wrong aud":  func(c jwt.MapClaims) { c["aud"] = "other.apps.googleusercontent.com" },
		"expired":    func(c jwt.MapClaims) { c["exp"] = time.Now().Add(-time.Hour).Unix() },
		"unverified": func(c jwt.MapClaims) { c["email_verified"] = false },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			c := googletest.Claims(googleWebID, "sub-x", "x@example.com")
			change(c)
			if status, _ := f.google(c, ""); status != http.StatusUnauthorized {
				t.Fatalf("status = %d, want 401", status)
			}
		})
	}
	resp, _ := f.public.do(http.MethodPost, "/auth/google", map[string]string{"idToken": "garbage"})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("garbage: %d", resp.StatusCode)
	}
}

func TestGoogleSignInLinksTheUserWithTheEmail(t *testing.T) {
	// A closed policy: linking does not make a user.
	f := newGoogleFixture(t, config.SignupPolicy{Mode: config.SignupClosed})
	for i, aud := range []string{googleWebID, googleIOSID} {
		status, res := f.google(googletest.Claims(aud, "sub-o", "O@Example.com"), "")
		if status != http.StatusOK || res.Token == "" || res.User.Email != "o@example.com" {
			t.Fatalf("aud %s: %d %+v", aud, status, res)
		}
		// Only the first link removes the password.
		if res.PasswordRemoved != (i == 0) {
			t.Fatalf("aud %s: passwordRemoved = %v", aud, res.PasswordRemoved)
		}
		// The name of the user stays; the avatar comes from Google.
		if res.User.Name != "O" || res.User.AvatarURL != "https://lh3.example/sub-o" {
			t.Fatalf("profile: %+v", res.User)
		}
		// The token is a session of the user, as from /auth/login.
		me := &client{t: t, base: f.base, token: res.Token}
		resp, data := me.do(http.MethodGet, "/auth/me", nil)
		var u struct{ Email string }
		me.mustJSON(data, &u)
		if resp.StatusCode != http.StatusOK || u.Email != "o@example.com" {
			t.Fatalf("me: %d %s", resp.StatusCode, data)
		}
	}
}

// An attacker signs up with the email of the victim and a password before
// the victim signs in with Google. The sign-in of the victim removes the
// password and ends the sessions that the password gave.
func TestGoogleSignInStopsThePreHijackOfAnAccount(t *testing.T) {
	f := newGoogleFixture(t, config.SignupPolicy{Mode: config.SignupOpen})
	attacker := f.register("victim@example.com", "")
	if resp, _ := attacker.do(http.MethodGet, "/auth/me", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("the session of the attacker before: %d", resp.StatusCode)
	}

	status, res := f.google(googletest.Claims(googleWebID, "sub-v", "victim@example.com"), "")
	if status != http.StatusOK || !res.PasswordRemoved || res.User.Email != "victim@example.com" {
		t.Fatalf("the Google sign-in of the victim: %d %+v", status, res)
	}

	login := func() int {
		resp, _ := f.public.do(http.MethodPost, "/auth/login", map[string]string{"email": "victim@example.com", "password": "secret123"})
		return resp.StatusCode
	}
	if got := login(); got != http.StatusUnauthorized {
		t.Fatalf("the password login of the attacker: %d, want 401", got)
	}
	if resp, _ := attacker.do(http.MethodGet, "/auth/me", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the session of the attacker after: %d, want 401", resp.StatusCode)
	}
	victim := &client{t: t, base: f.base, token: res.Token}
	resp, data := victim.do(http.MethodGet, "/auth/me", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(data), "victim@example.com") {
		t.Fatalf("the session of the victim: %d %s", resp.StatusCode, data)
	}

	// A later sign-in with Google keeps the sessions of the victim.
	status, again := f.google(googletest.Claims(googleIOSID, "sub-v", "victim@example.com"), "")
	if status != http.StatusOK || again.PasswordRemoved {
		t.Fatalf("a later sign-in: %d %+v", status, again)
	}
	if resp, _ := victim.do(http.MethodGet, "/auth/me", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("the first session of the victim after a later sign-in: %d", resp.StatusCode)
	}
}

// Two first sign-ins of a new person at the same time, as from two tabs,
// make one user, and both succeed.
func TestConcurrentFirstGoogleSignInsMakeOneUser(t *testing.T) {
	f := newGoogleFixture(t, config.SignupPolicy{Mode: config.SignupOpen})
	const n = 8
	tokens := make([]string, n)
	for i := range tokens {
		tokens[i] = f.iss.Sign(t, googletest.Claims(googleWebID, "sub-twin", "twin@example.com"))
	}
	type result struct {
		status int
		body   string
	}
	results := make([]result, n)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			body, _ := json.Marshal(map[string]string{"idToken": tokens[i]})
			resp, err := http.Post(f.base+"/auth/google", "application/json", bytes.NewReader(body))
			if err != nil {
				results[i] = result{body: err.Error()}
				return
			}
			defer resp.Body.Close()
			data, _ := io.ReadAll(resp.Body)
			results[i] = result{resp.StatusCode, string(data)}
		}()
	}
	close(start)
	wg.Wait()

	ids := map[string]bool{}
	for i, r := range results {
		if r.status != http.StatusOK {
			t.Fatalf("request %d: %d %s", i, r.status, r.body)
		}
		var res googleResult
		f.public.mustJSON([]byte(r.body), &res)
		ids[res.User.ID] = true
	}
	if len(ids) != 1 {
		t.Fatalf("users: %v, want one", ids)
	}
}

// When the server cannot get the keys of Google, the sign-in is 503 and
// not 401: the token can be valid.
func TestGoogleSignInWithoutTheKeysIsUnavailable(t *testing.T) {
	iss := googletest.New(t)
	keys := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "down", http.StatusBadGateway)
	}))
	t.Cleanup(keys.Close)
	srv := newTestServerWith(t, config.Config{GoogleClientIDs: []string{googleWebID}, GoogleJWKSURL: keys.URL})
	c := &client{t: t, base: srv.URL + "/api"}
	resp, data := c.do(http.MethodPost, "/auth/google",
		map[string]string{"idToken": iss.Sign(t, googletest.Claims(googleWebID, "s", "a@example.com"))})
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d %s, want 503", resp.StatusCode, data)
	}

	// A server that does not answer at all is the same.
	keys.Close()
	resp, data = c.do(http.MethodPost, "/auth/google",
		map[string]string{"idToken": iss.Sign(t, googletest.Claims(googleWebID, "s", "a@example.com"))})
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("closed: status = %d %s, want 503", resp.StatusCode, data)
	}
}

func TestGoogleSignUpFollowsTheSignupPolicy(t *testing.T) {
	t.Run("allowed", func(t *testing.T) {
		f := newGoogleFixture(t, config.SignupPolicy{Mode: config.SignupAllowlist, Domains: []string{"corp.example"}})
		status, res := f.google(googletest.Claims(googleWebID, "sub-a", "ada@corp.example"), "")
		if status != http.StatusOK || res.User.Name != "Google sub-a" || res.User.AvatarURL == "" {
			t.Fatalf("sign up: %d %+v", status, res)
		}
		// The next sign-in finds the same user by the subject.
		again, res2 := f.google(googletest.Claims(googleIOSID, "sub-a", "ada@corp.example"), "")
		if again != http.StatusOK || res2.User.ID != res.User.ID {
			t.Fatalf("sign in: %d %+v", again, res2)
		}
		// A user without a password cannot sign in with a password.
		resp, data := f.public.do(http.MethodPost, "/auth/login", map[string]string{"email": "ada@corp.example", "password": ""})
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("password login: %d %s", resp.StatusCode, data)
		}
		resp, data = f.public.do(http.MethodPost, "/auth/login", map[string]string{"email": "ada@corp.example", "password": "secret123"})
		if resp.StatusCode != http.StatusUnauthorized || !strings.Contains(string(data), "invalid email or password") {
			t.Fatalf("password login: %d %s", resp.StatusCode, data)
		}
	})
	t.Run("refused", func(t *testing.T) {
		f := newGoogleFixture(t, config.SignupPolicy{Mode: config.SignupAllowlist, Domains: []string{"corp.example"}})
		if status, _ := f.google(googletest.Claims(googleWebID, "sub-e", "eve@elsewhere.example"), ""); status != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", status)
		}
	})
	t.Run("join code", func(t *testing.T) {
		f := newGoogleFixture(t, config.SignupPolicy{Mode: config.SignupClosed})
		f.owner.useFirstTeam()
		code := f.owner.createJoinLink(f.owner.team, map[string]any{"role": "member"}).Code
		status, res := f.google(googletest.Claims(googleWebID, "sub-j", "joe@elsewhere.example"), code)
		if status != http.StatusOK {
			t.Fatalf("sign up with a code: %d", status)
		}
		user := &client{t: t, base: f.base, token: res.Token}
		_, data := user.do(http.MethodGet, "/teams", nil)
		var teams []teamView
		user.mustJSON(data, &teams)
		if len(teams) != 1 || teams[0].ID != f.owner.team {
			t.Fatalf("teams: %s", data)
		}
		if status, _ := f.google(googletest.Claims(googleWebID, "sub-k", "kim@elsewhere.example"), "no-such-code"); status != http.StatusNotFound {
			t.Fatalf("a bad code: %d, want 404", status)
		}
	})
}

func TestGoogleSignInOfTheFirstUserMakesTheFirstTeam(t *testing.T) {
	iss := googletest.New(t)
	srv := newTestServerWith(t, config.Config{GoogleClientIDs: []string{googleWebID}, GoogleJWKSURL: iss.URL})
	c := &client{t: t, base: srv.URL + "/api"}
	resp, data := c.do(http.MethodPost, "/auth/google", map[string]string{"idToken": iss.Sign(t, googletest.Claims(googleWebID, "s", "first@example.com"))})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("first user: %d %s", resp.StatusCode, data)
	}
	var res googleResult
	c.mustJSON(data, &res)
	c.token = res.Token
	c.useFirstTeam()
}

func TestGoogleConfig(t *testing.T) {
	srv := newTestServerWith(t, config.Config{GoogleClientIDs: []string{googleWebID, googleIOSID}})
	c := &client{t: t, base: srv.URL + "/api"}
	resp, data := c.do(http.MethodGet, "/auth/google/config", nil)
	var cfg struct{ ClientID string }
	c.mustJSON(data, &cfg)
	if resp.StatusCode != http.StatusOK || cfg.ClientID != googleWebID {
		t.Fatalf("config: %d %s", resp.StatusCode, data)
	}

	// Without client IDs, Google sign-in is not there.
	off := &client{t: t, base: newTestServer(t).URL + "/api"}
	if resp, _ := off.do(http.MethodGet, "/auth/google/config", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("config without client IDs: %d", resp.StatusCode)
	}
	if resp, _ := off.do(http.MethodPost, "/auth/google", map[string]string{"idToken": "x"}); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("sign-in without client IDs: %d", resp.StatusCode)
	}
}
