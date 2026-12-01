package httpapi_test

import (
	"net/http"
	"testing"
)

func TestProjectIconIsABuiltInIcon(t *testing.T) {
	srv := newTestServer(t)
	c := &client{t: t, base: srv.URL + "/api"}
	_, data := c.do(http.MethodPost, "/auth/register", map[string]string{
		"email": "g@example.com", "password": "secret123", "name": "Gump",
	})
	var auth struct{ Token string }
	c.mustJSON(data, &auth)
	c.token = auth.Token
	c.useFirstTeam()

	resp, data := c.do(http.MethodPost, "/projects", map[string]string{"name": "Engineering", "icon": "code"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create with an icon: %d %s", resp.StatusCode, data)
	}
	var p struct{ ID, Icon string }
	c.mustJSON(data, &p)
	if p.Icon != "code" {
		t.Fatalf("icon: %s", data)
	}

	if resp, data := c.do(http.MethodPost, "/projects", map[string]string{"name": "Other", "icon": "rocket-ship"}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("an unknown icon must be refused: %d %s", resp.StatusCode, data)
	}

	resp, data = c.do(http.MethodPatch, "/projects/"+p.ID, map[string]string{"icon": "design"})
	c.mustJSON(data, &p)
	if resp.StatusCode != http.StatusOK || p.Icon != "design" {
		t.Fatalf("change the icon: %d %s", resp.StatusCode, data)
	}
	if resp, data := c.do(http.MethodPatch, "/projects/"+p.ID, map[string]string{"icon": "nope"}); resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("an unknown icon must be refused: %d %s", resp.StatusCode, data)
	}
	// An empty icon takes the icon away.
	resp, data = c.do(http.MethodPatch, "/projects/"+p.ID, map[string]string{"icon": ""})
	c.mustJSON(data, &p)
	if resp.StatusCode != http.StatusOK || p.Icon != "" {
		t.Fatalf("clear the icon: %d %s", resp.StatusCode, data)
	}
}
