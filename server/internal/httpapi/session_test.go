package httpapi_test

import (
	"net/http"
	"testing"

	"github.com/gump/cotask/server/internal/config"
)

// A failure of the store while it checks a bearer is not a bad bearer: the
// server answers 500, so that the client keeps its session.
func TestAStoreFailureDuringAuthIsNotUnauthorized(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{})
	base := srv.URL + "/api"
	person := &client{t: t, base: base}
	_, data := person.do(http.MethodPost, "/auth/register", map[string]string{
		"email": "g@example.com", "password": "secret123", "name": "Gump",
	})
	var reg struct{ Token string }
	person.mustJSON(data, &reg)
	person.token = reg.Token
	person.useFirstTeam()
	_, machine := connect(t, base, connectCode(t, person), "daemon-1")
	daemon := &client{t: t, base: base, token: machine}

	for _, q := range []string{
		`ALTER TABLE users RENAME COLUMN session_epoch TO session_epoch_gone`,
		`ALTER TABLE machine_tokens RENAME TO machine_tokens_gone`,
	} {
		if _, err := st.DB().Exec(q); err != nil {
			t.Fatalf("break the store: %v", err)
		}
	}
	if resp, data := person.do(http.MethodGet, "/auth/me", nil); resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("a session during a store failure: %d %s, want 500", resp.StatusCode, data)
	}
	if resp, data := daemon.do(http.MethodGet, "/auth/me", nil); resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("a machine during a store failure: %d %s, want 500", resp.StatusCode, data)
	}
	// A bad bearer is still unauthorized.
	bad := &client{t: t, base: base, token: "not-a-token"}
	if resp, _ := bad.do(http.MethodGet, "/auth/me", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a bad bearer: %d, want 401", resp.StatusCode)
	}
}
