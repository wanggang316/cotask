package httpapi_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

func signGitHubPayload(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func TestReviewR4_03_LegacyNullDeadlinePrecheckBlockedAndNormalExecPreserved(t *testing.T) {
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c
	ownerID := currentUserID(t, owner)

	resp, data := owner.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":    f.projectID,
		"name":         "Legacy Precheck",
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

	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	pastDeadline := time.Now().UTC().Add(-2 * time.Minute).Format(time.RFC3339Nano)
	futureDeadline := time.Now().UTC().Add(10 * time.Minute).Format(time.RFC3339Nano)

	// 1) Legacy precheck job with NULL deadline_at and expired run deadline.
	legacyExpiredJob := "job-r4-legacy-expired"
	if _, err := st.DB().ExecContext(t.Context(),
		`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, project_id, payload, deadline_at, created_at)
		 VALUES (?, ?, ?, ?, 'queued', '', 'exec', ?, '{"script":"true","timeoutSec":30}', NULL, ?)`,
		legacyExpiredJob, ownerID, f.agentID, f.runtimeID, f.projectID, nowStr); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().ExecContext(t.Context(),
		`INSERT INTO schedule_runs (id, schedule_id, source, status, expected_revision, requires_precheck, precheck_job_id, precheck_deadline_at, created_at)
		 VALUES ('run-r4-legacy-expired', ?, 'schedule', 'pending', 1, 1, ?, ?, ?)`,
		sc.ID, legacyExpiredJob, pastDeadline, nowStr); err != nil {
		t.Fatal(err)
	}
	if got := f.claim(); got != nil {
		t.Fatalf("ClaimTask must skip legacy precheck with NULL deadline_at, got %+v", got)
	}
	if _, err := st.DB().ExecContext(t.Context(),
		`UPDATE agent_tasks SET status = 'dispatched' WHERE id = ?`, legacyExpiredJob); err != nil {
		t.Fatal(err)
	}
	resp, data = owner.do(http.MethodPost, "/daemon/tasks/"+legacyExpiredJob+"/start", nil)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("StartTask must reject legacy NULL-deadline precheck with 409, got %d %s", resp.StatusCode, data)
	}

	// 2) Legacy precheck job with NULL job deadline_at even when run deadline is in the future.
	legacyFutureRunJob := "job-r4-legacy-null-job-dl"
	if _, err := st.DB().ExecContext(t.Context(),
		`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, project_id, payload, deadline_at, created_at)
		 VALUES (?, ?, ?, ?, 'queued', '', 'exec', ?, '{"script":"true","timeoutSec":30}', NULL, ?)`,
		legacyFutureRunJob, ownerID, f.agentID, f.runtimeID, f.projectID, nowStr); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().ExecContext(t.Context(),
		`INSERT INTO schedule_runs (id, schedule_id, source, status, expected_revision, requires_precheck, precheck_job_id, precheck_deadline_at, created_at)
		 VALUES ('run-r4-legacy-future', ?, 'schedule', 'pending', 1, 1, ?, ?, ?)`,
		sc.ID, legacyFutureRunJob, futureDeadline, nowStr); err != nil {
		t.Fatal(err)
	}
	if got := f.claim(); got != nil {
		t.Fatalf("ClaimTask must skip precheck job missing agent_tasks.deadline_at, got %+v", got)
	}
	if _, err := st.DB().ExecContext(t.Context(),
		`UPDATE agent_tasks SET status = 'dispatched' WHERE id = ?`, legacyFutureRunJob); err != nil {
		t.Fatal(err)
	}
	resp, data = owner.do(http.MethodPost, "/daemon/tasks/"+legacyFutureRunJob+"/start", nil)
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("StartTask must reject precheck job with NULL deadline_at, got %d %s", resp.StatusCode, data)
	}
	// Cancel the two rejected legacy jobs so they do not occupy runtimeExecLimit slots.
	if _, err := st.DB().ExecContext(t.Context(),
		`UPDATE agent_tasks SET status = 'cancelled' WHERE id IN (?, ?)`,
		legacyExpiredJob, legacyFutureRunJob); err != nil {
		t.Fatal(err)
	}

	// 3) Ordinary non-precheck exec job with NULL deadline_at still claims and starts normally.
	normalExecJob := "job-r4-normal-exec"
	if _, err := st.DB().ExecContext(t.Context(),
		`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, project_id, payload, deadline_at, created_at)
		 VALUES (?, ?, ?, ?, 'queued', '', 'exec', ?, '{"script":"echo ok","timeoutSec":30}', NULL, ?)`,
		normalExecJob, ownerID, f.agentID, f.runtimeID, f.projectID, nowStr); err != nil {
		t.Fatal(err)
	}
	claimed := f.claim()
	if claimed == nil || claimed.ID != normalExecJob {
		t.Fatalf("expected normal non-precheck exec job to be claimed, got %+v", claimed)
	}
	if claimed.IsPrecheck {
		t.Fatal("normal exec job must not be marked IsPrecheck")
	}
	resp, data = owner.do(http.MethodPost, "/daemon/tasks/"+normalExecJob+"/start", nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected normal non-precheck exec job Start to return 204, got %d %s", resp.StatusCode, data)
	}
}

func TestReviewR4_04_AtomicPRClosedAndCIWebhooksAndCrashSweepRecovery(t *testing.T) {
	secret := "r4-webhook-secret"
	srv, st, api := newTestServerStoreAndAPI(t, config.Config{GitHubSecret: secret})
	f := newTableFixtureOn(t, srv)
	owner := f.c

	if err := st.UpsertInstallation(t.Context(), store.InstallationInput{
		ID: 4401, Account: "acme", AccountType: "Organization", AllRepos: new(true),
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.ClaimInstallation(t.Context(), 4401, owner.team); err != nil {
		t.Fatal(err)
	}

	postSigned := func(event, deliveryID string, payload any) int {
		body, err := json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/github/webhook", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-GitHub-Event", event)
		req.Header.Set("X-GitHub-Delivery", deliveryID)
		req.Header.Set("X-Hub-Signature-256", signGitHubPayload(secret, body))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		return res.StatusCode
	}

	// --- Subtest A: PR closed webhook rollback on processed UPDATE & wakeup INSERT ---
	t.Run("pr_closed_atomic_rollback_and_retry", func(t *testing.T) {
		taskID := owner.mustCreate("/tasks", map[string]any{
			"title": "PR Closed Atomicity", "projectId": f.projectID, "stateId": f.states["Todo"],
		})
		pr, _, _, err := st.UpsertPullRequest(t.Context(), taskID, store.PullRequestInput{
			Repo: "acme/app", Number: 401, URL: "https://github.com/acme/app/pull/401",
			Title: "Fix #401", State: "open", HeadRef: "feat/401", BaseRef: "main", HeadSHA: "sha401",
		})
		if err != nil {
			t.Fatal(err)
		}
		w, err := st.CreateEventWait(t.Context(), store.EventWaitInput{
			ProjectID:    f.projectID,
			TaskID:       &taskID,
			Kind:         models.WaitKindEvent,
			EventPattern: "pr.closed",
			Filter:       map[string]string{"repo": "acme/app", "prNumber": "401"},
			Instruction:  "Handle PR closure",
		})
		if err != nil {
			t.Fatal(err)
		}

		closedPayload := map[string]any{
			"action":       "closed",
			"installation": map[string]any{"id": 4401},
			"repository":   map[string]any{"full_name": "acme/app"},
			"pull_request": map[string]any{
				"number":   401,
				"state":    "closed",
				"merged":   false,
				"title":    "Fix #401",
				"html_url": "https://github.com/acme/app/pull/401",
				"head":     map[string]any{"ref": "feat/401", "sha": "sha401"},
				"base":     map[string]any{"ref": "main"},
			},
		}

		// Fault 1: abort final delivery processed UPDATE.
		if _, err := st.DB().ExecContext(t.Context(), `
			CREATE TEMP TRIGGER abort_r4_closed_processed
			BEFORE UPDATE ON github_deliveries
			WHEN NEW.status = 'processed'
			BEGIN
				SELECT RAISE(ABORT, 'injected processed fault');
			END`); err != nil {
			t.Fatal(err)
		}
		if code := postSigned("pull_request", "del-r4-closed", closedPayload); code != http.StatusInternalServerError {
			t.Fatalf("expected 500 on aborted processed UPDATE, got %d", code)
		}
		if _, err := st.DB().ExecContext(t.Context(), `DROP TRIGGER abort_r4_closed_processed`); err != nil {
			t.Fatal(err)
		}

		// PR state, wait status, and room wakeup events must all have rolled back.
		gotPR, err := st.GetPullRequest(t.Context(), pr.ID)
		if err != nil || gotPR.State != "open" {
			t.Fatalf("PR state must roll back to open, got %+v (err=%v)", gotPR, err)
		}
		var waitStatus string
		if err := st.DB().QueryRowContext(t.Context(), `SELECT status FROM event_waits WHERE id = ?`, w.ID).Scan(&waitStatus); err != nil {
			t.Fatal(err)
		}
		if waitStatus != models.WaitStatusActive {
			t.Fatalf("wait status must remain active after rollback, got %q", waitStatus)
		}
		var wakeCount int
		if err := st.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM room_events WHERE task_id = ? AND type = 'wakeup'`, taskID).Scan(&wakeCount); err != nil {
			t.Fatal(err)
		}
		if wakeCount != 0 {
			t.Fatalf("expected 0 wakeups after rollback, got %d", wakeCount)
		}

		// Fault 2: abort wakeup room_events INSERT.
		if _, err := st.DB().ExecContext(t.Context(), `
			CREATE TEMP TRIGGER abort_r4_closed_wakeup
			BEFORE INSERT ON room_events
			WHEN NEW.type = 'wakeup'
			BEGIN
				SELECT RAISE(ABORT, 'injected wakeup fault');
			END`); err != nil {
			t.Fatal(err)
		}
		if code := postSigned("pull_request", "del-r4-closed", closedPayload); code != http.StatusInternalServerError {
			t.Fatalf("expected 500 on aborted wakeup INSERT, got %d", code)
		}
		if _, err := st.DB().ExecContext(t.Context(), `DROP TRIGGER abort_r4_closed_wakeup`); err != nil {
			t.Fatal(err)
		}
		gotPR, _ = st.GetPullRequest(t.Context(), pr.ID)
		if gotPR.State != "open" {
			t.Fatalf("PR state must still be open after wakeup fault rollback, got %q", gotPR.State)
		}

		// Replay exact same delivery cleanly -> 200, PR closed, wait fired, 1 wakeup.
		if code := postSigned("pull_request", "del-r4-closed", closedPayload); code != http.StatusOK {
			t.Fatalf("expected 200 on clean retry, got %d", code)
		}
		gotPR, _ = st.GetPullRequest(t.Context(), pr.ID)
		if gotPR.State != "closed" {
			t.Fatalf("expected PR closed after retry, got %q", gotPR.State)
		}
		if err := st.DB().QueryRowContext(t.Context(), `SELECT status FROM event_waits WHERE id = ?`, w.ID).Scan(&waitStatus); err != nil {
			t.Fatal(err)
		}
		if waitStatus != models.WaitStatusFired {
			t.Fatalf("expected wait fired after retry, got %q", waitStatus)
		}
		if err := st.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM room_events WHERE task_id = ? AND type = 'wakeup'`, taskID).Scan(&wakeCount); err != nil {
			t.Fatal(err)
		}
		if wakeCount != 1 {
			t.Fatalf("expected exactly 1 wakeup after retry, got %d", wakeCount)
		}
	})

	// --- Subtest B: CI check completion webhook rollback & retry ---
	t.Run("ci_check_atomic_rollback_and_retry", func(t *testing.T) {
		taskID := owner.mustCreate("/tasks", map[string]any{
			"title": "CI Check Atomicity", "projectId": f.projectID, "stateId": f.states["Todo"],
		})
		pr, _, _, err := st.UpsertPullRequest(t.Context(), taskID, store.PullRequestInput{
			Repo: "acme/app", Number: 402, URL: "https://github.com/acme/app/pull/402",
			Title: "Fix #402", State: "open", HeadRef: "feat/402", BaseRef: "main", HeadSHA: "sha402",
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := st.SetCheck(t.Context(), owner.team, "acme/app", "sha402", "unit-tests", "pending"); err != nil {
			t.Fatal(err)
		}
		w, err := st.CreateEventWait(t.Context(), store.EventWaitInput{
			ProjectID:    f.projectID,
			TaskID:       &taskID,
			Kind:         models.WaitKindEvent,
			EventPattern: "pr.ci_finished",
			Filter:       map[string]string{"repo": "acme/app", "prNumber": "402"},
			Instruction:  "Check CI outcome",
		})
		if err != nil {
			t.Fatal(err)
		}

		ciPayload := map[string]any{
			"action":       "completed",
			"installation": map[string]any{"id": 4401},
			"repository":   map[string]any{"full_name": "acme/app"},
			"check_run": map[string]any{
				"name":       "unit-tests",
				"head_sha":   "sha402",
				"status":     "completed",
				"conclusion": "failure",
			},
		}

		if _, err := st.DB().ExecContext(t.Context(), `
			CREATE TEMP TRIGGER abort_r4_ci_processed
			BEFORE UPDATE ON github_deliveries
			WHEN NEW.status = 'processed'
			BEGIN
				SELECT RAISE(ABORT, 'injected ci processed fault');
			END`); err != nil {
			t.Fatal(err)
		}
		if code := postSigned("check_run", "del-r4-ci", ciPayload); code != http.StatusInternalServerError {
			t.Fatalf("expected 500 on aborted CI processed UPDATE, got %d", code)
		}
		if _, err := st.DB().ExecContext(t.Context(), `DROP TRIGGER abort_r4_ci_processed`); err != nil {
			t.Fatal(err)
		}

		gotPR, err := st.GetPullRequest(t.Context(), pr.ID)
		if err != nil || gotPR.Checks != "pending" {
			t.Fatalf("check aggregate must roll back to pending, got %q (err=%v)", gotPR.Checks, err)
		}
		var waitStatus string
		if err := st.DB().QueryRowContext(t.Context(), `SELECT status FROM event_waits WHERE id = ?`, w.ID).Scan(&waitStatus); err != nil {
			t.Fatal(err)
		}
		if waitStatus != models.WaitStatusActive {
			t.Fatalf("CI wait must remain active after rollback, got %q", waitStatus)
		}
		var wakeCount int
		if err := st.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM room_events WHERE task_id = ? AND type = 'wakeup'`, taskID).Scan(&wakeCount); err != nil {
			t.Fatal(err)
		}
		if wakeCount != 0 {
			t.Fatalf("expected 0 CI wakeups after rollback, got %d", wakeCount)
		}

		// Replay cleanly -> 200, check failure persisted, wait fired, 1 wakeup.
		if code := postSigned("check_run", "del-r4-ci", ciPayload); code != http.StatusOK {
			t.Fatalf("expected 200 on CI retry, got %d", code)
		}
		gotPR, _ = st.GetPullRequest(t.Context(), pr.ID)
		if gotPR.Checks != "failure" {
			t.Fatalf("expected check aggregate failure after retry, got %q", gotPR.Checks)
		}
		if err := st.DB().QueryRowContext(t.Context(), `SELECT status FROM event_waits WHERE id = ?`, w.ID).Scan(&waitStatus); err != nil {
			t.Fatal(err)
		}
		if waitStatus != models.WaitStatusFired {
			t.Fatalf("expected CI wait fired after retry, got %q", waitStatus)
		}
		if err := st.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM room_events WHERE task_id = ? AND type = 'wakeup'`, taskID).Scan(&wakeCount); err != nil {
			t.Fatal(err)
		}
		if wakeCount != 1 {
			t.Fatalf("expected 1 CI wakeup after retry, got %d", wakeCount)
		}
	})

	// --- Subtest C: Crash right after commit before post-commit nudges ---
	t.Run("post_commit_crash_recovers_via_sweeper", func(t *testing.T) {
		resp, data := owner.do(http.MethodPatch, "/projects/"+f.projectID, map[string]any{"botAgentId": f.agentID})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("set botAgentId: %d %s", resp.StatusCode, data)
		}
		for f.claim() != nil {
		}

		w, err := st.CreateEventWait(t.Context(), store.EventWaitInput{
			ProjectID:    f.projectID,
			Kind:         models.WaitKindEvent,
			EventPattern: "pr.closed",
			Filter:       map[string]string{"repo": "acme/app", "prNumber": "403"},
			Instruction:  "Bot wake after crash",
		})
		if err != nil {
			t.Fatal(err)
		}
		claimStatus, token, err := st.BeginGitHubDelivery(t.Context(), "del-r4-crash", "pull_request")
		if err != nil || claimStatus != "acquired" {
			t.Fatalf("BeginGitHubDelivery: %q %v", claimStatus, err)
		}
		if err := st.ProcessGitHubDeliveryAtomic(t.Context(), "del-r4-crash", token, func(tx *sql.Tx) error {
			matches, merr := store.MatchAndConsumeEventWaitsTx(t.Context(), tx, f.projectID, "", "pr.closed", map[string]string{
				"repo": "acme/app", "prNumber": "403",
			}, "PR acme/app#403 closed", true)
			if merr != nil {
				return merr
			}
			for _, m := range matches {
				if err := store.AppendChannelEventTx(t.Context(), tx, m.Wait.ProjectID, "", engine.Event{
					Type: engine.ChannelNotice,
					Payload: map[string]any{
						"text":      "Event wait matched (pr.closed).\nInstruction: " + m.Wait.Instruction,
						"waitId":    m.Wait.ID,
						"eventType": "pr.closed",
					},
				}); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		// Skip post-commit reconcile (simulating a crash immediately after commit).
		if j := f.claim(); j != nil {
			t.Fatalf("expected no bot job before sweeper runs, got %+v", j)
		}

		// Run the server sweeper (as after restart) to recover the committed durable wake.
		sweepCtx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() {
			api.RunSweeper(sweepCtx, 15*time.Millisecond)
			close(done)
		}()
		var botJob *claimedJob
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if botJob = f.claim(); botJob != nil {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		cancel()
		<-done

		if botJob == nil {
			t.Fatal("expected sweeper to enqueue bot turn for committed durable wake")
		}
		if !strings.Contains(botJob.Prompt, "Bot wake after crash") {
			t.Fatalf("expected wake instruction in recovered bot prompt, got %q", botJob.Prompt)
		}
		var status string
		_ = st.DB().QueryRowContext(t.Context(), `SELECT status FROM event_waits WHERE id = ?`, w.ID).Scan(&status)
		if status != models.WaitStatusFired {
			t.Fatalf("expected wait fired, got %q", status)
		}
	})
}

func TestReviewR4_05_PrecheckRejectsBadTimeMissingJobDeadlineAndRunDriftForBothWriters(t *testing.T) {
	modes := []string{models.ScheduleCreateTask, models.ScheduleRunOnly}
	for _, mode := range modes {
		t.Run(mode, func(t *testing.T) {
			srv, st, api := newTestServerStoreAndAPI(t, config.Config{})
			f := newTableFixtureOn(t, srv)
			owner := f.c

			if mode == models.ScheduleRunOnly {
				resp, data := owner.do(http.MethodPatch, "/projects/"+f.projectID, map[string]any{"botAgentId": f.agentID})
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("set botAgentId: %d %s", resp.StatusCode, data)
				}
			}

			setupPrecheck := func(name string) (models.Schedule, string, string, time.Time) {
				resp, data := owner.do(http.MethodPost, "/schedules", map[string]any{
					"projectId":          f.projectID,
					"name":               name,
					"instructions":       "Run " + name,
					"mode":               mode,
					"agentId":            f.agentID,
					"precheckCmd":        "echo ok",
					"precheckTimeoutSec": 30,
					"triggers":           []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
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
				runs, err := st.ListScheduleRuns(t.Context(), sc.ID, 5)
				if err != nil || len(runs) != 1 || runs[0].PrecheckJobID == nil {
					t.Fatalf("expected linked pending run for %s, got %+v (err=%v)", name, runs, err)
				}
				jobID := *runs[0].PrecheckJobID
				timelyDone := tickAt.Add(5 * time.Second).UTC().Format(time.RFC3339Nano)
				if _, err := st.DB().ExecContext(t.Context(),
					`UPDATE agent_tasks SET status = 'completed', completed_at = ? WHERE id = ?`,
					timelyDone, jobID); err != nil {
					t.Fatal(err)
				}
				return sc, runs[0].ID, jobID, tickAt
			}

			countSideEffects := func(runID string) int {
				var n int
				if mode == models.ScheduleCreateTask {
					_ = st.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM tasks WHERE schedule_run_id = ?`, runID).Scan(&n)
				} else {
					_ = st.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM project_events WHERE schedule_run_id = ?`, runID).Scan(&n)
				}
				return n
			}

			// 1) Invalid non-empty completed_at -> skipped, zero side effects.
			sc1, run1, job1, tick1 := setupPrecheck("BadCompletedAt")
			if _, err := st.DB().ExecContext(t.Context(),
				`UPDATE agent_tasks SET completed_at = 'not-a-timestamp' WHERE id = ?`, job1); err != nil {
				t.Fatal(err)
			}
			if err := api.TickSchedules(t.Context(), tick1.Add(10*time.Second)); err != nil {
				t.Fatalf("tick bad completed_at: %v", err)
			}
			r1, _ := st.GetScheduleRun(t.Context(), run1)
			if r1.Status != models.RunSkipped || countSideEffects(run1) != 0 {
				t.Fatalf("%s bad completed_at must fail closed: status=%s effects=%d (sc=%s)", mode, r1.Status, countSideEffects(run1), sc1.ID)
			}

			// 2) Missing agent_tasks.deadline_at -> skipped, zero side effects.
			_, run2, job2, tick2 := setupPrecheck("MissingJobDeadline")
			if _, err := st.DB().ExecContext(t.Context(),
				`UPDATE agent_tasks SET deadline_at = NULL WHERE id = ?`, job2); err != nil {
				t.Fatal(err)
			}
			if err := api.TickSchedules(t.Context(), tick2.Add(10*time.Second)); err != nil {
				t.Fatalf("tick missing job deadline: %v", err)
			}
			r2, _ := st.GetScheduleRun(t.Context(), run2)
			if r2.Status != models.RunSkipped || countSideEffects(run2) != 0 {
				t.Fatalf("%s missing job deadline_at must fail closed: status=%s effects=%d", mode, r2.Status, countSideEffects(run2))
			}

			// 3) Mutated schedule_runs.planned_at -> skipped, zero side effects.
			_, run3, _, tick3 := setupPrecheck("DriftedPlannedAt")
			driftedPlanned := tick3.Add(2 * time.Hour).UTC().Format(time.RFC3339Nano)
			if _, err := st.DB().ExecContext(t.Context(),
				`UPDATE schedule_runs SET planned_at = ? WHERE id = ?`, driftedPlanned, run3); err != nil {
				t.Fatal(err)
			}
			if err := api.TickSchedules(t.Context(), tick3.Add(10*time.Second)); err != nil {
				t.Fatalf("tick drifted planned_at: %v", err)
			}
			r3, _ := st.GetScheduleRun(t.Context(), run3)
			if r3.Status != models.RunSkipped || countSideEffects(run3) != 0 {
				t.Fatalf("%s drifted planned_at must fail closed: status=%s effects=%d", mode, r3.Status, countSideEffects(run3))
			}

			// 4) Mutated schedule_runs.started_by (actor drift) -> skipped, zero side effects.
			other := addTeamMember(t, st, owner.base, owner.team, mode+"-other@example.com", "Other", models.RoleMember)
			otherID := currentUserID(t, other)
			_, run4, _, tick4 := setupPrecheck("DriftedActor")
			if _, err := st.DB().ExecContext(t.Context(),
				`UPDATE schedule_runs SET started_by = ? WHERE id = ?`, otherID, run4); err != nil {
				t.Fatal(err)
			}
			if err := api.TickSchedules(t.Context(), tick4.Add(10*time.Second)); err != nil {
				t.Fatalf("tick drifted actor: %v", err)
			}
			r4, _ := st.GetScheduleRun(t.Context(), run4)
			if r4.Status != models.RunSkipped || countSideEffects(run4) != 0 {
				t.Fatalf("%s drifted actor must fail closed: status=%s effects=%d", mode, r4.Status, countSideEffects(run4))
			}

			// 5) Timely completion polled AFTER deadline still succeeds for both writers.
			_, run5, _, tick5 := setupPrecheck("TimelyLatePoll")
			if err := api.TickSchedules(t.Context(), tick5.Add(90*time.Second)); err != nil {
				t.Fatalf("tick timely late poll: %v", err)
			}
			r5, _ := st.GetScheduleRun(t.Context(), run5)
			wantStatus := models.RunRunning
			if mode == models.ScheduleRunOnly {
				wantStatus = models.RunCompleted
			}
			if r5.Status != wantStatus || countSideEffects(run5) != 1 {
				t.Fatalf("%s timely late poll should succeed: status=%s (want %s) effects=%d reason=%q",
					mode, r5.Status, wantStatus, countSideEffects(run5), r5.Reason)
			}
		})
	}
}

func TestReviewR4_06_MissingDirectRepoRootRejectedBeforeEnqueue(t *testing.T) {
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c
	ownerID := currentUserID(t, owner)

	resp, data := owner.do(http.MethodPatch, "/projects/"+f.projectID, map[string]any{"botAgentId": f.agentID})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set bot: %d %s", resp.StatusCode, data)
	}
	resp, data = owner.do(http.MethodPatch, "/projects/"+f.projectID+"/bot/settings", map[string]any{"codeWorkMode": "direct"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set direct mode: %d %s", resp.StatusCode, data)
	}

	// Without a repository binding, triggering look-around in direct mode must fail closed.
	resp, data = owner.do(http.MethodPost, "/projects/"+f.projectID+"/bot/look-around/run", map[string]any{"focus": "audit"})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 when direct mode lacks repo root, got %d %s", resp.StatusCode, data)
	}
	if j := f.claim(); j != nil {
		t.Fatalf("expected 0 jobs queued when direct root is missing, got %+v", j)
	}

	// Bind a repository root for this daemon -> direct scan queues with ScanMode="direct" & WorkDir.
	repoPath := t.TempDir()
	var daemonID string
	if err := st.DB().QueryRowContext(t.Context(), `SELECT daemon_id FROM runtimes WHERE id = ?`, f.runtimeID).Scan(&daemonID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().ExecContext(t.Context(),
		`INSERT INTO project_repos (project_id, user_id, daemon_id, root, base_branch) VALUES (?, ?, ?, ?, 'main')`,
		f.projectID, ownerID, daemonID, repoPath); err != nil {
		t.Fatal(err)
	}
	resp, data = owner.do(http.MethodPost, "/projects/"+f.projectID+"/bot/look-around/run", map[string]any{"focus": "audit"})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("direct scan with repo root: %d %s", resp.StatusCode, data)
	}
	directJob := f.claim()
	if directJob == nil || !directJob.ReadOnly || directJob.ScanMode != "direct" || directJob.WorkDir != repoPath {
		t.Fatalf("unexpected direct scan job: %+v", directJob)
	}
	f.complete(directJob, "done", "")

	// Remove the repository binding after direct mode was selected -> rejected again with zero queued jobs.
	if _, err := st.DB().ExecContext(t.Context(), `DELETE FROM project_repos WHERE project_id = ?`, f.projectID); err != nil {
		t.Fatal(err)
	}
	resp, data = owner.do(http.MethodPost, "/projects/"+f.projectID+"/bot/look-around/run", map[string]any{"focus": "audit"})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 after removing repo binding in direct mode, got %d %s", resp.StatusCode, data)
	}
	if j := f.claim(); j != nil {
		t.Fatalf("expected 0 jobs queued after removing direct repo binding, got %+v", j)
	}

	// Explicit delegate mode still succeeds with ScanMode="delegate" and empty WorkDir.
	resp, data = owner.do(http.MethodPatch, "/projects/"+f.projectID+"/bot/settings", map[string]any{"codeWorkMode": "delegate"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("switch to delegate: %d %s", resp.StatusCode, data)
	}
	resp, data = owner.do(http.MethodPost, "/projects/"+f.projectID+"/bot/look-around/run", map[string]any{"focus": "audit"})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("delegate scan: %d %s", resp.StatusCode, data)
	}
	delegateJob := f.claim()
	if delegateJob == nil || !delegateJob.ReadOnly || delegateJob.ScanMode != "delegate" || delegateJob.WorkDir != "" {
		t.Fatalf("unexpected delegate scan job: %+v", delegateJob)
	}
}

func TestReviewR4_08_LarkCrossOwnerPatchRejectedAndAtomicMuteGuard(t *testing.T) {
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	adminA := f.c
	adminAID := currentUserID(t, adminA)

	resp, data := adminA.do(http.MethodPatch, "/projects/"+f.projectID, map[string]any{"botAgentId": f.agentID})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set project A bot: %d %s", resp.StatusCode, data)
	}
	bindingA, err := st.CreateLarkBinding(t.Context(), adminAID, adminA.team, store.LarkBindingInput{
		Name:               "Admin A Binding",
		AppID:              "cli_r4_08_a",
		AppSecretEncrypted: []byte("enc"),
		VerificationToken:  "tok_r4_08_a",
		BotOpenID:          "ou_r4_08_a",
		Region:             "feishu",
		AgentID:            &f.agentID,
		ProjectID:          &f.projectID,
	})
	if err != nil {
		t.Fatalf("create binding A: %v", err)
	}

	adminB := addTeamMember(t, st, adminA.base, adminA.team, "admin-b@example.com", "Admin B", models.RoleAdmin)
	resp, data = adminB.do(http.MethodPost, "/daemon/register", map[string]any{
		"daemonId": "daemon-admin-b",
		"runtimes": []map[string]string{{"provider": "opencode", "version": "1.0", "name": "b-box"}},
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("register runtime B: %d %s", resp.StatusCode, data)
	}
	var regB models.RegisterResponse
	adminB.mustJSON(data, &regB)
	agentBID := adminB.mustCreate("/agents", map[string]any{
		"name": "Agent B", "runtimeId": regB.Runtimes[0].ID, "visibility": "team",
	})
	resp, data = adminB.do(http.MethodPost, "/projects", map[string]any{
		"key": "PRB", "name": "Project B",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create project B: %d %s", resp.StatusCode, data)
	}
	var projB models.Project
	adminB.mustJSON(data, &projB)
	resp, data = adminB.do(http.MethodPatch, "/projects/"+projB.ID, map[string]any{"botAgentId": agentBID})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set project B bot: %d %s", resp.StatusCode, data)
	}

	// 1) Admin B attempts to PATCH Admin A's binding to Admin B's agent & Project B -> 403, binding intact.
	resp, data = adminB.do(http.MethodPatch, "/integrations/lark/bindings/"+bindingA.ID, map[string]any{
		"agentId":   agentBID,
		"projectId": projB.ID,
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-owner Lark binding PATCH, got %d %s", resp.StatusCode, data)
	}
	after, err := st.GetLarkBinding(t.Context(), adminA.team, bindingA.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.AgentID == nil || *after.AgentID != f.agentID || after.ProjectID == nil || *after.ProjectID != f.projectID {
		t.Fatalf("Admin A binding must remain unchanged after rejected PATCH, got %+v", after)
	}

	// 2) Mute delete failure stops inbound message delivery (never ignored).
	if _, err := st.MuteThread(t.Context(), adminA.team, &f.projectID, "lark", "oc_r4_08", "th_r4_08", "muted", "bot"); err != nil {
		t.Fatal(err)
	}
	postLark := func(eventID, appID, chatID, threadID, botOpenID string) {
		body, _ := json.Marshal(map[string]any{
			"schema": "2.0",
			"header": map[string]any{
				"event_id":   eventID,
				"event_type": "im.message.receive_v1",
				"app_id":     appID,
			},
			"event": map[string]any{
				"message": map[string]any{
					"chat_id":      chatID,
					"thread_id":    threadID,
					"message_type": "text",
					"content":      `{"text":"@bot hello"}`,
					"mentions": []map[string]any{
						{"key": "@_user_1", "name": "Bot", "id": map[string]any{"open_id": botOpenID}},
					},
				},
			},
		})
		res, err := http.Post(srv.URL+"/api/lark/events", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
	}

	if _, err := st.DB().ExecContext(t.Context(), `
		CREATE TEMP TRIGGER abort_r4_mute_delete
		BEFORE DELETE ON muted_threads
		BEGIN
			SELECT RAISE(ABORT, 'injected mute delete failure');
		END`); err != nil {
		t.Fatal(err)
	}
	postLark("ev-r4-08-del-err", bindingA.AppID, "oc_r4_08", "th_r4_08", bindingA.BotOpenID)
	if _, err := st.DB().ExecContext(t.Context(), `DROP TRIGGER abort_r4_mute_delete`); err != nil {
		t.Fatal(err)
	}
	if j := f.claim(); j != nil {
		t.Fatalf("mute deletion error must halt inbound delivery, got job %+v", j)
	}
	if m, _ := st.IsLarkThreadMutedForProject(t.Context(), adminA.team, f.projectID, "oc_r4_08", "th_r4_08"); !m {
		t.Fatal("mute must remain present after aborted DELETE")
	}

	// 3) Ambiguous shared-agent binding leaves mutes untouched.
	resp, data = adminA.do(http.MethodPost, "/projects", map[string]any{
		"key": "PRC", "name": "Project C",
	})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create project C: %d %s", resp.StatusCode, data)
	}
	var projC models.Project
	adminA.mustJSON(data, &projC)
	resp, data = adminA.do(http.MethodPatch, "/projects/"+projC.ID, map[string]any{"botAgentId": f.agentID})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set project C bot: %d %s", resp.StatusCode, data)
	}
	shared, err := st.CreateLarkBinding(t.Context(), adminAID, adminA.team, store.LarkBindingInput{
		Name:               "Shared Unpinned",
		AppID:              "cli_r4_08_shared",
		AppSecretEncrypted: []byte("enc"),
		VerificationToken:  "tok_r4_08_shared",
		BotOpenID:          "ou_r4_08_shared",
		Region:             "feishu",
		AgentID:            &f.agentID,
	})
	if err != nil {
		t.Fatalf("create shared binding: %v", err)
	}
	if _, err := st.MuteThread(t.Context(), adminA.team, &projC.ID, "lark", "oc_r4_08", "th_r4_08", "muted", "bot"); err != nil {
		t.Fatal(err)
	}
	postLark("ev-r4-08-ambig", shared.AppID, "oc_r4_08", "th_r4_08", shared.BotOpenID)
	if m, _ := st.IsLarkThreadMutedForProject(t.Context(), adminA.team, f.projectID, "oc_r4_08", "th_r4_08"); !m {
		t.Fatal("ambiguous shared agent must leave project A mute intact")
	}
	if m, _ := st.IsLarkThreadMutedForProject(t.Context(), adminA.team, projC.ID, "oc_r4_08", "th_r4_08"); !m {
		t.Fatal("ambiguous shared agent must leave project C mute intact")
	}
	if j := f.claim(); j != nil {
		t.Fatalf("ambiguous muted thread must not deliver message, got %+v", j)
	}

	// 4) Reassigning Project A's bot right before inbound message keeps mute intact.
	resp, data = adminA.do(http.MethodPatch, "/projects/"+f.projectID, map[string]any{"botAgentId": agentBID})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("reassign project A bot: %d %s", resp.StatusCode, data)
	}
	postLark("ev-r4-08-reassigned", bindingA.AppID, "oc_r4_08", "th_r4_08", bindingA.BotOpenID)
	if m, _ := st.IsLarkThreadMutedForProject(t.Context(), adminA.team, f.projectID, "oc_r4_08", "th_r4_08"); !m {
		t.Fatal("reassigned project bot must fail closed and leave mute intact")
	}
	if j := f.claim(); j != nil {
		t.Fatalf("reassigned project bot must not deliver message, got %+v", j)
	}
}

func TestReviewR4_09_UnlinkedRecoverySkipsPausedOrModifiedScheduleHandlesLinkRaceAndMissingAgent(t *testing.T) {
	// --- Subtest A: Aborted link -> pause + clear shell command -> next tick skips without creating a task ---
	t.Run("paused_and_cleared_schedule_skips_unlinked_run", func(t *testing.T) {
		srv, st, api := newTestServerStoreAndAPI(t, config.Config{})
		f := newTableFixtureOn(t, srv)
		owner := f.c

		resp, data := owner.do(http.MethodPost, "/schedules", map[string]any{
			"projectId":    f.projectID,
			"name":         "Gated Recovery",
			"instructions": "Create task only after shell gate",
			"mode":         "create_task",
			"agentId":      f.agentID,
			"precheckCmd":  "echo gate",
			"triggers":     []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create schedule: %d %s", resp.StatusCode, data)
		}
		var sc models.Schedule
		owner.mustJSON(data, &sc)

		if _, err := st.DB().ExecContext(t.Context(), `
			CREATE TEMP TRIGGER abort_r4_09_link
			BEFORE UPDATE ON schedule_runs
			WHEN NEW.precheck_job_id IS NOT NULL AND NEW.precheck_job_id != ''
			BEGIN
				SELECT RAISE(ABORT, 'injected link failure');
			END`); err != nil {
			t.Fatal(err)
		}
		tickAt := sc.NextRunAt.Add(time.Minute)
		if err := api.TickSchedules(t.Context(), tickAt); err == nil {
			t.Fatal("expected TickSchedules to return injected link error")
		}
		if _, err := st.DB().ExecContext(t.Context(), `DROP TRIGGER abort_r4_09_link`); err != nil {
			t.Fatal(err)
		}

		// Pause the schedule and remove its shell command before the retry tick.
		resp, data = owner.do(http.MethodPatch, "/schedules/"+sc.ID, map[string]any{
			"status":           "paused",
			"precheckCmd":      "",
			"expectedRevision": sc.Revision,
		})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("pause & clear schedule: %d %s", resp.StatusCode, data)
		}

		if err := api.TickSchedules(t.Context(), tickAt.Add(5*time.Second)); err != nil {
			t.Fatalf("recovery tick failed: %v", err)
		}
		runs, err := st.ListScheduleRuns(t.Context(), sc.ID, 5)
		if err != nil || len(runs) != 1 {
			t.Fatalf("expected 1 run, got %+v (err=%v)", runs, err)
		}
		if runs[0].Status != models.RunSkipped || runs[0].TaskID != nil {
			t.Fatalf("expected paused/modified unlinked run to be skipped with no task, got %+v", runs[0])
		}
		var taskCount int
		_ = st.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM tasks WHERE schedule_run_id = ?`, runs[0].ID).Scan(&taskCount)
		if taskCount != 0 {
			t.Fatalf("expected 0 tasks created for paused/cleared gated run, got %d", taskCount)
		}
	})

	// --- Subtest B: Concurrent ticks racing to link the same unlinked run preserve winner ---
	t.Run("concurrent_link_race_preserves_winner", func(t *testing.T) {
		srv, st, api := newTestServerStoreAndAPI(t, config.Config{})
		f := newTableFixtureOn(t, srv)
		owner := f.c

		resp, data := owner.do(http.MethodPost, "/schedules", map[string]any{
			"projectId":    f.projectID,
			"name":         "Concurrent Race",
			"instructions": "Work",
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

		run, created, err := st.BeginRun(t.Context(), sc.ID, &sc.Triggers[0].ID, "schedule", sc.NextRunAt, nil)
		if err != nil || !created {
			t.Fatalf("BeginRun: created=%v err=%v", created, err)
		}

		now := sc.NextRunAt.Add(time.Minute)
		var wg sync.WaitGroup
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = api.TickSchedules(t.Context(), now)
			}()
		}
		wg.Wait()

		gotRun, err := st.GetScheduleRun(t.Context(), run.ID)
		if err != nil {
			t.Fatal(err)
		}
		if gotRun.Status != models.RunPending || gotRun.PrecheckJobID == nil || *gotRun.PrecheckJobID == "" {
			t.Fatalf("concurrent ticks must preserve winning linked run, got %+v", gotRun)
		}
		// Guarded FinishUnlinkedPendingRun must not touch the linked run.
		updated, _, err := st.FinishUnlinkedPendingRun(t.Context(), run.ID, models.RunSkipped, nil, "stale loser")
		if err != nil || updated {
			t.Fatalf("FinishUnlinkedPendingRun must not modify linked run: updated=%v err=%v", updated, err)
		}
	})

	// --- Subtest C: Missing/archived agent returns ErrInvalidScheduleAgent, not offline runtime ---
	t.Run("archived_agent_not_classified_as_offline_runtime", func(t *testing.T) {
		srv, st, api := newTestServerStoreAndAPI(t, config.Config{})
		f := newTableFixtureOn(t, srv)
		owner := f.c
		ownerID := currentUserID(t, owner)

		resp, data := owner.do(http.MethodPost, "/schedules", map[string]any{
			"projectId":    f.projectID,
			"name":         "Archived Agent Schedule",
			"instructions": "Work",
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

		if _, err := st.DB().ExecContext(t.Context(),
			`UPDATE agents SET archived_at = ? WHERE id = ?`,
			time.Now().UTC().Format(time.RFC3339Nano), f.agentID); err != nil {
			t.Fatal(err)
		}

		run, _, err := st.BeginRun(t.Context(), sc.ID, &sc.Triggers[0].ID, "schedule", sc.NextRunAt, nil)
		if err != nil {
			t.Fatal(err)
		}
		_, enqErr := st.EnqueuePrecheckForRun(t.Context(), sc.ID, run.ID, sc.Revision, sc.Triggers[0].ID, "UTC", sc.NextRunAt, ownerID, sc.NextRunAt.Add(time.Minute))
		if !errors.Is(enqErr, store.ErrInvalidScheduleAgent) {
			t.Fatalf("expected ErrInvalidScheduleAgent for archived agent, got %v", enqErr)
		}
		if errors.Is(enqErr, store.ErrNoOnlineRuntime) {
			t.Fatalf("archived agent must not be classified as ErrNoOnlineRuntime: %v", enqErr)
		}

		if err := api.TickSchedules(t.Context(), sc.NextRunAt.Add(time.Minute)); err != nil {
			t.Fatalf("TickSchedules: %v", err)
		}
		gotRun, err := st.GetScheduleRun(t.Context(), run.ID)
		if err != nil {
			t.Fatal(err)
		}
		if gotRun.Status != models.RunSkipped || !strings.Contains(gotRun.Reason, "missing or archived") || strings.Contains(gotRun.Reason, "no online runtime") {
			t.Fatalf("unexpected run outcome for archived agent: status=%s reason=%q", gotRun.Status, gotRun.Reason)
		}
	})
}
