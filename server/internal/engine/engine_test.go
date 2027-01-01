package engine

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestImplementThenReviewReachesTheGate(t *testing.T) {
	h := newHarness(t, "Todo", templates(t, "implement", "review-loop")...)

	h.reconcile()
	h.wantState("In Progress")
	h.wantStatus(StatusWorking)
	h.workspace()

	turn := h.theJob(JobTurn)
	if turn.Spec.Role != "implementer" || turn.Spec.WorkDir != "/ws/ENG-42" || turn.Spec.DaemonID != "daemon-1" {
		t.Fatalf("turn job: %+v", turn.Spec)
	}
	for _, want := range []string{"ENG-42", "Export the list as CSV.", "## Completion", "cotask deliver --verdict <done|blocked>", "## Verification"} {
		if !strings.Contains(turn.Spec.Prompt, want) {
			t.Errorf("prompt misses %q:\n%s", want, turn.Spec.Prompt)
		}
	}
	if turn.Spec.Env["COTASK_TURN_TOKEN"] == "" || turn.Spec.Env["WORKSPACE_BRANCH"] != "cotask/eng-42" {
		t.Fatalf("turn env: %v", turn.Spec.Env)
	}

	// A second reconcile with no new fact queues nothing.
	h.reconcile()
	h.theJob(JobTurn)

	h.deliver(turn, "done", handoff)
	h.wantState("In Review")

	reviewTurn := h.theJob(JobTurn)
	if reviewTurn.Spec.Role != "reviewer" || reviewTurn.Spec.PriorSessionID != "" {
		t.Fatalf("review job: %+v", reviewTurn.Spec)
	}
	h.deliver(reviewTurn, "clean", review)

	h.wantState("Reviewed")
	if h.run() != nil {
		t.Fatalf("a run is still active at the gate: %+v", h.run())
	}
	h.wantStatus(StatusNeedsInput)
	if len(h.queued()) != 0 {
		t.Fatalf("jobs are queued at the gate: %d", len(h.queued()))
	}
}

func TestReviewFindingsGoBackToTheImplementerSession(t *testing.T) {
	h := newHarness(t, "Todo", templates(t, "implement", "review-loop")...)
	h.reconcile()
	h.workspace()
	h.deliver(h.theJob(JobTurn), "done", handoff)

	h.deliver(h.theJob(JobTurn), "issues", "## Standards\n1. Labels with a semicolon break the column.\n## Spec\nAC2 not met.\n")

	fix := h.theJob(JobTurn)
	if fix.Spec.Role != "implementer" || fix.Spec.PriorSessionID != "session-implementer" {
		t.Fatalf("the fix must continue the implementer session: %+v", fix.Spec)
	}
	if !strings.Contains(fix.Spec.Prompt, "Labels with a semicolon") {
		t.Fatalf("the fix prompt misses the review:\n%s", fix.Spec.Prompt)
	}
	h.deliver(fix, "done", handoff)

	again := h.theJob(JobTurn)
	if again.Spec.Role != "reviewer" || again.Spec.PriorSessionID != "session-reviewer" {
		t.Fatalf("the second review must continue the reviewer session: %+v", again.Spec)
	}
	h.deliver(again, "clean", review)

	h.wantState("Reviewed")
	var comment string
	for _, ev := range h.s.events[taskID] {
		if ev.Type == EventStateChanged && ev.Payload["to"] == "Reviewed" {
			comment, _ = ev.Payload["comment"].(string)
		}
	}
	if !strings.Contains(comment, "after 1 fix round(s)") {
		t.Fatalf("comment: %q", comment)
	}
}

func TestTurnWithoutDeliveryIsRetriedThenNeedsAttention(t *testing.T) {
	h := newHarness(t, "Todo", templates(t, "implement")...)
	h.reconcile()
	h.workspace()

	first := h.theJob(JobTurn)
	h.complete(first, "I am done.")
	second := h.theJob(JobTurn)
	if second.ID == first.ID || second.Spec.PriorSessionID != "session-implementer" {
		t.Fatalf("the second turn must continue the session: %+v", second.Spec)
	}
	if !strings.Contains(second.Spec.Prompt, "ended without the delivery") || !strings.Contains(second.Spec.Prompt, "Continue task ENG-42") {
		t.Fatalf("the second turn needs the resume prompt and the reminder:\n%s", second.Spec.Prompt)
	}
	h.complete(second, "")
	h.failJob(h.theJob(JobTurn), "boom")

	h.wantAttention(AttentionTurns)
	h.wantStatus(StatusNeedsInput)
	if len(h.queued()) != 0 {
		t.Fatal("no job may be queued during attention")
	}

	if err := h.e.Resolve(h.ctx, taskID, Person("u1"), ResolveRetry, ""); err != nil {
		t.Fatal(err)
	}
	h.wantStatus(StatusWorking)
	h.deliver(h.theJob(JobTurn), "done", handoff)
	h.wantState("In Review")
}

func TestIncompleteDeliveryWaitsForAccept(t *testing.T) {
	h := newHarness(t, "Todo", templates(t, "implement")...)
	h.reconcile()
	h.workspace()
	turn := h.theJob(JobTurn)

	if _, err := h.e.Deliver(h.ctx, turn.Spec.Token, "done", "## Changes\nOnly this.\n"); err != nil {
		t.Fatal(err)
	}
	a := h.wantAttention(AttentionIncomplete)
	if !strings.Contains(a.Reason, "## Verification") {
		t.Fatalf("reason: %s", a.Reason)
	}
	h.wantState("In Progress")

	if err := h.e.Resolve(h.ctx, taskID, Person("u1"), ResolveRetry, "nope"); err != nil {
		t.Fatal(err)
	}
	// Retry starts a new turn; the old token no longer delivers.
	if _, err := h.e.Deliver(h.ctx, turn.Spec.Token, "done", handoff); !errors.Is(err, ErrNotExpecting) {
		t.Fatalf("a stale token must be rejected, got %v", err)
	}
	next := h.theJob(JobTurn)
	if _, err := h.e.Deliver(h.ctx, next.Spec.Token, "maybe", handoff); err != nil {
		t.Fatal(err)
	}
	h.wantAttention(AttentionIncomplete)
	if err := h.e.Resolve(h.ctx, taskID, Person("u1"), ResolveAccept, ""); !errors.Is(err, ErrInvalidAction) {
		t.Fatalf("accept needs a valid verdict, got %v", err)
	}
	if err := h.e.Resolve(h.ctx, taskID, Person("u1"), ResolveAccept, "done"); err != nil {
		t.Fatal(err)
	}
	h.wantState("In Review")
}

func TestBlockedVerdictAsksForAttentionAndRetryIsRefused(t *testing.T) {
	h := newHarness(t, "Todo", templates(t, "implement")...)
	h.reconcile()
	h.workspace()
	h.deliver(h.theJob(JobTurn), "blocked", handoff)

	h.wantAttention(AttentionStep)
	if err := h.e.Resolve(h.ctx, taskID, Person("u1"), ResolveRetry, ""); !errors.Is(err, ErrInvalidAction) {
		t.Fatalf("retry of an attention step: got %v", err)
	}

	// The person answers in the room and runs the workflow again: the
	// implementer continues its session and gets the answer.
	if err := h.e.PostMessage(h.ctx, taskID, "Use CSV."); err != nil {
		t.Fatal(err)
	}
	if len(h.queued()) != 0 {
		t.Fatal("a message during attention must not start a turn")
	}
	if err := h.e.Resolve(h.ctx, taskID, Person("u1"), ResolveRestart, ""); err != nil {
		t.Fatal(err)
	}
	again := h.theJob(JobTurn)
	if again.Spec.PriorSessionID != "session-implementer" || !strings.Contains(again.Spec.Prompt, "Use CSV.") {
		t.Fatalf("restart must resume the session with the message: %+v", again.Spec)
	}
	h.deliver(again, "blocked", handoff)
	h.wantAttention(AttentionStep)

	// The person moves the task back to Todo: the workflow starts again and
	// continues the implementer session.
	h.task().State, h.task().Category = "Todo", "todo"
	h.reconcile()
	turn := h.theJob(JobTurn)
	if turn.Spec.PriorSessionID != "session-implementer" || !strings.Contains(turn.Spec.Prompt, "Continue task ENG-42") {
		t.Fatalf("restart must resume the session: %+v", turn.Spec)
	}
}

func TestMoveToAnEndStateCancelsTheRunAndCleansTheWorkspace(t *testing.T) {
	h := newHarness(t, "Todo", templates(t, "implement", "teardown")...)
	h.s.repos["user-1/daemon-1"] = &Repo{Root: "/repo", Base: "main"}
	h.reconcile()
	ws := h.theJob(JobWorkspace)
	if ws.Spec.Workspace.Root != "/repo" || ws.Spec.Workspace.Branch != "cotask/eng-42" {
		t.Fatalf("workspace job: %+v", ws.Spec.Workspace)
	}
	h.workspace()
	turn := h.theJob(JobTurn)

	h.task().State, h.task().Category = "Canceled", "canceled"
	h.reconcile()

	if turn.Status != JobCancelled {
		t.Fatalf("the running turn must be cancelled, got %s", turn.Status)
	}
	cleanup := h.theJob(JobWorkspace)
	if cleanup.Spec.Workspace.Op != "cleanup" || cleanup.Spec.Workspace.Path != "/ws/ENG-42" || cleanup.Spec.Workspace.Root != "/repo" {
		t.Fatalf("cleanup job: %+v", cleanup.Spec.Workspace)
	}
	if h.tc() == nil || len(h.tc().PendingCleanups) != 1 {
		t.Fatalf("task context should track pending cleanup until completion, got %+v", h.tc())
	}
	cleanup.Status = JobCompleted
	cleanup.Output = `{}`
	h.reconcile()
	if h.tc() != nil {
		t.Fatal("the task context must be deleted after cleanup completes")
	}
	if h.run() != nil {
		t.Fatal("no run may stay active")
	}
}

func TestTrackedWorkflowIgnoresATaskWithoutContext(t *testing.T) {
	h := newHarness(t, "Done", templates(t, "teardown")...)
	h.reconcile()
	if h.lastRun() != nil || len(h.queued()) != 0 {
		t.Fatal("teardown must not start for a task that was never worked on")
	}
}

func TestDraftWaitsForAPersonAndPassesMessagesToTheDispatcher(t *testing.T) {
	h := newHarness(t, "Backlog", templates(t, "draft")...)
	h.reconcile()
	h.wantStatus(StatusIdle)
	if len(h.queued()) != 0 {
		t.Fatal("no agent turn may start before the person writes")
	}

	if err := h.e.PostMessage(h.ctx, taskID, "I need a CSV export of the filtered list."); err != nil {
		t.Fatal(err)
	}
	h.workspace()
	open := h.theJob(JobTurn)
	if !strings.Contains(open.Spec.Prompt, "I need a CSV export of the filtered list.") {
		t.Fatalf("the first message is not in the prompt:\n%s", open.Spec.Prompt)
	}
	h.deliver(open, "question", "All matching issues or only the loaded page?")
	h.wantStatus(StatusNeedsInput)

	if err := h.e.PostMessage(h.ctx, taskID, "All matching issues."); err != nil {
		t.Fatal(err)
	}
	follow := h.theJob(JobTurn)
	if follow.Spec.PriorSessionID != "session-dispatcher" || !strings.Contains(follow.Spec.Prompt, "All matching issues.") {
		t.Fatalf("follow turn: %+v", follow.Spec)
	}
	if strings.Count(follow.Spec.Prompt, "All matching issues.") != 1 {
		t.Fatalf("a message that an input step took must not be repeated:\n%s", follow.Spec.Prompt)
	}
	h.deliver(follow, "spec", "The spec is saved. Move the task to Todo to start the build.")
	h.wantStatus(StatusNeedsInput)
}

func TestMessageDuringATurnReachesTheNextTurn(t *testing.T) {
	h := newHarness(t, "Todo", templates(t, "implement")...)
	h.reconcile()
	h.workspace()
	first := h.theJob(JobTurn)
	if err := h.e.PostMessage(h.ctx, taskID, "Use the same date format as the list view."); err != nil {
		t.Fatal(err)
	}
	h.complete(first, "")
	second := h.theJob(JobTurn)
	if !strings.Contains(second.Spec.Prompt, "## New messages in the room") || !strings.Contains(second.Spec.Prompt, "same date format") {
		t.Fatalf("the message is not in the next turn:\n%s", second.Spec.Prompt)
	}
}

func TestRunStepsSetAndLoops(t *testing.T) {
	def := yamlDef(t, `
name: checks
on: { states: [Todo] }
roles: { worker: { max_attempts: 1 } }
state: { tries: 0, result: none }
steps:
  - id: prepare
    launch: worker
    prompt: Prepare.
  - while: state.result != 'green'
    max-iterations: 2
    steps:
      - set: { tries: "${{ state.tries + 1 }}" }
      - id: ci
        run: ./ci.sh ${{ loop.iteration }}
        env: { TITLE: "${{ task.title }}" }
      - set: { result: "${{ steps.ci.outcome }}" }
  - transition: { state: In Review, comment: "Green after ${{ state.tries }} try(s)." }
`)
	h := newHarness(t, "Todo", def)
	h.reconcile()
	h.workspace()
	h.complete(h.theJob(JobTurn), "ready")

	ci := h.theJob(JobExec)
	if ci.Spec.Script != "./ci.sh 1" || ci.Spec.Env["TITLE"] != "Add CSV export" || ci.Spec.WorkDir != "/ws/ENG-42" {
		t.Fatalf("exec job: %+v", ci.Spec)
	}
	// "pending" runs the same step again after a delay, in the same iteration.
	h.complete(ci, `{"outcome":"pending"}`)
	if len(h.queued()) != 0 {
		t.Fatal("a pending step must wait before it runs again")
	}
	h.now = h.now.Add(retryDelay + time.Second)
	h.reconcile()
	h.complete(h.theJob(JobExec), `{"outcome":"red"}`)

	second := h.theJob(JobExec)
	if second.Spec.Script != "./ci.sh 2" {
		t.Fatalf("second iteration: %q", second.Spec.Script)
	}
	h.complete(second, `{"outcome":"red"}`)
	h.wantAttention(AttentionLoop)

	if err := h.e.Resolve(h.ctx, taskID, Person("u1"), ResolveSkip, ""); err != nil {
		t.Fatal(err)
	}
	h.wantState("In Review")
}

func TestFailedCommandFailsTheRunAndParksTheTask(t *testing.T) {
	def := yamlDef(t, `
name: checks
on: { states: [Todo] }
roles: { worker: { max_attempts: 1 } }
steps:
  - { launch: worker, prompt: Prepare. }
  - run: ./ci.sh
`)
	h := newHarness(t, "Todo", def)
	h.reconcile()
	h.workspace()
	h.complete(h.theJob(JobTurn), "")
	h.failJob(h.theJob(JobExec), "exit status 2")

	if r := h.lastRun(); r.Status != RunFailed {
		t.Fatalf("run status: %s", r.Status)
	}
	h.wantStatus(StatusError)
	h.reconcile()
	if len(h.queued()) != 0 {
		t.Fatal("a failed run must not start again by itself")
	}
	if err := h.e.Resolve(h.ctx, taskID, Person("u1"), ResolveRetry, ""); err != nil {
		t.Fatal(err)
	}
	h.theJob(JobTurn)
}

func TestWorkflowThatLeavesTheTaskInItsStateIsParked(t *testing.T) {
	def := yamlDef(t, `
name: once
on: { states: [Todo] }
roles: { worker: { max_attempts: 1 } }
steps:
  - { launch: worker, prompt: Work. }
`)
	h := newHarness(t, "Todo", def)
	h.reconcile()
	h.workspace()
	h.complete(h.theJob(JobTurn), "done")

	if len(h.queued()) != 0 || h.run() != nil {
		t.Fatal("the workflow must not start again while the task stays in Todo")
	}
	h.wantStatus(StatusNeedsInput)
}

func TestUnboundRoleNeedsAttention(t *testing.T) {
	h := newHarness(t, "Todo", templates(t, "implement")...)
	h.s.bindings[0].RoleAgents = map[string]string{}
	h.reconcile()
	a := h.wantAttention(AttentionConfig)
	if !strings.Contains(a.Reason, "implementer") {
		t.Fatalf("reason: %s", a.Reason)
	}
}

func TestTurnTimeoutNeedsAttention(t *testing.T) {
	h := newHarness(t, "Merging", templates(t, "merge")...)
	// merge is tracked: it needs a task context.
	h.s.contexts[taskID] = `{"daemonId":"daemon-1","workspace":{"path":"/ws/ENG-42","git":true},"roles":{},"deliveries":{}}`
	h.reconcile()
	turn := h.theJob(JobTurn)
	h.now = h.now.Add(91 * time.Minute)
	h.reconcile()
	if turn.Status != JobCancelled {
		t.Fatalf("the turn must be cancelled, got %s", turn.Status)
	}
	h.wantAttention(AttentionTimeout)
}

func TestMergeReturnedGoesBackToTheImplementerWithANote(t *testing.T) {
	h := newHarness(t, "Merging", templates(t, "merge", "implement")...)
	h.s.contexts[taskID] = `{"daemonId":"daemon-1","workspace":{"path":"/ws/ENG-42","base":"main","git":true},"roles":{"implementer":{"agentId":"agent-implementer","sessionId":"session-implementer"}},"deliveries":{}}`
	h.reconcile()
	h.deliver(h.theJob(JobTurn), "returned", "## PR\nhttps://example.test/pr/1\n## Merge\nConflict in export.go.\n")

	h.wantState("In Progress")
	turn := h.theJob(JobTurn)
	if turn.Spec.Role != "implementer" || !strings.Contains(turn.Spec.Prompt, "## Merge note") || !strings.Contains(turn.Spec.Prompt, "origin/main") {
		t.Fatalf("implementer turn after a returned merge:\n%s", turn.Spec.Prompt)
	}
}

func TestContextWithoutWorkspaceFollowsTheAgentToItsMachine(t *testing.T) {
	h := newHarness(t, "Todo", templates(t, "implement")...)
	// An earlier attempt chose a machine but never prepared a workspace there.
	h.s.contexts[taskID] = `{"daemonId":"daemon-gone","roles":{},"deliveries":{}}`
	h.reconcile()
	if job := h.theJob(JobWorkspace); job.Spec.DaemonID != "daemon-1" {
		t.Fatalf("the workspace job must go to the machine of the agent, got %s", job.Spec.DaemonID)
	}
}

func TestAgentOnAnotherMachineThanTheWorkspaceNeedsAttention(t *testing.T) {
	h := newHarness(t, "Todo", templates(t, "implement")...)
	h.s.contexts[taskID] = `{"daemonId":"daemon-2","workspace":{"path":"/ws/ENG-42","git":true},"roles":{},"deliveries":{}}`
	h.reconcile()
	a := h.wantAttention(AttentionConfig)
	if !strings.Contains(a.Reason, "different machine") {
		t.Fatalf("reason: %s", a.Reason)
	}
}

func TestJobsWithoutAnAgentGoToTheUserOfTheMachine(t *testing.T) {
	h := newHarness(t, "Todo", templates(t, "implement")...)
	h.reconcile()
	if job := h.theJob(JobWorkspace); job.Spec.DaemonID != "daemon-1" || job.Spec.UserID != "user-1" {
		t.Fatalf("workspace job: daemon %q, user %q", job.Spec.DaemonID, job.Spec.UserID)
	}
}

func TestAJobWithoutAnAgentOnTheMachineNeedsAttention(t *testing.T) {
	h := newHarness(t, "Todo", templates(t, "implement")...)
	h.s.noAgent = true
	h.reconcile()
	a := h.wantAttention(AttentionConfig)
	if !strings.Contains(a.Reason, "no agent") {
		t.Fatalf("reason: %s", a.Reason)
	}
}

func TestAgentOfAnotherUserOnTheSameDaemonIDNeedsAttention(t *testing.T) {
	h := newHarness(t, "Todo", templates(t, "implement")...)
	h.s.contexts[taskID] = `{"daemonId":"daemon-1","userId":"user-2","workspace":{"path":"/ws/ENG-42","git":true},"roles":{},"deliveries":{}}`
	h.reconcile()
	a := h.wantAttention(AttentionConfig)
	if !strings.Contains(a.Reason, "different machine") {
		t.Fatalf("reason: %s", a.Reason)
	}
}

func TestFailedTurnsTellTheReason(t *testing.T) {
	h := newHarness(t, "Todo", templates(t, "implement")...)
	h.reconcile()
	h.workspace()
	for i := 0; i < 3; i++ {
		h.failJob(h.theJob(JobTurn), "stack line\nError: the CLI is not installed correctly")
	}
	a := h.wantAttention(AttentionTurns)
	if !strings.Contains(a.Reason, "failed") {
		t.Fatalf("reason: %s", a.Reason)
	}
}

func TestRepositoryOnAnotherMachineNeedsAttention(t *testing.T) {
	h := newHarness(t, "Todo", templates(t, "implement")...)
	h.s.repos["user-1/daemon-gone"] = &Repo{Root: "/src/app", Base: "main"}
	h.reconcile()
	a := h.wantAttention(AttentionConfig)
	if !strings.Contains(a.Reason, "repository path") {
		t.Fatalf("reason: %s", a.Reason)
	}
	if len(h.queued()) != 0 {
		t.Fatal("no workspace job may be queued without the repository path")
	}
}

// Two users can send one daemon id: the path of the other user is not the
// path of the machine of the agent.
func TestRepositoryOfAnotherUserOfTheDaemonIDNeedsAttention(t *testing.T) {
	h := newHarness(t, "Todo", templates(t, "implement")...)
	h.s.repos["user-2/daemon-1"] = &Repo{Root: "/src/app", Base: "main"}
	h.reconcile()
	a := h.wantAttention(AttentionConfig)
	if !strings.Contains(a.Reason, "repository path") {
		t.Fatalf("reason: %s", a.Reason)
	}
	if len(h.queued()) != 0 {
		t.Fatal("no workspace job may be queued with the path of another user")
	}
}

func TestHandlerPromptNamesThePersonWhoWrote(t *testing.T) {
	h := newHarness(t, "Todo", templates(t, "implement")...)
	h.s.users["u-bob"] = "Bob Ray"
	h.reconcile()
	h.workspace()
	h.deliver(h.theJob(JobTurn), "blocked", handoff)
	h.wantAttention(AttentionStep)

	if err := h.e.PostMessageBy(h.ctx, taskID, Person("u-bob"), "Use CSV."); err != nil {
		t.Fatal(err)
	}
	if err := h.e.Resolve(h.ctx, taskID, Person("u-bob"), ResolveRestart, ""); err != nil {
		t.Fatal(err)
	}
	again := h.theJob(JobTurn)
	if !strings.Contains(again.Spec.Prompt, "The person <<COTASK_TEXT_") || !strings.Contains(again.Spec.Prompt, "\nBob Ray\n") || !strings.Contains(again.Spec.Prompt, "Use CSV.") {
		t.Fatalf("the handler needs the name of the person:\n%s", again.Spec.Prompt)
	}
	var resolved Event
	for _, ev := range h.s.events[taskID] {
		if ev.Type == EventResolved {
			resolved = ev
		}
	}
	if resolved.Payload["by"] != "user" || resolved.Payload["userId"] != "u-bob" {
		t.Fatalf("the choice names its person: %v", resolved.Payload)
	}
}
