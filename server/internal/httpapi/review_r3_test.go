package httpapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

func TestReviewR3_02_RevokedApprovalStaleEnqueueExistingLinkAndRevisionPatch(t *testing.T) {
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c
	ownerID := currentUserID(t, owner)

	// Create an approved shell precheck schedule.
	resp, data := owner.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":    f.projectID,
		"name":         "Revocable Shell",
		"instructions": "Run triage",
		"mode":         "run_only",
		"agentId":      f.agentID,
		"precheckCmd":  "echo approved",
		"triggers":     []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create schedule: %d %s", resp.StatusCode, data)
	}
	var sc models.Schedule
	owner.mustJSON(data, &sc)
	if sc.Revision != 1 {
		t.Fatalf("expected initial revision 1, got %d", sc.Revision)
	}

	// Begin a pending run, then revoke/clear the shell command via HTTP.
	run, created, err := st.BeginRun(t.Context(), sc.ID, nil, "schedule", sc.NextRunAt, nil)
	if err != nil || !created {
		t.Fatalf("begin run: created=%v err=%v", created, err)
	}
	resp, data = owner.do(http.MethodPatch, "/schedules/"+sc.ID, map[string]any{
		"precheckCmd":      "",
		"expectedRevision": sc.Revision,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("clear precheckCmd: %d %s", resp.StatusCode, data)
	}
	var updated models.Schedule
	owner.mustJSON(data, &updated)
	if updated.Revision != 2 {
		t.Fatalf("expected revision 2 after PATCH, got %d", updated.Revision)
	}

	// Attempting enqueue with the stale revision/command must be rejected; daemon claims nothing.
	if _, err := st.EnqueuePrecheckForRun(t.Context(), sc.ID, run.ID, sc.Revision, "", "UTC", sc.NextRunAt, ownerID, time.Now().UTC()); err == nil {
		t.Fatal("expected EnqueuePrecheckForRun to reject revoked/stale schedule")
	}
	if j := f.claim(); j != nil {
		t.Fatalf("daemon must not claim revoked exec job, got %+v", j)
	}

	// Stale expectedRevision on PATCH returns 409 Conflict.
	resp, data = owner.do(http.MethodPatch, "/schedules/"+sc.ID, map[string]any{
		"name":             "Stale Rename",
		"expectedRevision": sc.Revision,
	})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 for stale expectedRevision, got %d %s", resp.StatusCode, data)
	}

	// Re-approve shell precheck and test rejecting overwrite of an existing precheck_job_id.
	resp, data = owner.do(http.MethodPatch, "/schedules/"+sc.ID, map[string]any{
		"precheckCmd":      "echo again",
		"agentId":          f.agentID,
		"expectedRevision": updated.Revision,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("re-approve precheck: %d %s", resp.StatusCode, data)
	}
	owner.mustJSON(data, &updated)

	run2, created2, err := st.BeginRun(t.Context(), sc.ID, nil, "schedule", sc.NextRunAt, nil)
	if err != nil || !created2 {
		t.Fatalf("BeginRun run2: created=%v err=%v", created2, err)
	}
	job1, err := st.EnqueuePrecheckForRun(t.Context(), sc.ID, run2.ID, updated.Revision, "", "UTC", sc.NextRunAt, ownerID, time.Now().UTC())
	if err != nil {
		t.Fatalf("first enqueue: %v", err)
	}
	if _, err := st.EnqueuePrecheckForRun(t.Context(), sc.ID, run2.ID, updated.Revision, "", "UTC", sc.NextRunAt, ownerID, time.Now().UTC()); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("expected ErrConflict overwriting existing precheck_job_id, got %v", err)
	}
	gotRun, err := st.GetScheduleRun(t.Context(), run2.ID)
	if err != nil || gotRun.PrecheckJobID == nil || *gotRun.PrecheckJobID != job1 {
		t.Fatalf("existing precheck_job_id was altered: %+v (err=%v)", gotRun, err)
	}

	// Non-owner admin trying an agent-only PATCH onto owner's agent while shell precheck is active -> 403.
	otherAdmin := addTeamMember(t, st, owner.base, owner.team, "adm2@example.com", "Admin Two", models.RoleAdmin)
	resp, data = otherAdmin.do(http.MethodPatch, "/schedules/"+sc.ID, map[string]any{
		"agentId": f.agentID,
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-owner agent PATCH on shell schedule, got %d %s", resp.StatusCode, data)
	}
}

func TestReviewR3_03_ExpiredPrecheckRejectedOnClaimAndStart(t *testing.T) {
	srv, st, api := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c
	ownerID := currentUserID(t, owner)

	resp, data := owner.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":          f.projectID,
		"name":               "Deadline Check",
		"instructions":       "Run check",
		"mode":               "run_only",
		"agentId":            f.agentID,
		"precheckCmd":        "echo ok",
		"precheckTimeoutSec": 5,
		"triggers":           []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create schedule: %d %s", resp.StatusCode, data)
	}
	var sc models.Schedule
	owner.mustJSON(data, &sc)

	// 1) Enqueue with a past timestamp so deadline_at is already expired -> ClaimTask skips it.
	pastRun, _, err := st.BeginRun(t.Context(), sc.ID, nil, "schedule", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	expiredJobID, err := st.EnqueuePrecheckForRun(t.Context(), sc.ID, pastRun.ID, sc.Revision, "", "UTC", nil, ownerID, time.Now().UTC().Add(-2*time.Minute))
	if err != nil {
		t.Fatalf("enqueue expired precheck: %v", err)
	}
	if j := f.claim(); j != nil {
		t.Fatalf("ClaimTask must skip expired precheck job, got %+v", j)
	}
	_ = st.CancelAgentTask(t.Context(), expiredJobID, "cleanup")
	_, _ = st.FinishRun(t.Context(), pastRun.ID, models.RunSkipped, nil, "cleanup")

	// 2) Claim a live precheck job, move its deadline into the past, and verify Start rejects it.
	run2, _, err := st.BeginRun(t.Context(), sc.ID, nil, "schedule", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	job2ID, err := st.EnqueuePrecheckForRun(t.Context(), sc.ID, run2.ID, sc.Revision, "", "UTC", nil, ownerID, time.Now().UTC())
	if err != nil {
		t.Fatalf("enqueue live precheck: %v", err)
	}
	claimed := f.claim()
	if claimed == nil || claimed.ID != job2ID || claimed.DeadlineAt == "" {
		t.Fatalf("expected claimed job %s with DeadlineAt, got %+v", job2ID, claimed)
	}
	pastStr := time.Now().UTC().Add(-time.Second).Format("2006-01-02T15:04:05.000000000Z")
	if _, err := st.DB().ExecContext(t.Context(), `UPDATE agent_tasks SET deadline_at = ? WHERE id = ?`, pastStr, job2ID); err != nil {
		t.Fatal(err)
	}
	resp, data = owner.do(http.MethodPost, "/daemon/tasks/"+job2ID+"/start", map[string]any{})
	if resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusOK {
		t.Fatalf("Start must reject expired job, got %d %s", resp.StatusCode, data)
	}
	_ = st.CancelAgentTask(t.Context(), job2ID, "cleanup")
	_, _ = st.FinishRun(t.Context(), run2.ID, models.RunSkipped, nil, "cleanup")

	// 3) Timely completion (completed_at <= deadline_at) observed on a late poll still executes.
	tickAt := sc.NextRunAt.Add(time.Minute)
	if err := api.TickSchedules(t.Context(), tickAt); err != nil {
		t.Fatal(err)
	}
	job3 := f.claim()
	if job3 == nil {
		t.Fatal("expected third precheck job")
	}
	// Mark completed 1s after tickAt (well before 5s deadline), then poll 20s later.
	timelyDone := tickAt.Add(1 * time.Second).UTC().Format("2006-01-02T15:04:05.000000000Z")
	if _, err := st.DB().ExecContext(t.Context(),
		`UPDATE agent_tasks SET status = 'completed', output = 'ok', completed_at = ? WHERE id = ?`, timelyDone, job3.ID); err != nil {
		t.Fatal(err)
	}
	if err := api.TickSchedules(t.Context(), tickAt.Add(20*time.Second)); err != nil {
		t.Fatalf("late poll of timely completion: %v", err)
	}
	var schedEvents int
	if err := st.DB().QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM project_events WHERE project_id = ? AND type = 'schedule'`, f.projectID).Scan(&schedEvents); err != nil {
		t.Fatal(err)
	}
	if schedEvents != 1 {
		t.Fatalf("timely completion observed on late poll should execute once, got %d events", schedEvents)
	}
}

func TestReviewR3_04_WebhookRetryAtomicAttemptsAndDurableWake(t *testing.T) {
	const ghSecret = "whsec-r3-04"
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{GitHubSecret: ghSecret})
	f := newTableFixtureOn(t, srv)
	owner := f.c

	if err := st.UpsertInstallation(t.Context(), store.InstallationInput{ID: 8801, Account: "acme", AccountType: "Organization"}); err != nil {
		t.Fatal(err)
	}
	if err := st.ClaimInstallation(t.Context(), 8801, owner.team); err != nil {
		t.Fatal(err)
	}
	// Trust reviewer "alice".
	resp, data := owner.do(http.MethodPatch, "/projects/"+f.projectID+"/bot/charter", map[string]any{
		"trustedGithubLogins": []string{"alice"},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set trusted login: %d %s", resp.StatusCode, data)
	}

	task := f.newTask("Atomic webhook task", "")
	if j := f.claim(); j != nil {
		f.complete(j, "triaged", "")
	}
	resp, data = owner.do(http.MethodPost, "/tasks/"+task.ID+"/pull-requests", map[string]any{
		"url": "https://github.com/acme/repo/pull/55",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("link PR: %d %s", resp.StatusCode, data)
	}
	// Register BOTH a watch-pr wait AND a one-shot event wait on pr.review.
	resp, data = owner.do(http.MethodPost, "/tasks/"+task.ID+"/watch-pr", map[string]any{
		"prNumber": 55, "repo": "acme/repo", "maxAttempts": 2,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("watch PR: %d %s", resp.StatusCode, data)
	}
	var watchWait models.EventWait
	owner.mustJSON(data, &watchWait)

	resp, data = owner.do(http.MethodPost, "/projects/"+f.projectID+"/bot/waits", map[string]any{
		"eventPattern": "pr.review",
		"filter":       map[string]string{"repo": "acme/repo", "prNumber": "55"},
		"instruction":  "one-shot review wait",
		"taskId":       task.ID,
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create one-shot wait: %d %s", resp.StatusCode, data)
	}
	var oneShotWait models.EventWait
	owner.mustJSON(data, &oneShotWait)

	payload := map[string]any{
		"action":       "submitted",
		"installation": map[string]any{"id": 8801},
		"repository":   map[string]any{"full_name": "acme/repo"},
		"pull_request": map[string]any{"number": 55},
		"review": map[string]any{
			"state":    "changes_requested",
			"body":     "Fix edge case",
			"html_url": "https://github.com/acme/repo/pull/55#pullrequestreview-1",
			"user":     map[string]any{"login": "alice"},
		},
	}

	faults := []struct {
		name    string
		trigger string
		drop    string
	}{
		{
			name: "wait_update_fault",
			trigger: `CREATE TEMP TRIGGER r3_04_wait_fault BEFORE UPDATE ON event_waits
				BEGIN SELECT RAISE(ABORT, 'fault on wait update'); END`,
			drop: `DROP TRIGGER r3_04_wait_fault`,
		},
		{
			name: "wake_insert_fault",
			trigger: `CREATE TEMP TRIGGER r3_04_wake_fault BEFORE INSERT ON room_events
				WHEN NEW.type = 'wakeup'
				BEGIN SELECT RAISE(ABORT, 'fault on wakeup insert'); END`,
			drop: `DROP TRIGGER r3_04_wake_fault`,
		},
		{
			name: "processed_update_fault",
			trigger: `CREATE TEMP TRIGGER r3_04_processed_fault BEFORE UPDATE ON github_deliveries
				WHEN NEW.status = 'processed'
				BEGIN SELECT RAISE(ABORT, 'fault on delivery processed update'); END`,
			drop: `DROP TRIGGER r3_04_processed_fault`,
		},
	}

	for _, tc := range faults {
		if _, err := st.DB().ExecContext(t.Context(), tc.trigger); err != nil {
			t.Fatalf("%s create trigger: %v", tc.name, err)
		}
		code, body := sendSignedWebhookWithDelivery(t, owner.base, ghSecret, "pull_request_review", "del-r3-04", payload)
		if code != http.StatusInternalServerError {
			t.Fatalf("%s: expected 500, got %d %s", tc.name, code, body)
		}
		if _, err := st.DB().ExecContext(t.Context(), tc.drop); err != nil {
			t.Fatalf("%s drop trigger: %v", tc.name, err)
		}

		// Verify complete rollback after each fault: 0 attempts, one-shot still active, 0 wakes.
		var watchAttempts int
		var oneShotStatus string
		var wakeCount int
		_ = st.DB().QueryRowContext(t.Context(), `SELECT attempt_count FROM event_waits WHERE id = ?`, watchWait.ID).Scan(&watchAttempts)
		_ = st.DB().QueryRowContext(t.Context(), `SELECT status FROM event_waits WHERE id = ?`, oneShotWait.ID).Scan(&oneShotStatus)
		_ = st.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM room_events WHERE task_id = ? AND type = 'wakeup'`, task.ID).Scan(&wakeCount)
		if watchAttempts != 0 || oneShotStatus != models.WaitStatusActive || wakeCount != 0 {
			t.Fatalf("%s leaked partial state: watchAttempts=%d oneShotStatus=%s wakeCount=%d",
				tc.name, watchAttempts, oneShotStatus, wakeCount)
		}
	}

	// Clean retry with the exact same delivery ID commits exactly once.
	code, body := sendSignedWebhookWithDelivery(t, owner.base, ghSecret, "pull_request_review", "del-r3-04", payload)
	if code != http.StatusOK || !strings.Contains(string(body), `"ok"`) {
		t.Fatalf("clean retry failed: %d %s", code, body)
	}
	var watchAttempts int
	var oneShotStatus string
	var wakeCount int
	_ = st.DB().QueryRowContext(t.Context(), `SELECT attempt_count FROM event_waits WHERE id = ?`, watchWait.ID).Scan(&watchAttempts)
	_ = st.DB().QueryRowContext(t.Context(), `SELECT status FROM event_waits WHERE id = ?`, oneShotWait.ID).Scan(&oneShotStatus)
	_ = st.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM room_events WHERE task_id = ? AND type = 'wakeup'`, task.ID).Scan(&wakeCount)
	if watchAttempts != 1 || oneShotStatus != models.WaitStatusFired || wakeCount != 2 {
		t.Fatalf("expected watchAttempts=1 oneShot=fired wakes=2 (1 per wait), got watchAttempts=%d oneShot=%s wakes=%d",
			watchAttempts, oneShotStatus, wakeCount)
	}
}

func TestReviewR3_05_PrecheckSnapshotFailClosedOnBodyEditsAndLegacyEmpty(t *testing.T) {
	srv, st, api := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c

	createAndRunPrecheck := func(name string) (models.Schedule, *claimedJob, time.Time) {
		resp, data := owner.do(http.MethodPost, "/schedules", map[string]any{
			"projectId":     f.projectID,
			"name":          name,
			"instructions":  "Original body",
			"titleTemplate": "{{name}} · {{date}}",
			"mode":          "create_task",
			"agentId":       f.agentID,
			"precheckCmd":   "echo ok",
			"triggers":      []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create %s: %d %s", name, resp.StatusCode, data)
		}
		var sc models.Schedule
		owner.mustJSON(data, &sc)
		tickAt := sc.NextRunAt.Add(time.Minute)
		if err := api.TickSchedules(t.Context(), tickAt); err != nil {
			t.Fatalf("tick %s: %v", name, err)
		}
		job := f.claim()
		if job == nil || job.Kind != "exec" {
			t.Fatalf("expected exec job for %s, got %+v", name, job)
		}
		return sc, job, tickAt
	}

	assertNoTaskAndSkipped := func(sc models.Schedule, label string) {
		runs, err := st.ListScheduleRuns(t.Context(), sc.ID, 5)
		if err != nil || len(runs) != 1 || runs[0].Status != models.RunSkipped || runs[0].TaskID != nil {
			t.Fatalf("%s: expected skipped run with nil task, got %+v (err=%v)", label, runs, err)
		}
	}

	// 1) Mid-flight titleTemplate edit fails closed.
	sc1, job1, t1 := createAndRunPrecheck("Edit TitleTemplate")
	resp, data := owner.do(http.MethodPatch, "/schedules/"+sc1.ID, map[string]any{"titleTemplate": "Hijacked {{name}}"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch titleTemplate: %d %s", resp.StatusCode, data)
	}
	f.complete(job1, "ok", "")
	if err := api.TickSchedules(t.Context(), t1.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	assertNoTaskAndSkipped(sc1, "titleTemplate edit")

	// 2) Mid-flight initialStateId edit fails closed.
	sc2, job2, t2 := createAndRunPrecheck("Edit InitialState")
	resp, data = owner.do(http.MethodPatch, "/schedules/"+sc2.ID, map[string]any{"initialStateId": f.states["In Progress"]})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch initialStateId: %d %s", resp.StatusCode, data)
	}
	f.complete(job2, "ok", "")
	if err := api.TickSchedules(t.Context(), t2.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	assertNoTaskAndSkipped(sc2, "initialStateId edit")

	// 3) Legacy empty precheck_snapshot row (0044/0045 upgrade state) fails closed.
	sc3, job3, t3 := createAndRunPrecheck("Legacy Empty Snapshot")
	if _, err := st.DB().ExecContext(t.Context(),
		`UPDATE schedule_runs SET precheck_snapshot = '' WHERE schedule_id = ?`, sc3.ID); err != nil {
		t.Fatal(err)
	}
	f.complete(job3, "ok", "")
	if err := api.TickSchedules(t.Context(), t3.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	assertNoTaskAndSkipped(sc3, "legacy empty snapshot")

	// 4) Missing completed_at on completed precheck job fails closed.
	sc4, job4, t4 := createAndRunPrecheck("Missing CompletedAt")
	if _, err := st.DB().ExecContext(t.Context(),
		`UPDATE agent_tasks SET status = 'completed', completed_at = NULL WHERE id = ?`, job4.ID); err != nil {
		t.Fatal(err)
	}
	if err := api.TickSchedules(t.Context(), t4.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	assertNoTaskAndSkipped(sc4, "missing completed_at")

	// 5) Trigger timezone changed mid-flight fails closed.
	sc5, job5, t5 := createAndRunPrecheck("Trigger TZ Edit")
	beforeRuns, err := st.ListScheduleRuns(t.Context(), sc5.ID, 5)
	if err != nil || len(beforeRuns) != 1 {
		t.Fatalf("expected 1 run before tz edit, got %+v (err=%v)", beforeRuns, err)
	}
	origRunID := beforeRuns[0].ID
	resp, data = owner.do(http.MethodPatch, "/schedules/"+sc5.ID, map[string]any{
		"triggers": []map[string]any{{"cron": "0 * * * *", "timezone": "Asia/Shanghai", "enabled": true}},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("patch trigger tz: %d %s", resp.StatusCode, data)
	}
	f.complete(job5, "ok", "")
	if err := api.TickSchedules(t.Context(), t5.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	origRun, err := st.GetScheduleRun(t.Context(), origRunID)
	if err != nil || origRun.Status != models.RunSkipped || origRun.TaskID != nil {
		t.Fatalf("trigger timezone edit: expected original run skipped with nil task, got %+v (err=%v)", origRun, err)
	}
}

func TestReviewR3_07_WebhookLeaseConcurrent503ExpiredTakeoverAndWithoutCancel(t *testing.T) {
	const ghSecret = "whsec-r3-07"
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{GitHubSecret: ghSecret})
	f := newTableFixtureOn(t, srv)
	owner := f.c

	if err := st.UpsertInstallation(t.Context(), store.InstallationInput{ID: 8901, Account: "acme", AccountType: "Organization"}); err != nil {
		t.Fatal(err)
	}
	if err := st.ClaimInstallation(t.Context(), 8901, owner.team); err != nil {
		t.Fatal(err)
	}

	// 1) Concurrent lease: winner acquires; active second caller gets in_progress (HTTP 503).
	now := time.Now().UTC()
	state1, tok1, err := st.BeginGitHubDeliveryAt(t.Context(), "del-lease-1", "pull_request", now)
	if err != nil || state1 != "acquired" || tok1 == "" {
		t.Fatalf("first claim: state=%q tok=%q err=%v", state1, tok1, err)
	}
	state2, _, err := st.BeginGitHubDeliveryAt(t.Context(), "del-lease-1", "pull_request", now.Add(10*time.Second))
	if err != nil || state2 != "in_progress" {
		t.Fatalf("expected in_progress under active lease, got state=%q err=%v", state2, err)
	}

	// 2) Expired lease takeover (simulated crash): caller after TTL acquires with a new token;
	// stale token is rejected on Finish and cannot delete the new owner's pending row on Abort.
	state3, tok3, err := st.BeginGitHubDeliveryAt(t.Context(), "del-lease-1", "pull_request", now.Add(store.WebhookLeaseTTL+time.Second))
	if err != nil || state3 != "acquired" || tok3 == "" || tok3 == tok1 {
		t.Fatalf("expected takeover with fresh token, got state=%q tok=%q err=%v", state3, tok3, err)
	}
	if err := st.FinishGitHubDelivery(t.Context(), "del-lease-1", tok1); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("stale token Finish must fail with ErrConflict, got %v", err)
	}
	if err := st.AbortGitHubDelivery(t.Context(), "del-lease-1", tok1); err != nil {
		t.Fatal(err)
	}
	// New token must still commit cleanly after stale abort attempt.
	if err := st.FinishGitHubDelivery(t.Context(), "del-lease-1", tok3); err != nil {
		t.Fatalf("new owner Finish failed: %v", err)
	}

	// 3) Parallel HTTP race on same delivery ID: one winner, others 503 or duplicate.
	var wg sync.WaitGroup
	codes := make([]int, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			c, _ := sendSignedWebhookWithDelivery(t, owner.base, ghSecret, "ping", "del-race-http", map[string]any{"zen": "keep calm"})
			codes[idx] = c
		}(i)
	}
	wg.Wait()
	for _, c := range codes {
		if c != http.StatusOK && c != http.StatusServiceUnavailable {
			t.Fatalf("unexpected concurrent webhook status: %v", codes)
		}
	}

	// 4) Abort cleanup with cancelled context still succeeds via context.WithoutCancel.
	stState, tokCancel, err := st.BeginGitHubDelivery(t.Context(), "del-cancel-cleanup", "ping")
	if err != nil || stState != "acquired" {
		t.Fatalf("claim cancel test: %q %v", stState, err)
	}
	cancelledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	cleanupCtx, cleanupCancel := context.WithTimeout(context.WithoutCancel(cancelledCtx), 5*time.Second)
	defer cleanupCancel()
	if err := st.AbortGitHubDelivery(cleanupCtx, "del-cancel-cleanup", tokCancel); err != nil {
		t.Fatalf("WithoutCancel abort failed: %v", err)
	}
	retryState, _, err := st.BeginGitHubDelivery(t.Context(), "del-cancel-cleanup", "ping")
	if err != nil || retryState != "acquired" {
		t.Fatalf("expected clean re-acquire after WithoutCancel abort, got %q %v", retryState, err)
	}
}

func TestReviewR3_08_LarkBindingProjectAgentValidationStalePinAndPatchAssign(t *testing.T) {
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c
	ownerID := currentUserID(t, owner)

	// Create Project B WITHOUT a bot, and Project C sharing f.agentID.
	resp, data := owner.do(http.MethodPost, "/projects", map[string]any{"name": "No Bot", "key": "NOB"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create project B: %d %s", resp.StatusCode, data)
	}
	var projNoBot models.Project
	owner.mustJSON(data, &projNoBot)

	resp, data = owner.do(http.MethodPost, "/projects", map[string]any{"name": "Shared C", "key": "SHC"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create project C: %d %s", resp.StatusCode, data)
	}
	var projC models.Project
	owner.mustJSON(data, &projC)
	resp, data = owner.do(http.MethodPatch, "/projects/"+projC.ID, map[string]any{"botAgentId": f.agentID})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set bot C: %d %s", resp.StatusCode, data)
	}

	// Create an existing unpinned (ambiguous) Lark binding sharing f.agentID.
	unpinned, err := st.CreateLarkBinding(t.Context(), ownerID, owner.team, store.LarkBindingInput{
		Name: "Shared Lark", AppID: "cli_r3_08", AppSecretEncrypted: []byte("enc"),
		VerificationToken: "vt-r3-08", BotOpenID: "ou_r3_bot", Region: "feishu", AgentID: &f.agentID,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1) Assigning a project whose bot != binding agent must be rejected with 400.
	resp, data = owner.do(http.MethodPatch, "/integrations/lark/bindings/"+unpinned.ID, map[string]any{
		"projectId": projNoBot.ID,
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 pinning project with mismatched bot agent, got %d %s", resp.StatusCode, data)
	}

	// Mute thread on both Project A and Project C.
	for _, pid := range []string{f.projectID, projC.ID} {
		resp, data = owner.do(http.MethodPost, "/projects/"+pid+"/bot/muted-threads", map[string]any{
			"source": "lark", "externalChatId": "oc_r3_08", "threadId": "th_r3_08", "reason": "leave",
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("mute %s: %d %s", pid, resp.StatusCode, data)
		}
	}

	postLark := func(eventID string) {
		contentBytes, _ := json.Marshal(map[string]string{"text": "@_user_1 hello"})
		body := map[string]any{
			"schema": "2.0",
			"header": map[string]any{"event_id": eventID, "event_type": "im.message.receive_v1", "app_id": "cli_r3_08"},
			"event": map[string]any{
				"message": map[string]any{
					"chat_id": "oc_r3_08", "thread_id": "th_r3_08", "message_type": "text",
					"content":  string(contentBytes),
					"mentions": []map[string]any{{"key": "@_user_1", "name": "Shared Lark", "id": map[string]any{"open_id": "ou_r3_bot"}}},
				},
			},
		}
		raw, _ := json.Marshal(body)
		r, err := http.Post(srv.URL+"/api/lark/events", "application/json", strings.NewReader(string(raw)))
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
	}

	// 2) Before assignment: ambiguous shared binding fails closed and deletes neither mute.
	postLark("ev-r3-08-amb")
	if m, _ := st.IsLarkThreadMutedForProject(t.Context(), owner.team, f.projectID, "oc_r3_08", "th_r3_08"); !m {
		t.Fatal("ambiguous binding must preserve project A mute")
	}
	if m, _ := st.IsLarkThreadMutedForProject(t.Context(), owner.team, projC.ID, "oc_r3_08", "th_r3_08"); !m {
		t.Fatal("ambiguous binding must preserve project C mute")
	}

	// 3) Assign Project A via PATCH /integrations/lark/bindings/{id}, then change Project A's bot -> stale pin fails closed!
	resp, data = owner.do(http.MethodPatch, "/integrations/lark/bindings/"+unpinned.ID, map[string]any{
		"projectId": f.projectID,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("assign valid projectId via PATCH: %d %s", resp.StatusCode, data)
	}
	var assigned models.LarkBinding
	owner.mustJSON(data, &assigned)
	if assigned.ProjectID == nil || *assigned.ProjectID != f.projectID {
		t.Fatalf("expected projectId=%s in PATCH response, got %+v", f.projectID, assigned)
	}

	// Remove Project A's bot so the pin becomes stale.
	resp, data = owner.do(http.MethodPatch, "/projects/"+f.projectID, map[string]any{"botAgentId": ""})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("remove bot from project A: %d %s", resp.StatusCode, data)
	}
	postLark("ev-r3-08-stale")
	if m, _ := st.IsLarkThreadMutedForProject(t.Context(), owner.team, f.projectID, "oc_r3_08", "th_r3_08"); !m {
		t.Fatal("stale pin must fail closed and must not clear project A mute")
	}
	if j := f.claim(); j != nil {
		t.Fatalf("stale pin must not deliver inbound message, got %+v", j)
	}

	// 4) Reassign binding to Project C (which still uses f.agentID) -> unmutes ONLY Project C.
	resp, data = owner.do(http.MethodPatch, "/integrations/lark/bindings/"+unpinned.ID, map[string]any{
		"projectId": projC.ID,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reassign to project C: %d %s", resp.StatusCode, data)
	}
	postLark("ev-r3-08-valid")
	if m, _ := st.IsLarkThreadMutedForProject(t.Context(), owner.team, projC.ID, "oc_r3_08", "th_r3_08"); m {
		t.Fatal("valid pinned project C should have been unmuted")
	}
	if m, _ := st.IsLarkThreadMutedForProject(t.Context(), owner.team, f.projectID, "oc_r3_08", "th_r3_08"); !m {
		t.Fatal("project A mute must stay intact")
	}
	if j := f.claim(); j == nil {
		t.Fatal("expected inbound chat job after valid pinned unmute")
	}
}

func TestReviewR3_09_FailedPrecheckJobLinkPropagatesErrorAndRecovers(t *testing.T) {
	srv, st, api := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c

	resp, data := owner.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":    f.projectID,
		"name":         "Link Fault Schedule",
		"instructions": "Run triage",
		"mode":         "run_only",
		"agentId":      f.agentID,
		"precheckCmd":  "echo ok",
		"triggers":     []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create schedule: %d %s", resp.StatusCode, data)
	}
	var sc models.Schedule
	owner.mustJSON(data, &sc)

	// Abort the schedule_runs precheck_job_id link UPDATE.
	_, err := st.DB().ExecContext(t.Context(), `
		CREATE TEMP TRIGGER abort_precheck_job_link
		BEFORE UPDATE ON schedule_runs
		WHEN NEW.precheck_job_id IS NOT NULL AND NEW.precheck_job_id != ''
		BEGIN
			SELECT RAISE(ABORT, 'injected job link fault');
		END`)
	if err != nil {
		t.Fatal(err)
	}

	tickAt := sc.NextRunAt.Add(time.Minute)
	if err := api.TickSchedules(t.Context(), tickAt); err == nil {
		t.Fatal("expected TickSchedules to propagate DB error when job link update aborts")
	}

	// Zero orphan exec jobs and run must stay pending (not falsely skipped as offline runtime).
	var execCount int
	if err := st.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM agent_tasks WHERE kind = 'exec'`).Scan(&execCount); err != nil {
		t.Fatal(err)
	}
	if execCount != 0 {
		t.Fatalf("expected 0 orphan exec jobs after rollback, got %d", execCount)
	}
	runs, err := st.ListScheduleRuns(t.Context(), sc.ID, 5)
	if err != nil || len(runs) != 1 || runs[0].Status != models.RunPending || strings.Contains(runs[0].Reason, "no online runtime") {
		t.Fatalf("expected recoverable pending run without offline-runtime reason, got %+v (err=%v)", runs, err)
	}

	// Drop trigger and retry TickSchedules -> recovers cleanly with exactly 1 exec job.
	if _, err := st.DB().ExecContext(t.Context(), `DROP TRIGGER abort_precheck_job_link`); err != nil {
		t.Fatal(err)
	}
	if err := api.TickSchedules(t.Context(), tickAt.Add(time.Second)); err != nil {
		t.Fatalf("recovery tick failed: %v", err)
	}
	if err := st.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM agent_tasks WHERE kind = 'exec'`).Scan(&execCount); err != nil {
		t.Fatal(err)
	}
	if execCount != 1 {
		t.Fatalf("expected exactly 1 exec job after recovery, got %d", execCount)
	}
}

func TestReviewR3_10_ScheduledTerminalTasksSetCompletedAt(t *testing.T) {
	srv, _, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c

	// 1) Schedule created with a terminal initialStateId ("Done").
	resp, data := owner.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":      f.projectID,
		"name":           "Terminal Initial",
		"instructions":   "Record snapshot",
		"mode":           "create_task",
		"initialStateId": f.states["Done"],
		"triggers":       []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create terminal schedule: %d %s", resp.StatusCode, data)
	}
	var sc1 models.Schedule
	owner.mustJSON(data, &sc1)

	resp, data = owner.do(http.MethodPost, "/schedules/"+sc1.ID+"/run", nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("run terminal schedule: %d %s", resp.StatusCode, data)
	}
	var run1 models.ScheduleRun
	owner.mustJSON(data, &run1)
	if run1.TaskID == nil {
		t.Fatalf("expected task created, got %+v", run1)
	}
	resp, data = owner.do(http.MethodGet, "/tasks/"+*run1.TaskID, nil)
	var t1 models.Task
	owner.mustJSON(data, &t1)
	if t1.Status != models.StatusDone || t1.CompletedAt == nil {
		t.Fatalf("scheduled terminal task must set completedAt, got status=%s completedAt=%v", t1.Status, t1.CompletedAt)
	}

	// 2) Schedule created with a non-terminal state later recategorized to terminal before firing.
	customStateID := owner.mustCreate("/projects/"+f.projectID+"/states", map[string]string{
		"name": "ArchiveBucket", "category": "backlog",
	})
	resp, data = owner.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":      f.projectID,
		"name":           "Recategorized Initial",
		"instructions":   "Record archive",
		"mode":           "create_task",
		"initialStateId": customStateID,
		"triggers":       []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create recategorized schedule: %d %s", resp.StatusCode, data)
	}
	var sc2 models.Schedule
	owner.mustJSON(data, &sc2)

	// Recategorize the state to terminal 'canceled' before firing the schedule.
	resp, data = owner.do(http.MethodPatch, "/states/"+customStateID, map[string]any{"category": "canceled"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("recategorize state: %d %s", resp.StatusCode, data)
	}

	resp, data = owner.do(http.MethodPost, "/schedules/"+sc2.ID+"/run", nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("run recategorized schedule: %d %s", resp.StatusCode, data)
	}
	var run2 models.ScheduleRun
	owner.mustJSON(data, &run2)
	if run2.TaskID == nil {
		t.Fatalf("expected task created for recategorized state, got %+v", run2)
	}
	resp, data = owner.do(http.MethodGet, "/tasks/"+*run2.TaskID, nil)
	var t2 models.Task
	owner.mustJSON(data, &t2)
	if t2.Status != models.StatusCanceled || t2.CompletedAt == nil {
		t.Fatalf("recategorized terminal scheduled task must set completedAt, got status=%s completedAt=%v", t2.Status, t2.CompletedAt)
	}
}
