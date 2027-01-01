package engine

import (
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
		ID:              taskID,
		Identifier:      "TASK-1",
		Title:           "Fix direct issue",
		Description:     "Handle standalone task directly.",
		State:           state,
		Category:        category,
		ProjectID:       projectID,
		AssigneeAgentID: agentID,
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
	h.complete(wsJob, `{"path":"/tmp/ws/scratch/TASK-1"}`)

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
	h.reconcile()
	turnB2 := h.workJob()
	h.task().State, h.task().Category = "backlog", "backlog"
	h.reconcile()
	if h.s.jobs[turnB2.ID].Status != JobCancelled {
		t.Fatalf("job should be cancelled on move to backlog, got %s", h.s.jobs[turnB2.ID].Status)
	}

	// Move to done (even after unassigning agent) -> direct:cleanup runs and cleans workspace.
	h.task().AssigneeAgentID = ""
	h.task().State, h.task().Category = "done", "done"
	h.reconcile()
	cleanup := h.theJob(JobWorkspace)
	if cleanup.Spec.Workspace.Op != "cleanup" || cleanup.Spec.Workspace.Path != "/tmp/ws/scratch/TASK-1" {
		t.Fatalf("unexpected cleanup op: %+v", cleanup.Spec.Workspace)
	}
	if _, ok := h.s.contexts[taskID]; ok {
		t.Fatal("task context should be deleted after direct:cleanup")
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
	h.complete(wsJob, `{"path":"/tmp/ws/lite/TASK-1"}`)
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
		if ws1.Spec.Workspace.StorageKey == "" || !strings.HasPrefix(ws1.Spec.Workspace.StorageKey, taskID+"-g1") {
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

		// First workspace failure + reconcile -> one auto-retry consumes DirectResumeSeq.
		h.failJob(ws1, "clone failed for /Users/secret/repo")
		h.reconcile()
		ws2 := h.theJob(JobWorkspace)
		if ws2.Spec.Workspace.StorageKey == ws1.Spec.Workspace.StorageKey {
			t.Fatalf("second provision should bump generation: %q == %q", ws2.Spec.Workspace.StorageKey, ws1.Spec.Workspace.StorageKey)
		}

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

		// F13: closing the task after failed provisions still enqueues idempotent cleanup for both storage keys.
		h.task().State = "done"
		h.task().Category = "done"
		h.reconcile()
		var cleanupKeys []string
		for _, j := range h.queued() {
			if j.Kind == JobWorkspace && j.Spec.Workspace != nil && j.Spec.Workspace.Op == "cleanup" {
				cleanupKeys = append(cleanupKeys, j.Spec.Workspace.StorageKey)
			}
		}
		if len(cleanupKeys) != 2 {
			t.Fatalf("expected 2 cleanup jobs for failed provisions, got %v", cleanupKeys)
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
		h.complete(ws, `{"path":"/tmp/ws","git":false}`)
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
		h.complete(ws, `{"path":"/Users/alice/private-primary","branch":"main","base":"main","git":true,"executionMode":"in_place","manifestPath":"/tmp/ws/.meta/t1-g1/resources.json","resources":[{"id":"r1","kind":"local_directory","name":"primary","path":"/Users/alice/private-primary","executionMode":"in_place","isPrimary":true},{"id":"r2","kind":"local_directory","name":"secret-lib","path":"/Users/alice/private-secondary","executionMode":"in_place","isPrimary":false}]}`)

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
