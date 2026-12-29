package httpapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/auth"
	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/db"
	"github.com/gump/cotask/server/internal/httpapi"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

// newTestAPI starts a server and returns its API too, for the ticks of the
// scheduler.
func newTestAPI(t *testing.T) (*httptest.Server, *httpapi.API) {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	api := httpapi.New(store.New(database), auth.NewIssuer("test-secret"), config.Config{CORSOrigin: "*", UploadDir: t.TempDir()})
	srv := httptest.NewServer(api.Router())
	t.Cleanup(srv.Close)
	return srv, api
}

func tickAt(t *testing.T, api *httpapi.API, at time.Time) {
	t.Helper()
	if err := api.TickSchedules(context.Background(), at); err != nil {
		t.Fatalf("tick: %v", err)
	}
}

func wakeups(t *testing.T, c *client, taskID string) []models.Wakeup {
	t.Helper()
	resp, data := c.do(http.MethodGet, "/tasks/"+taskID+"/wakeups?all=true", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("wakeups: %d %s", resp.StatusCode, data)
	}
	var out []models.Wakeup
	c.mustJSON(data, &out)
	return out
}

func createWakeup(t *testing.T, c *client, taskID string, body map[string]any) models.Wakeup {
	t.Helper()
	resp, data := c.do(http.MethodPost, "/tasks/"+taskID+"/wakeups", body)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create wakeup: %d %s", resp.StatusCode, data)
	}
	var w models.Wakeup
	c.mustJSON(data, &w)
	return w
}

func TestAWakeupGivesTheOwnerATurnWithItsInstruction(t *testing.T) {
	srv, api := newTestAPI(t)
	f := newTableFixtureOn(t, srv)
	task := f.newTask("Watch the release", "Backlog")
	if j := f.claim(); j != nil {
		t.Fatalf("a new task costs no turn, got %+v", j)
	}

	now := time.Now()
	w := createWakeup(t, f.c, task.ID, map[string]any{
		"at": now.Add(10 * time.Minute), "instruction": "Check whether the release went out.",
	})
	if w.Status != models.WakeupActive || w.NextRunAt == nil || w.CreatedRole != "user" {
		t.Fatalf("wakeup: %+v", w)
	}

	tickAt(t, api, now.Add(5*time.Minute))
	if j := f.claim(); j != nil {
		t.Fatalf("before its time the wakeup costs no turn, got %+v", j)
	}

	tickAt(t, api, now.Add(11*time.Minute))
	tickAt(t, api, now.Add(12*time.Minute)) // a second tick does not repeat it
	owner := f.mustClaim("turn")
	if owner.Env["COTASK_ROLE"] != "owner" || !strings.Contains(owner.Prompt, "Check whether the release went out.") ||
		!strings.Contains(owner.Prompt, "A wakeup of the task fired") {
		t.Fatalf("owner turn: %+v", owner)
	}
	list := wakeups(t, f.c, task.ID)
	if len(list) != 1 || list[0].Status != models.WakeupDone || list[0].FireCount != 1 || list[0].NextRunAt != nil {
		t.Fatalf("wakeups after the time: %+v", list)
	}

	// The owner sets its own wakeup on a cron, with an end date.
	agent := f.asAgent(owner)
	mine := createWakeup(t, agent, task.ID, map[string]any{
		"cron": "0 9 * * *", "timezone": "Asia/Shanghai", "until": now.Add(72 * time.Hour), "instruction": "Look again.",
	})
	if mine.CreatedRole != "owner" || mine.Cron != "0 9 * * *" || mine.Until == nil {
		t.Fatalf("the wakeup of the owner: %+v", mine)
	}
	if code := f.c.status(http.MethodDelete, "/tasks/"+task.ID+"/wakeups/"+mine.ID, nil); code != http.StatusOK {
		t.Fatalf("cancel: %d", code)
	}
	if list := wakeups(t, f.c, task.ID); list[0].Status != models.WakeupCanceled && list[1].Status != models.WakeupCanceled {
		t.Fatalf("after the cancel: %+v", list)
	}
}

func TestAWakeupOnACronFiresUntilItsEndAndEndsWithTheTask(t *testing.T) {
	f := newScheduleFixture(t)
	taskID := f.owner.mustCreate("/tasks", map[string]any{"title": "Daily check", "projectId": f.project})
	now := time.Now()

	for name, body := range map[string]map[string]any{
		"nothing":       {"instruction": "x"},
		"both":          {"at": now.Add(time.Hour), "cron": "0 9 * * *", "until": now.Add(48 * time.Hour)},
		"past":          {"at": now.Add(-time.Minute)},
		"too far":       {"at": now.Add(400 * 24 * time.Hour)},
		"no end":        {"cron": "0 9 * * *"},
		"every minute":  {"cron": "* * * * *", "until": now.Add(48 * time.Hour)},
		"ends too soon": {"cron": "0 9 1 1 *", "until": now.Add(time.Hour)},
		"bad zone":      {"cron": "0 9 * * *", "timezone": "Nowhere/City", "until": now.Add(48 * time.Hour)},
		"long text":     {"at": now.Add(time.Hour), "instruction": strings.Repeat("x", 4001)},
		"unknown field": {"at": now.Add(time.Hour), "agentId": "x"},
	} {
		if code := f.owner.status(http.MethodPost, "/tasks/"+taskID+"/wakeups", body); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, code)
		}
	}

	w := createWakeup(t, f.owner, taskID, map[string]any{
		"cron": "0 9 * * *", "timezone": "UTC", "until": now.Add(50 * time.Hour), "instruction": "Check the build.",
	})
	first := *w.NextRunAt
	if first.Hour() != 9 || !first.After(now) {
		t.Fatalf("first time %v", first)
	}
	tickAt(t, f.api, first.Add(time.Second))
	_, data := f.owner.do(http.MethodGet, "/tasks/"+taskID+"/room/events", nil)
	var events []struct {
		Type    string
		Payload map[string]any
	}
	f.owner.mustJSON(data, &events)
	fired := 0
	for _, ev := range events {
		if ev.Type == "wakeup" && ev.Payload["instruction"] == "Check the build." && ev.Payload["wakeupId"] == w.ID {
			fired++
		}
	}
	if fired != 1 {
		t.Fatalf("wakeup events: %+v", events)
	}
	got := wakeups(t, f.owner, taskID)[0]
	if got.Status != models.WakeupActive || got.FireCount != 1 || got.NextRunAt == nil || !got.NextRunAt.Equal(first.Add(24*time.Hour)) {
		t.Fatalf("after the first time: %+v", got)
	}

	// After a down time the latest missed time fires once, when it is not
	// after the end date, and the wakeup ends at its end date.
	tickAt(t, f.api, first.Add(48*time.Hour+time.Minute))
	got = wakeups(t, f.owner, taskID)[0]
	want := 2
	if first.Add(48 * time.Hour).After(*got.Until) {
		want = 1
	}
	if got.FireCount != want || got.Status != models.WakeupDone || got.NextRunAt != nil {
		t.Fatalf("after a down time: %+v, want %d fires", got, want)
	}

	// The task ends: its wakeups are canceled, and it takes no new one.
	other := createWakeup(t, f.owner, taskID, map[string]any{"at": now.Add(time.Hour)})
	if code := f.owner.status(http.MethodPatch, "/tasks/"+taskID, map[string]any{"status": "done", "force": true, "closeReason": "test done"}); code != http.StatusOK {
		t.Fatalf("done: %d", code)
	}
	tickAt(t, f.api, now)
	for _, x := range wakeups(t, f.owner, taskID) {
		if x.ID == other.ID && x.Status != models.WakeupCanceled {
			t.Fatalf("a wakeup of a done task: %+v", x)
		}
	}
	if code := f.owner.status(http.MethodPost, "/tasks/"+taskID+"/wakeups", map[string]any{"at": now.Add(time.Hour)}); code != http.StatusBadRequest {
		t.Fatalf("a wakeup on a done task: %d", code)
	}
}

func TestARunOnlyScheduleWakesTheBot(t *testing.T) {
	f := newTableFixture(t)
	resp, data := f.c.do(http.MethodPost, "/schedules", map[string]any{
		"projectId": f.projectID, "name": "Triage", "mode": "run_only", "instructions": "Triage the new tasks.",
		"triggers": []map[string]any{{"cron": "0 9 * * 1-5", "timezone": "UTC"}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %s", resp.StatusCode, data)
	}
	var sc models.Schedule
	f.c.mustJSON(data, &sc)
	resp, data = f.c.do(http.MethodPost, "/schedules/"+sc.ID+"/run", nil)
	var run models.ScheduleRun
	f.c.mustJSON(data, &run)
	if resp.StatusCode != http.StatusCreated || run.Status != models.RunCompleted || run.TaskID != nil {
		t.Fatalf("run: %d %+v", resp.StatusCode, run)
	}
	ev := f.lastOf("schedule")
	if ev == nil || ev.Payload["text"] != "Triage the new tasks." || ev.Payload["scheduleId"] != sc.ID || ev.Payload["runId"] != run.ID {
		t.Fatalf("channel event: %+v", ev)
	}
	bot := f.mustClaim("turn")
	if bot.Env["COTASK_ROLE"] != "bot" || !strings.Contains(bot.Prompt, "Triage the new tasks.") {
		t.Fatalf("bot turn: %+v", bot)
	}
}

func TestARunOnlyScheduleFailsWithoutABot(t *testing.T) {
	f := newScheduleFixture(t)
	sc := f.create(f.owner, map[string]any{
		"projectId": f.project, "name": "Triage", "mode": "run_only",
		"triggers": []map[string]any{{"cron": "0 9 * * *"}},
	})
	resp, data := f.owner.do(http.MethodPost, "/schedules/"+sc.ID+"/run", nil)
	var run models.ScheduleRun
	f.owner.mustJSON(data, &run)
	if resp.StatusCode != http.StatusCreated || run.Status != models.RunFailed || run.Reason != "the project has no bot" {
		t.Fatalf("run: %d %+v", resp.StatusCode, run)
	}
}
