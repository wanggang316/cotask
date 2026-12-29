package httpapi_test

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

func TestReviewR8_01_BotScanRejectsMachineKindsAndPrecheckMarker(t *testing.T) {
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c
	ownerID := currentUserID(t, owner)

	now := time.Now().UTC().Format(time.RFC3339Nano)

	// Queued bot_scan rows with kind=exec, kind=workspace, or turn+isPrecheck
	// must be quarantined (status='failed') rather than dispatched or skipped.
	badQueued := []struct {
		id      string
		kind    string
		payload string
	}{
		{id: "r8-scan-exec", kind: "exec", payload: `{"readOnly":true,"scanMode":"delegate","script":"echo bad"}`},
		{id: "r8-scan-ws", kind: "workspace", payload: `{"readOnly":true,"scanMode":"delegate","workspace":{"op":"provision"}}`},
		{id: "r8-scan-precheck", kind: "turn", payload: `{"isPrecheck":true}`},
		{id: "r8-scan-precheck-ro", kind: "turn", payload: `{"isPrecheck":true,"readOnly":true,"scanMode":"delegate"}`},
	}

	for _, tc := range badQueued {
		t.Run("claim_quarantines_"+tc.id, func(t *testing.T) {
			if _, err := st.DB().ExecContext(t.Context(),
				`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, role, project_id, payload, created_at)
				 VALUES (?, ?, ?, ?, 'queued', 'scan', ?, 'bot_scan', ?, ?, ?)`,
				tc.id, ownerID, f.agentID, f.runtimeID, tc.kind, f.projectID, tc.payload, now); err != nil {
				t.Fatal(err)
			}
			ct, q, err := st.ClaimTaskWithQuarantine(t.Context(), ownerID, f.runtimeID)
			if err != nil {
				t.Fatalf("ClaimTaskWithQuarantine(%s): %v", tc.id, err)
			}
			if ct != nil {
				t.Fatalf("damaged bot_scan %s must never be claimed, got %+v", tc.id, ct)
			}
			if len(q) != 1 || q[0].TaskID != tc.id {
				t.Fatalf("expected exactly 1 quarantine for %s, got %+v", tc.id, q)
			}
			var status string
			if err := st.DB().QueryRowContext(t.Context(), `SELECT status FROM agent_tasks WHERE id = ?`, tc.id).Scan(&status); err != nil {
				t.Fatal(err)
			}
			if status != "failed" {
				t.Fatalf("expected %s status='failed', got %q", tc.id, status)
			}
		})
	}

	// Ordinary non-scan unlinked precheck must still be skipped (not quarantined),
	// whereas contradictory scan+precheck markers on a non-scan row are quarantined.
	t.Run("ordinary_unlinked_precheck_still_skipped_while_contradictory_quarantined", func(t *testing.T) {
		t1 := time.Now().UTC().Add(time.Second).Format(time.RFC3339Nano)
		t2 := time.Now().UTC().Add(2 * time.Second).Format(time.RFC3339Nano)
		if _, err := st.DB().ExecContext(t.Context(),
			`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, project_id, payload, created_at)
			 VALUES ('r8-ordinary-unlinked-pre', ?, ?, ?, 'queued', '', 'exec', ?, '{"isPrecheck":true,"script":"echo skip"}', ?)`,
			ownerID, f.agentID, f.runtimeID, f.projectID, t1); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB().ExecContext(t.Context(),
			`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, project_id, payload, created_at)
			 VALUES ('r8-contradictory-pre-scan', ?, ?, ?, 'queued', '', 'exec', ?, '{"isPrecheck":true,"readOnly":true,"script":"echo bad"}', ?)`,
			ownerID, f.agentID, f.runtimeID, f.projectID, t2); err != nil {
			t.Fatal(err)
		}
		ct, q, err := st.ClaimTaskWithQuarantine(t.Context(), ownerID, f.runtimeID)
		if err != nil {
			t.Fatalf("ClaimTaskWithQuarantine: %v", err)
		}
		if ct != nil {
			t.Fatalf("expected nil claim, got %+v", ct)
		}
		if len(q) != 1 || q[0].TaskID != "r8-contradictory-pre-scan" {
			t.Fatalf("expected only contradictory row quarantined, got %+v", q)
		}
		var skipStatus, badStatus string
		if err := st.DB().QueryRowContext(t.Context(), `SELECT status FROM agent_tasks WHERE id = 'r8-ordinary-unlinked-pre'`).Scan(&skipStatus); err != nil {
			t.Fatal(err)
		}
		if err := st.DB().QueryRowContext(t.Context(), `SELECT status FROM agent_tasks WHERE id = 'r8-contradictory-pre-scan'`).Scan(&badStatus); err != nil {
			t.Fatal(err)
		}
		if skipStatus != "queued" || badStatus != "failed" {
			t.Fatalf("expected ordinary unlinked precheck queued and contradictory row failed, got %q and %q", skipStatus, badStatus)
		}
	})

	// StartTask must reject dispatched bot_scan rows with kind='exec' or kind='workspace'
	// without modifying status or started_at.
	badDispatched := []struct {
		id      string
		kind    string
		payload string
	}{
		{id: "r8-start-scan-exec", kind: "exec", payload: `{"readOnly":true,"scanMode":"delegate","script":"echo ok"}`},
		{id: "r8-start-scan-ws", kind: "workspace", payload: `{"readOnly":true,"scanMode":"delegate","workspace":{"op":"provision"}}`},
	}
	for _, tc := range badDispatched {
		t.Run("start_rejects_"+tc.id, func(t *testing.T) {
			if _, err := st.DB().ExecContext(t.Context(),
				`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, role, project_id, payload, created_at)
				 VALUES (?, ?, ?, ?, 'dispatched', 'scan', ?, 'bot_scan', ?, ?, ?)`,
				tc.id, ownerID, f.agentID, f.runtimeID, tc.kind, f.projectID, tc.payload, now); err != nil {
				t.Fatal(err)
			}
			if err := st.StartTask(t.Context(), ownerID, tc.id); !errors.Is(err, store.ErrConflict) {
				t.Fatalf("StartTask(%s): expected ErrConflict, got %v", tc.id, err)
			}
			resp, data := owner.do(http.MethodPost, "/daemon/tasks/"+tc.id+"/start", nil)
			if resp.StatusCode != http.StatusConflict {
				t.Fatalf("HTTP start(%s): expected 409, got %d %s", tc.id, resp.StatusCode, data)
			}
			var status string
			var startedAt sql.NullString
			if err := st.DB().QueryRowContext(t.Context(),
				`SELECT status, started_at FROM agent_tasks WHERE id = ?`, tc.id).Scan(&status, &startedAt); err != nil {
				t.Fatal(err)
			}
			if status != "dispatched" || startedAt.Valid {
				t.Fatalf("StartTask(%s) mutated row: status=%q started_at=%v", tc.id, status, startedAt)
			}
		})
	}
}

func TestReviewR8_02_MalformedOwnerContextCountsConservativelyWithoutBlockingUnrelatedClaims(t *testing.T) {
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newRoomFixtureOn(t, srv)
	owner := f.c
	ownerID := currentUserID(t, owner)

	// Create a second project below the active-owner limit (3).
	resp, data := owner.do(http.MethodPost, "/projects", map[string]string{"name": "Second", "key": "SEC"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create second project: %d %s", resp.StatusCode, data)
	}
	var proj2 struct{ ID string }
	owner.mustJSON(data, &proj2)

	now := time.Now().UTC()
	ts := func(offset time.Duration) string {
		return now.Add(offset).Format(time.RFC3339Nano)
	}

	// Seed 3 active owner turns in project 1 (at projectOwnerLimit = 3):
	// two with valid unreplied owner contexts, and one with malformed JSON '{'.
	for i := 1; i <= 3; i++ {
		taskID := fmt.Sprintf("r8-p1-task-%d", i)
		jobID := fmt.Sprintf("r8-p1-owner-job-%d", i)
		if _, err := st.DB().ExecContext(t.Context(),
			`INSERT INTO tasks (id, team_id, project_id, number, identifier, title, description, status, priority, created_by, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, 'T', '', 'todo', 'medium', ?, ?, ?)`,
			taskID, owner.team, f.projectID, 900+i, fmt.Sprintf("ENG-%d", 900+i), ownerID, ts(0), ts(0)); err != nil {
			t.Fatal(err)
		}
		stateJSON := fmt.Sprintf(`{"owner":{"jobId":%q,"replied":false}}`, jobID)
		if i == 3 {
			stateJSON = `{`
		}
		if _, err := st.DB().ExecContext(t.Context(),
			`INSERT INTO task_contexts (task_id, state, created_at, updated_at) VALUES (?, ?, ?, ?)`,
			taskID, stateJSON, ts(0), ts(0)); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB().ExecContext(t.Context(),
			`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, room_task_id, role, payload, created_at)
			 VALUES (?, ?, ?, ?, 'running', 'own', 'turn', ?, 'owner', '{}', ?)`,
			jobID, ownerID, f.agentID, f.runtimeID, taskID, ts(time.Duration(i)*time.Millisecond)); err != nil {
			t.Fatal(err)
		}
	}

	// Queue a 4th owner turn on project 1 (must stay gated because project 1 has 3 active owners
	// including the malformed context counted conservatively).
	if _, err := st.DB().ExecContext(t.Context(),
		`INSERT INTO tasks (id, team_id, project_id, number, identifier, title, description, status, priority, created_by, created_at, updated_at)
		 VALUES ('r8-p1-task-4', ?, ?, 904, 'ENG-904', 'T4', '', 'todo', 'medium', ?, ?, ?)`,
		owner.team, f.projectID, ownerID, ts(0), ts(0)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().ExecContext(t.Context(),
		`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, room_task_id, role, payload, created_at)
		 VALUES ('r8-p1-owner-queued', ?, ?, ?, 'queued', 'own', 'turn', 'r8-p1-task-4', 'owner', '{}', ?)`,
		ownerID, f.agentID, f.runtimeID, ts(10*time.Millisecond)); err != nil {
		t.Fatal(err)
	}

	// With only the gated project-1 owner queued, claim must return nil with zero error
	// (no SQL malformed JSON error, and the malformed active owner kept project 1 at limit).
	ct, q, err := st.ClaimTaskWithQuarantine(t.Context(), ownerID, f.runtimeID)
	if err != nil {
		t.Fatalf("claim with malformed active owner context returned error: %v", err)
	}
	if ct != nil || len(q) != 0 {
		t.Fatalf("expected project 1 owner turn to remain gated at limit, got ct=%+v q=%+v", ct, q)
	}

	// Unrelated queued exec and an owner turn on project 2 (below limit) must claim cleanly.
	if _, err := st.DB().ExecContext(t.Context(),
		`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, project_id, payload, created_at)
		 VALUES ('r8-unrelated-exec', ?, ?, ?, 'queued', '', 'exec', ?, '{"script":"echo ok"}', ?)`,
		ownerID, f.agentID, f.runtimeID, f.projectID, ts(20*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().ExecContext(t.Context(),
		`INSERT INTO tasks (id, team_id, project_id, number, identifier, title, description, status, priority, created_by, created_at, updated_at)
		 VALUES ('r8-p2-task-1', ?, ?, 1, 'SEC-1', 'S1', '', 'todo', 'medium', ?, ?, ?)`,
		owner.team, proj2.ID, ownerID, ts(0), ts(0)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().ExecContext(t.Context(),
		`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, room_task_id, role, payload, created_at)
		 VALUES ('r8-p2-owner-queued', ?, ?, ?, 'queued', 'own', 'turn', 'r8-p2-task-1', 'owner', '{}', ?)`,
		ownerID, f.agentID, f.runtimeID, ts(30*time.Millisecond)); err != nil {
		t.Fatal(err)
	}

	ct1, _, err := st.ClaimTaskWithQuarantine(t.Context(), ownerID, f.runtimeID)
	if err != nil {
		t.Fatalf("claim unrelated exec failed: %v", err)
	}
	if ct1 == nil || ct1.ID != "r8-unrelated-exec" {
		t.Fatalf("expected r8-unrelated-exec claimed, got %+v", ct1)
	}

	ct2, _, err := st.ClaimTaskWithQuarantine(t.Context(), ownerID, f.runtimeID)
	if err != nil {
		t.Fatalf("claim project 2 owner failed: %v", err)
	}
	if ct2 == nil || ct2.ID != "r8-p2-owner-queued" {
		t.Fatalf("expected r8-p2-owner-queued claimed, got %+v", ct2)
	}

	// Mark one of project 1's valid owners replied=true so active owners drop from 3 to 2;
	// now project 1's queued owner must claim cleanly even while task 3 still has malformed state '{'.
	if _, err := st.DB().ExecContext(t.Context(),
		`UPDATE task_contexts SET state = '{"owner":{"jobId":"r8-p1-owner-job-1","replied":true}}' WHERE task_id = 'r8-p1-task-1'`); err != nil {
		t.Fatal(err)
	}
	ct3, _, err := st.ClaimTaskWithQuarantine(t.Context(), ownerID, f.runtimeID)
	if err != nil {
		t.Fatalf("claim project 1 owner after slot freed failed: %v", err)
	}
	if ct3 == nil || ct3.ID != "r8-p1-owner-queued" {
		t.Fatalf("expected r8-p1-owner-queued claimed once project 1 dropped below limit, got %+v", ct3)
	}
}

func TestReviewR8_03_ConcurrentMultiPageQuarantineAndSkipRace(t *testing.T) {
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	ownerID := currentUserID(t, f.c)

	// Seed 195 tied-timestamp rows:
	// - Positions 1..193 (except 64, 129, 193): skipped unlinked valid-JSON prechecks
	// - Positions 64, 129, 193: malformed turns (span 3 pages of 64)
	// - Positions 194, 195: valid ordinary turns (max_concurrent_tasks = 1 -> only 0194 may win)
	tiedTS := "2026-07-01T12:00:00.1Z"
	tx, err := st.DB().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	stmt, err := tx.PrepareContext(t.Context(),
		`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, payload, created_at)
		 VALUES (?, ?, ?, ?, 'queued', 'p', ?, ?, ?)`)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 195; i++ {
		id := fmt.Sprintf("%04d", i)
		kind := "exec"
		payload := `{"isPrecheck":true,"script":"skip"}`
		switch i {
		case 64, 129, 193:
			kind = "turn"
			payload = `{`
		case 194, 195:
			kind = "turn"
			payload = `{}`
		}
		if _, err := stmt.ExecContext(t.Context(), id, ownerID, f.agentID, f.runtimeID, kind, payload, tiedTS); err != nil {
			t.Fatal(err)
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	type outcome struct {
		ct  *models.ClaimedTask
		q   []store.QuarantinedTask
		err error
	}
	const workers = 8
	start := make(chan struct{})
	results := make([]outcome, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			ct, q, cerr := st.ClaimTaskWithQuarantine(t.Context(), ownerID, f.runtimeID)
			results[idx] = outcome{ct: ct, q: q, err: cerr}
		}(i)
	}
	close(start)
	wg.Wait()

	winners := 0
	var winnerID string
	quarantinedIDs := map[string]int{}
	for idx, r := range results {
		if r.err != nil {
			t.Fatalf("worker %d returned error: %v", idx, r.err)
		}
		if r.ct != nil {
			winners++
			winnerID = r.ct.ID
		}
		for _, q := range r.q {
			quarantinedIDs[q.TaskID]++
		}
	}
	if winners != 1 || winnerID != "0194" {
		t.Fatalf("expected exactly 1 winner claiming 0194, got winners=%d id=%q", winners, winnerID)
	}
	wantBad := []string{"0064", "0129", "0193"}
	if len(quarantinedIDs) != len(wantBad) {
		t.Fatalf("expected exactly 3 unique quarantines %v, got %v", wantBad, quarantinedIDs)
	}
	for _, id := range wantBad {
		if quarantinedIDs[id] != 1 {
			t.Fatalf("expected %s quarantined exactly once, got count %d", id, quarantinedIDs[id])
		}
	}
	// Row 0195 must still be queued (gated by max_concurrent_tasks = 1).
	var status195 string
	if err := st.DB().QueryRowContext(t.Context(), `SELECT status FROM agent_tasks WHERE id = '0195'`).Scan(&status195); err != nil {
		t.Fatal(err)
	}
	if status195 != "queued" {
		t.Fatalf("expected 0195 to remain queued while 0194 is dispatched, got %q", status195)
	}
}
