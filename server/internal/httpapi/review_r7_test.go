package httpapi_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/config"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

func TestReviewR7_01_DamagedBotScanPayloadsQuarantinedInDirectAndDelegateModes(t *testing.T) {
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c
	ownerID := currentUserID(t, owner)

	repoDir := t.TempDir()
	resp, data := owner.do(http.MethodPost, "/projects/"+f.projectID+"/repos", map[string]any{
		"daemonId": "dmn-1", "root": repoDir, "baseBranch": "main",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("set repo: %d %s", resp.StatusCode, data)
	}

	damagedPayloads := []struct {
		name    string
		payload string
	}{
		{name: "empty", payload: ""},
		{name: "null", payload: "null"},
		{name: "empty_object", payload: "{}"},
		{name: "direct_without_readonly", payload: `{"scanMode":"direct"}`},
		{name: "delegate_without_readonly", payload: `{"scanMode":"delegate"}`},
		{name: "readonly_without_mode", payload: `{"readOnly":true}`},
		{name: "readonly_unknown_mode", payload: `{"readOnly":true,"scanMode":"unknown"}`},
	}

	// --- Delegate mode damaged scans ---
	for _, tc := range damagedPayloads {
		t.Run("delegate_"+tc.name, func(t *testing.T) {
			resp, data := owner.do(http.MethodPost, "/projects/"+f.projectID+"/bot/look-around/run", map[string]any{
				"focus": "delegate-" + tc.name,
			})
			if resp.StatusCode != http.StatusAccepted {
				t.Fatalf("run delegate look-around: %d %s", resp.StatusCode, data)
			}
			var scanID string
			if err := st.DB().QueryRowContext(t.Context(),
				`SELECT id FROM agent_tasks WHERE role = 'bot_scan' AND status = 'queued' ORDER BY created_at DESC LIMIT 1`).Scan(&scanID); err != nil {
				t.Fatalf("find queued delegate scan: %v", err)
			}
			if _, err := st.DB().ExecContext(t.Context(),
				`UPDATE agent_tasks SET payload = ? WHERE id = ?`, tc.payload, scanID); err != nil {
				t.Fatal(err)
			}
			if got := f.claim(); got != nil {
				t.Fatalf("damaged delegate bot_scan %q must never be dispatched, got %+v", tc.name, got)
			}
			var status, errMsg string
			if err := st.DB().QueryRowContext(t.Context(),
				`SELECT status, error FROM agent_tasks WHERE id = ?`, scanID).Scan(&status, &errMsg); err != nil {
				t.Fatal(err)
			}
			if status != "failed" || errMsg == "" {
				t.Fatalf("damaged delegate bot_scan %q must be quarantined as failed, got status=%q err=%q", tc.name, status, errMsg)
			}
		})
	}

	// Delegate scan with mismatched non-empty work_dir must also be quarantined.
	t.Run("delegate_mismatched_workdir", func(t *testing.T) {
		resp, data := owner.do(http.MethodPost, "/projects/"+f.projectID+"/bot/look-around/run", map[string]any{
			"focus": "delegate-workdir",
		})
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("run delegate look-around: %d %s", resp.StatusCode, data)
		}
		var scanID string
		if err := st.DB().QueryRowContext(t.Context(),
			`SELECT id FROM agent_tasks WHERE role = 'bot_scan' AND status = 'queued' ORDER BY created_at DESC LIMIT 1`).Scan(&scanID); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB().ExecContext(t.Context(),
			`UPDATE agent_tasks SET work_dir = ? WHERE id = ?`, repoDir, scanID); err != nil {
			t.Fatal(err)
		}
		if got := f.claim(); got != nil {
			t.Fatalf("delegate scan with non-empty workDir must never be dispatched, got %+v", got)
		}
		var status string
		if err := st.DB().QueryRowContext(t.Context(), `SELECT status FROM agent_tasks WHERE id = ?`, scanID).Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status != "failed" {
			t.Fatalf("expected failed status for mismatched delegate workDir, got %q", status)
		}
	})

	// Switch project bot to direct mode.
	resp, data = owner.do(http.MethodPatch, "/projects/"+f.projectID+"/bot/settings", map[string]any{
		"codeWorkMode": "direct",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("switch to direct mode: %d %s", resp.StatusCode, data)
	}

	// --- Direct mode damaged scans ---
	for _, tc := range damagedPayloads {
		t.Run("direct_"+tc.name, func(t *testing.T) {
			resp, data := owner.do(http.MethodPost, "/projects/"+f.projectID+"/bot/look-around/run", map[string]any{
				"focus": "direct-" + tc.name,
			})
			if resp.StatusCode != http.StatusAccepted {
				t.Fatalf("run direct look-around: %d %s", resp.StatusCode, data)
			}
			var scanID string
			if err := st.DB().QueryRowContext(t.Context(),
				`SELECT id FROM agent_tasks WHERE role = 'bot_scan' AND status = 'queued' ORDER BY created_at DESC LIMIT 1`).Scan(&scanID); err != nil {
				t.Fatalf("find queued direct scan: %v", err)
			}
			if _, err := st.DB().ExecContext(t.Context(),
				`UPDATE agent_tasks SET payload = ? WHERE id = ?`, tc.payload, scanID); err != nil {
				t.Fatal(err)
			}
			if got := f.claim(); got != nil {
				t.Fatalf("damaged direct bot_scan %q must never be dispatched, got %+v", tc.name, got)
			}
			var status, errMsg string
			if err := st.DB().QueryRowContext(t.Context(),
				`SELECT status, error FROM agent_tasks WHERE id = ?`, scanID).Scan(&status, &errMsg); err != nil {
				t.Fatal(err)
			}
			if status != "failed" || errMsg == "" {
				t.Fatalf("damaged direct bot_scan %q must be quarantined as failed, got status=%q err=%q", tc.name, status, errMsg)
			}
		})
	}

	// Direct scan with mismatched empty work_dir must be quarantined, and a
	// following valid ordinary turn with payload '{}' must claim cleanly.
	t.Run("direct_mismatched_workdir_then_ordinary_turn", func(t *testing.T) {
		resp, data := owner.do(http.MethodPost, "/projects/"+f.projectID+"/bot/look-around/run", map[string]any{
			"focus": "direct-empty-workdir",
		})
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("run direct look-around: %d %s", resp.StatusCode, data)
		}
		var scanID string
		if err := st.DB().QueryRowContext(t.Context(),
			`SELECT id FROM agent_tasks WHERE role = 'bot_scan' AND status = 'queued' ORDER BY created_at DESC LIMIT 1`).Scan(&scanID); err != nil {
			t.Fatal(err)
		}
		if _, err := st.DB().ExecContext(t.Context(),
			`UPDATE agent_tasks SET work_dir = '' WHERE id = ?`, scanID); err != nil {
			t.Fatal(err)
		}

		// Queue an ordinary turn with valid empty JSON object payload '{}'.
		now := time.Now().UTC().Add(time.Second).Format(time.RFC3339Nano)
		if _, err := st.DB().ExecContext(t.Context(),
			`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, payload, created_at)
			 VALUES ('job-r7-ordinary-turn', ?, ?, ?, 'queued', 'hello', 'turn', '{}', ?)`,
			ownerID, f.agentID, f.runtimeID, now); err != nil {
			t.Fatal(err)
		}

		got := f.claim()
		if got == nil || got.ID != "job-r7-ordinary-turn" {
			t.Fatalf("expected ordinary turn claimed after quarantining damaged scan, got %+v", got)
		}
		var scanStatus string
		if err := st.DB().QueryRowContext(t.Context(), `SELECT status FROM agent_tasks WHERE id = ?`, scanID).Scan(&scanStatus); err != nil {
			t.Fatal(err)
		}
		if scanStatus != "failed" {
			t.Fatalf("expected damaged scan quarantined as failed, got %q", scanStatus)
		}
		f.complete(got, "ok", "")
	})

	// Valid direct scan still claims cleanly with Role="bot_scan", ReadOnly=true, ScanMode="direct", and starts cleanly.
	t.Run("valid_direct_bot_scan_claims_and_starts", func(t *testing.T) {
		resp, data := owner.do(http.MethodPost, "/projects/"+f.projectID+"/bot/look-around/run", map[string]any{
			"focus": "valid-direct",
		})
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("run valid direct look-around: %d %s", resp.StatusCode, data)
		}
		got := f.claim()
		if got == nil || got.Role != "bot_scan" || !got.ReadOnly || got.ScanMode != "direct" || got.WorkDir != repoDir {
			t.Fatalf("unexpected valid direct scan claim: %+v", got)
		}
		if err := st.StartTask(t.Context(), ownerID, got.ID); err != nil {
			t.Fatalf("StartTask on valid direct scan failed: %v", err)
		}
		f.complete(got, "", "")
	})

	// StartTask must reject a dispatched bot_scan whose payload or workDir is damaged.
	t.Run("start_rejects_damaged_dispatched_bot_scan", func(t *testing.T) {
		now := time.Now().UTC().Format(time.RFC3339Nano)
		badCases := []struct {
			id      string
			payload string
			workDir string
		}{
			{id: "job-r7-start-scan-1", payload: `{"scanMode":"direct"}`, workDir: repoDir},
			{id: "job-r7-start-scan-2", payload: `{"readOnly":true,"scanMode":"direct"}`, workDir: ""},
			{id: "job-r7-start-scan-3", payload: `{"readOnly":true,"scanMode":"delegate"}`, workDir: repoDir},
			{id: "job-r7-start-scan-4", payload: `null`, workDir: repoDir},
		}
		for _, bc := range badCases {
			if _, err := st.DB().ExecContext(t.Context(),
				`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, role, work_dir, project_id, payload, created_at)
				 VALUES (?, ?, ?, ?, 'dispatched', 'scan', 'turn', 'bot_scan', ?, ?, ?, ?)`,
				bc.id, ownerID, f.agentID, f.runtimeID, bc.workDir, f.projectID, bc.payload, now); err != nil {
				t.Fatal(err)
			}
			if err := st.StartTask(t.Context(), ownerID, bc.id); !errors.Is(err, store.ErrConflict) {
				t.Fatalf("StartTask(%s): expected ErrConflict, got %v", bc.id, err)
			}
			var status string
			var startedAt sql.NullString
			if err := st.DB().QueryRowContext(t.Context(),
				`SELECT status, started_at FROM agent_tasks WHERE id = ?`, bc.id).Scan(&status, &startedAt); err != nil {
				t.Fatal(err)
			}
			if status != "dispatched" || startedAt.Valid {
				t.Fatalf("StartTask(%s) mutated row: status=%q started_at=%v", bc.id, status, startedAt)
			}
		}
	})
}

func TestReviewR7_02_StartTaskRejectsMalformedUnlinkedPrecheckBothFieldOrders(t *testing.T) {
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	owner := f.c
	ownerID := currentUserID(t, owner)

	now := time.Now().UTC().Format(time.RFC3339Nano)
	badJobs := []struct {
		id      string
		payload string
	}{
		{id: "job-r7-pre-order-a", payload: `{"isPrecheck":true,"script":1}`},
		{id: "job-r7-pre-order-b", payload: `{"script":1,"isPrecheck":true}`},
		{id: "job-r7-pre-empty", payload: ``},
		{id: "job-r7-pre-null", payload: `null`},
		{id: "job-r7-pre-array", payload: `[]`},
		{id: "job-r7-pre-unlinked-valid", payload: `{"isPrecheck":true,"script":"echo ok"}`},
	}

	for _, bj := range badJobs {
		if _, err := st.DB().ExecContext(t.Context(),
			`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, project_id, payload, deadline_at, created_at)
			 VALUES (?, ?, ?, ?, 'dispatched', '', 'exec', ?, ?, NULL, ?)`,
			bj.id, ownerID, f.agentID, f.runtimeID, f.projectID, bj.payload, now); err != nil {
			t.Fatal(err)
		}
		if err := st.StartTask(t.Context(), ownerID, bj.id); !errors.Is(err, store.ErrConflict) {
			t.Fatalf("StartTask(%s, %s): expected ErrConflict, got %v", bj.id, bj.payload, err)
		}
		resp, data := owner.do(http.MethodPost, "/daemon/tasks/"+bj.id+"/start", nil)
		if resp.StatusCode != http.StatusConflict {
			t.Fatalf("HTTP start(%s): expected 409, got %d %s", bj.id, resp.StatusCode, data)
		}
		var status string
		var startedAt sql.NullString
		if err := st.DB().QueryRowContext(t.Context(),
			`SELECT status, started_at FROM agent_tasks WHERE id = ?`, bj.id).Scan(&status, &startedAt); err != nil {
			t.Fatal(err)
		}
		if status != "dispatched" || startedAt.Valid {
			t.Fatalf("job %s mutated on rejected start: status=%q started_at=%v", bj.id, status, startedAt)
		}
	}

	// Ordinary valid execs ('{}' and '{"script":"echo ok"}') must still start cleanly.
	goodJobs := []struct {
		id      string
		payload string
	}{
		{id: "job-r7-exec-empty-obj", payload: `{}`},
		{id: "job-r7-exec-script", payload: `{"script":"echo ok"}`},
	}
	for _, gj := range goodJobs {
		if _, err := st.DB().ExecContext(t.Context(),
			`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, project_id, payload, deadline_at, created_at)
			 VALUES (?, ?, ?, ?, 'dispatched', '', 'exec', ?, ?, NULL, ?)`,
			gj.id, ownerID, f.agentID, f.runtimeID, f.projectID, gj.payload, now); err != nil {
			t.Fatal(err)
		}
		resp, data := owner.do(http.MethodPost, "/daemon/tasks/"+gj.id+"/start", nil)
		if resp.StatusCode != http.StatusNoContent {
			t.Fatalf("HTTP start(%s): expected 204, got %d %s", gj.id, resp.StatusCode, data)
		}
		var status string
		var startedAt sql.NullString
		if err := st.DB().QueryRowContext(t.Context(),
			`SELECT status, started_at FROM agent_tasks WHERE id = ?`, gj.id).Scan(&status, &startedAt); err != nil {
			t.Fatal(err)
		}
		if status != "running" || !startedAt.Valid {
			t.Fatalf("valid exec %s did not transition to running: status=%q started_at=%v", gj.id, status, startedAt)
		}
	}
}

func TestReviewR7_03_MalformedTurnBacklogMakesBoundedDurableProgressUnderTimeout(t *testing.T) {
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	ownerID := currentUserID(t, f.c)

	const badCount = 1199
	base := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)

	tx, err := st.DB().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	stmt, err := tx.PrepareContext(t.Context(),
		`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, payload, created_at)
		 VALUES (?, ?, ?, ?, 'queued', 'turn', 'turn', ?, ?)`)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= badCount; i++ {
		id := fmt.Sprintf("turn-%04d", i)
		ts := base.Add(time.Duration(i) * time.Millisecond).Format(time.RFC3339Nano)
		if _, err := stmt.ExecContext(t.Context(), id, ownerID, f.agentID, f.runtimeID, "{", ts); err != nil {
			t.Fatal(err)
		}
	}
	validID := fmt.Sprintf("turn-%04d", badCount+1)
	validTS := base.Add(time.Duration(badCount+1) * time.Millisecond).Format(time.RFC3339Nano)
	if _, err := stmt.ExecContext(t.Context(), validID, ownerID, f.agentID, f.runtimeID, "{}", validTS); err != nil {
		t.Fatal(err)
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	var (
		prevQueued       = badCount + 1
		totalQuarantined = 0
		claimed          *models.ClaimedTask
	)
	for poll := 1; poll <= 40; poll++ {
		callCtx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
		ct, q, cerr := st.ClaimTaskWithQuarantine(callCtx, ownerID, f.runtimeID)
		cancel()
		if cerr != nil {
			t.Fatalf("poll %d returned error (must commit bounded progress instead of timing out): %v", poll, cerr)
		}
		if len(q) > 64 {
			t.Fatalf("poll %d exceeded per-claim quarantine bound: got %d > 64", poll, len(q))
		}
		totalQuarantined += len(q)

		var queued int
		if err := st.DB().QueryRowContext(t.Context(),
			`SELECT COUNT(*) FROM agent_tasks WHERE runtime_id = ? AND status = 'queued'`, f.runtimeID).Scan(&queued); err != nil {
			t.Fatal(err)
		}
		if queued >= prevQueued {
			t.Fatalf("poll %d did not make monotonic progress: queued=%d prevQueued=%d", poll, queued, prevQueued)
		}
		prevQueued = queued
		if ct != nil {
			claimed = ct
			break
		}
	}

	if claimed == nil || claimed.ID != validID {
		t.Fatalf("expected valid turn %s to be claimed, got %+v", validID, claimed)
	}
	if totalQuarantined != badCount {
		t.Fatalf("expected %d quarantined turns, got %d", badCount, totalQuarantined)
	}
	var failedCount int
	if err := st.DB().QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM agent_tasks WHERE runtime_id = ? AND status = 'failed'`, f.runtimeID).Scan(&failedCount); err != nil {
		t.Fatal(err)
	}
	if failedCount != badCount {
		t.Fatalf("expected %d failed rows persisted, got %d", badCount, failedCount)
	}
	if prevQueued != 0 {
		t.Fatalf("expected 0 queued rows remaining, got %d", prevQueued)
	}
}

func TestReviewR7_04_CursorFractionVariantsAndQuarantineMessages(t *testing.T) {
	srv, st, _ := newTestServerStoreAndAPI(t, config.Config{})
	f := newTableFixtureOn(t, srv)
	ownerID := currentUserID(t, f.c)

	// Create a chat session so quarantined chat turns emit assistant error messages
	// with failure_reason, completed_at, and unread_since.
	now := time.Now().UTC().Format(time.RFC3339Nano)
	chatID := "chat-r7-cursor"
	if _, err := st.DB().ExecContext(t.Context(),
		`INSERT INTO chat_sessions (id, user_id, agent_id, title, created_at, updated_at)
		 VALUES (?, ?, ?, 'Cursor Test', ?, ?)`,
		chatID, ownerID, f.agentID, now, now); err != nil {
		t.Fatal(err)
	}

	rows := []struct {
		id      string
		kind    string
		chat    sql.NullString
		payload string
		created string
	}{
		// Fractional timestamp variants + ID ties + unlinked precheck skip + partial decode isolation.
		{id: "c01-whole", kind: "exec", payload: `{"script":"s1"}`, created: "2026-06-01T10:00:00Z"},
		{id: "c02-frac-no-z", kind: "exec", payload: `{"script":"s2"}`, created: "2026-06-01T10:00:00.1"},
		{id: "c03-frac-z-tie", kind: "exec", payload: `{"script":"s3"}`, created: "2026-06-01T10:00:00.1Z"},
		{id: "c04-unlinked-pre", kind: "exec", payload: `{"isPrecheck":true,"script":"skip"}`, created: "2026-06-01T10:00:00.100Z"},
		{id: "c05-frac-101", kind: "turn", chat: sql.NullString{String: chatID, Valid: true}, payload: `{"timeoutSec":99,"script":1}`, created: "2026-06-01T10:00:00.101Z"},
		{id: "c06-frac-11-bad", kind: "turn", chat: sql.NullString{String: chatID, Valid: true}, payload: `null`, created: "2026-06-01T10:00:00.11Z"},
		{id: "c07-valid-after-bad", kind: "exec", payload: `{"script":"clean","timeoutSec":7}`, created: "2026-06-01T10:00:00.12Z"},
		{id: "c08-tail-bad", kind: "turn", chat: sql.NullString{String: chatID, Valid: true}, payload: ``, created: "2026-06-01T10:00:00.13Z"},
	}
	for _, r := range rows {
		if _, err := st.DB().ExecContext(t.Context(),
			`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, chat_session_id, status, prompt, kind, payload, created_at)
			 VALUES (?, ?, ?, ?, ?, 'queued', 'p', ?, ?, ?)`,
			r.id, ownerID, f.agentID, f.runtimeID, r.chat, r.kind, r.payload, r.created); err != nil {
			t.Fatal(err)
		}
	}

	// Claim first three valid execs in deterministic trimmed-key order.
	wantOrder := []string{"c01-whole", "c02-frac-no-z", "c03-frac-z-tie"}
	for _, want := range wantOrder {
		ct, q, err := st.ClaimTaskWithQuarantine(t.Context(), ownerID, f.runtimeID)
		if err != nil {
			t.Fatalf("claim %s: %v", want, err)
		}
		if len(q) != 0 || ct == nil || ct.ID != want {
			t.Fatalf("want %s with 0 quarantines, got ct=%+v q=%+v", want, ct, q)
		}
		if _, err := st.CompleteTask(t.Context(), ownerID, ct.ID, "ok", "", ""); err != nil {
			t.Fatal(err)
		}
	}

	// Next claim skips unlinked precheck c04, quarantines c05 and c06, and claims c07 cleanly
	// without partial decode leakage from c05 (timeoutSec=99 must NOT leak into c07).
	ct, q, err := st.ClaimTaskWithQuarantine(t.Context(), ownerID, f.runtimeID)
	if err != nil {
		t.Fatalf("claim c07: %v", err)
	}
	if ct == nil || ct.ID != "c07-valid-after-bad" || ct.Script != "clean" || ct.TimeoutSec != 7 {
		t.Fatalf("unexpected claimed task for c07: %+v", ct)
	}
	if len(q) != 2 || q[0].TaskID != "c05-frac-101" || q[1].TaskID != "c06-frac-11-bad" {
		t.Fatalf("expected c05 and c06 quarantined, got %+v", q)
	}

	// Unlinked valid-JSON precheck c04 remains queued (skipped, not quarantined).
	var c04Status string
	if err := st.DB().QueryRowContext(t.Context(), `SELECT status FROM agent_tasks WHERE id = 'c04-unlinked-pre'`).Scan(&c04Status); err != nil {
		t.Fatal(err)
	}
	if c04Status != "queued" {
		t.Fatalf("unlinked valid precheck must remain queued, got %q", c04Status)
	}

	// Next claim hits only c08-tail-bad (quarantine-only commit) and returns nil task + 1 quarantine.
	ctTail, qTail, err := st.ClaimTaskWithQuarantine(t.Context(), ownerID, f.runtimeID)
	if err != nil {
		t.Fatalf("claim tail: %v", err)
	}
	if ctTail != nil || len(qTail) != 1 || qTail[0].TaskID != "c08-tail-bad" {
		t.Fatalf("expected quarantine-only commit for c08-tail-bad, got ct=%+v q=%+v", ctTail, qTail)
	}

	// Verify all three quarantined chat turns recorded assistant failure messages,
	// matching failure_reason, completed_at, and chat_sessions.unread_since.
	for _, badID := range []string{"c05-frac-101", "c06-frac-11-bad", "c08-tail-bad"} {
		var taskStatus, taskReason string
		var completedAt sql.NullString
		if err := st.DB().QueryRowContext(t.Context(),
			`SELECT status, failure_reason, completed_at FROM agent_tasks WHERE id = ?`, badID).Scan(&taskStatus, &taskReason, &completedAt); err != nil {
			t.Fatal(err)
		}
		if taskStatus != "failed" || !completedAt.Valid || !strings.Contains(taskReason, "malformed job payload") {
			t.Fatalf("task %s unexpected quarantine row: status=%q reason=%q completed=%v", badID, taskStatus, taskReason, completedAt)
		}
		var msgReason string
		if err := st.DB().QueryRowContext(t.Context(),
			`SELECT failure_reason FROM chat_messages WHERE chat_session_id = ? AND task_id = ? AND role = 'assistant'`,
			chatID, badID).Scan(&msgReason); err != nil {
			t.Fatalf("assistant failure message missing for %s: %v", badID, err)
		}
		if msgReason != taskReason {
			t.Fatalf("assistant message failure_reason mismatch for %s: got %q want %q", badID, msgReason, taskReason)
		}
	}
	var unreadSince sql.NullString
	if err := st.DB().QueryRowContext(t.Context(), `SELECT unread_since FROM chat_sessions WHERE id = ?`, chatID).Scan(&unreadSince); err != nil {
		t.Fatal(err)
	}
	if !unreadSince.Valid || unreadSince.String == "" {
		t.Fatalf("expected chat_sessions.unread_since set after chat turn quarantine, got %v", unreadSince)
	}
}
