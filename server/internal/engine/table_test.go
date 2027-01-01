package engine

import (
	"strings"
	"testing"

	"github.com/gump/cotask/server/internal/workflow"
)

const built = "## Changes\nAdded export.\n"

func TestTableTaskGoesFromTodoToTheGateOfThePerson(t *testing.T) {
	h := newTableHarness(t, "Todo", "")
	h.reconcile()
	h.wantState("In Progress")
	h.workspace()

	if detail := h.s.status[taskID][1]; detail != "coder is working" {
		t.Fatalf("the room names the agent that works, got %q", detail)
	}
	build := h.workJob()
	if build.Spec.AgentID != "coder" {
		t.Fatalf("the build goes to the agent of the line, got %s", build.Spec.AgentID)
	}
	for _, want := range []string{"Follow the implement skill.", "`done`", "In Review", "`blocked`"} {
		if !strings.Contains(build.Spec.Prompt, want) {
			t.Fatalf("the prompt needs %q:\n%s", want, build.Spec.Prompt)
		}
	}
	if strings.Contains(build.Spec.Prompt, "`changes`") {
		t.Fatal("a line without a back state has no changes verdict")
	}
	h.deliver(build, workflow.VerdictDone, built)
	h.wantState("In Review")

	review := h.workJob()
	if review.Spec.AgentID != "critic" {
		t.Fatalf("the review goes to the agent of the line, got %s", review.Spec.AgentID)
	}
	if !strings.Contains(review.Spec.Prompt, "Added export.") || !strings.Contains(review.Spec.Prompt, "From coder") {
		t.Fatalf("the reviewer needs the result of the builder:\n%s", review.Spec.Prompt)
	}
	h.deliver(review, workflow.VerdictDone, "## Standards\nNone.\n")

	// Without an owner, the state of the owner is a gate for the person.
	h.wantState("Reviewed")
	h.wantStatus(StatusNeedsInput)
	h.noOwnerJob()
}

func TestTableReviewSendsTheTaskBackToTheSessionOfTheBuilder(t *testing.T) {
	h := newTableHarness(t, "Todo", "")
	h.reconcile()
	h.workspace()
	h.deliver(h.workJob(), workflow.VerdictDone, built)
	h.deliver(h.workJob(), workflow.VerdictChanges, "## Standards\n1. The export has no test.\n")
	h.wantState("In Progress")

	fix := h.workJob()
	if fix.Spec.AgentID != "coder" || fix.Spec.PriorSessionID == "" {
		t.Fatalf("the builder must continue its session: %+v", fix.Spec)
	}
	if !strings.Contains(fix.Spec.Prompt, "The export has no test.") {
		t.Fatalf("the builder needs the findings:\n%s", fix.Spec.Prompt)
	}
	h.deliver(fix, workflow.VerdictDone, built)
	h.wantState("In Review")
	if again := h.workJob(); again.Spec.PriorSessionID == "" {
		t.Fatal("the reviewer must continue its session")
	}
}

func TestTableBackLimitAsksForAttention(t *testing.T) {
	h := newTableHarness(t, "Todo", "")
	h.reconcile()
	h.workspace()
	for i := 0; i < workflow.MaxBackMoves; i++ {
		h.deliver(h.workJob(), workflow.VerdictDone, built)
		h.deliver(h.workJob(), workflow.VerdictChanges, "## Standards\n1. Still wrong.\n")
		h.wantState("In Progress")
	}
	h.deliver(h.workJob(), workflow.VerdictDone, built)
	h.deliver(h.workJob(), workflow.VerdictChanges, "## Standards\n1. Still wrong.\n")
	h.wantState("In Review")
	h.wantAttention(AttentionLoop)

	// A retry by a person gives the loop a new start.
	if err := h.e.Resolve(h.ctx, taskID, Person("u1"), ResolveRetry, ""); err != nil {
		t.Fatal(err)
	}
	h.wantState("In Progress")
}

func TestTableDoneTaskIsCleaned(t *testing.T) {
	h := newTableHarness(t, "Todo", "")
	h.reconcile()
	h.workspace()
	h.move("Done")
	cleanup := h.theJob(JobWorkspace)
	if cleanup.Spec.Workspace == nil || cleanup.Spec.Workspace.Op != "cleanup" {
		t.Fatalf("expected cleanup job on done, got %+v", cleanup.Spec.Workspace)
	}
	if _, ok := h.s.contexts[taskID]; !ok {
		t.Fatal("the context of a done task must remain tracked while cleanup is in flight")
	}
	cleanup.Status = JobCompleted
	cleanup.Output = `{}`
	h.reconcile()
	if _, ok := h.s.contexts[taskID]; ok {
		t.Fatal("the context of a done task must be deleted after cleanup completes")
	}
}

func TestOwnerWakesOnAMessageInBacklogAndAsksThePerson(t *testing.T) {
	h := newTableHarness(t, "Backlog", "boss")
	h.reconcile()
	h.noOwnerJob() // a task that nobody discusses costs no turn

	h.say("I need an export of the board.")
	turn := h.ownerJob()
	if turn.Spec.AgentID != "boss" {
		t.Fatalf("the owner turn goes to the owner agent, got %s", turn.Spec.AgentID)
	}
	for _, want := range []string{"You are the owner", "Follow the owner skill.", "I need an export of the board.", "Follow the clarify skill.", "- State: <<COTASK_TEXT_", "\nTodo\n", "\ncoder\n"} {
		if !strings.Contains(turn.Spec.Prompt, want) {
			t.Fatalf("the owner prompt needs %q:\n%s", want, turn.Spec.Prompt)
		}
	}
	h.wantStatus(StatusWorking)

	h.deliver(turn, OwnerWaiting, "Which format: CSV or JSON?")
	h.wantStatus(StatusNeedsInput)
	h.noOwnerJob() // the reply of the owner does not wake the owner

	h.say("CSV.")
	next := h.ownerJob()
	if next.Spec.PriorSessionID == "" {
		t.Fatal("the owner continues its session")
	}
	if strings.Contains(next.Spec.Prompt, "You are the owner") || !strings.Contains(next.Spec.Prompt, "CSV.") {
		t.Fatalf("the second turn gets only the news:\n%s", next.Spec.Prompt)
	}
}

func TestOwnerAcceptsInReviewedAndTheMergeStarts(t *testing.T) {
	h := newTableHarness(t, "Todo", "boss")
	h.reconcile()
	h.workspace()
	h.deliver(h.workJob(), workflow.VerdictDone, built)
	h.deliver(h.workJob(), workflow.VerdictDone, "## Standards\nNone.\n")
	h.wantState("Reviewed")

	turn := h.ownerJob()
	for _, want := range []string{"entered the state <<COTASK_TEXT_", "\nReviewed\n", "Follow the accept skill.", "Added export.", "Next state: <<COTASK_TEXT_", "\nMerging\n"} {
		if !strings.Contains(turn.Spec.Prompt, want) {
			t.Fatalf("the owner prompt needs %q:\n%s", want, turn.Spec.Prompt)
		}
	}
	h.wantStatus(StatusWorking)

	// The owner approves: it moves the task, then replies.
	h.move("Merging")
	h.deliver(turn, OwnerHandled, "Approved: the evidence covers each criterion.")
	h.wantState("Merging")
	land := h.workJob()
	if land.Spec.AgentID != "coder" || !strings.Contains(land.Spec.Prompt, "Follow the land skill.") {
		t.Fatalf("the merge goes to the agent of the line: %+v", land.Spec)
	}
	h.noOwnerJob()
}

func TestOwnerTakesOverAnAttentionOnceThenThePersonGetsIt(t *testing.T) {
	h := newTableHarness(t, "Todo", "boss")
	h.reconcile()
	h.workspace()
	h.deliver(h.workJob(), workflow.VerdictBlocked, "I need the name of the export format.")
	h.wantAttention(AttentionStep)

	// The owner gets the problem first; the person is not asked yet.
	turn := h.ownerJob()
	if !strings.Contains(turn.Spec.Prompt, "needs help") || !strings.Contains(turn.Spec.Prompt, "name of the export format") {
		t.Fatalf("the owner needs the problem and the result:\n%s", turn.Spec.Prompt)
	}
	h.wantStatus(StatusWorking)

	// The owner answers in the room and starts the state again.
	if err := h.e.PostMessageBy(h.ctx, taskID, Actor{By: OwnerRole}, "The format is CSV."); err != nil {
		t.Fatal(err)
	}
	if err := h.e.Resolve(h.ctx, taskID, Actor{By: OwnerRole}, ResolveRestart, ""); err != nil {
		t.Fatal(err)
	}
	h.deliver(turn, OwnerHandled, "I answered the question and started the work again.")
	again := h.workJob()
	if !strings.Contains(again.Spec.Prompt, "The owner of the task:\nThe format is CSV.") {
		t.Fatalf("the handler needs the answer of the owner:\n%s", again.Spec.Prompt)
	}

	// The same problem comes back: now it is for the person.
	h.deliver(again, workflow.VerdictBlocked, "I still cannot continue.")
	h.wantAttention(AttentionStep)
	h.noOwnerJob()
	h.wantStatus(StatusNeedsInput)
}

func TestOwnerEscalationShowsItsTextToThePerson(t *testing.T) {
	h := newTableHarness(t, "Todo", "boss")
	h.reconcile()
	h.workspace()
	h.deliver(h.workJob(), workflow.VerdictDone, built)
	h.deliver(h.workJob(), workflow.VerdictDone, "## Standards\nNone.\n")
	h.deliver(h.ownerJob(), OwnerEscalate, "The change has a data migration. Please look at it before the merge.")

	h.wantState("Reviewed")
	h.wantStatus(StatusNeedsInput)
	if detail := h.s.status[taskID][1]; !strings.Contains(detail, "data migration") {
		t.Fatalf("the person must see what the owner needs, got %q", detail)
	}
	// The person approves. The question is answered.
	h.move("Merging")
	h.wantStatus(StatusWorking)
}

func TestOwnerTurnWithoutAReplyIsTriedAgainThenEscalates(t *testing.T) {
	h := newTableHarness(t, "Backlog", "boss")
	h.say("Make an export.")
	first := h.ownerJob()
	h.failJob(first, "Error: the CLI does not run")
	second := h.ownerJob()
	if second.ID == first.ID || !strings.Contains(second.Spec.Prompt, "Make an export.") {
		t.Fatalf("the second attempt gets the same events:\n%s", second.Spec.Prompt)
	}
	h.failJob(second, "Error: the CLI does not run")
	h.noOwnerJob()
	h.wantStatus(StatusNeedsInput)
	if detail := h.s.status[taskID][1]; !strings.Contains(detail, "the agent turn failed") {
		t.Fatalf("the person must see a safe category when the owner failed, got %q", detail)
	}
}

func TestOwnerOutputIsItsReplyWhenItForgetsTheCommand(t *testing.T) {
	h := newTableHarness(t, "Backlog", "boss")
	h.say("Make an export.")
	h.complete(h.ownerJob(), "The spec is saved.")
	h.noOwnerJob()
	last := h.s.events[taskID][len(h.s.events[taskID])-1]
	if last.Type != EventMessage || last.Payload["by"] != OwnerRole || last.Payload["text"] != "The spec is saved." {
		t.Fatalf("the output must become a message of the owner: %+v", last)
	}
}

func TestSubtaskEventWakesTheOwnerOfTheParent(t *testing.T) {
	h := newTableHarness(t, "Backlog", "boss")
	ev := Event{Type: EventSubtask, Payload: map[string]any{"identifier": "ENG-43", "title": "Export header", "state": "Done"}}
	if err := h.e.Emit(h.ctx, taskID, ev); err != nil {
		t.Fatal(err)
	}
	if turn := h.ownerJob(); !strings.Contains(turn.Spec.Prompt, "ENG-43") {
		t.Fatalf("the owner needs the sub-task:\n%s", turn.Spec.Prompt)
	}
}

func TestOwnerPromptNamesThePersonWhoWrote(t *testing.T) {
	h := newTableHarness(t, "Backlog", "boss")
	h.s.users["u-ann"] = "Ann Lee"
	h.reconcile()
	if err := h.e.PostMessageBy(h.ctx, taskID, Person("u-ann"), "I need an export of the board."); err != nil {
		t.Fatal(err)
	}
	turn := h.ownerJob()
	for _, want := range []string{"The person <<COTASK_TEXT_", "\nAnn Lee\n", "wrote in the room.", "wrote:\n"} {
		if !strings.Contains(turn.Spec.Prompt, want) {
			t.Fatalf("the owner prompt needs %q:\n%s", want, turn.Spec.Prompt)
		}
	}
}
