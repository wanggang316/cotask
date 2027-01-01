package engine

import (
	"fmt"
	"strings"
	"testing"

	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/workflow"
)

func newDirectHarness(t *testing.T, projectID, state, category, agentID string) *harness {
	t.Helper()
	h := newHarness(t, state)
	h.s.states["backlog"] = "backlog"
	h.s.states["todo"] = "todo"
	h.s.states["in_progress"] = "in_progress"
	h.s.states["done"] = "done"
	h.s.states["canceled"] = "canceled"
	h.s.agents["agentA"] = &Agent{ID: "agentA", Name: "Agent A", DaemonID: "daemon-1", UserID: "user-1"}
	h.s.agents["agentB"] = &Agent{ID: "agentB", Name: "Agent B", DaemonID: "daemon-1", UserID: "user-1"}
	h.s.tasks[taskID] = &Task{
		ID:               taskID,
		Identifier:       "TASK-1",
		Title:            "Fix direct issue",
		Description:      "Handle standalone task directly.",
		State:            state,
		Category:         category,
		ProjectID:        projectID,
		AssigneeAgentID:  agentID,
		DirectAgentArmed: agentID != "",
	}
	return h
}

func TestDirectAgentProjectLessFullLifecycle(t *testing.T) {
	h := newDirectHarness(t, "", "todo", "todo", "agentA")
	h.reconcile()

	// Todo automatically transitions to in_progress and provisions a scratch workspace.
	h.wantState("in_progress")
	wsJob := h.theJob(JobWorkspace)
	if wsJob.Spec.Workspace.Op != "provision" || wsJob.Spec.Workspace.Root != "" || wsJob.Spec.Workspace.URL != "" {
		t.Fatalf("unexpected scratch workspace op: %+v", wsJob.Spec.Workspace)
	}
	h.complete(wsJob, `{"path":"/tmp/ws/scratch/TASK-1","storageKey":"`+wsJob.Spec.Workspace.StorageKey+`"}`)

	// Turn 1 starts on Agent A.
	turn1 := h.workJob()
	if turn1.Spec.AgentID != "agentA" {
		t.Fatalf("turn1 agent = %q, want agentA", turn1.Spec.AgentID)
	}
	if !strings.Contains(turn1.Spec.Prompt, "TASK-1") || !strings.Contains(turn1.Spec.Prompt, "Handle standalone task directly.") {
		t.Fatalf("turn1 prompt did not render task details:\n%s", turn1.Spec.Prompt)
	}

	// Deliver done -> run completes and parks.
	h.deliver(turn1, workflow.VerdictDone, "Implemented initial fix.")
	if h.run() != nil {
		t.Fatalf("expected completed run to finish, got %+v", h.run())
	}
	tc, err := h.s.Context(h.ctx, taskID)
	if err != nil || tc == nil || tc.ParkedState != "in_progress" {
		t.Fatalf("expected parked in in_progress, got %+v %v", tc, err)
	}

	// Reconciling again without a new user message does NOT loop.
	h.reconcile()
	if len(h.queued()) != 0 {
		t.Fatalf("expected no queued job while parked with no new user message")
	}

	// User posts a follow-up message -> resumes Agent A with its SessionID.
	if err := h.e.PostMessageBy(h.ctx, taskID, Person("user-1"), "Please also handle empty input."); err != nil {
		t.Fatal(err)
	}
	turn2 := h.workJob()
	if turn2.Spec.AgentID != "agentA" || turn2.Spec.PriorSessionID != "session-agent_agentA" {
		t.Fatalf("follow-up turn did not resume session: %+v", turn2.Spec)
	}
	if !strings.Contains(turn2.Spec.Prompt, "TASK-1") || !strings.Contains(turn2.Spec.Prompt, "Please also handle empty input.") {
		t.Fatalf("follow-up prompt missing task id or user message:\n%s", turn2.Spec.Prompt)
	}

	// Agent A delivers blocked -> enters attention.
	h.deliver(turn2, workflow.VerdictBlocked, "Need API token format.")
	h.wantAttention(AttentionStep)

	// Reconciling without a new user message stays in attention.
	h.reconcile()
	h.wantAttention(AttentionStep)

	// User replies -> clears attention and resumes Agent A's session.
	if err := h.e.PostMessageBy(h.ctx, taskID, Person("user-1"), "Use bearer token format."); err != nil {
		t.Fatal(err)
	}
	turn3 := h.workJob()
	if turn3.Spec.AgentID != "agentA" || turn3.Spec.PriorSessionID != "session-agent_agentA" {
		t.Fatalf("attention resume turn = %+v", turn3.Spec)
	}
	if !strings.Contains(turn3.Spec.Prompt, "Use bearer token format.") {
		t.Fatalf("attention resume prompt missing user reply:\n%s", turn3.Spec.Prompt)
	}

	// Reassign Agent A -> Agent B -> cancels A and starts B.
	h.task().AssigneeAgentID = "agentB"
	h.reconcile()
	if h.s.jobs[turn3.ID].Status != JobCancelled {
		t.Fatalf("Agent A job should be cancelled on reassignment, got %s", h.s.jobs[turn3.ID].Status)
	}
	turnB := h.workJob()
	if turnB.Spec.AgentID != "agentB" {
		t.Fatalf("expected Agent B turn, got %+v", turnB.Spec)
	}

	// Unassign -> cancels Agent B's active run.
	h.task().AssigneeAgentID = ""
	h.reconcile()
	if h.s.jobs[turnB.ID].Status != JobCancelled {
		t.Fatalf("Agent B job should be cancelled on unassign, got %s", h.s.jobs[turnB.ID].Status)
	}
	if h.run() != nil {
		t.Fatalf("expected no active run after unassign, got %+v", h.run())
	}

	// Re-assign Agent B, start turn, then move to backlog -> cancels active run.
	h.task().AssigneeAgentID = "agentB"
	h.task().DirectAgentArmed = true
	h.reconcile()
	turnB2 := h.workJob()
	h.task().State, h.task().Category = "backlog", "backlog"
	h.reconcile()
	if h.s.jobs[turnB2.ID].Status != JobCancelled {
		t.Fatalf("job should be cancelled on move to backlog, got %s", h.s.jobs[turnB2.ID].Status)
	}

	// Move to done (even after unassigning agent) -> direct:cleanup runs and cleans workspace.
	h.task().AssigneeAgentID = ""
	h.task().DirectAgentArmed = false
	h.task().State, h.task().Category = "done", "done"
	h.reconcile()
	cleanup := h.theJob(JobWorkspace)
	if cleanup.Spec.Workspace.Op != "cleanup" || cleanup.Spec.Workspace.Path != "/tmp/ws/scratch/TASK-1" {
		t.Fatalf("unexpected cleanup op: %+v", cleanup.Spec.Workspace)
	}
	if _, ok := h.s.contexts[taskID]; !ok {
		t.Fatal("task context should persist until cleanup job completes")
	}
	cleanup.Status = JobCompleted
	cleanup.Output = `{}`
	h.reconcile()
	if _, ok := h.s.contexts[taskID]; ok {
		t.Fatal("task context should be deleted after cleanup completes")
	}
}

func TestDirectAgentLightweightProjectCustomLocalizedStates(t *testing.T) {
	h := newDirectHarness(t, "proj-lite", "待办", "todo", "agentA")
	h.s.states["待办"] = "todo"
	h.s.states["进行中"] = "in_progress"
	h.s.states["已完成"] = "done"
	h.s.table = []workflow.Row{
		{StateID: "s1", State: "待办", Category: "todo"},
		{StateID: "s2", State: "进行中", Category: "in_progress"},
		{StateID: "s3", State: "已完成", Category: "done"},
	}

	h.reconcile()
	// Transitions using actual localized state name ("进行中"), not hardcoded "In Progress".
	if got := h.task().State; got != "进行中" {
		t.Fatalf("state = %q, want 进行中", got)
	}
	wsJob := h.theJob(JobWorkspace)
	h.complete(wsJob, `{"path":"/tmp/ws/lite/TASK-1","storageKey":"`+wsJob.Spec.Workspace.StorageKey+`"}`)
	turn := h.workJob()
	if turn.Spec.AgentID != "agentA" {
		t.Fatalf("expected agentA turn, got %+v", turn.Spec)
	}

	// Moving to localized terminal state cleans up workspace.
	h.task().State, h.task().Category = "已完成", "done"
	h.reconcile()
	cleanup := h.theJob(JobWorkspace)
	if cleanup.Spec.Workspace.Op != "cleanup" {
		t.Fatalf("expected cleanup job, got %+v", cleanup.Spec.Workspace)
	}
}

func TestDirectAgentDoesNotHijackProjectWithWorkflowOrHandlers(t *testing.T) {
	// Project with state-table handlers: a human gate state ("Gate") must NOT be hijacked by direct:.
	h := newTableHarness(t, "Reviewed", "")
	// Make Reviewed a human gate (no handler) while other states have handlers.
	for i := range h.s.table {
		if h.s.table[i].State == "Reviewed" {
			h.s.table[i].Handler = workflow.HandlerNone
			h.s.table[i].Category = "in_progress"
		}
	}
	h.task().AssigneeAgentID = "coder"
	h.reconcile()
	if h.run() != nil || len(h.queued()) != 0 {
		t.Fatalf("project with state-table handlers must not be hijacked by direct:, run=%+v queued=%d", h.run(), len(h.queued()))
	}
}

func TestOwnerWakeOnMergedPRPolicyMatrix(t *testing.T) {
	bTrue, bFalse := true, false
	cases := []struct {
		name       string
		projPolicy string
		close      *bool
		taskCat    string
		wantWake   bool
	}{
		{"done + inherit + open (multi-PR)", models.PRMergePolicyDone, nil, "in_progress", true},
		{"done + true + open (multi-PR)", models.PRMergePolicyDone, &bTrue, "in_progress", true},
		{"done + false + open", models.PRMergePolicyDone, &bFalse, "in_progress", false},
		{"wake_owner + inherit + open", models.PRMergePolicyWakeOwner, nil, "in_progress", true},
		{"wake_owner + true + open (multi-PR)", models.PRMergePolicyWakeOwner, &bTrue, "in_progress", true},
		{"wake_owner + false + open", models.PRMergePolicyWakeOwner, &bFalse, "in_progress", true},
		{"none + inherit + open", models.PRMergePolicyNone, nil, "in_progress", false},
		{"none + true + open (multi-PR)", models.PRMergePolicyNone, &bTrue, "in_progress", true},
		{"none + false + open", models.PRMergePolicyNone, &bFalse, "in_progress", false},
		{"done + inherit + already done", models.PRMergePolicyDone, nil, "done", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newTableHarness(t, "In Progress", "boss")
			h.task().ProjectPRMergePolicy = tc.projPolicy
			h.task().CloseOnMerge = tc.close
			h.task().Category = tc.taskCat
			if tc.taskCat == "done" {
				h.task().State = "Done"
			}
			// Clear state-table handlers so only Owner logic runs.
			h.s.table = nil
			err := h.e.Emit(h.ctx, taskID, Event{
				Type: EventPullRequest,
				Payload: map[string]any{
					"action": "merged",
					"url":    "https://github.com/acme/app/pull/42",
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantWake {
				j := h.ownerJob()
				if !strings.Contains(j.Spec.Prompt, "was merged") {
					t.Fatalf("owner prompt missing merge wake:\n%s", j.Spec.Prompt)
				}
			} else {
				h.noOwnerJob()
			}
		})
	}
}

func TestReviewR1_Batch3_EngineFixes(t *testing.T) {
	t.Run("F8_F13_single_message_no_retry_loop_and_failed_provision_cleanup", func(t *testing.T) {
		h := newDirectHarness(t, "", "todo", "todo", "agentA")

		h.reconcile()
		ws1 := h.theJob(JobWorkspace)
		if ws1.Spec.Workspace.StorageKey == "" || !strings.HasPrefix(ws1.Spec.Workspace.StorageKey, taskID+"-") {
			t.Fatalf("expected task-unique storageKey, got %q", ws1.Spec.Workspace.StorageKey)
		}

		// User posts ONE message while workspace is provisioning.
		if err := h.e.PostMessageBy(h.ctx, taskID, Person("user-1"), "please continue"); err != nil {
			t.Fatal(err)
		}
		// Empty-by message must never trigger auto-resume either.
		if err := h.e.PostMessageBy(h.ctx, taskID, Actor{By: ""}, "anonymous"); err != nil {
			t.Fatal(err)
		}

		// First workspace failure + reconcile -> one auto-retry consumes DirectResumeSeq
		// AND enqueues idempotent cleanup for the failed ws1 storageKey.
		h.failJob(ws1, "clone failed for /Users/secret/repo")
		h.reconcile()
		var ws2, clean1 *fakeJob
		for _, j := range h.queued() {
			if j.Kind == JobWorkspace && j.Spec.Workspace != nil {
				switch j.Spec.Workspace.Op {
				case "provision":
					ws2 = j
				case "cleanup":
					clean1 = j
				}
			}
		}
		if ws2 == nil || clean1 == nil || clean1.Spec.Workspace.StorageKey != ws1.Spec.Workspace.StorageKey {
			t.Fatalf("expected cleanup for ws1 and fresh provision ws2, got clean1=%+v ws2=%+v", clean1, ws2)
		}
		if ws2.Spec.Workspace.StorageKey == ws1.Spec.Workspace.StorageKey {
			t.Fatalf("second provision should get a unique storage key: %q == %q", ws2.Spec.Workspace.StorageKey, ws1.Spec.Workspace.StorageKey)
		}
		clean1.Status = JobCompleted
		clean1.Output = `{}`

		// Second workspace failure + reconciles -> MUST NOT loop again without a strictly newer user message!
		h.failJob(ws2, "clone failed again")
		for i := 0; i < 3; i++ {
			h.reconcile()
			if q := h.queued(); len(q) != 0 {
				t.Fatalf("reconcile %d triggered retry loop: %d queued", i, len(q))
			}
		}
		if r := h.run(); r == nil || r.Status != RunAttention || r.State.Attention.Kind != AttentionFailed {
			t.Fatalf("expected RunAttention/failed, got %+v", r)
		}

		// F13: closing the task after failed provisions still enqueues idempotent cleanup for ws2.
		h.task().State = "done"
		h.task().Category = "done"
		h.reconcile()
		var cleanupKeys []string
		for _, j := range h.queued() {
			if j.Kind == JobWorkspace && j.Spec.Workspace != nil && j.Spec.Workspace.Op == "cleanup" {
				cleanupKeys = append(cleanupKeys, j.Spec.Workspace.StorageKey)
			}
		}
		if len(cleanupKeys) != 1 || cleanupKeys[0] != ws2.Spec.Workspace.StorageKey {
			t.Fatalf("expected cleanup job for failed ws2 (%s), got %v", ws2.Spec.Workspace.StorageKey, cleanupKeys)
		}
	})

	t.Run("F9_reassign_while_parked_and_across_daemons", func(t *testing.T) {
		h := newDirectHarness(t, "", "todo", "todo", "agentA")
		h.s.agents["agentA"] = &Agent{ID: "agentA", Name: "AgentA", DaemonID: "dmn-a", UserID: "u-a", Online: true}
		h.s.agents["agentB"] = &Agent{ID: "agentB", Name: "AgentB", DaemonID: "dmn-b", UserID: "u-b", Online: true}

		h.reconcile()
		wsA := h.theJob(JobWorkspace)
		h.complete(wsA, `{"path":"/tmp/ws-a","storageKey":"`+wsA.Spec.Workspace.StorageKey+`","git":false}`)
		turnA := h.workJob()
		h.deliver(turnA, workflow.VerdictDone, "A finished")

		tc, _ := h.s.Context(h.ctx, taskID)
		if tc == nil || tc.ParkedState != "in_progress" || tc.ParkedWorkflowID != workflow.DirectWorkPrefix+"agentA" {
			t.Fatalf("expected parked on agentA, got %+v", tc)
		}

		// Reassign A -> B while parked AND on a different daemon/user:
		// must unpark, enqueue cleanup on dmn-a, and provision on dmn-b!
		h.task().AssigneeAgentID = "agentB"
		h.reconcile()

		var sawCleanupA, sawProvisionB bool
		for _, j := range h.queued() {
			if j.Kind == JobWorkspace && j.Spec.Workspace != nil {
				if j.Spec.Workspace.Op == "cleanup" && j.Spec.DaemonID == "dmn-a" {
					sawCleanupA = true
				}
				if j.Spec.Workspace.Op == "provision" && j.Spec.DaemonID == "dmn-b" {
					sawProvisionB = true
				}
			}
		}
		if !sawCleanupA || !sawProvisionB {
			t.Fatalf("expected cleanup on dmn-a (%v) and provision on dmn-b (%v); run=%+v", sawCleanupA, sawProvisionB, h.run())
		}
		if r := h.run(); r == nil || r.Status != RunRunning {
			t.Fatalf("expected agentB run running, got %+v", r)
		}
	})

	t.Run("F11_acked_live_steer_not_replayed_while_normal_message_preserved", func(t *testing.T) {
		h := newDirectHarness(t, "", "todo", "todo", "agentA")

		h.reconcile()
		ws := h.theJob(JobWorkspace)
		h.complete(ws, `{"path":"/tmp/ws","git":false,"storageKey":"`+ws.Spec.Workspace.StorageKey+`"}`)
		turn1 := h.workJob()

		// Live steer while turn1 is running, then acknowledge it.
		if _, err := h.e.SteerRoom(h.ctx, taskID, Person("user-1"), "live steer note", "", false, false); err != nil {
			t.Fatal(err)
		}
		inputs, err := h.e.RoomSteerInputs(h.ctx, taskID, turn1.ID)
		if err != nil || len(inputs) != 1 {
			t.Fatalf("RoomSteerInputs = %+v %v", inputs, err)
		}
		if err := h.e.AcceptRoomSteerInputs(h.ctx, taskID, turn1.ID, []int64{inputs[0].Seq}); err != nil {
			t.Fatal(err)
		}

		// Turn 1 delivers done -> must stay parked with ZERO extra turns queued!
		h.deliver(turn1, workflow.VerdictDone, "incorporated steer")
		h.reconcile()
		if q := h.queued(); len(q) != 0 {
			t.Fatalf("acked steer replayed as extra turn: %d queued", len(q))
		}

		// Now user posts an ordinary follow-up message -> resumes turn2,
		// prompt includes the new normal message and does NOT repeat the acked steer!
		if err := h.e.PostMessageBy(h.ctx, taskID, Person("user-1"), "normal follow-up message"); err != nil {
			t.Fatal(err)
		}
		turn2 := h.workJob()
		if !strings.Contains(turn2.Spec.Prompt, "normal follow-up message") {
			t.Fatalf("turn2 missing normal follow-up:\n%s", turn2.Spec.Prompt)
		}
		if strings.Contains(turn2.Spec.Prompt, "live steer note") {
			t.Fatalf("turn2 replayed acked steer:\n%s", turn2.Spec.Prompt)
		}
	})

	t.Run("F5_no_raw_local_path_in_handler_prompt_or_workspace_event", func(t *testing.T) {
		h := newDirectHarness(t, "", "todo", "todo", "agentA")

		h.reconcile()
		ws := h.theJob(JobWorkspace)
		h.complete(ws, `{"path":"/Users/alice/private-primary","branch":"main","base":"main","git":true,"executionMode":"in_place","storageKey":"`+ws.Spec.Workspace.StorageKey+`","manifestPath":"/tmp/ws/.meta/t1-g1/resources.json","resources":[{"id":"r1","kind":"local_directory","name":"primary","path":"/Users/alice/private-primary","executionMode":"in_place","isPrimary":true},{"id":"r2","kind":"local_directory","name":"secret-lib","path":"/Users/alice/private-secondary","executionMode":"in_place","isPrimary":false}]}`)

		turn := h.workJob()
		if strings.Contains(turn.Spec.Prompt, "/Users/alice/private-primary") ||
			strings.Contains(turn.Spec.Prompt, "/Users/alice/private-secondary") ||
			strings.Contains(turn.Spec.Prompt, "/tmp/ws/.meta/t1-g1/resources.json") {
			t.Fatalf("handler prompt leaked raw path:\n%s", turn.Spec.Prompt)
		}
		if !strings.Contains(turn.Spec.Prompt, "$COTASK_PROJECT_RESOURCES") {
			t.Fatalf("handler prompt missing $COTASK_PROJECT_RESOURCES pointer:\n%s", turn.Spec.Prompt)
		}
		for _, ev := range h.s.events[taskID] {
			if ev.Type == EventWorkspace {
				if p, _ := ev.Payload["path"].(string); p != "" {
					t.Fatalf("in_place EventWorkspace leaked raw path %q", p)
				}
			}
		}
	})
}

func TestReviewR2_EngineHardening(t *testing.T) {
	t.Run("R2_1_unarmed_direct_assignment_never_auto_launches", func(t *testing.T) {
		h := newDirectHarness(t, "", "todo", "todo", "agentA")
		h.task().DirectAgentArmed = false
		h.reconcile()
		if h.run() != nil || len(h.queued()) != 0 {
			t.Fatalf("unarmed task must not auto-launch: run=%+v queued=%d", h.run(), len(h.queued()))
		}
	})

	t.Run("R2_4_R2_7_unique_storage_key_across_reopen_legacy_retain_and_cleanup_retry", func(t *testing.T) {
		h := newDirectHarness(t, "", "todo", "todo", "agentA")
		h.reconcile()
		ws1 := h.theJob(JobWorkspace)
		key1 := ws1.Spec.Workspace.StorageKey
		if key1 == "" || ws1.Spec.Workspace.TaskID != taskID {
			t.Fatalf("missing storageKey or taskId: %+v", ws1.Spec.Workspace)
		}
		h.complete(ws1, `{"path":"/tmp/ws/scratch/`+key1+`","storageKey":"`+key1+`"}`)
		_ = h.theJob(JobTurn)

		// Close -> cleanup enqueued, context retained while cleanup fails, retried on reconcile, deleted after completion.
		h.task().State, h.task().Category = "done", "done"
		h.reconcile()
		cl1 := h.theJob(JobWorkspace)
		if cl1.Spec.Workspace.Op != "cleanup" || cl1.Spec.Workspace.StorageKey != key1 {
			t.Fatalf("expected cleanup for %s, got %+v", key1, cl1.Spec.Workspace)
		}
		h.failJob(cl1, "transient daemon error")
		h.reconcile()
		cl2 := h.theJob(JobWorkspace)
		if cl2.ID == cl1.ID || cl2.Spec.Workspace.StorageKey != key1 {
			t.Fatalf("expected retry cleanup job for %s, got %+v", key1, cl2.Spec.Workspace)
		}
		cl2.Status = JobCompleted
		cl2.Output = `{}`
		h.reconcile()
		if h.tc() != nil {
			t.Fatal("context must be deleted after cleanup reaches JobCompleted")
		}

		// Reopen -> must allocate a brand-new StorageKey (never reuse key1).
		h.task().State, h.task().Category = "todo", "todo"
		h.reconcile()
		ws2 := h.theJob(JobWorkspace)
		key2 := ws2.Spec.Workspace.StorageKey
		if key2 == "" || key2 == key1 {
			t.Fatalf("reopened task reused StorageKey: key1=%q key2=%q", key1, key2)
		}

		// Legacy Workspace JSON without StorageKey detaches safely without synthesizing display-name cleanup.
		h2 := newDirectHarness(t, "", "done", "done", "")
		h2.s.contexts[taskID] = `{"daemonId":"daemon-1","userId":"user-1","workspace":{"path":"/tmp/ws/scratch/TASK-1"},"roles":{},"deliveries":{}}`
		h2.reconcile()
		for _, j := range h2.queued() {
			if j.Kind == JobWorkspace {
				t.Fatalf("legacy workspace without StorageKey must not enqueue display-name cleanup: %+v", j.Spec.Workspace)
			}
		}
	})

	t.Run("R2_5_redact_host_paths_across_turn_exec_attention_and_status_detail", func(t *testing.T) {
		h := newDirectHarness(t, "", "todo", "todo", "agentA")
		h.reconcile()
		ws := h.theJob(JobWorkspace)
		h.complete(ws, `{"path":"/Users/alice/private-secret/repo","executionMode":"in_place","git":true,"storageKey":"`+ws.Spec.Workspace.StorageKey+`"}`)
		turn := h.theJob(JobTurn)

		rawErr := "chdir /Users/alice/private-secret/repo: no such file or directory (and /private/var/secret/token)"
		for i := 0; i < 3; i++ {
			h.failJob(turn, rawErr)
			if i < 2 {
				turn = h.theJob(JobTurn)
			}
		}
		if !strings.Contains(h.s.jobs[turn.ID].Error, "/Users/alice/private-secret/repo") {
			t.Fatalf("raw job error should remain on agent_tasks.error: %q", h.s.jobs[turn.ID].Error)
		}
		if strings.Contains(h.tc().StatusDetail, "/Users/alice/private-secret") || strings.Contains(h.tc().StatusDetail, "/private/var/secret") {
			t.Fatalf("StatusDetail leaked host path: %q", h.tc().StatusDetail)
		}
		if r := h.run(); r == nil || r.State.Attention == nil || strings.Contains(r.State.Attention.Reason, "/Users/alice/private-secret") {
			t.Fatalf("Attention.Reason leaked host path: %+v", r)
		}
		for _, ev := range h.s.events[taskID] {
			if ev.Type == EventTurnFinished || ev.Type == EventAttention || ev.Type == EventExec {
				for _, v := range ev.Payload {
					if s, ok := v.(string); ok && (strings.Contains(s, "/Users/alice/private-secret") || strings.Contains(s, "/private/var/secret")) {
						t.Fatalf("room event %s leaked host path: %+v", ev.Type, ev.Payload)
					}
				}
			}
		}
	})

	t.Run("R2_6_reassign_A_to_B_to_A_resets_session_on_new_workspace", func(t *testing.T) {
		h := newDirectHarness(t, "", "todo", "todo", "agentA")
		h.s.agents["agentA"] = &Agent{ID: "agentA", Name: "AgentA", DaemonID: "dmn-a", UserID: "u-a", Online: true}
		h.s.agents["agentB"] = &Agent{ID: "agentB", Name: "AgentB", DaemonID: "dmn-b", UserID: "u-b", Online: true}

		h.reconcile()
		wsA1 := h.theJob(JobWorkspace)
		h.complete(wsA1, `{"path":"/tmp/ws/a1","storageKey":"`+wsA1.Spec.Workspace.StorageKey+`"}`)
		tA1 := h.theJob(JobTurn)
		h.s.jobs[tA1.ID].SessionID = "sess-a1"
		h.deliver(tA1, "done", "First pass by A")

		h.task().AssigneeAgentID = "agentB"
		h.reconcile()
		var wsB *fakeJob
		for _, j := range h.queued() {
			if j.Kind == JobWorkspace && j.Spec.Workspace != nil {
				switch j.Spec.Workspace.Op {
				case "cleanup":
					j.Status = JobCompleted
					j.Output = `{}`
				case "provision":
					wsB = j
				}
			}
		}
		if wsB == nil {
			t.Fatal("expected provision on B")
		}
		h.complete(wsB, `{"path":"/tmp/ws/b1","storageKey":"`+wsB.Spec.Workspace.StorageKey+`"}`)
		tB := h.theJob(JobTurn)
		h.s.jobs[tB.ID].SessionID = "sess-b1"
		h.deliver(tB, "done", "Second pass by B")

		h.task().AssigneeAgentID = "agentA"
		h.reconcile()
		var wsA2 *fakeJob
		for _, j := range h.queued() {
			if j.Kind == JobWorkspace && j.Spec.Workspace != nil {
				switch j.Spec.Workspace.Op {
				case "cleanup":
					j.Status = JobCompleted
					j.Output = `{}`
				case "provision":
					wsA2 = j
				}
			}
		}
		if wsA2 == nil || wsA2.Spec.Workspace.StorageKey == wsA1.Spec.Workspace.StorageKey {
			t.Fatalf("expected fresh provision on A, got %+v", wsA2)
		}
		h.complete(wsA2, `{"path":"/tmp/ws/a2","storageKey":"`+wsA2.Spec.Workspace.StorageKey+`"}`)
		tA2 := h.theJob(JobTurn)
		if tA2.Spec.PriorSessionID != "" {
			t.Fatalf("A -> B -> A must reset A session on new workspace, got PriorSessionID=%q", tA2.Spec.PriorSessionID)
		}
	})

	t.Run("R2_8_acked_steer_survives_interrupt_and_unacked_steer_falls_back_on_done", func(t *testing.T) {
		h := newDirectHarness(t, "", "todo", "todo", "agentA")
		h.reconcile()
		ws := h.theJob(JobWorkspace)
		h.complete(ws, `{"path":"/tmp/ws/scratch/s1","storageKey":"`+ws.Spec.Workspace.StorageKey+`"}`)
		turn1 := h.theJob(JobTurn)

		if _, err := h.e.SteerRoom(h.ctx, taskID, Person("user-1"), "acked-steer-before-interrupt", "", false, false); err != nil {
			t.Fatal(err)
		}
		inputs, err := h.e.RoomSteerInputs(h.ctx, taskID, turn1.ID)
		if err != nil || len(inputs) != 1 {
			t.Fatalf("RoomSteerInputs = %+v, err=%v", inputs, err)
		}
		if err := h.e.AcceptRoomSteerInputs(h.ctx, taskID, turn1.ID, []int64{inputs[0].Seq}); err != nil {
			t.Fatal(err)
		}
		mode, err := h.e.SteerRoom(h.ctx, taskID, Person("user-1"), "interrupt-correction", "", true, false)
		if err != nil || mode != "interrupted" {
			t.Fatalf("SteerRoom interrupt = %q, err=%v", mode, err)
		}
		turn2 := h.theJob(JobTurn)
		if strings.Contains(turn2.Spec.Prompt, "acked-steer-before-interrupt") {
			t.Fatalf("acked steer was replayed after interrupt:\n%s", turn2.Spec.Prompt)
		}
		if !strings.Contains(turn2.Spec.Prompt, "interrupt-correction") {
			t.Fatalf("interrupt message missing from restarted turn:\n%s", turn2.Spec.Prompt)
		}

		// Unacked steer left when turn delivers done falls back to unread delivery and wakes once.
		if _, err := h.e.SteerRoom(h.ctx, taskID, Person("user-1"), "unacked-steer-on-done", "", false, false); err != nil {
			t.Fatal(err)
		}
		h.deliver(turn2, "done", "Finished turn 2 before seeing steer.")
		turn3 := h.theJob(JobTurn)
		if !strings.Contains(turn3.Spec.Prompt, "unacked-steer-on-done") {
			t.Fatalf("unacked steer should fall back to unread delivery:\n%s", turn3.Spec.Prompt)
		}
		h.deliver(turn3, "done", "Handled follow-up.")
		if q := h.queued(); len(q) != 0 {
			t.Fatalf("expected parked with 0 queued jobs after handling unacked steer once, got %d", len(q))
		}
	})
}

func TestR3PathsAndStrictStorageKey(t *testing.T) {
	t.Run("R3_4_hide_workspace_path_all_modes_and_harden_recursive_redaction", func(t *testing.T) {
		// Worktree mode must also emit path:"" in EventWorkspace.
		h := newDirectHarness(t, "proj-1", "todo", "todo", "agentA")
		h.s.localPaths = []string{"/custom/secret/secondary dir"}
		h.reconcile()
		ws := h.theJob(JobWorkspace)
		h.complete(ws, `{"path":"/Users/alice/workspaces/task","branch":"cotask/task-1","base":"main","git":true,"executionMode":"worktree","storageKey":"`+ws.Spec.Workspace.StorageKey+`"}`)
		for _, ev := range h.s.events[taskID] {
			if ev.Type == EventWorkspace {
				if p, _ := ev.Payload["path"].(string); p != "" {
					t.Fatalf("worktree EventWorkspace leaked host path %q", p)
				}
			}
		}

		// RedactHostPaths covers custom roots, spaced paths, pre-provision localPaths,
		// and preserves URLs and git refs.
		sample := "stat /data/local/team: no such file; chdir /Users/Full Name/private: missing; " +
			"/Users/Full Name/private /custom/secret/secondary dir C:\\Users\\dev\\repo " +
			"https://github.com/org/repo origin/main cotask/eng-1"
		got := RedactHostPaths(sample, nil, "/custom/secret/secondary dir")
		for _, leaked := range []string{"/data/local/team", "Full Name", "Name/private", "/custom/secret", `C:\Users\dev\repo`} {
			if strings.Contains(got, leaked) {
				t.Fatalf("RedactHostPaths leaked %q in %q", leaked, got)
			}
		}
		for _, keep := range []string{"https://github.com/org/repo", "origin/main", "cotask/eng-1"} {
			if !strings.Contains(got, keep) {
				t.Fatalf("RedactHostPaths stripped safe token %q from %q", keep, got)
			}
		}

		// RedactSharedValue sanitizes nested maps/slices (e.g. EventExec detail).
		nested := RedactSharedValue(map[string]any{
			"err":   "stat /data/local/team: no such file",
			"items": []any{"/Users/Full Name/private", "https://github.com/org/repo"},
		}, nil).(map[string]any)
		if strings.Contains(nested["err"].(string), "/data/local/team") {
			t.Fatalf("nested map err leaked path: %+v", nested)
		}
		items := nested["items"].([]any)
		if strings.Contains(items[0].(string), "Name/private") || items[1].(string) != "https://github.com/org/repo" {
			t.Fatalf("nested slice sanitization unexpected: %+v", items)
		}

		// Pre-provision workspace failure with custom root path is redacted in Attention.Reason.
		h2 := newDirectHarness(t, "proj-1", "todo", "todo", "agentA")
		h2.s.localPaths = []string{"/data/local/team"}
		h2.reconcile()
		ws2 := h2.theJob(JobWorkspace)
		h2.failJob(ws2, "stat /data/local/team: no such file")
		if r := h2.run(); r == nil || r.State.Attention == nil || strings.Contains(r.State.Attention.Reason, "/data/local/team") {
			t.Fatalf("pre-provision Attention.Reason leaked path: %+v", r)
		}
	})

	t.Run("R3_3_pollWorkspace_rejects_missing_or_mismatched_storageKey", func(t *testing.T) {
		for _, badOutput := range []string{
			`{"path":"/tmp/ws/no-key"}`,
			`{"path":"/tmp/ws/wrong-key","storageKey":"wrong-key"}`,
		} {
			h := newDirectHarness(t, "", "todo", "todo", "agentA")
			h.reconcile()
			ws := h.theJob(JobWorkspace)
			h.complete(ws, badOutput)
			r := h.run()
			if r == nil || r.Status != RunAttention || r.State.Attention == nil || !strings.Contains(r.State.Attention.Reason, "storage key") {
				t.Fatalf("expected AttentionFailed for %s, got run=%+v", badOutput, r)
			}
			if h.tc().Workspace != nil {
				t.Fatalf("unverified workspace must not be adopted for %s", badOutput)
			}
		}
	})
}

func TestR4RedactionAndSafeCategories(t *testing.T) {
	cases := []struct {
		name  string
		in    string
		extra []string
		want  string
	}{
		{
			name: "unquoted_spaced_unix_path",
			in:   "unable to prepare /custom/Full Name/private/file",
			want: "unable to prepare <local-path>",
		},
		{
			name: "unquoted_spaced_windows_path",
			in:   `failed at C:\Full Name\private`,
			want: "failed at <local-path>",
		},
		{
			name:  "known_prefix_consumes_full_continuation",
			in:    "stat /data/team/private/file: failed",
			extra: []string{"/data/team"},
			want:  "stat <local-path>: failed",
		},
		{
			name: "preserves_urls_and_git_refs",
			in:   "https://host/org/repo origin/main cotask/eng-1",
			want: "https://host/org/repo origin/main cotask/eng-1",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RedactHostPaths(tc.in, nil, tc.extra...); got != tc.want {
				t.Fatalf("RedactHostPaths(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}

	// Typed Go slices/maps must be normalized into JSON values and redacted cleanly.
	typed := map[string]any{
		"a": []map[string]string{{"path": "/custom/team"}},
		"b": map[string][]string{"dirs": {"/foo/bar", "https://host/org/repo"}},
	}
	clean := RedactSharedValue(typed, nil).(map[string]any)
	aSlice := clean["a"].([]any)
	aMap := aSlice[0].(map[string]any)
	if aMap["path"] != "<local-path>" {
		t.Fatalf("typed []map[string]string not redacted: %+v", clean)
	}
	bDirs := clean["b"].(map[string]any)["dirs"].([]any)
	if bDirs[0] != "<local-path>" || bDirs[1] != "https://host/org/repo" {
		t.Fatalf("typed map[string][]string not redacted cleanly: %+v", clean)
	}

	// Persisted Attention.Reason, room events, and StatusDetail must publish safe
	// categories without any fragment of spaced host paths.
	h := newDirectHarness(t, "proj-1", "todo", "todo", "agentA")
	h.reconcile()
	ws := h.theJob(JobWorkspace)
	h.failJob(ws, "unable to prepare /custom/Full Name/private/file")
	r := h.run()
	if r == nil || r.State.Attention == nil {
		t.Fatalf("expected attention after workspace failure, got %+v", r)
	}
	for _, forbidden := range []string{"/custom", "Full", "Name", "private", "file"} {
		if strings.Contains(r.State.Attention.Reason, forbidden) {
			t.Fatalf("Attention.Reason leaked %q: %q", forbidden, r.State.Attention.Reason)
		}
		if strings.Contains(h.tc().StatusDetail, forbidden) {
			t.Fatalf("StatusDetail leaked %q: %q", forbidden, h.tc().StatusDetail)
		}
	}
	for _, ev := range h.s.events[taskID] {
		if ev.Type == EventAttention {
			if reason, _ := ev.Payload["reason"].(string); strings.Contains(reason, "Name") || strings.Contains(reason, "/custom") {
				t.Fatalf("EventAttention leaked path fragment: %+v", ev.Payload)
			}
		}
	}
	// Raw daemon diagnostic stays owner-only on the job record.
	if !strings.Contains(h.s.jobs[ws.ID].Error, "/custom/Full Name/private/file") {
		t.Fatalf("expected raw error preserved on job record, got %q", h.s.jobs[ws.ID].Error)
	}
}

func TestR5Shared(t *testing.T) {
	// 1. Ordinary failed turns publish constant allowlisted categories only,
	// never echoing raw host paths regardless of brackets, Unicode, or UNC format.
	rawFailures := []string{
		"failed [/custom/Full Name/private/file]",
		"error: /项目/密钥/目录",
		`failed \\server\Private Team\repo`,
	}
	for _, rawErr := range rawFailures {
		h := newDirectHarness(t, "proj-1", "todo", "todo", "agentA")
		h.s.localPaths = []string{"/data/team"}
		h.reconcile()
		ws := h.theJob(JobWorkspace)
		h.complete(ws, `{"path":"/tmp/ws","storageKey":"`+ws.Spec.Workspace.StorageKey+`","executionMode":"worktree","git":true}`)
		turn := h.theJob(JobTurn)
		h.failJob(turn, rawErr)

		var foundEvent bool
		for _, ev := range h.s.events[taskID] {
			if ev.Type != EventTurnFinished {
				continue
			}
			foundEvent = true
			reason, _ := ev.Payload["reason"].(string)
			if reason != "the agent turn failed" {
				t.Fatalf("raw %q: EventTurnFinished.reason = %q, want constant category", rawErr, reason)
			}
			for _, bad := range []string{"/custom", "Full", "Name", "项目", "密钥", "server", "Private"} {
				if strings.Contains(reason, bad) {
					t.Fatalf("EventTurnFinished.reason leaked %q: %q", bad, reason)
				}
			}
		}
		if !foundEvent {
			t.Fatalf("expected EventTurnFinished for %q", rawErr)
		}
	}

	// 2. RedactHostPaths handles brackets, Unicode, UNC, and multi-word spaced
	// known-prefix continuations while keeping URLs and bare git refs intact.
	cases := []struct {
		in    string
		extra []string
		want  string
	}{
		{in: "failed [/custom/Full Name/private/file]", want: "failed [<local-path>]"},
		{in: "error: /项目/密钥/目录", want: "error: <local-path>"},
		{in: `failed \\server\Private Team\repo`, want: "failed <local-path>"},
		{in: "failed /data/team/Full Middle Name/private/file", extra: []string{"/data/team"}, want: "failed <local-path>"},
		{in: "https://host/org/repo origin/main cotask/eng-1", want: "https://host/org/repo origin/main cotask/eng-1"},
	}
	for _, tc := range cases {
		if got := RedactHostPaths(tc.in, nil, tc.extra...); got != tc.want {
			t.Fatalf("RedactHostPaths(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// 3. RedactSharedValue sanitizes BOTH map keys and values across typed maps.
	typed := map[string][]string{
		"/data/team/secret": {"failed [/custom/Full Name/private/file]", "https://host/org/repo"},
		"/other/secret/key": {"error: /项目/密钥/目录"},
	}
	clean := RedactSharedValue(typed, nil, "/data/team").(map[string]any)
	for k, v := range clean {
		if strings.Contains(k, "/data/team") || strings.Contains(k, "/other/secret") {
			t.Fatalf("map key was not sanitized: %q", k)
		}
		rawVal := fmt.Sprint(v)
		for _, bad := range []string{"/custom", "Full", "Name", "项目", "密钥"} {
			if strings.Contains(rawVal, bad) {
				t.Fatalf("map value leaked %q: %v", bad, v)
			}
		}
	}
	if len(clean) != 2 {
		t.Fatalf("expected deterministic disambiguation of colliding sanitized keys, got %+v", clean)
	}
}

func TestR6ExecAndRedact(t *testing.T) {
	// 1. Direct RedactHostPaths & RedactSharedValue on internal brackets, trailing
	// spaced filenames, Unicode, and UNC paths.
	pathCases := []struct {
		in   string
		want string
	}{
		{in: "/data/team/Client [Secret]/private/file", want: "<local-path>"},
		{in: "/data/team/Private Final Report.pdf", want: "<local-path>"},
		{in: "/项目/目录/内部  报表.xlsx", want: "<local-path>"},
		{in: `\\server\Private Team\Quarterly Report.xlsx`, want: "<local-path>"},
		{in: "/data/team/Full   Middle  Name/private/file", want: "<local-path>"},
		{in: "https://host/org/repo origin/main cotask/eng-1", want: "https://host/org/repo origin/main cotask/eng-1"},
	}
	for _, tc := range pathCases {
		if got := RedactHostPaths(tc.in, nil, "/data/team"); got != tc.want {
			t.Fatalf("RedactHostPaths(%q) = %q, want %q", tc.in, got, tc.want)
		}
		structured := map[string][]string{tc.in: {tc.in}}
		clean := RedactSharedValue(structured, nil, "/data/team").(map[string]any)
		vals, ok := clean[tc.want].([]any)
		if !ok || len(vals) != 1 || vals[0] != tc.want {
			t.Fatalf("RedactSharedValue(%q) = %+v, want key/value %q", tc.in, clean, tc.want)
		}
	}

	// 2. Completed EventExec must allowlist outcome and suppress path-bearing detail
	// keys/values without losing safe references.
	def := yamlDef(t, `
name: exec-check
on: { states: [Todo] }
roles: { worker: { max_attempts: 1 } }
steps:
  - { launch: worker, prompt: Prepare. }
  - id: run-1
    run: "echo hi"
`)
	h := newHarness(t, "Todo", def)
	h.s.localPaths = []string{"/data/team"}
	h.reconcile()
	h.workspace()
	h.complete(h.theJob(JobTurn), "")
	execJob := h.theJob(JobExec)
	h.complete(execJob, `{"outcome":"/data/team/secret","detail":{"/data/team/Client [Secret]/private/file":"/data/team/Private Final Report.pdf","ref":"https://host/org/repo origin/main cotask/eng-1"}}`)

	var execEv *Event
	for i := range h.s.events[taskID] {
		if h.s.events[taskID][i].Type == EventExec {
			execEv = &h.s.events[taskID][i]
		}
	}
	if execEv == nil {
		t.Fatal("expected EventExec")
	}
	if execEv.Payload["outcome"] != "completed" {
		t.Fatalf("EventExec outcome = %v, want allowlisted fallback \"completed\"", execEv.Payload["outcome"])
	}
	detailMap, ok := execEv.Payload["detail"].(map[string]any)
	if !ok {
		t.Fatalf("expected detail map, got %T %+v", execEv.Payload["detail"], execEv.Payload["detail"])
	}
	rawDetail := fmt.Sprint(detailMap)
	for _, bad := range []string{"/data/team", "Client", "Secret", "Final", "Report.pdf"} {
		if strings.Contains(rawDetail, bad) {
			t.Fatalf("EventExec detail leaked %q: %+v", bad, detailMap)
		}
	}
	if detailMap["ref"] != "https://host/org/repo origin/main cotask/eng-1" {
		t.Fatalf("safe ref in EventExec detail was altered: %+v", detailMap)
	}
}

func TestR7ExecAndText(t *testing.T) {
	// 1. Direct RedactHostPaths on URL query paths, joined flags, non-ASCII delimiters,
	// adjacent brackets, and path-internal ']' before '/'.
	textCases := []struct {
		in   string
		want string
	}{
		{in: "https://example.org/open?path=/data/team/secret", want: "https://example.org/open?path=<local-path>"},
		{in: "https://github.com/org/repo origin/main cotask/eng-1", want: "https://github.com/org/repo origin/main cotask/eng-1"},
		{in: "open /dir]/private/file: denied", want: "open <local-path>: denied"},
		{in: "open /outside/Client [Secret]/private/file: denied", want: "open <local-path>: denied"},
		{in: "/data/team[Secret]/private/file", want: "<local-path>"},
		{in: "/data/team/Client[Secret]/private/file", want: "<local-path>"},
		{in: "-I/opt/private/include", want: "-I<local-path>"},
		{in: "error→/outside/private/file", want: "error→<local-path>"},
	}
	for _, tc := range textCases {
		if got := RedactHostPaths(tc.in, nil, "/data/team"); got != tc.want {
			t.Fatalf("RedactHostPaths(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// 2. Completed EventExec with joined flags, URL query path, and non-ASCII arrow
	// delimiter must emit zero raw paths in keys or values.
	def := yamlDef(t, `
name: exec-r7
on: { states: [Todo] }
roles: { worker: { max_attempts: 1 } }
steps:
  - { launch: worker, prompt: Prepare. }
  - id: run-1
    run: "echo hi"
`)
	h := newHarness(t, "Todo", def)
	h.s.localPaths = []string{"/data/team"}
	h.reconcile()
	h.workspace()
	h.complete(h.theJob(JobTurn), "")
	execJob := h.theJob(JobExec)
	h.complete(execJob, `{"outcome":"/data/team/secret","detail":{"cli":"-I/opt/private/include https://example.org/open?path=/data/team/secret","other":"error→/outside/private/file","https://example.org/open?path=/data/team/key":"-L/opt/lib/secret","safe":"https://github.com/org/repo origin/main cotask/eng-1"}}`)

	var execEv *Event
	for i := range h.s.events[taskID] {
		if h.s.events[taskID][i].Type == EventExec {
			execEv = &h.s.events[taskID][i]
		}
	}
	if execEv == nil {
		t.Fatal("expected EventExec")
	}
	if execEv.Payload["outcome"] != "completed" {
		t.Fatalf("outcome = %v, want \"completed\"", execEv.Payload["outcome"])
	}
	detailMap := execEv.Payload["detail"].(map[string]any)
	rawDetail := fmt.Sprint(detailMap)
	for _, bad := range []string{"/opt/private", "/data/team", "/outside/private", "/opt/lib"} {
		if strings.Contains(rawDetail, bad) {
			t.Fatalf("EventExec detail leaked %q: %+v", bad, detailMap)
		}
	}
	if detailMap["safe"] != "https://github.com/org/repo origin/main cotask/eng-1" {
		t.Fatalf("safe repo URL and git refs altered: %+v", detailMap)
	}
}

func TestR8Text(t *testing.T) {
	textCases := []struct {
		name           string
		in             string
		wantText       string
		wantStructured string
	}{
		{
			name:           "url_containing_known_prefix",
			in:             "https://host/data/team/secret",
			wantText:       "https://host/<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "known_prefix_extensionless_spaced_name",
			in:             "/data/team/Final Report",
			wantText:       "<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "known_prefix_extensionless_multiword_spaced_name",
			in:             "/data/team/Private Final Report",
			wantText:       "<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "multi_letter_cli_flag",
			in:             "-isystem/opt/private/include",
			wantText:       "-isystem<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "multi_letter_cli_flag_after_colon",
			in:             "cli:-isystem/opt/private/include",
			wantText:       "cli:-isystem<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "long_cli_flag_with_equals",
			in:             "--sysroot=/opt/private/sysroot",
			wantText:       "--sysroot=<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "unicode_delimiter_before_flag",
			in:             "错误→-I/outside/private/file",
			wantText:       "错误→-I<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "ascii_arrow_delimiter_before_flag",
			in:             "error→-I/outside/private/file",
			wantText:       "error→-I<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "repeated_leading_slashes_after_colon",
			in:             "double://outside/private/file",
			wantText:       "double:<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "repeated_leading_and_internal_slashes",
			in:             "///var//private//file",
			wantText:       "<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "safe_repo_url_preserved",
			in:             "https://github.com/org/repo",
			wantText:       "https://github.com/org/repo",
			wantStructured: "https://github.com/org/repo",
		},
		{
			name:           "safe_git_refs_preserved",
			in:             "origin/main cotask/eng-1",
			wantText:       "origin/main cotask/eng-1",
			wantStructured: "origin/main cotask/eng-1",
		},
	}
	for _, tc := range textCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RedactHostPaths(tc.in, nil, "/data/team"); got != tc.wantText {
				t.Fatalf("RedactHostPaths(%q) = %q, want %q", tc.in, got, tc.wantText)
			}
			gotVal := RedactSharedValue(tc.in, nil, "/data/team")
			if gotVal != tc.wantStructured {
				t.Fatalf("RedactSharedValue(%q) = %q, want %q", tc.in, gotVal, tc.wantStructured)
			}
		})
	}
}

func TestR8Exec(t *testing.T) {
	def := yamlDef(t, `
name: exec-r8
on: { states: [Todo] }
roles: { worker: { max_attempts: 1 } }
steps:
  - { launch: worker, prompt: Prepare. }
  - id: run-1
    run: "echo hi"
`)
	h := newHarness(t, "Todo", def)
	h.s.localPaths = []string{"/data/team"}
	h.reconcile()
	h.workspace()
	h.complete(h.theJob(JobTurn), "")
	execJob := h.theJob(JobExec)
	h.complete(execJob, `{"outcome":"-isystem/opt/private/include","detail":{"cli":"-isystem/opt/private/include","cliColon":"cli:-isystem/opt/private/include","unicode":"错误→-I/outside/private/file","double":"double://outside/private/file","knownUrl":"https://host/data/team/secret","-isystem/opt/private/include":"错误→-I/outside/private/file","double://outside/private/file":"/data/team/Final Report","url":"https://github.com/org/repo","refs":"origin/main cotask/eng-1"}}`)

	var execEv *Event
	for i := range h.s.events[taskID] {
		if h.s.events[taskID][i].Type == EventExec {
			execEv = &h.s.events[taskID][i]
		}
	}
	if execEv == nil {
		t.Fatal("expected EventExec")
	}
	if execEv.Payload["outcome"] != "completed" {
		t.Fatalf("outcome = %v, want \"completed\"", execEv.Payload["outcome"])
	}
	detailMap, ok := execEv.Payload["detail"].(map[string]any)
	if !ok {
		t.Fatalf("expected detail map, got %T %+v", execEv.Payload["detail"], execEv.Payload["detail"])
	}
	for k, v := range detailMap {
		for _, bad := range []string{"/opt/private", "/outside/private", "/data/team", "Final Report", "-isystem", "-I/"} {
			if strings.Contains(k, bad) {
				t.Fatalf("EventExec detail key leaked %q: %q", bad, k)
			}
			if s, ok := v.(string); ok && strings.Contains(s, bad) {
				t.Fatalf("EventExec detail[%q] leaked %q: %q", k, bad, s)
			}
		}
	}
	if detailMap["url"] != "https://github.com/org/repo" {
		t.Fatalf("safe url altered: %+v", detailMap)
	}
	if detailMap["refs"] != "origin/main cotask/eng-1" {
		t.Fatalf("safe refs altered: %+v", detailMap)
	}
}

func TestR9Text(t *testing.T) {
	extra := []string{"/data/team", "/secret/deeper"}
	cases := []struct {
		name           string
		in             string
		wantText       string
		wantStructured string
	}{
		{
			name:           "url_followed_by_cjk_punctuation_and_path",
			in:             "https://github.com/org/repo，输出目录：/outside/private/file",
			wantText:       "https://github.com/org/repo，输出目录：<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "url_followed_by_nbsp_and_flag",
			in:             "https://github.com/org/repo\u00a0-isystem/opt/private/include",
			wantText:       "https://github.com/org/repo\u00a0-isystem<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "url_followed_by_arrow_and_path",
			in:             "https://github.com/org/repo→/outside/private/file",
			wantText:       "https://github.com/org/repo→<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "url_followed_by_colon_unicode_and_flag",
			in:             "https://github.com/org/repo:错误→-I/outside/private/file",
			wantText:       "https://github.com/org/repo:错误→-I<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "url_followed_by_arrow_and_multiletter_flag",
			in:             "https://github.com/org/repo→-isystem/opt/private/include",
			wantText:       "https://github.com/org/repo→-isystem<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "earliest_overlapping_known_prefix_in_url",
			in:             "https://host/data/team/secret/deeper",
			wantText:       "https://host/<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "earliest_overlapping_known_prefix_in_text",
			in:             "open /data/team/secret/deeper: denied",
			wantText:       "open <local-path>: denied",
			wantStructured: "<local-path>",
		},
		{
			name:           "parenthesized_spaced_filename_copy",
			in:             "/data/team/Final Report (copy)",
			wantText:       "<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "parenthesized_spaced_filename_numbered",
			in:             "/data/team/Final Report (1)",
			wantText:       "<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "parenthesized_spaced_filename_wrapped_in_outer_parens",
			in:             "failed (/data/team/Final Report (copy))",
			wantText:       "failed (<local-path>)",
			wantStructured: "<local-path>",
		},
		{
			name:           "safe_repo_url_preserved",
			in:             "https://github.com/org/repo",
			wantText:       "https://github.com/org/repo",
			wantStructured: "https://github.com/org/repo",
		},
		{
			name:           "safe_git_refs_preserved",
			in:             "origin/main cotask/eng-1",
			wantText:       "origin/main cotask/eng-1",
			wantStructured: "origin/main cotask/eng-1",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RedactHostPaths(tc.in, nil, extra...); got != tc.wantText {
				t.Fatalf("RedactHostPaths(%q) = %q, want %q", tc.in, got, tc.wantText)
			}
			if got := RedactSharedValue(tc.in, nil, extra...); got != tc.wantStructured {
				t.Fatalf("RedactSharedValue(%q) = %q, want %q", tc.in, got, tc.wantStructured)
			}
		})
	}
}

func TestR9Exec(t *testing.T) {
	def := yamlDef(t, `
name: exec-r9
on: { states: [Todo] }
roles: { worker: { max_attempts: 1 } }
steps:
  - { launch: worker, prompt: Prepare. }
  - id: run-1
    run: "echo hi"
`)
	h := newHarness(t, "Todo", def)
	h.s.localPaths = []string{"/data/team", "/secret/deeper"}
	h.reconcile()
	h.workspace()
	h.complete(h.theJob(JobTurn), "")
	execJob := h.theJob(JobExec)
	h.complete(execJob, `{"outcome":"https://github.com/org/repo→/outside/private/file","detail":{"cjk":"https://github.com/org/repo，输出目录：/outside/private/file","nbsp":"https://github.com/org/repo\u00a0-isystem/opt/private/include","arrow":"https://github.com/org/repo→/outside/private/file","stderr":"https://github.com/org/repo:错误→-I/outside/private/file","combo":"https://github.com/org/repo→-isystem/opt/private/include","https://github.com/org/repo，输出目录：/outside/private/file":"https://github.com/org/repo\u00a0-isystem/opt/private/include","url":"https://github.com/org/repo","refs":"origin/main cotask/eng-1"}}`)

	var execEv *Event
	for i := range h.s.events[taskID] {
		if h.s.events[taskID][i].Type == EventExec {
			execEv = &h.s.events[taskID][i]
		}
	}
	if execEv == nil {
		t.Fatal("expected EventExec")
	}
	if execEv.Payload["outcome"] != "completed" {
		t.Fatalf("outcome = %v, want \"completed\"", execEv.Payload["outcome"])
	}
	detailMap, ok := execEv.Payload["detail"].(map[string]any)
	if !ok {
		t.Fatalf("expected detail map, got %T %+v", execEv.Payload["detail"], execEv.Payload["detail"])
	}
	for k, v := range detailMap {
		for _, bad := range []string{"/outside/private", "/opt/private", "-isystem", "-I/"} {
			if strings.Contains(k, bad) {
				t.Fatalf("EventExec detail key leaked %q: %q", bad, k)
			}
			if s, ok := v.(string); ok && strings.Contains(s, bad) {
				t.Fatalf("EventExec detail[%q] leaked %q: %q", k, bad, s)
			}
		}
	}
	if detailMap["url"] != "https://github.com/org/repo" {
		t.Fatalf("safe url altered: %+v", detailMap)
	}
	if detailMap["refs"] != "origin/main cotask/eng-1" {
		t.Fatalf("safe refs altered: %+v", detailMap)
	}
}

func TestR10Boundary(t *testing.T) {
	extra := []string{"/data/team", "/secret/deeper"}
	cases := []struct {
		name           string
		in             string
		wantText       string
		wantStructured string
	}{
		{
			name:           "kelvin_sign_after_url_unconfigured",
			in:             "https://github.com/org/repo\u212a/outside/private/file",
			wantText:       "https://github.com/org/repo\u212a<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "long_s_after_url_unconfigured",
			in:             "https://github.com/org/repo\u017f/outside/private/file",
			wantText:       "https://github.com/org/repo\u017f<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "kelvin_sign_after_uppercase_https_url",
			in:             "HTTPS://github.com/org/repo\u212a/outside/private/file",
			wantText:       "HTTPS://github.com/org/repo\u212a<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "long_s_after_ssh_url_and_flag",
			in:             "SSH://git@github.com/org/repo\u017f-isystem/opt/private/include",
			wantText:       "SSH://git@github.com/org/repo\u017f-isystem<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "kelvin_sign_after_git_ssh_remote",
			in:             "GIT@github.com:org/repo.git\u212a/data/team/secret",
			wantText:       "GIT@github.com:org/repo.git\u212a<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "kelvin_sign_before_flag",
			in:             "\u212a-I/outside/private/file",
			wantText:       "\u212a-I<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "spaced_parenthesized_tail_before_pipe",
			in:             "/data/team/Final Report (copy) | failed",
			wantText:       "<local-path> | failed",
			wantStructured: "<local-path>",
		},
		{
			name:           "spaced_parenthesized_tail_before_unicode_arrow",
			in:             "/data/team/Final Report (copy) → denied",
			wantText:       "<local-path> → denied",
			wantStructured: "<local-path>",
		},
		{
			name:           "spaced_parenthesized_tail_before_ascii_arrow",
			in:             "/data/team/Final Report (copy) -> denied",
			wantText:       "<local-path> -> denied",
			wantStructured: "<local-path>",
		},
		{
			name:           "spaced_parenthesized_tail_before_em_dash",
			in:             "/data/team/Final Report (copy) — failed",
			wantText:       "<local-path> — failed",
			wantStructured: "<local-path>",
		},
		{
			name:           "spaced_parenthesized_tail_before_ascii_dash",
			in:             "/data/team/Final Report (copy) - failed",
			wantText:       "<local-path> - failed",
			wantStructured: "<local-path>",
		},
		{
			name:           "spaced_parenthesized_tail_before_colon",
			in:             "/data/team/Final Report (copy): failed",
			wantText:       "<local-path>: failed",
			wantStructured: "<local-path>",
		},
		{
			name:           "spaced_parenthesized_tail_at_eos",
			in:             "/data/team/Final Report (copy)",
			wantText:       "<local-path>",
			wantStructured: "<local-path>",
		},
		{
			name:           "safe_ascii_url_preserved",
			in:             "https://github.com/org/repo/issues/1",
			wantText:       "https://github.com/org/repo/issues/1",
			wantStructured: "https://github.com/org/repo/issues/1",
		},
		{
			name:           "safe_git_refs_preserved",
			in:             "origin/main cotask/eng-1",
			wantText:       "origin/main cotask/eng-1",
			wantStructured: "origin/main cotask/eng-1",
		},
		{
			name:           "overlapping_known_prefix_in_url",
			in:             "https://host/data/team/secret/deeper",
			wantText:       "https://host/<local-path>",
			wantStructured: "<local-path>",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := RedactHostPaths(tc.in, nil, extra...); got != tc.wantText {
				t.Fatalf("RedactHostPaths(%q) = %q, want %q", tc.in, got, tc.wantText)
			}
			if got := RedactSharedValue(tc.in, nil, extra...); got != tc.wantStructured {
				t.Fatalf("RedactSharedValue(%q) = %q, want %q", tc.in, got, tc.wantStructured)
			}
		})
	}
}

func TestR10Exec(t *testing.T) {
	def := yamlDef(t, `
name: exec-r10
on: { states: [Todo] }
roles: { worker: { max_attempts: 1 } }
steps:
  - { launch: worker, prompt: Prepare. }
  - id: run-1
    run: "echo hi"
`)
	h := newHarness(t, "Todo", def)
	h.s.localPaths = []string{"/data/team"}
	h.reconcile()
	h.workspace()
	h.complete(h.theJob(JobTurn), "")
	execJob := h.theJob(JobExec)
	h.complete(execJob, `{"outcome":"https://github.com/org/repo\u212a/outside/private/file","detail":{"fold":"https://github.com/org/repo\u212a/outside/private/file","longs":"https://github.com/org/repo\u017f/outside/private/file","https://github.com/org/repo\u212a/outside/private/file":"https://github.com/org/repo\u017f/data/team/secret","pipe":"/data/team/Final Report (copy) | failed","url":"https://github.com/org/repo/issues/1","refs":"origin/main cotask/eng-1"}}`)

	var execEv *Event
	for i := range h.s.events[taskID] {
		if h.s.events[taskID][i].Type == EventExec {
			execEv = &h.s.events[taskID][i]
		}
	}
	if execEv == nil {
		t.Fatal("expected EventExec")
	}
	if execEv.Payload["outcome"] != "completed" {
		t.Fatalf("outcome = %v, want \"completed\"", execEv.Payload["outcome"])
	}
	detailMap, ok := execEv.Payload["detail"].(map[string]any)
	if !ok {
		t.Fatalf("expected detail map, got %T %+v", execEv.Payload["detail"], execEv.Payload["detail"])
	}
	for k, v := range detailMap {
		for _, bad := range []string{"/outside/private", "/data/team", "Final Report", "\u212a", "\u017f"} {
			if strings.Contains(k, bad) {
				t.Fatalf("EventExec detail key leaked %q: %q", bad, k)
			}
			if s, ok := v.(string); ok && strings.Contains(s, bad) {
				t.Fatalf("EventExec detail[%q] leaked %q: %q", k, bad, s)
			}
		}
	}
	if detailMap["url"] != "https://github.com/org/repo/issues/1" {
		t.Fatalf("safe url altered: %+v", detailMap)
	}
	if detailMap["refs"] != "origin/main cotask/eng-1" {
		t.Fatalf("safe refs altered: %+v", detailMap)
	}
}

func TestR11Matrix(t *testing.T) {
	for _, base := range []string{"HtTpS://github.com/org/repo", "sSh://host/repo", "GiT@host:org/repo", "git://host/repo"} {
		for _, sep := range []string{"\u212a", "\u017f", "，", "\u00a0", "\u2007", "→", "界"} {
			s := base + sep + "/outside/private/file"
			if got := RedactHostPaths(s, nil); got != base+sep+"<local-path>" {
				t.Fatalf("RedactHostPaths(%q) = %q, want %q", s, got, base+sep+"<local-path>")
			}
			m := RedactSharedValue(map[string]any{s: s}, nil).(map[string]any)
			if m["<local-path>"] != "<local-path>" {
				t.Fatalf("RedactSharedValue(%q) = %+v, want suppressed key and value", s, m)
			}
		}
	}
	for _, file := range []string{"Final Report", "Final Report (copy)", "Final Report (copy).pdf", "Final Report(copy).pdf", "Final Report(1)(2).tar.gz"} {
		for _, space := range []string{" ", "\t", " \t ", "\u00a0"} {
			for _, delim := range []string{"|", "→", "⇒", "←", "↔", "➜", "->", "=>", "—", "–", "-", "--", "•", "·", ":", ";", ",", "\"", "'", "]", ")", "\n", ""} {
				suffix := space + delim
				if delim != "" {
					suffix += " failed"
				}
				in := "/data/team/" + file + suffix
				if got := RedactHostPaths(in, nil, "/data/team"); got != "<local-path>"+suffix {
					t.Fatalf("RedactHostPaths(%q) = %q, want %q", in, got, "<local-path>"+suffix)
				}
			}
		}
	}
}

func TestR11Contract(t *testing.T) {
	// Uppercase and mixed-case filesystem/Git diagnostics in both free text and structured output.
	diagCases := []struct {
		in       string
		wantText string
	}{
		{in: "OPEN /secretfile: denied", wantText: "OPEN <local-path>: denied"},
		{in: "OpEn /secretfile: denied", wantText: "OpEn <local-path>: denied"},
		{in: "STAT /secretfile: denied", wantText: "STAT <local-path>: denied"},
		{in: "StAt /secretfile: denied", wantText: "StAt <local-path>: denied"},
		{in: "LSTAT /secretfile: denied", wantText: "LSTAT <local-path>: denied"},
		{in: "GIT -c /secretfile: failed", wantText: "GIT -c <local-path>: failed"},
		{in: "GIT --GIT-DIR /secretfile: failed", wantText: "GIT --GIT-DIR <local-path>: failed"},
		{in: "GIT --GIT-DIR=/secretfile: failed", wantText: "GIT --GIT-DIR=<local-path>: failed"},
		{in: "OPEN /outside/private/Final Report (copy): denied", wantText: "OPEN <local-path>: denied"},
		{in: "OPEN /outside/private/Final Report(copy).pdf: denied", wantText: "OPEN <local-path>: denied"},
	}
	for _, tc := range diagCases {
		if got := RedactHostPaths(tc.in, nil, "/data/team"); got != tc.wantText {
			t.Fatalf("RedactHostPaths(%q) = %q, want %q", tc.in, got, tc.wantText)
		}
		if got := RedactSharedValue(tc.in, nil, "/data/team"); got != "<local-path>" {
			t.Fatalf("RedactSharedValue(%q) = %q, want \"<local-path>\"", tc.in, got)
		}
	}

	// Dash line endings, attached parenthesized segments, multi-group extensions, and outer parens.
	tailCases := []struct {
		in   string
		want string
	}{
		{in: "/data/team/Final Report (copy) --\nfailed", want: "<local-path> --\nfailed"},
		{in: "/data/team/Final Report (copy) -\r\nfailed", want: "<local-path> -\r\nfailed"},
		{in: "/data/team/Final Report(copy).pdf | failed", want: "<local-path> | failed"},
		{in: "/data/team/Final Report (copy).pdf | failed", want: "<local-path> | failed"},
		{in: "/data/team/Final Report(1)(2).tar.gz | failed", want: "<local-path> | failed"},
		{in: "(/data/team/Final Report(copy).pdf)", want: "(<local-path>)"},
		{in: "(/data/team/Final Report (copy).pdf)", want: "(<local-path>)"},
	}
	for _, tc := range tailCases {
		if got := RedactHostPaths(tc.in, nil, "/data/team"); got != tc.want {
			t.Fatalf("RedactHostPaths(%q) = %q, want %q", tc.in, got, tc.want)
		}
		if got := RedactSharedValue(tc.in, nil, "/data/team"); got != "<local-path>" {
			t.Fatalf("RedactSharedValue(%q) = %q, want \"<local-path>\"", tc.in, got)
		}
	}
}

func TestR11Event(t *testing.T) {
	def := yamlDef(t, `
name: exec-r11
on: { states: [Todo] }
roles: { worker: { max_attempts: 1 } }
steps:
  - { launch: worker, prompt: Prepare. }
  - id: run-1
    run: "echo hi"
`)
	h := newHarness(t, "Todo", def)
	h.s.localPaths = []string{"/data/team"}
	h.reconcile()
	h.workspace()
	h.complete(h.theJob(JobTurn), "")
	execJob := h.theJob(JobExec)
	h.complete(execJob, `{"outcome":"OPEN /secretfile: denied","detail":{"OPEN /secretfile: denied":"STAT /secretfile: denied","OpEn /secretfile: denied":"StAt /secretfile: denied","GIT --GIT-DIR /secretfile: failed":"OPEN /outside/private/Final Report(copy).pdf: denied","fold":"https://github.com/org/repo\u212a/outside/private/file","longs":"https://github.com/org/repo\u017f/outside/private/file","pipe":"/data/team/Final Report(copy).pdf | failed","url":"https://github.com/org/repo/issues/1","refs":"origin/main cotask/eng-1"}}`)

	var execEv *Event
	for i := range h.s.events[taskID] {
		if h.s.events[taskID][i].Type == EventExec {
			execEv = &h.s.events[taskID][i]
		}
	}
	if execEv == nil {
		t.Fatal("expected EventExec")
	}
	if execEv.Payload["outcome"] != "completed" {
		t.Fatalf("outcome = %v, want \"completed\"", execEv.Payload["outcome"])
	}
	detailMap, ok := execEv.Payload["detail"].(map[string]any)
	if !ok {
		t.Fatalf("expected detail map, got %T %+v", execEv.Payload["detail"], execEv.Payload["detail"])
	}
	for k, v := range detailMap {
		for _, bad := range []string{"/secretfile", "/outside/private", "/data/team", "Final Report", "\u212a", "\u017f"} {
			if strings.Contains(k, bad) {
				t.Fatalf("EventExec detail key leaked %q: %q", bad, k)
			}
			if s, ok := v.(string); ok && strings.Contains(s, bad) {
				t.Fatalf("EventExec detail[%q] leaked %q: %q", k, bad, s)
			}
		}
	}
	if detailMap["url"] != "https://github.com/org/repo/issues/1" {
		t.Fatalf("safe url altered: %+v", detailMap)
	}
	if detailMap["refs"] != "origin/main cotask/eng-1" {
		t.Fatalf("safe refs altered: %+v", detailMap)
	}
}
