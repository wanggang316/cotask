package httpapi_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

func TestReviewR5_03_PrecheckClaimAndStartRejectMalformedAndOffsetExpiredRunDeadlines(t *testing.T) {
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c
	ownerID := currentUserID(t, owner)

	resp, data := owner.do(http.MethodPost, "/schedules", map[string]any{
		"projectId":    f.projectID,
		"name":         "Offset Precheck",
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
	createdBase := now.Add(-5 * time.Minute)
	futureUTC := now.Add(10 * time.Minute).Format("2006-01-02T15:04:05.000000000Z")
	tzPlus8 := time.FixedZone("UTC+8", 8*3600)
	expiredOffset := now.Add(-1 * time.Minute).In(tzPlus8).Format(time.RFC3339Nano)

	insertPrecheck := func(idx int, jobID, runID, jobDL, runDL string) {
		ts := createdBase.Add(time.Duration(idx) * time.Second).Format(time.RFC3339Nano)
		if _, err := st.DB().ExecContext(t.Context(),
			`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, project_id, payload, deadline_at, created_at)
			 VALUES (?, ?, ?, ?, 'queued', '', 'exec', ?, '{"script":"true","isPrecheck":true}', ?, ?)`,
			jobID, ownerID, f.agentID, f.runtimeID, f.projectID, jobDL, ts); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB().ExecContext(t.Context(),
			`INSERT INTO schedule_runs (id, schedule_id, source, status, expected_revision, requires_precheck, precheck_job_id, precheck_deadline_at, created_at)
			 VALUES (?, ?, 'schedule', 'pending', 1, 1, ?, ?, ?)`,
			runID, sc.ID, jobID, runDL, ts); err != nil {
			t.Fatal(err)
		}
	}

	// (a) Future UTC job deadline paired with malformed run deadline.
	insertPrecheck(1, "job-r5-bad-run-dl", "run-r5-bad-run-dl", futureUTC, "not-a-time")
	// (b) Future UTC job deadline paired with past UTC+08:00 run deadline.
	insertPrecheck(2, "job-r5-offset-run-dl", "run-r5-offset-run-dl", futureUTC, expiredOffset)
	// (c) Past UTC+08:00 job deadline paired with future UTC run deadline.
	insertPrecheck(3, "job-r5-offset-job-dl", "run-r5-offset-job-dl", expiredOffset, futureUTC)
	// (d) Valid future UTC precheck queued behind the invalid rows.
	insertPrecheck(4, "job-r5-valid-precheck", "run-r5-valid-precheck", futureUTC, futureUTC)
	// (e) Ordinary non-precheck exec job queued behind all of them.
	if _, err := st.DB().ExecContext(t.Context(),
		`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, project_id, payload, deadline_at, created_at)
		 VALUES ('job-r5-normal-exec', ?, ?, ?, 'queued', '', 'exec', ?, '{"script":"echo ok"}', NULL, ?)`,
		ownerID, f.agentID, f.runtimeID, f.projectID, createdBase.Add(5*time.Second).Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}

	// ClaimTask must skip (a), (b), (c) without starving (d) and (e).
	c1 := f.claim()
	if c1 == nil || c1.ID != "job-r5-valid-precheck" {
		t.Fatalf("expected valid UTC precheck to be claimed first, got %+v", c1)
	}
	resp, data = owner.do(http.MethodPost, "/daemon/tasks/"+c1.ID+"/start", nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 starting valid UTC precheck, got %d %s", resp.StatusCode, data)
	}
	c2 := f.claim()
	if c2 == nil || c2.ID != "job-r5-normal-exec" {
		t.Fatalf("expected ordinary exec job to be claimed second, got %+v", c2)
	}
	resp, data = owner.do(http.MethodPost, "/daemon/tasks/"+c2.ID+"/start", nil)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("expected 204 starting ordinary exec job, got %d %s", resp.StatusCode, data)
	}
	// Mark valid jobs completed to free exec slots and verify nothing else claims.
	if _, err := st.DB().ExecContext(t.Context(),
		`UPDATE agent_tasks SET status = 'completed' WHERE id IN ('job-r5-valid-precheck', 'job-r5-normal-exec')`); err != nil {
		t.Fatal(err)
	}
	if c3 := f.claim(); c3 != nil {
		t.Fatalf("expected invalid/expired prechecks to remain unclaimed, got %+v", c3)
	}

	// Force (a), (b), (c) to dispatched and verify StartTask rejects all three with 409 and leaves status untouched.
	for _, badID := range []string{"job-r5-bad-run-dl", "job-r5-offset-run-dl", "job-r5-offset-job-dl"} {
		if _, err := st.DB().ExecContext(t.Context(),
			`UPDATE agent_tasks SET status = 'dispatched' WHERE id = ?`, badID); err != nil {
			t.Fatal(err)
		}
		resp, data = owner.do(http.MethodPost, "/daemon/tasks/"+badID+"/start", nil)
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("%s: expected 409 on Start, got %d %s", badID, resp.StatusCode, data)
		}
		var stNow string
		if err := st.DB().QueryRowContext(t.Context(), `SELECT status FROM agent_tasks WHERE id = ?`, badID).Scan(&stNow); err != nil {
			t.Fatal(err)
		}
		if stNow != "dispatched" {
			t.Fatalf("%s: rejected Start mutated status to %q", badID, stNow)
		}
	}
}

func TestReviewR5_05_PrecheckRejectsNullToCreatorStarterFlip(t *testing.T) {
	for _, mode := range []string{models.ScheduleCreateTask, models.ScheduleRunOnly} {
		t.Run(mode, func(t *testing.T) {
			srv, st, api := newTestServerStoreAndAPI(t, config.Config{})
			f := newTableFixtureOn(t, srv)
			owner := f.c
			creatorID := currentUserID(t, owner)

			if mode == models.ScheduleRunOnly {
				resp, data := owner.do(http.MethodPatch, "/projects/"+f.projectID, map[string]any{"botAgentId": f.agentID})
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("set botAgentId: %d %s", resp.StatusCode, data)
				}
			}
			resp, data := owner.do(http.MethodPost, "/schedules", map[string]any{
				"projectId":          f.projectID,
				"name":               "Starter Provenance " + mode,
				"instructions":       "Run check",
				"mode":               mode,
				"agentId":            f.agentID,
				"precheckCmd":        "echo ok",
				"precheckTimeoutSec": 30,
				"triggers":           []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
			})
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("create schedule: %d %s", resp.StatusCode, data)
			}
			var sc models.Schedule
			owner.mustJSON(data, &sc)

			tickAt := sc.NextRunAt.Add(time.Minute)
			if err := api.TickSchedules(t.Context(), tickAt); err != nil {
				t.Fatalf("initial tick: %v", err)
			}
			runs, err := st.ListScheduleRuns(t.Context(), sc.ID, 5)
			if err != nil || len(runs) != 1 || runs[0].PrecheckJobID == nil {
				t.Fatalf("expected linked pending run, got %+v (err=%v)", runs, err)
			}
			runID, jobID := runs[0].ID, *runs[0].PrecheckJobID

			// Complete precheck timely, then flip started_by from NULL to schedule.created_by.
			timelyDone := tickAt.Add(5 * time.Second).UTC().Format(time.RFC3339Nano)
			if _, err := st.DB().ExecContext(t.Context(),
				`UPDATE agent_tasks SET status = 'completed', completed_at = ? WHERE id = ?`,
				timelyDone, jobID); err != nil {
				t.Fatal(err)
			}
			if _, err := st.DB().ExecContext(t.Context(),
				`UPDATE schedule_runs SET started_by = ? WHERE id = ?`, creatorID, runID); err != nil {
				t.Fatal(err)
			}

			if err := api.TickSchedules(t.Context(), tickAt.Add(10*time.Second)); err != nil {
				t.Fatalf("completion tick: %v", err)
			}
			gotRun, err := st.GetScheduleRun(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			if gotRun.Status != models.RunSkipped {
				t.Fatalf("%s: expected NULL->creator starter flip to be skipped, got %+v", mode, gotRun)
			}
			var effects int
			if mode == models.ScheduleCreateTask {
				_ = st.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM tasks WHERE schedule_run_id = ?`, runID).Scan(&effects)
			} else {
				_ = st.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM project_events WHERE schedule_run_id = ?`, runID).Scan(&effects)
			}
			if effects != 0 {
				t.Fatalf("%s: expected 0 effects after starter flip, got %d", mode, effects)
			}
		})
	}
}

func TestReviewR5_08_LarkMissingChatIDAndStalePinRejected(t *testing.T) {
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	admin := f.c
	adminID := currentUserID(t, admin)

	resp, data := admin.do(http.MethodPatch, "/projects/"+f.projectID, map[string]any{"botAgentId": f.agentID})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set bot: %d %s", resp.StatusCode, data)
	}
	binding, err := st.CreateLarkBinding(t.Context(), adminID, admin.team, store.LarkBindingInput{
		Name:               "Pinned Lark",
		AppID:              "cli_r5_08",
		AppSecretEncrypted: []byte("enc"),
		VerificationToken:  "tok_r5_08",
		BotOpenID:          "ou_r5_08",
		Region:             "feishu",
		AgentID:            &f.agentID,
		ProjectID:          &f.projectID,
	})
	if err != nil {
		t.Fatalf("create binding: %v", err)
	}

	postLarkChat := func(eventID, chatID string) {
		body, _ := json.Marshal(map[string]any{
			"schema": "2.0",
			"header": map[string]any{
				"event_id":   eventID,
				"event_type": "im.message.receive_v1",
				"app_id":     binding.AppID,
			},
			"event": map[string]any{
				"message": map[string]any{
					"chat_id":      chatID,
					"message_type": "text",
					"content":      `{"text":"hello"}`,
				},
			},
		})
		res, err := http.Post(srv.URL+"/api/lark/events", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
	}

	// 1) Valid binding with empty or whitespace chat_id must produce zero jobs and fail store check.
	postLarkChat("ev-r5-08-valid-empty", "")
	postLarkChat("ev-r5-08-valid-blank", "   ")
	if j := f.claim(); j != nil {
		t.Fatalf("missing/blank chat_id must not enqueue a job on valid binding, got %+v", j)
	}
	_, _, allowed, cerr := st.ConsumeLarkInboundMute(t.Context(), binding.ID, "  ", "", false)
	if allowed || !errors.Is(cerr, store.ErrInvalid) {
		t.Fatalf("ConsumeLarkInboundMute with blank chat_id: allowed=%v err=%v, want false + ErrInvalid", allowed, cerr)
	}

	// 2) Reassign pinned project's bot away, then send missing/blank chat_id -> zero jobs.
	resp, data = admin.do(http.MethodPatch, "/projects/"+f.projectID, map[string]any{"botAgentId": ""})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("clear project bot: %d %s", resp.StatusCode, data)
	}
	postLarkChat("ev-r5-08-stale-empty", "")
	postLarkChat("ev-r5-08-stale-blank", "\t ")
	if j := f.claim(); j != nil {
		t.Fatalf("stale pin with missing chat_id must not enqueue a job, got %+v", j)
	}
	_, _, allowed, cerr = st.ConsumeLarkInboundMute(t.Context(), binding.ID, "", "", false)
	if allowed || cerr == nil {
		t.Fatalf("ConsumeLarkInboundMute stale pin + empty chat_id must fail closed, got allowed=%v err=%v", allowed, cerr)
	}
}

func TestReviewR5_09_ConcurrentLinkedSettlementPreservesWinner(t *testing.T) {
	for _, mode := range []string{models.ScheduleCreateTask, models.ScheduleRunOnly} {
		t.Run(mode, func(t *testing.T) {
			for iter := range 4 {
				srv, st, api := newTestServerStoreAndAPI(t, config.Config{})
				f := newTableFixtureOn(t, srv)
				owner := f.c

				if mode == models.ScheduleRunOnly {
					resp, data := owner.do(http.MethodPatch, "/projects/"+f.projectID, map[string]any{"botAgentId": f.agentID})
					if resp.StatusCode != http.StatusOK {
						t.Fatalf("set botAgentId: %d %s", resp.StatusCode, data)
					}
				}
				resp, data := owner.do(http.MethodPost, "/schedules", map[string]any{
					"projectId":          f.projectID,
					"name":               "Concurrent Linked " + mode,
					"instructions":       "Run work",
					"mode":               mode,
					"agentId":            f.agentID,
					"precheckCmd":        "echo ok",
					"precheckTimeoutSec": 30,
					"triggers":           []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
				})
				if resp.StatusCode != http.StatusCreated {
					t.Fatalf("create schedule: %d %s", resp.StatusCode, data)
				}
				var sc models.Schedule
				owner.mustJSON(data, &sc)

				tickAt := sc.NextRunAt.Add(time.Minute)
				if err := api.TickSchedules(t.Context(), tickAt); err != nil {
					t.Fatalf("initial tick: %v", err)
				}
				runs, err := st.ListScheduleRuns(t.Context(), sc.ID, 5)
				if err != nil || len(runs) != 1 || runs[0].PrecheckJobID == nil {
					t.Fatalf("expected 1 linked pending run, got %+v (err=%v)", runs, err)
				}
				runID, jobID := runs[0].ID, *runs[0].PrecheckJobID

				timelyDone := tickAt.Add(5 * time.Second).UTC().Format(time.RFC3339Nano)
				if _, err := st.DB().ExecContext(t.Context(),
					`UPDATE agent_tasks SET status = 'completed', completed_at = ? WHERE id = ?`,
					timelyDone, jobID); err != nil {
					t.Fatal(err)
				}

				// Fire 8 concurrent TickSchedules against the completed linked precheck.
				const workers = 8
				start := make(chan struct{})
				var wg sync.WaitGroup
				for range workers {
					wg.Add(1)
					go func() {
						defer wg.Done()
						<-start
						_ = api.TickSchedules(t.Context(), tickAt.Add(10*time.Second))
					}()
				}
				close(start)
				wg.Wait()

				gotRun, err := st.GetScheduleRun(t.Context(), runID)
				if err != nil {
					t.Fatal(err)
				}
				if mode == models.ScheduleCreateTask {
					var taskID string
					var taskCount int
					_ = st.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM tasks WHERE schedule_run_id = ?`, runID).Scan(&taskCount)
					if taskCount != 1 {
						t.Fatalf("iter %d create_task: expected 1 task, got %d", iter, taskCount)
					}
					if err := st.DB().QueryRowContext(t.Context(), `SELECT id FROM tasks WHERE schedule_run_id = ?`, runID).Scan(&taskID); err != nil {
						t.Fatal(err)
					}
					if gotRun.Status != models.RunRunning || gotRun.TaskID == nil || *gotRun.TaskID != taskID {
						t.Fatalf("iter %d create_task: losing reconciler corrupted winning run: status=%s taskId=%v reason=%q (want running + %s)",
							iter, gotRun.Status, gotRun.TaskID, gotRun.Reason, taskID)
					}
					// OpenRun must see the winning active task to prevent overlap.
					open, err := st.OpenRun(t.Context(), sc.ID, "other-run")
					if err != nil || open == nil || open.ID != runID {
						t.Fatalf("iter %d create_task: OpenRun missed active task: open=%+v err=%v", iter, open, err)
					}
				} else {
					var evCount int
					_ = st.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM project_events WHERE schedule_run_id = ?`, runID).Scan(&evCount)
					if evCount != 1 {
						t.Fatalf("iter %d run_only: expected 1 schedule event, got %d", iter, evCount)
					}
					if gotRun.Status != models.RunCompleted {
						t.Fatalf("iter %d run_only: losing reconciler corrupted winning run: status=%s reason=%q (want completed)",
							iter, gotRun.Status, gotRun.Reason)
					}
				}
				gotSc, err := st.GetScheduleByID(t.Context(), sc.ID)
				if err != nil || gotSc.FailureStreak != 0 {
					t.Fatalf("iter %d %s: expected failure_streak 0, got %+v (err=%v)", iter, mode, gotSc, err)
				}
			}
		})
	}

	// TimeoutLinkedPrecheckRun must not cancel or skip a job that already completed on time.
	t.Run("timeout_rechecks_live_timely_completion", func(t *testing.T) {
		srv, st, api := newTestServerStoreAndAPI(t, config.Config{})
		f := newTableFixtureOn(t, srv)
		owner := f.c

		resp, data := owner.do(http.MethodPost, "/schedules", map[string]any{
			"projectId":          f.projectID,
			"name":               "Timeout Recheck",
			"instructions":       "Run",
			"mode":               "create_task",
			"agentId":            f.agentID,
			"precheckCmd":        "echo ok",
			"precheckTimeoutSec": 10,
			"triggers":           []map[string]any{{"cron": "0 * * * *", "timezone": "UTC", "enabled": true}},
		})
		if resp.StatusCode != http.StatusCreated {
			t.Fatalf("create schedule: %d %s", resp.StatusCode, data)
		}
		var sc models.Schedule
		owner.mustJSON(data, &sc)
		tickAt := sc.NextRunAt.Add(time.Minute)
		if err := api.TickSchedules(t.Context(), tickAt); err != nil {
			t.Fatal(err)
		}
		runs, _ := st.ListScheduleRuns(t.Context(), sc.ID, 5)
		runID, jobID := runs[0].ID, *runs[0].PrecheckJobID

		// Job completed 2s after tickAt (before 10s deadline).
		timelyDone := tickAt.Add(2 * time.Second).UTC().Format(time.RFC3339Nano)
		if _, err := st.DB().ExecContext(t.Context(),
			`UPDATE agent_tasks SET status = 'completed', completed_at = ? WHERE id = ?`,
			timelyDone, jobID); err != nil {
			t.Fatal(err)
		}

		// A stale timeout check running after deadline must NOT cancel/skip the timely completed job.
		settled, err := st.TimeoutLinkedPrecheckRun(t.Context(), runID, jobID, "precheck: timed out after 10s", tickAt.Add(30*time.Second))
		if err != nil {
			t.Fatalf("TimeoutLinkedPrecheckRun: %v", err)
		}
		if settled {
			t.Fatal("TimeoutLinkedPrecheckRun must not cancel or skip a timely completed precheck")
		}
		gotRun, _ := st.GetScheduleRun(t.Context(), runID)
		if gotRun.Status != models.RunPending {
			t.Fatalf("run must stay pending for completion, got %+v", gotRun)
		}
		// Next tick completes it cleanly into a running task.
		if err := api.TickSchedules(t.Context(), tickAt.Add(31*time.Second)); err != nil {
			t.Fatal(err)
		}
		gotRun, _ = st.GetScheduleRun(t.Context(), runID)
		if gotRun.Status != models.RunRunning || gotRun.TaskID == nil {
			t.Fatalf("expected timely job to settle into running task, got %+v", gotRun)
		}
	})
}
