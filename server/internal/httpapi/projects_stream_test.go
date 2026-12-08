package httpapi_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/models"
)

// botStatusUpdate is the data of a bot_status event of the projects stream.
type botStatusUpdate struct{ ProjectID, BotStatus string }

// openProjectsStream opens the projects stream of a team as the given user,
// over real HTTP. It returns the response and, when the status is 200, the
// bot_status events in the order of the stream. The stream ends with ctx.
func openProjectsStream(ctx context.Context, t *testing.T, base, token, team string) (*http.Response, <-chan botStatusUpdate) {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/projects/stream?token="+token+"&team="+team, nil)
	if err != nil {
		t.Fatalf("stream request: %v", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("stream: %v", err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	updates := make(chan botStatusUpdate, 16)
	if resp.StatusCode != http.StatusOK {
		close(updates)
		return resp, updates
	}
	go func() {
		defer close(updates)
		sc := bufio.NewScanner(resp.Body)
		event := ""
		for sc.Scan() {
			line := sc.Text()
			switch {
			case strings.HasPrefix(line, "event: "):
				event = strings.TrimPrefix(line, "event: ")
			case strings.HasPrefix(line, "data: ") && event == "bot_status":
				var u botStatusUpdate
				if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &u) == nil {
					updates <- u
				}
			}
		}
	}()
	return resp, updates
}

// nextUpdate returns the next bot_status event, or fails the test when none
// comes before ctx ends.
func nextUpdate(ctx context.Context, t *testing.T, updates <-chan botStatusUpdate) botStatusUpdate {
	t.Helper()
	select {
	case u, ok := <-updates:
		if !ok {
			t.Fatal("the stream ended")
		}
		return u
	case <-ctx.Done():
		t.Fatal("no event on the stream")
	}
	return botStatusUpdate{}
}

func TestTheProjectsStreamOfATeamIsOnlyForItsMembers(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{})
	f := newTableFixtureOn(t, srv) // the user g and the team "default"
	outsider := addUser(t, st, f.c.base, "b@example.com")
	outsider.createTeam("Beta", "beta")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, _ := openProjectsStream(ctx, t, f.c.base, outsider.token, f.c.team)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("the stream of a team of which the user is not a member: %d, want 404", resp.StatusCode)
	}
}

func TestTheProjectsStreamSendsOnlyTheEventsOfItsTeam(t *testing.T) {
	srv, st := newTestServerAndStore(t, config.Config{})
	foreign := newTableFixtureOn(t, srv) // the user g and the team "default"

	// The team "Beta" has a project with a bot, and a member who is not in
	// the team of the fixture.
	beta := foreign.c.createTeam("Beta", "beta")
	admin := &client{t: t, base: foreign.c.base, token: foreign.c.token, team: beta.ID}
	_, data := admin.do(http.MethodGet, "/agents", nil)
	var agents []struct{ ID string }
	admin.mustJSON(data, &agents)
	if len(agents) == 0 {
		t.Fatalf("no agent in the team Beta: %s", data)
	}
	ownProject := admin.mustCreate("/projects", map[string]string{"name": "Ops", "key": "OPS"})
	if resp, data := admin.do(http.MethodPatch, "/projects/"+ownProject, map[string]any{"botAgentId": agents[0].ID}); resp.StatusCode != http.StatusOK {
		t.Fatalf("give Ops a bot: %d %s", resp.StatusCode, data)
	}
	member := addUser(t, st, foreign.c.base, "b@example.com")
	_, data = member.do(http.MethodGet, "/auth/me", nil)
	var me struct{ ID string }
	member.mustJSON(data, &me)
	if err := st.AddMember(context.Background(), beta.ID, me.ID, models.RoleMember); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, updates := openProjectsStream(ctx, t, foreign.c.base, member.token, beta.ID)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the stream of the own team: %d", resp.StatusCode)
	}

	// The bot of the other team changes first, then the bot of the own team.
	foreign.say("Hello")
	foreign.wantBotStatus("working")
	if resp, data := admin.do(http.MethodPost, "/projects/"+ownProject+"/channel/messages", map[string]string{"text": "Hello"}); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("say in Ops: %d %s", resp.StatusCode, data)
	}

	got := nextUpdate(ctx, t, updates)
	if got.ProjectID != ownProject || got.BotStatus != "working" {
		t.Fatalf("the first event: %+v, want the bot of %s working (the project of the other team is %s)", got, ownProject, foreign.projectID)
	}
}
