package httpapi_test

import (
	"net/http"
	"testing"

	"github.com/gump/cotask/server/internal/models"
)

// TestALarkBindingTakesOnlyAnAgentOfItsCreator: the inbound messages of a
// Lark binding run in a chat of its creator, so the creator must own the
// agent, also when the agent is shared with the team. An agent of another
// team is not found. Only owners and admins add a binding.
func TestALarkBindingTakesOnlyAnAgentOfItsCreator(t *testing.T) {
	f := newAccessFixture(t)
	create := func(c *client, agent string) int {
		return c.status(http.MethodPost, "/integrations/lark/bindings", map[string]any{
			"appId": "cli_x", "appSecret": "sec", "verificationToken": "vt", "agentId": agent,
		})
	}
	for _, caller := range roles {
		for _, of := range roles {
			for _, vis := range []string{models.AgentPrivate, models.AgentTeam} {
				want := http.StatusForbidden
				if caller != models.RoleMember && caller == of {
					// The agent check passes; the test server has no Lark
					// secret key, so the request stops after it.
					want = http.StatusInternalServerError
				}
				if got := create(f.as[caller], f.agents[of][vis]); got != want {
					t.Errorf("%s binds a %s agent of %s: %d, want %d", caller, vis, of, got, want)
				}
			}
		}
		want := http.StatusNotFound
		if caller == models.RoleMember {
			want = http.StatusForbidden
		}
		if got := create(f.as[caller], f.otherAgent); got != want {
			t.Errorf("%s binds an agent of another team: %d, want %d", caller, got, want)
		}
	}
}
