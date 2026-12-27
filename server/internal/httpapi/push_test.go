package httpapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/store"
)

const testDeviceToken = "a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f90"

// pushClient registers a user on a server and selects its team.
func pushClient(t *testing.T, cfg config.Config) (*client, *store.Store) {
	t.Helper()
	srv, st := newTestServerAndStore(t, cfg)
	c := &client{t: t, base: srv.URL + "/api"}
	_, data := c.do(http.MethodPost, "/auth/register", map[string]string{"email": "o@example.com", "password": "secret123", "name": "O"})
	var reg struct{ Token string }
	c.mustJSON(data, &reg)
	c.token = reg.Token
	c.useFirstTeam()
	return c, st
}

// Without an APNs key the server stores no device, so it queues no push.
func TestPushOffStoresNoDevice(t *testing.T) {
	owner, st := pushClient(t, config.Config{})
	resp, data := owner.do(http.MethodPut, "/devices", map[string]string{"token": testDeviceToken, "environment": "development"})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(data), `"enabled":false`) {
		t.Fatalf("register without a key: %d %s", resp.StatusCode, data)
	}
	if d, _ := st.PushDevices(context.Background(), userID(owner)); len(d) != 0 {
		t.Fatalf("a device stored without a key: %+v", d)
	}
}

// TestPushQueueWithKey: a device of a person registers; a needs-input
// notification of a task that they follow queues a push, a comment does not;
// a removed device gets nothing.
func TestPushQueueWithKey(t *testing.T) {
	owner, st := pushClient(t, config.Config{APNsKeyID: "K", APNsTeamID: "T", APNsKey: "x"})
	ownerID := userID(owner)
	ctx := context.Background()

	// A token that is not hex, or an unknown environment, is refused.
	if code := owner.status(http.MethodPut, "/devices", map[string]string{"token": "nope", "environment": "production"}); code != http.StatusBadRequest {
		t.Fatalf("bad token: %d", code)
	}
	if code := owner.status(http.MethodPut, "/devices", map[string]string{"token": testDeviceToken, "environment": "staging"}); code != http.StatusBadRequest {
		t.Fatalf("bad environment: %d", code)
	}

	_, data := owner.do(http.MethodPost, "/tasks", map[string]any{"title": "Ship pushes"})
	var task struct{ ID, Identifier string }
	owner.mustJSON(data, &task)

	// Without a device, nothing is queued.
	if err := st.AppendRoomEvent(ctx, task.ID, engine.Event{Type: engine.EventAttention, Payload: map[string]any{"reason": "first"}}); err != nil {
		t.Fatal(err)
	}
	if jobs, _ := st.DuePushes(ctx, 10); len(jobs) != 0 {
		t.Fatalf("queued without a device: %+v", jobs)
	}

	resp, data := owner.do(http.MethodPut, "/devices", map[string]string{
		"token": strings.ToUpper(testDeviceToken), "environment": "development", "bundleId": "com.gumpw.cotask"})
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(data), `"enabled":true`) {
		t.Fatalf("register: %d %s", resp.StatusCode, data)
	}

	// The owner asks the person: a push with the task and the question.
	if err := st.AppendRoomEvent(ctx, task.ID, engine.Event{Type: engine.EventMessage, Payload: map[string]any{
		"by": engine.OwnerRole, "text": "Which branch?", "status": engine.OwnerEscalate}}); err != nil {
		t.Fatal(err)
	}
	// A comment of the owner's own does not notify the owner, and a
	// comment is no push anyway.
	owner.status(http.MethodPost, "/tasks/"+task.ID+"/room/messages", map[string]string{"text": "noted"})

	jobs, err := st.DuePushes(ctx, 10)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("queue: %+v %v", jobs, err)
	}
	j := jobs[0]
	if j.UserID != ownerID || j.TaskID != task.ID || j.Title != task.Identifier+" · Ship pushes" ||
		!strings.HasSuffix(j.Body, "needs your input: Which branch?") || j.NotificationID == "" ||
		len(j.Devices) != 1 || j.Devices[0].Token != testDeviceToken || j.Devices[0].Environment != "development" {
		t.Fatalf("job: %+v", j)
	}
	if err := st.FinishPush(ctx, j.ID); err != nil {
		t.Fatal(err)
	}

	// Removed at sign-out: nothing more is queued.
	if code := owner.status(http.MethodDelete, "/devices/"+testDeviceToken, nil); code != http.StatusNoContent {
		t.Fatalf("remove: %d", code)
	}
	_ = st.AppendRoomEvent(ctx, task.ID, engine.Event{Type: engine.EventAttention, Payload: map[string]any{"reason": "again"}})
	if jobs, _ := st.DuePushes(ctx, 10); len(jobs) != 0 {
		t.Fatalf("queued after removal: %+v", jobs)
	}
}
