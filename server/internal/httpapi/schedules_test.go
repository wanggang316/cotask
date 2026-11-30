package httpapi_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/auth"
	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/db"
	"github.com/gump/cotask/server/internal/httpapi"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

// scheduleFixture is a server, its API for the ticks of the scheduler, and
// the owner of the first team with a project.
type scheduleFixture struct {
	t       *testing.T
	api     *httpapi.API
	st      *store.Store
	base    string
	owner   *client
	project string
}

func newScheduleFixture(t *testing.T) *scheduleFixture {
	t.Helper()
	database, err := db.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	st := store.New(database)
	api := httpapi.New(st, auth.NewIssuer("test-secret"), config.Config{CORSOrigin: "*", UploadDir: t.TempDir()})
	srv := httptest.NewServer(api.Router())
	t.Cleanup(srv.Close)
	f := &scheduleFixture{t: t, api: api, st: st, base: srv.URL + "/api"}
	f.owner = &client{t: t, base: f.base}
	_, data := f.owner.do(http.MethodPost, "/auth/register", map[string]string{"email": "o@example.com", "password": "secret123", "name": "O"})
	var reg struct{ Token string }
	f.owner.mustJSON(data, &reg)
	f.owner.token = reg.Token
	f.owner.useFirstTeam()
	f.project = f.owner.mustCreate("/projects", map[string]string{"name": "Engineering", "key": "ENG"})
	return f
}

func (f *scheduleFixture) create(c *client, body map[string]any) models.Schedule {
	f.t.Helper()
	resp, data := c.do(http.MethodPost, "/schedules", body)
	if resp.StatusCode != http.StatusCreated {
		f.t.Fatalf("create schedule: %d %s", resp.StatusCode, data)
	}
	var sc models.Schedule
	c.mustJSON(data, &sc)
	return sc
}

func (f *scheduleFixture) get(id string) models.Schedule {
	f.t.Helper()
	_, data := f.owner.do(http.MethodGet, "/schedules/"+id, nil)
	var sc models.Schedule
	f.owner.mustJSON(data, &sc)
	return sc
}

func (f *scheduleFixture) runs(id string) []models.ScheduleRun {
	f.t.Helper()
	_, data := f.owner.do(http.MethodGet, "/schedules/"+id+"/runs", nil)
	var runs []models.ScheduleRun
	f.owner.mustJSON(data, &runs)
	return runs
}

func (f *scheduleFixture) tick(at time.Time) {
	f.t.Helper()
	if err := f.api.TickSchedules(context.Background(), at); err != nil {
		f.t.Fatalf("tick: %v", err)
	}
}

func (f *scheduleFixture) daily(name string) models.Schedule {
	return f.create(f.owner, map[string]any{
		"projectId": f.project, "name": name, "instructions": "Write the weekly report.",
		"triggers": []map[string]any{{"cron": "0 9 * * *", "timezone": "Asia/Shanghai"}},
	})
}

func TestScheduleRefusesBadInput(t *testing.T) {
	f := newScheduleFixture(t)
	for name, body := range map[string]map[string]any{
		"no name":        {"projectId": f.project, "triggers": []map[string]any{{"cron": "0 9 * * *"}}},
		"no trigger":     {"projectId": f.project, "name": "x"},
		"every minute":   {"projectId": f.project, "name": "x", "triggers": []map[string]any{{"cron": "* * * * *"}}},
		"bad zone":       {"projectId": f.project, "name": "x", "triggers": []map[string]any{{"cron": "0 9 * * *", "timezone": "Nowhere/City"}}},
		"run only agent": {"projectId": f.project, "name": "x", "mode": "run_only", "agentId": "nope", "triggers": []map[string]any{{"cron": "0 9 * * *"}}},
		"bad project":    {"projectId": "nope", "name": "x", "triggers": []map[string]any{{"cron": "0 9 * * *"}}},
		"bad state":      {"projectId": f.project, "name": "x", "initialStateId": "nope", "triggers": []map[string]any{{"cron": "0 9 * * *"}}},
	} {
		if code := f.owner.status(http.MethodPost, "/schedules", body); code < 400 || code >= 500 {
			t.Errorf("%s: %d, want a 4xx", name, code)
		}
	}
	resp, data := f.owner.do(http.MethodGet, "/schedules/preview?cron=0+9+*+*+1-5&timezone=Asia/Shanghai&count=3", nil)
	var preview struct{ Times []time.Time }
	f.owner.mustJSON(data, &preview)
	if resp.StatusCode != http.StatusOK || len(preview.Times) != 3 {
		t.Fatalf("preview: %d %s", resp.StatusCode, data)
	}
	for _, tm := range preview.Times {
		if tm.UTC().Hour() != 1 || tm.UTC().Weekday() == time.Saturday || tm.UTC().Weekday() == time.Sunday {
			t.Fatalf("preview time %v is not a weekday 09:00 in Shanghai", tm)
		}
	}
	if code := f.owner.status(http.MethodGet, "/schedules/preview?cron=nope", nil); code != http.StatusBadRequest {
		t.Fatalf("bad preview: %d", code)
	}
}

func TestScheduleCreatesATaskAtItsTime(t *testing.T) {
	f := newScheduleFixture(t)
	sc := f.daily("Weekly report")
	if sc.NextRunAt == nil || sc.NextRunAt.UTC().Hour() != 1 || sc.NextRunAt.UTC().Minute() != 0 {
		t.Fatalf("next run %v, want 01:00 UTC", sc.NextRunAt)
	}
	due := *sc.NextRunAt

	// Before its time: nothing.
	f.tick(due.Add(-time.Minute))
	if runs := f.runs(sc.ID); len(runs) != 0 {
		t.Fatalf("runs before the time: %+v", runs)
	}

	// At its time: one run, one task in the first todo state.
	f.tick(due.Add(20 * time.Second))
	f.tick(due.Add(50 * time.Second)) // a second tick does not repeat it
	runs := f.runs(sc.ID)
	if len(runs) != 1 || runs[0].Status != models.RunRunning || runs[0].TaskID == nil || runs[0].Source != "schedule" {
		t.Fatalf("runs: %+v", runs)
	}
	if runs[0].PlannedAt == nil || !runs[0].PlannedAt.Equal(due) || runs[0].TaskIdentifier != "ENG-1" {
		t.Fatalf("run: %+v", runs[0])
	}
	_, data := f.owner.do(http.MethodGet, "/tasks/"+*runs[0].TaskID, nil)
	var task models.Task
	f.owner.mustJSON(data, &task)
	wantTitle := "Weekly report · " + due.In(mustZone(t, "Asia/Shanghai")).Format("2006-01-02")
	if task.Title != wantTitle || task.Status != models.StatusTodo || task.ProjectID == nil || *task.ProjectID != f.project {
		t.Fatalf("task: %+v, want the title %q in todo", task, wantTitle)
	}
	if got := f.get(sc.ID); got.NextRunAt == nil || !got.NextRunAt.Equal(due.Add(24*time.Hour)) || got.LastRun == nil {
		t.Fatalf("schedule after the run: %+v", got)
	}

	// The next day the task is still open: the run is skipped.
	f.tick(due.Add(24*time.Hour + time.Second))
	runs = f.runs(sc.ID)
	if len(runs) != 2 || runs[0].Status != models.RunSkipped || runs[0].Reason == "" {
		t.Fatalf("runs: %+v", runs)
	}

	// The task is done: its run completes, and the next day makes a task.
	if code := f.owner.status(http.MethodPatch, "/tasks/"+task.ID, map[string]string{"status": "done"}); code != http.StatusOK {
		t.Fatalf("done: %d", code)
	}
	f.tick(due.Add(48*time.Hour + time.Second))
	runs = f.runs(sc.ID)
	if len(runs) != 3 || runs[0].Status != models.RunRunning || runs[0].TaskIdentifier != "ENG-2" || runs[2].Status != models.RunCompleted {
		t.Fatalf("runs: %+v", runs)
	}
}

func TestScheduleRunsOnceAfterADownTime(t *testing.T) {
	f := newScheduleFixture(t)
	sc := f.create(f.owner, map[string]any{
		"projectId": f.project, "name": "Hourly",
		"triggers": []map[string]any{{"cron": "0 * * * *", "timezone": "UTC"}},
	})
	due := *sc.NextRunAt
	// The server was down for five hours: one run, for the latest hour.
	f.tick(due.Add(5*time.Hour + 10*time.Minute))
	runs := f.runs(sc.ID)
	if len(runs) != 1 || !runs[0].PlannedAt.Equal(due.Add(5*time.Hour)) {
		t.Fatalf("runs: %+v", runs)
	}
	if got := f.get(sc.ID); !got.NextRunAt.Equal(due.Add(6 * time.Hour)) {
		t.Fatalf("next run %v", got.NextRunAt)
	}
	// Down for three days: the missed runs are too old.
	f.tick(due.Add(80 * time.Hour))
	if runs := f.runs(sc.ID); len(runs) != 2 {
		t.Fatalf("runs: %+v", runs)
	}
}

func TestSchedulePauseResumeAndRunNow(t *testing.T) {
	f := newScheduleFixture(t)
	sc := f.daily("Daily")
	due := *sc.NextRunAt

	resp, data := f.owner.do(http.MethodPatch, "/schedules/"+sc.ID, map[string]any{"status": "paused"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pause: %d %s", resp.StatusCode, data)
	}
	if got := f.get(sc.ID); got.Status != models.SchedulePaused || got.NextRunAt != nil {
		t.Fatalf("paused: %+v", got)
	}
	f.tick(due.Add(time.Minute))
	if runs := f.runs(sc.ID); len(runs) != 0 {
		t.Fatalf("a paused schedule ran: %+v", runs)
	}

	// Run now works on a paused schedule, to try it.
	resp, data = f.owner.do(http.MethodPost, "/schedules/"+sc.ID+"/run", nil)
	var run models.ScheduleRun
	f.owner.mustJSON(data, &run)
	if resp.StatusCode != http.StatusCreated || run.Source != "manual" || run.Status != models.RunRunning || run.TaskID == nil {
		t.Fatalf("run now: %d %s", resp.StatusCode, data)
	}

	if code := f.owner.status(http.MethodPatch, "/schedules/"+sc.ID, map[string]any{"status": "active"}); code != http.StatusOK {
		t.Fatalf("resume: %d", code)
	}
	if got := f.get(sc.ID); got.Status != models.ScheduleActive || got.NextRunAt == nil || got.NextRunAt.Before(time.Now()) {
		t.Fatalf("resumed: %+v", got)
	}

	// New triggers replace the old ones.
	resp, data = f.owner.do(http.MethodPatch, "/schedules/"+sc.ID, map[string]any{
		"name":     "Twice a day",
		"triggers": []map[string]any{{"cron": "0 9 * * *", "timezone": "UTC"}, {"cron": "0 18 * * *", "timezone": "UTC", "enabled": false}},
	})
	var got models.Schedule
	f.owner.mustJSON(data, &got)
	if resp.StatusCode != http.StatusOK || got.Name != "Twice a day" || len(got.Triggers) != 2 || got.Triggers[1].Enabled || got.Triggers[1].NextRunAt != nil {
		t.Fatalf("update: %d %s", resp.StatusCode, data)
	}

	// Delete archives: the list leaves it out, its runs stay.
	if code := f.owner.status(http.MethodDelete, "/schedules/"+sc.ID, nil); code != http.StatusNoContent {
		t.Fatalf("delete: %d", code)
	}
	_, data = f.owner.do(http.MethodGet, "/schedules?projectId="+f.project, nil)
	var list []models.Schedule
	f.owner.mustJSON(data, &list)
	if len(list) != 0 {
		t.Fatalf("list: %+v", list)
	}
	if runs := f.runs(sc.ID); len(runs) != 1 {
		t.Fatalf("runs of the archived schedule: %+v", runs)
	}
	if code := f.owner.status(http.MethodPost, "/schedules/"+sc.ID+"/run", nil); code != http.StatusConflict {
		t.Fatalf("run an archived schedule: %d", code)
	}
}

func TestScheduleIsManagedByItsCreatorAndTheAdmins(t *testing.T) {
	f := newScheduleFixture(t)
	member := addUser(t, f.st, f.base, "m@example.com")
	other := addUser(t, f.st, f.base, "x@example.com")
	for _, c := range []*client{member, other} {
		if err := f.st.AddMember(context.Background(), f.owner.team, userID(c), models.RoleMember); err != nil {
			t.Fatal(err)
		}
		c.team = f.owner.team
	}
	mine := f.create(member, map[string]any{
		"projectId": f.project, "name": "Mine",
		"triggers": []map[string]any{{"cron": "0 9 * * *"}},
	})
	ownerSc := f.daily("The owner's")

	// Everyone in the team sees both.
	_, data := other.do(http.MethodGet, "/schedules", nil)
	var list []models.Schedule
	other.mustJSON(data, &list)
	if len(list) != 2 {
		t.Fatalf("list: %+v", list)
	}
	// Another member changes neither.
	for _, id := range []string{mine.ID, ownerSc.ID} {
		if code := other.status(http.MethodPatch, "/schedules/"+id, map[string]any{"name": "x"}); code != http.StatusForbidden {
			t.Fatalf("other member patch: %d", code)
		}
		if code := other.status(http.MethodPost, "/schedules/"+id+"/run", nil); code != http.StatusForbidden {
			t.Fatalf("other member run: %d", code)
		}
	}
	// The creator and the owner of the team change it.
	if code := member.status(http.MethodPatch, "/schedules/"+mine.ID, map[string]any{"name": "Mine 2"}); code != http.StatusOK {
		t.Fatalf("creator patch: %d", code)
	}
	if code := f.owner.status(http.MethodPatch, "/schedules/"+mine.ID, map[string]any{"status": "paused"}); code != http.StatusOK {
		t.Fatalf("owner patch: %d", code)
	}

	// The creator leaves the team: the runs of the schedule are skipped.
	if code := f.owner.status(http.MethodPatch, "/schedules/"+mine.ID, map[string]any{"status": "active"}); code != http.StatusOK {
		t.Fatalf("resume: %d", code)
	}
	if code := member.status(http.MethodPost, "/teams/"+f.owner.team+"/leave", nil); code >= 300 {
		t.Fatalf("leave: %d", code)
	}
	f.tick(f.get(mine.ID).NextRunAt.Add(time.Second))
	runs := f.runs(mine.ID)
	if len(runs) != 1 || runs[0].Status != models.RunSkipped {
		t.Fatalf("runs: %+v", runs)
	}

	// A schedule of another team is not found.
	if code := f.owner.status(http.MethodGet, "/schedules/nope", nil); code != http.StatusNotFound {
		t.Fatalf("missing: %d", code)
	}
}

func TestSchedulePausesAfterFailedRuns(t *testing.T) {
	f := newScheduleFixture(t)
	sc := f.daily("Daily")
	// A run fails when it cannot create its task: here the state of the
	// schedule is gone from the project after the schedule was made.
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		for _, q := range []string{`PRAGMA foreign_keys = OFF`, `UPDATE schedules SET initial_state_id = 'gone' WHERE id = '` + sc.ID + `'`, `PRAGMA foreign_keys = ON`} {
			if _, err := f.st.DB().ExecContext(ctx, q); err != nil {
				t.Fatal(err)
			}
		}
		_, data := f.owner.do(http.MethodPost, "/schedules/"+sc.ID+"/run", nil)
		var run models.ScheduleRun
		f.owner.mustJSON(data, &run)
		if run.Status != models.RunFailed || run.Reason == "" {
			t.Fatalf("run %d: %s", i, data)
		}
	}
	got := f.get(sc.ID)
	if got.Status != models.SchedulePaused || got.PausedReason == "" || got.FailureStreak != 5 || got.NextRunAt != nil {
		t.Fatalf("schedule after 5 failures: %+v", got)
	}
}

func mustZone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}
