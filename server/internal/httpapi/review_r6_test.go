package httpapi_test

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

func TestReviewR6_01_PoolContentionWaitRejectsExpiredClaimAndStart(t *testing.T) {
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c
	ownerID := currentUserID(t, owner)

	resp, data := owner.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":    f.projectID,
		"name":         "Contention Precheck",
		"instructions": "Run",
		"mode":         "create_task",
		"agentId":      f.agentID,
		"precheckCmd":  "echo ok",
		"triggers":     []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create schedule: %d %s", resp.StatusCode, data)
	}
	var sc models.Schedule
	owner.mustJSON(data, &sc)

	// --- Subtest 1: ClaimTask waits on MaxOpenConns(1) past a 250ms deadline ---
	t.Run("claim_rejects_expired_after_pool_wait", func(t *testing.T) {
		now := time.Now().UTC()
		dl := now.Add(250 * time.Millisecond)
		dlStr := dl.Format("2006-01-02T15:04:05.000000000Z")
		createdStr := now.Format(time.RFC3339Nano)

		jobID := "job-r6-wait-claim"
		if _, err := st.DB().ExecContext(t.Context(),
			`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, project_id, payload, deadline_at, created_at)
			 VALUES (?, ?, ?, ?, 'queued', '', 'exec', ?, '{"script":"true","isPrecheck":true}', ?, ?)`,
			jobID, ownerID, f.agentID, f.runtimeID, f.projectID, dlStr, createdStr); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB().ExecContext(t.Context(),
			`INSERT INTO schedule_runs (id, schedule_id, source, status, expected_revision, requires_precheck, precheck_job_id, precheck_deadline_at, created_at)
			 VALUES ('run-r6-wait-claim', ?, 'schedule', 'pending', 1, 1, ?, ?, ?)`,
			sc.ID, jobID, dlStr, createdStr); err != nil {
			t.Fatal(err)
		}

		waitBefore := st.DB().Stats().WaitCount
		conn, err := st.DB().Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}

		type claimRes struct {
			task *models.ClaimedTask
			err  error
		}
		ch := make(chan claimRes, 1)
		go func() {
			task, cerr := st.ClaimTask(t.Context(), ownerID, f.runtimeID)
			ch <- claimRes{task: task, err: cerr}
		}()

		// Hold the single SQLite connection until 80ms after the deadline passes
		// and verify the goroutine actually queued on the pool.
		for st.DB().Stats().WaitCount == waitBefore && time.Now().UTC().Before(dl.Add(80*time.Millisecond)) {
			time.Sleep(10 * time.Millisecond)
		}
		if rem := time.Until(dl.Add(80 * time.Millisecond)); rem > 0 {
			time.Sleep(rem)
		}
		_ = conn.Close()

		res := <-ch
		if st.DB().Stats().WaitCount <= waitBefore {
			t.Fatalf("expected pool WaitCount to increase during contention (before=%d after=%d)", waitBefore, st.DB().Stats().WaitCount)
		}
		if res.err != nil {
			t.Fatalf("ClaimTask returned unexpected error: %v", res.err)
		}
		if res.task != nil {
			t.Fatalf("ClaimTask must not dispatch precheck that expired during pool wait, got %+v", res.task)
		}
		var status string
		var dispatchedAt sql.NullString
		if err := st.DB().QueryRowContext(t.Context(), `SELECT status, dispatched_at FROM agent_tasks WHERE id = ?`, jobID).Scan(&status, &dispatchedAt); err != nil {
			t.Fatal(err)
		}
		if status != "queued" || dispatchedAt.Valid {
			t.Fatalf("expired claim must leave row queued with NULL dispatched_at, got status=%q dispatched_at=%v", status, dispatchedAt)
		}
	})

	// --- Subtest 2: StartTask & HTTP /daemon/tasks/{id}/start wait past a 250ms deadline ---
	t.Run("start_rejects_expired_after_pool_wait", func(t *testing.T) {
		now := time.Now().UTC()
		dl := now.Add(250 * time.Millisecond)
		dlStr := dl.Format("2006-01-02T15:04:05.000000000Z")
		createdStr := now.Format(time.RFC3339Nano)

		jobID := "job-r6-wait-start"
		if _, err := st.DB().ExecContext(t.Context(),
			`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, project_id, payload, deadline_at, created_at)
			 VALUES (?, ?, ?, ?, 'dispatched', '', 'exec', ?, '{"script":"true","isPrecheck":true}', ?, ?)`,
			jobID, ownerID, f.agentID, f.runtimeID, f.projectID, dlStr, createdStr); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB().ExecContext(t.Context(),
			`INSERT INTO schedule_runs (id, schedule_id, source, status, expected_revision, requires_precheck, precheck_job_id, precheck_deadline_at, created_at)
			 VALUES ('run-r6-wait-start', ?, 'schedule', 'pending', 1, 1, ?, ?, ?)`,
			sc.ID, jobID, dlStr, createdStr); err != nil {
			t.Fatal(err)
		}

		waitBefore := st.DB().Stats().WaitCount
		conn, err := st.DB().Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}

		errCh := make(chan error, 1)
		go func() {
			errCh <- st.StartTask(t.Context(), ownerID, jobID)
		}()

		for st.DB().Stats().WaitCount == waitBefore && time.Now().UTC().Before(dl.Add(80*time.Millisecond)) {
			time.Sleep(10 * time.Millisecond)
		}
		if rem := time.Until(dl.Add(80 * time.Millisecond)); rem > 0 {
			time.Sleep(rem)
		}
		_ = conn.Close()

		serr := <-errCh
		if st.DB().Stats().WaitCount <= waitBefore {
			t.Fatalf("expected pool WaitCount to increase during StartTask contention (before=%d after=%d)", waitBefore, st.DB().Stats().WaitCount)
		}
		if !errors.Is(serr, store.ErrConflict) {
			t.Fatalf("expected ErrConflict for expired StartTask after pool wait, got %v", serr)
		}
		var status string
		var startedAt sql.NullString
		if err := st.DB().QueryRowContext(t.Context(), `SELECT status, started_at FROM agent_tasks WHERE id = ?`, jobID).Scan(&status, &startedAt); err != nil {
			t.Fatal(err)
		}
		if status != "dispatched" || startedAt.Valid {
			t.Fatalf("expired StartTask must leave row dispatched with NULL started_at, got status=%q started_at=%v", status, startedAt)
		}

		// HTTP /daemon/tasks/{id}/start also rejects with 409 Conflict.
		resp, data := owner.do(http.MethodPost, "/daemon/tasks/"+jobID+"/start", nil)
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("expected 409 from HTTP /daemon/tasks/{id}/start, got %d %s", resp.StatusCode, data)
		}
	})
}

func TestReviewR6_02_MalformedPayloadSkippedWhenExpiredAndQuarantinedWhenEligible(t *testing.T) {
	// --- Subtest A: Expired linked precheck with {"script":1} skipped before decode ---
	t.Run("expired_malformed_precheck_skipped_without_failing_queue", func(t *testing.T) {
		srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
		f := newTableFixtureOn(t, srv)
		owner := f.c
		ownerID := currentUserID(t, owner)

		resp, data := owner.do(http.MethodPost, "/schedules", map[string]any{
			"projectId":    f.projectID,
			"name":         "Expired Malformed",
			"instructions": "Run",
			"mode":         "create_task",
			"agentId":      f.agentID,
			"precheckCmd":  "echo ok",
			"triggers":     []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create schedule: %d %s", resp.StatusCode, data)
		}
		var sc models.Schedule
		owner.mustJSON(data, &sc)

		now := time.Now().UTC()
		pastDL := now.Add(-2 * time.Minute).Format("2006-01-02T15:04:05.000000000Z")
		futureDL := now.Add(10 * time.Minute).Format("2006-01-02T15:04:05.000000000Z")

		// Oldest queued job: expired linked precheck with malformed JSON payload {"script":1}.
		if _, err := st.DB().ExecContext(t.Context(),
			`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, project_id, payload, deadline_at, created_at)
			 VALUES ('job-r6-exp-bad', ?, ?, ?, 'queued', '', 'exec', ?, '{"script":1}', ?, ?)`,
			ownerID, f.agentID, f.runtimeID, f.projectID, pastDL, now.Add(-3*time.Minute).Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB().ExecContext(t.Context(),
			`INSERT INTO schedule_runs (id, schedule_id, source, status, expected_revision, requires_precheck, precheck_job_id, precheck_deadline_at, created_at)
			 VALUES ('run-r6-exp-bad', ?, 'schedule', 'pending', 1, 1, 'job-r6-exp-bad', ?, ?)`,
			sc.ID, pastDL, now.Add(-3*time.Minute).Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}

		// Valid precheck queued behind it.
		if _, err := st.DB().ExecContext(t.Context(),
			`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, project_id, payload, deadline_at, created_at)
			 VALUES ('job-r6-good-a', ?, ?, ?, 'queued', '', 'exec', ?, '{"script":"echo good","isPrecheck":true}', ?, ?)`,
			ownerID, f.agentID, f.runtimeID, f.projectID, futureDL, now.Add(-1*time.Minute).Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB().ExecContext(t.Context(),
			`INSERT INTO schedule_runs (id, schedule_id, source, status, expected_revision, requires_precheck, precheck_job_id, precheck_deadline_at, created_at)
			 VALUES ('run-r6-good-a', ?, 'schedule', 'pending', 1, 1, 'job-r6-good-a', ?, ?)`,
			sc.ID, futureDL, now.Add(-1*time.Minute).Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}

		// HTTP claim must immediately return 200 with "job-r6-good-a" (never 500).
		got := f.claim()
		if got == nil || got.ID != "job-r6-good-a" || got.Script != "echo good" {
			t.Fatalf("expected job-r6-good-a to be claimed immediately, got %+v", got)
		}
		// Expired malformed row was skipped pre-decode and left untouched for scheduler cleanup.
		var badStatus string
		if err := st.DB().QueryRowContext(t.Context(), `SELECT status FROM agent_tasks WHERE id = 'job-r6-exp-bad'`).Scan(&badStatus); err != nil {
			t.Fatal(err)
		}
		if badStatus != "queued" {
			t.Fatalf("expired precheck should be skipped pre-decode without JSON quarantine, got status=%q", badStatus)
		}
	})

	// --- Subtest B: Eligible unexpired precheck with {"script":1} quarantined & next job claimed ---
	t.Run("eligible_malformed_precheck_quarantined_and_next_job_claimed", func(t *testing.T) {
		srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
		f := newTableFixtureOn(t, srv)
		owner := f.c
		ownerID := currentUserID(t, owner)

		resp, data := owner.do(http.MethodPost, "/schedules", map[string]any{
			"projectId":    f.projectID,
			"name":         "Eligible Malformed",
			"instructions": "Run",
			"mode":         "create_task",
			"agentId":      f.agentID,
			"precheckCmd":  "echo ok",
			"triggers":     []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create schedule: %d %s", resp.StatusCode, data)
		}
		var sc models.Schedule
		owner.mustJSON(data, &sc)

		now := time.Now().UTC()
		futureDL := now.Add(10 * time.Minute).Format("2006-01-02T15:04:05.000000000Z")

		// Unexpired eligible precheck with malformed payload {"script":1,"timeoutSec":99}.
		if _, err := st.DB().ExecContext(t.Context(),
			`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, project_id, payload, deadline_at, created_at)
			 VALUES ('job-r6-elig-bad', ?, ?, ?, 'queued', '', 'exec', ?, '{"script":1,"timeoutSec":99}', ?, ?)`,
			ownerID, f.agentID, f.runtimeID, f.projectID, futureDL, now.Add(-2*time.Minute).Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB().ExecContext(t.Context(),
			`INSERT INTO schedule_runs (id, schedule_id, source, status, expected_revision, requires_precheck, precheck_job_id, precheck_deadline_at, created_at)
			 VALUES ('run-r6-elig-bad', ?, 'schedule', 'pending', 1, 1, 'job-r6-elig-bad', ?, ?)`,
			sc.ID, futureDL, now.Add(-2*time.Minute).Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}

		// Valid ordinary exec job behind it.
		if _, err := st.DB().ExecContext(t.Context(),
			`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, project_id, payload, deadline_at, created_at)
			 VALUES ('job-r6-good-b', ?, ?, ?, 'queued', '', 'exec', ?, '{"script":"echo clean","timeoutSec":15}', NULL, ?)`,
			ownerID, f.agentID, f.runtimeID, f.projectID, now.Add(-1*time.Minute).Format(time.RFC3339Nano)); err != nil {
			t.Fatal(err)
		}

		got := f.claim()
		if got == nil || got.ID != "job-r6-good-b" || got.Script != "echo clean" || got.TimeoutSec != 15 {
			t.Fatalf("expected clean job-r6-good-b claimed after quarantine, got %+v", got)
		}
		var badStatus, badErr string
		var badCompleted sql.NullString
		if err := st.DB().QueryRowContext(t.Context(),
			`SELECT status, error, completed_at FROM agent_tasks WHERE id = 'job-r6-elig-bad'`).Scan(&badStatus, &badErr, &badCompleted); err != nil {
			t.Fatal(err)
		}
		if badStatus != "failed" || !strings.Contains(badErr, "malformed job payload") || !badCompleted.Valid {
			t.Fatalf("expected malformed eligible job quarantined as failed, got status=%q err=%q completed_at=%v", badStatus, badErr, badCompleted)
		}
	})

	// --- Subtest C: Eligible room task with malformed payload quarantined & reconciled ---
	t.Run("malformed_room_task_quarantined_reconciled_and_returns_empty_without_500", func(t *testing.T) {
		srv, st, api := newTestServerStoreAndAPI(t, config.Config{})
		f := newRoomFixtureOn(t, srv)
		owner := f.c

		// Create a task in Todo so the template workflow queues a room job.
		resp, data := owner.do(http.MethodPost, "/tasks", map[string]any{
			"title":       "Malformed room job task",
			"description": "spec",
			"projectId":   f.projectID,
			"stateId":     f.states["Todo"],
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create task: %d %s", resp.StatusCode, data)
		}
		var task struct {
			ID string `json:"id"`
		}
		owner.mustJSON(data, &task)

		var queuedJobID string
		if err := st.DB().QueryRowContext(t.Context(),
			`SELECT id FROM agent_tasks WHERE room_task_id = ? AND status = 'queued' LIMIT 1`, task.ID).Scan(&queuedJobID); err != nil {
			t.Fatalf("find queued room job: %v", err)
		}
		// Corrupt the queued room job's payload JSON.
		if _, err := st.DB().ExecContext(t.Context(),
			`UPDATE agent_tasks SET payload = '{"script":1}' WHERE id = ?`, queuedJobID); err != nil {
			t.Fatal(err)
		}

		if before := f.task(task.ID).RoomStatus; before != "working" {
			t.Fatalf("expected room to start in working status, got %q", before)
		}

		// Claim via HTTP when the malformed room job is alone in the queue:
		// must commit quarantine, reconcile the room, and return 200 with null task (never 500).
		if got := f.claim(); got != nil {
			t.Fatalf("expected nil task when only malformed room job was queued, got %+v", got)
		}
		var status, errMsg string
		if err := st.DB().QueryRowContext(t.Context(), `SELECT status, error FROM agent_tasks WHERE id = ?`, queuedJobID).Scan(&status, &errMsg); err != nil {
			t.Fatal(err)
		}
		if status != "failed" || !strings.Contains(errMsg, "malformed job payload") {
			t.Fatalf("expected room job quarantined as failed, got status=%q err=%q", status, errMsg)
		}

		// Room must have been reconciled immediately from working into needs_input.
		if tv := f.task(task.ID); tv.RoomStatus != "needs_input" {
			t.Fatalf("expected room reconciled into needs_input after malformed job quarantine, got %q (detail=%q)", tv.RoomStatus, tv.RoomDetail)
		}

		// Also verify direct store ClaimTask quarantine on a second malformed room job
		// is picked up and reconciled by RunSweeper.
		resp, data = owner.do(http.MethodPost, "/tasks", map[string]any{
			"title":       "Direct claim malformed room job",
			"description": "spec",
			"projectId":   f.projectID,
			"stateId":     f.states["Todo"],
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create task2: %d %s", resp.StatusCode, data)
		}
		var task2 struct {
			ID string `json:"id"`
		}
		owner.mustJSON(data, &task2)

		var queuedJob2 string
		if err := st.DB().QueryRowContext(t.Context(),
			`SELECT id FROM agent_tasks WHERE room_task_id = ? AND status = 'queued' ORDER BY created_at DESC LIMIT 1`, task2.ID).Scan(&queuedJob2); err != nil {
			t.Fatalf("find queued room job 2: %v", err)
		}
		if _, err := st.DB().ExecContext(t.Context(),
			`UPDATE agent_tasks SET payload = '{"script":1}' WHERE id = ?`, queuedJob2); err != nil {
			t.Fatal(err)
		}
		ownerID := currentUserID(t, owner)
		// Drain any prior queued job first so queuedJob2 is reached.
		for {
			ct, cerr := st.ClaimTask(t.Context(), ownerID, f.runtimeID)
			if cerr != nil {
				t.Fatalf("direct ClaimTask: %v", cerr)
			}
			if ct == nil {
				break
			}
		}
		if err := st.DB().QueryRowContext(t.Context(), `SELECT status FROM agent_tasks WHERE id = ?`, queuedJob2).Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status != "failed" {
			t.Fatalf("direct ClaimTask must quarantine malformed room job 2, got status=%q", status)
		}
		if before2 := f.task(task2.ID).RoomStatus; before2 != "working" {
			t.Fatalf("expected task2 room still working before sweeper runs, got %q", before2)
		}

		sweepCtx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			api.RunSweeper(sweepCtx, 15*time.Millisecond)
			close(done)
		}()
		deadline := time.Now().Add(2 * time.Second)
		reconciled := false
		for time.Now().Before(deadline) {
			if f.task(task2.ID).RoomStatus == "needs_input" {
				reconciled = true
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		cancel()
		<-done
		if !reconciled {
			t.Fatal("RunSweeper did not reconcile task2 out of working after direct store ClaimTask quarantine")
		}
	})
}
