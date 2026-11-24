package httpapi_test

import (
	"net/http"
	"strings"
	"testing"
)

// connectCode makes a connect code as the web app does.
func connectCode(t *testing.T, c *client) string {
	t.Helper()
	resp, data := c.do(http.MethodPost, "/daemon/connect-codes", nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("connect code: %d %s", resp.StatusCode, data)
	}
	var out struct{ Code, ExpiresAt string }
	c.mustJSON(data, &out)
	if !strings.HasPrefix(out.Code, "ctc_") || out.ExpiresAt == "" {
		t.Fatalf("connect code: %s", data)
	}
	return out.Code
}

// connect exchanges a connect code for the token of a machine.
func connect(t *testing.T, base, code, daemonID string) (int, string) {
	t.Helper()
	anon := &client{t: t, base: base}
	resp, data := anon.do(http.MethodPost, "/daemon/connect", map[string]string{
		"code": code, "daemonId": daemonID, "deviceName": "build box",
	})
	var out struct{ Token string }
	if resp.StatusCode == http.StatusOK {
		anon.mustJSON(data, &out)
	}
	return resp.StatusCode, out.Token
}

func TestAMachineConnectsWithACodeFromTheWebApp(t *testing.T) {
	srv := newTestServer(t)
	base := srv.URL + "/api"
	person := &client{t: t, base: base}
	_, data := person.do(http.MethodPost, "/auth/register", map[string]string{
		"email": "g@example.com", "password": "secret123", "name": "Gump",
	})
	var auth struct{ Token string }
	person.mustJSON(data, &auth)
	person.token = auth.Token
	person.useFirstTeam()

	// A connect code needs a person who is logged in.
	if resp, _ := (&client{t: t, base: base}).do(http.MethodPost, "/daemon/connect-codes", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("connect code without a login: %d", resp.StatusCode)
	}

	code := connectCode(t, person)
	status, token := connect(t, base, code, "daemon-1")
	if status != http.StatusOK || !strings.HasPrefix(token, "ctm_") {
		t.Fatalf("connect: %d %q", status, token)
	}

	// The token of the machine is a login of the person.
	machine := &client{t: t, base: base, token: token}
	resp, data := machine.do(http.MethodGet, "/auth/me", nil)
	var me struct{ Email string }
	machine.mustJSON(data, &me)
	if resp.StatusCode != http.StatusOK || me.Email != "g@example.com" {
		t.Fatalf("me with the machine token: %d %s", resp.StatusCode, data)
	}
	resp, data = machine.do(http.MethodPost, "/daemon/register", map[string]any{
		"daemonId": "daemon-1", "deviceName": "build box",
		"runtimes": []map[string]string{{"provider": "claude", "version": "1.0"}},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("register with the machine token: %d %s", resp.StatusCode, data)
	}

	// A code works one time.
	if status, _ := connect(t, base, code, "daemon-2"); status != http.StatusUnauthorized {
		t.Fatalf("second use of a code: %d", status)
	}
	if status, _ := connect(t, base, "ctc_unknown", "daemon-2"); status != http.StatusUnauthorized {
		t.Fatalf("unknown code: %d", status)
	}
	if status, _ := connect(t, base, connectCode(t, person), ""); status != http.StatusBadRequest {
		t.Fatalf("connect without a daemon id: %d", status)
	}

	// A machine has one token: a new connection replaces the old one.
	status, second := connect(t, base, connectCode(t, person), "daemon-1")
	if status != http.StatusOK || second == token {
		t.Fatalf("second connect: %d", status)
	}
	if resp, _ := machine.do(http.MethodGet, "/auth/me", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the replaced token: %d", resp.StatusCode)
	}
	machine.token = second
	if resp, _ := machine.do(http.MethodGet, "/auth/me", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("the new token: %d", resp.StatusCode)
	}

	// The person disconnects the machine.
	if resp, data := person.do(http.MethodDelete, "/machines/daemon-1", nil); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("disconnect: %d %s", resp.StatusCode, data)
	}
	if resp, _ := machine.do(http.MethodGet, "/auth/me", nil); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the token of a disconnected machine: %d", resp.StatusCode)
	}
	if resp, _ := person.do(http.MethodDelete, "/machines/daemon-1", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("second disconnect: %d", resp.StatusCode)
	}
}
