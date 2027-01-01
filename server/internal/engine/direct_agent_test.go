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
	h.say("Please also handle empty input.")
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
	h.say("Use bearer token format.")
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
