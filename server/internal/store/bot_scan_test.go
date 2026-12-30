package store

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
)

func setupBotScanStoreFixture(t *testing.T) (*Store, string, string, string, string) {
	t.Helper()
	s := openStore(t)
	ctx := context.Background()
	user, team, err := s.RegisterUser(ctx, "scan@example.com", "Owner", "hash", "Core")
	if err != nil {
		t.Fatal(err)
	}
	rts, err := s.RegisterRuntimes(ctx, user.ID, "dmn-scan", "Workstation", []models.RuntimeRegister{{Provider: "custom", Version: "1"}})
	if err != nil || len(rts) != 1 {
		t.Fatalf("register runtimes: %+v %v", rts, err)
	}
	agents, err := s.ListAgents(ctx, team.ID, user.ID, false, false)
	if err != nil || len(agents) != 1 {
		t.Fatalf("list agents: %+v %v", agents, err)
	}
	proj, err := s.CreateProject(ctx, team.ID, ProjectInput{Key: "SCN", Name: "Scanner", CreatedBy: user.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateProject(ctx, team.ID, proj.ID, map[string]any{"bot_agent_id": agents[0].ID}); err != nil {
		t.Fatal(err)
	}
	return s, user.ID, agents[0].ID, rts[0].ID, proj.ID
}

func TestJobBotProjectScopesActiveInteractiveBotTurns(t *testing.T) {
	s, userID, agentID, _, projectID := setupBotScanStoreFixture(t)
	ctx := context.Background()

	chat, err := s.CreateBotChat(ctx, projectID, "Release triage", "none", userID)
	if err != nil {
		t.Fatal(err)
	}

	var homeJobID, topicJobID, scanJobID, ownerJobID, doneJobID string
	if err := s.BotTx(ctx, func(tx engine.BotTx) error {
		var e error
		homeJobID, e = tx.EnqueueBot(ctx, engine.BotJobSpec{
			ProjectID: projectID, AgentID: agentID, Prompt: "home turn", Token: "tok-home",
		})
		if e != nil {
			return e
		}
		topicJobID, e = tx.EnqueueBot(ctx, engine.BotJobSpec{
			ProjectID: projectID, ChatID: chat.ID, AgentID: agentID, Prompt: "topic turn", Token: "tok-topic",
		})
		if e != nil {
			return e
		}
		scanJobID, e = tx.EnqueueBot(ctx, engine.BotJobSpec{
			ProjectID: projectID, Role: engine.BotScanRole, AgentID: agentID, Prompt: "scan", ReadOnly: true, ScanMode: "delegate", Token: "tok-scan",
		})
		if e != nil {
			return e
		}
		ownerJobID, e = tx.EnqueueBot(ctx, engine.BotJobSpec{
			ProjectID: projectID, Role: engine.OwnerRole, AgentID: agentID, Prompt: "owner", Token: "tok-owner",
		})
		if e != nil {
			return e
		}
		doneJobID, e = tx.EnqueueBot(ctx, engine.BotJobSpec{
			ProjectID: projectID, ChatID: chat.ID, AgentID: agentID, Prompt: "done turn", Token: "tok-done",
		})
		return e
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE agent_tasks SET status = 'running' WHERE id = ?`, topicJobID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE agent_tasks SET status = 'completed' WHERE id = ?`, doneJobID); err != nil {
		t.Fatal(err)
	}

	gotProject, gotChat, err := s.JobBotProject(ctx, userID, homeJobID)
	if err != nil || gotProject != projectID || gotChat != "" {
		t.Fatalf("home job: got (%q, %q, %v), want (%q, %q, nil)", gotProject, gotChat, err, projectID, "")
	}
	gotProject, gotChat, err = s.JobBotProject(ctx, userID, topicJobID)
	if err != nil || gotProject != projectID || gotChat != chat.ID {
		t.Fatalf("topic job: got (%q, %q, %v), want (%q, %q, nil)", gotProject, gotChat, err, projectID, chat.ID)
	}
	for _, tc := range []struct {
		name string
		id   string
	}{
		{"bot_scan", scanJobID},
		{"owner", ownerJobID},
		{"completed", doneJobID},
	} {
		pid, cid, err := s.JobBotProject(ctx, userID, tc.id)
		if err != nil || pid != "" || cid != "" {
			t.Fatalf("%s job: got (%q, %q, %v), want empty", tc.name, pid, cid, err)
		}
	}
	if _, _, err := s.JobBotProject(ctx, "other-user", homeJobID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other user: got %v, want ErrNotFound", err)
	}
}

func TestSweepOrphanBotScansHandlesOfflineRuntimeMissingRuntimeAndTTL(t *testing.T) {
	s, userID, agentID, runtimeID, projectID := setupBotScanStoreFixture(t)
	ctx := context.Background()

	// Seed interactive bot state and a topic chat to verify the sweeper never touches them.
	chat, err := s.CreateBotChat(ctx, projectID, "Keep intact", "none", userID)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.BotTx(ctx, func(tx engine.BotTx) error {
		if err := tx.SaveBotState(ctx, projectID, &engine.BotState{Streak: 4, JobID: "live-home-job"}); err != nil {
			return err
		}
		return tx.SaveBotStateForChat(ctx, projectID, chat.ID, &engine.BotState{Streak: 2, JobID: "live-topic-job"})
	}); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC().Truncate(time.Second)
	enqueueScan := func(status string, createdAt time.Time, rtID string) string {
		t.Helper()
		id := newID()
		payload, _ := json.Marshal(jobPayload{ReadOnly: true, ScanMode: "delegate"})
		_, err := s.db.ExecContext(ctx,
			`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, project_id, role, token, payload, created_at)
			 VALUES (?, ?, ?, ?, ?, 'scan', 'turn', ?, ?, ?, ?, ?)`,
			id, userID, agentID, rtID, status, projectID, engine.BotScanRole, "tok-"+id, string(payload), createdAt.Format(rfc3339))
		if err != nil {
			t.Fatal(err)
		}
		return id
	}

	// 1. Dispatched/running scan on an offline runtime -> failed.
	offlineRunningID := enqueueScan("running", now.Add(-2*time.Minute), runtimeID)
	// 2. Queued scan within TTL on an offline runtime -> stays queued.
	recentQueuedID := enqueueScan("queued", now.Add(-5*time.Minute), runtimeID)
	// 3. Queued scan exceeding 30-minute TTL -> failed.
	staleQueuedID := enqueueScan("queued", now.Add(-31*time.Minute), runtimeID)
	// 4. Dispatched scan whose runtime row is missing -> failed.
	if _, err := s.db.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		t.Fatal(err)
	}
	missingRuntimeID := enqueueScan("dispatched", now.Add(-1*time.Minute), "missing-runtime-id")
	if _, err := s.db.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		t.Fatal(err)
	}
	// 5. Running interactive bot job on the same offline runtime -> untouched by bot_scan sweeper.
	interactiveBotID := newID()
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, project_id, role, token, payload, created_at)
		 VALUES (?, ?, ?, ?, 'running', 'chat', 'turn', ?, ?, ?, '{}', ?)`,
		interactiveBotID, userID, agentID, runtimeID, projectID, engine.BotRole, "tok-bot", now.Add(-45*time.Minute).Format(rfc3339)); err != nil {
		t.Fatal(err)
	}

	// Mark runtime offline (past runtimeOnlineWindow).
	if _, err := s.db.ExecContext(ctx, `UPDATE runtimes SET last_seen_at = ? WHERE id = ?`,
		now.Add(-runtimeOnlineWindow-time.Second).Format(rfc3339), runtimeID); err != nil {
		t.Fatal(err)
	}

	swept, err := s.SweepOrphanBotScans(ctx, now)
	if err != nil {
		t.Fatalf("SweepOrphanBotScans: %v", err)
	}
	if swept != 3 {
		t.Fatalf("swept = %d, want 3", swept)
	}

	assertStatus := func(id, wantStatus, wantReason string) {
		t.Helper()
		var status, errText, reason, completed string
		if err := s.db.QueryRowContext(ctx,
			`SELECT status, COALESCE(error, ''), COALESCE(failure_reason, ''), COALESCE(completed_at, '')
			   FROM agent_tasks WHERE id = ?`, id).Scan(&status, &errText, &reason, &completed); err != nil {
			t.Fatalf("query %s: %v", id, err)
		}
		if status != wantStatus {
			t.Fatalf("task %s status = %q, want %q", id, status, wantStatus)
		}
		if wantStatus == "failed" {
			if errText == "" || completed == "" {
				t.Fatalf("task %s missing diagnostic fields: error=%q completed_at=%q", id, errText, completed)
			}
			if wantReason != "" && reason != wantReason {
				t.Fatalf("task %s failure_reason = %q, want %q", id, reason, wantReason)
			}
		}
	}

	assertStatus(offlineRunningID, "failed", "heartbeat_expired")
	assertStatus(missingRuntimeID, "failed", "runtime_missing")
	assertStatus(staleQueuedID, "failed", "scan_ttl_expired")
	assertStatus(recentQueuedID, "queued", "")
	assertStatus(interactiveBotID, "running", "")

	// Interactive bot state and topic chat state must be completely undisturbed.
	homeSt, err := s.GetBotState(ctx, projectID)
	if err != nil || homeSt == nil || homeSt.Streak != 4 || homeSt.JobID != "live-home-job" {
		t.Fatalf("home bot state disturbed: %+v %v", homeSt, err)
	}
	topicSt, err := s.GetBotStateForChat(ctx, projectID, chat.ID)
	if err != nil || topicSt == nil || topicSt.Streak != 2 || topicSt.JobID != "live-topic-job" {
		t.Fatalf("topic bot state disturbed: %+v %v", topicSt, err)
	}

	// Bring runtime online and verify a fresh running scan within TTL is NOT swept,
	// whereas a running scan past TTL IS swept.
	if _, err := s.db.ExecContext(ctx, `UPDATE runtimes SET last_seen_at = ? WHERE id = ?`,
		now.Format(rfc3339), runtimeID); err != nil {
		t.Fatal(err)
	}
	freshRunningID := enqueueScan("running", now.Add(-5*time.Minute), runtimeID)
	ttlRunningID := enqueueScan("running", now.Add(-31*time.Minute), runtimeID)
	swept2, err := s.SweepOrphanBotScans(ctx, now)
	if err != nil {
		t.Fatalf("SweepOrphanBotScans 2: %v", err)
	}
	if swept2 != 1 {
		t.Fatalf("swept2 = %d, want 1", swept2)
	}
	assertStatus(freshRunningID, "running", "")
	assertStatus(ttlRunningID, "failed", "scan_ttl_expired")
}
