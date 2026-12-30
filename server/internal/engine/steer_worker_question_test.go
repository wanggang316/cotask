package engine

import (
	"errors"
	"strings"
	"testing"
)

func TestSteerInterruptReconcilesAlreadyCompletedJob(t *testing.T) {
	def := yamlDef(t, `
name: once-done
on: { states: [Todo] }
roles: { worker: { max_attempts: 1 } }
steps:
  - { id: work, launch: worker, prompt: Do the work. }
  - { id: ship, transition: { state: In Review } }
`)
	h := newHarness(t, "Todo", def)
	h.reconcile()
	h.workspace()

	j := h.theJob(JobTurn)
	// Simulate the race where the daemon completes the turn job immediately
	// before SteerRoom(interrupt=true) enters the transaction, without an
	// intervening Reconcile call.
	j.Status = JobCompleted
	j.Output = "finished cleanly"
	j.SessionID = "session-worker"

	mode, err := h.e.SteerRoom(h.ctx, taskID, Person("u1"), "Late interrupt", "", true, false)
	if err != nil {
		t.Fatalf("SteerRoom: %v", err)
	}
	if mode != "reconciled" {
		t.Fatalf("mode = %q, want reconciled", mode)
	}
	if j.Status != JobCompleted {
		t.Fatalf("already-completed job must not be cancelled, got %s", j.Status)
	}
	h.wantState("In Review")
}

func setupParallelCursorsHarness(t *testing.T, owner string) (*harness, *fakeJob, *fakeJob) {
	t.Helper()
	def := yamlDef(t, `
name: parallel-test
on: { states: [Todo] }
roles:
  role_a: { max_attempts: 3 }
  role_b: { max_attempts: 3 }
steps:
  - { id: step_a, launch: role_a, prompt: Work on part A., resume_prompt: Continue A., expect: { delivery: out_a, verdicts: [done, blocked] } }
  - { id: step_b, launch: role_b, prompt: Work on part B., resume_prompt: Continue B., expect: { delivery: out_b, verdicts: [done, blocked] } }
`)
	h := newHarness(t, "Todo", def)
	h.s.agents["agent-role_a"] = &Agent{ID: "agent-role_a", Name: "alpha", DaemonID: "daemon-1", UserID: "user-1"}
	h.s.agents["agent-role_b"] = &Agent{ID: "agent-role_b", Name: "beta", DaemonID: "daemon-1", UserID: "user-1"}
	h.s.bindings[0].RoleAgents["role_a"] = "agent-role_a"
	h.s.bindings[0].RoleAgents["role_b"] = "agent-role_b"
	if owner != "" {
		h.s.agents[owner] = &Agent{ID: owner, Name: owner, DaemonID: "daemon-1", UserID: "user-1"}
		h.s.skills["owner"] = &Skill{ID: "owner", Name: "owner", Content: "Follow the owner skill."}
		h.s.settings = Settings{OwnerAgentID: owner, OwnerMayMerge: true}
	}

	h.reconcile()
	h.workspace()

	jobA := h.theJob(JobTurn)
	if jobA.Spec.Role != "role_a" {
		t.Fatalf("expected role_a first, got %s", jobA.Spec.Role)
	}

	// Manually add a second concurrent WaitTurn cursor for role_b on the same active run,
	// exercising multi-cursor run isolation in SteerRoom and ReplyWorker.
	jobBID, err := h.s.Enqueue(h.ctx, JobSpec{
		Kind: JobTurn, TaskID: taskID, RunID: h.run().ID, StepID: "step_b", Role: "role_b",
		DaemonID: "daemon-1", AgentID: "agent-role_b", UserID: "user-1",
		Prompt: "Work on part B.", Token: "tok-role_b", WorkDir: "/ws/ENG-42",
	})
	if err != nil {
		t.Fatalf("enqueue jobB: %v", err)
	}
	run := h.run()
	run.State.Cursors = append(run.State.Cursors, Cursor{
		StepID: "step_b",
		Wait: &Wait{
			Kind:     WaitTurn,
			Role:     "role_b",
			JobID:    jobBID,
			Token:    "tok-role_b",
			Attempts: 1,
		},
	})
	if err := h.s.SaveRun(h.ctx, run); err != nil {
		t.Fatalf("save run: %v", err)
	}
	return h, jobA, h.s.jobs[jobBID]
}

func TestSteerInterruptScopesCancelAndPendingSteersToTargetRole(t *testing.T) {
	h, jobA, jobB := setupParallelCursorsHarness(t, "")

	// Queue live steer messages on both parallel roles.
	if _, err := h.e.SteerRoom(h.ctx, taskID, Person("u1"), "Steer note for A", "role_a", false, false); err != nil {
		t.Fatalf("steer A: %v", err)
	}
	if _, err := h.e.SteerRoom(h.ctx, taskID, Person("u1"), "Steer note for B", "role_b", false, false); err != nil {
		t.Fatalf("steer B: %v", err)
	}

	// Interrupt ONLY role_a.
	if _, err := h.e.SteerRoom(h.ctx, taskID, Person("u1"), "Pivot A immediately", "role_a", true, false); err != nil {
		t.Fatalf("interrupt A: %v", err)
	}

	if jobA.Status != JobCancelled {
		t.Fatalf("jobA should be cancelled, got %s", jobA.Status)
	}
	if jobB.Status != JobQueued {
		t.Fatalf("jobB must stay queued when interrupting role_a, got %s", jobB.Status)
	}

	tc, err := h.s.Context(h.ctx, taskID)
	if err != nil {
		t.Fatal(err)
	}
	var keptB, keptA bool
	for _, ps := range tc.PendingSteers {
		if ps.JobID == jobB.ID && strings.Contains(ps.Text, "Steer note for B") {
			keptB = true
		}
		if ps.JobID == jobA.ID {
			keptA = true
		}
	}
	if !keptB {
		t.Fatalf("role_b pending steer was lost: %+v", tc.PendingSteers)
	}
	if keptA {
		t.Fatalf("cancelled jobA pending steer should have been removed: %+v", tc.PendingSteers)
	}
}

func TestParallelWorkerQuestionsTrackedPerCursorAndResumedIndividually(t *testing.T) {
	h, jobA, jobB := setupParallelCursorsHarness(t, "boss")

	// Both parallel cursors deliver verdict "question".
	if _, err := h.e.Deliver(h.ctx, jobA.Spec.Token, "question", "Which API token header?"); err != nil {
		t.Fatalf("deliver question A: %v", err)
	}
	jobA.Status, jobA.SessionID = JobCompleted, "session-role_a"
	if _, err := h.e.Deliver(h.ctx, jobB.Spec.Token, "question", "Which SQL index name?"); err != nil {
		t.Fatalf("deliver question B: %v", err)
	}
	jobB.Status, jobB.SessionID = JobCompleted, "session-role_b"
	h.reconcile()

	tc, err := h.s.Context(h.ctx, taskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tc.PendingWorkerQuestions) != 2 {
		t.Fatalf("expected 2 pending worker questions, got %+v", tc.PendingWorkerQuestions)
	}
	var qA, qB *WorkerQuestion
	for i := range tc.PendingWorkerQuestions {
		q := &tc.PendingWorkerQuestions[i]
		if q.Role == "role_a" {
			qA = q
		} else if q.Role == "role_b" {
			qB = q
		}
	}
	if qA == nil || qB == nil || qA.ID == "" || qB.ID == "" || qA.ID == qB.ID {
		t.Fatalf("expected distinct question IDs for role_a and role_b, got %+v", tc.PendingWorkerQuestions)
	}

	// The first owner turn was queued on jobA's question; finishing it wakes
	// the next owner turn on jobB's question with BOTH pending question IDs.
	ownerTurn1 := h.ownerJob()
	if !strings.Contains(ownerTurn1.Spec.Prompt, "--question-id "+qA.ID) {
		t.Fatalf("first owner prompt missing qA:\n%s", ownerTurn1.Spec.Prompt)
	}
	if _, err := h.e.Deliver(h.ctx, ownerTurn1.Spec.Token, OwnerHandled, "Reviewing question A."); err != nil {
		t.Fatalf("owner deliver 1: %v", err)
	}
	ownerTurn1.Status, ownerTurn1.SessionID = JobCompleted, "session-boss"
	h.reconcile()
	ownerTurn2 := h.ownerJob()
	if !strings.Contains(ownerTurn2.Spec.Prompt, "--question-id "+qA.ID) || !strings.Contains(ownerTurn2.Spec.Prompt, "--question-id "+qB.ID) {
		t.Fatalf("second owner prompt missing both question IDs:\n%s", ownerTurn2.Spec.Prompt)
	}

	// Replying without questionId or role must fail with AmbiguousWorkerQuestionError.
	err = h.e.ReplyWorker(h.ctx, taskID, Actor{By: OwnerRole}, "ambiguous answer", "", "")
	var amb *AmbiguousWorkerQuestionError
	if !errors.As(err, &amb) || len(amb.Pending) != 2 {
		t.Fatalf("expected AmbiguousWorkerQuestionError with 2 pending, got %v", err)
	}

	// Answering qA resumes ONLY role_a while role_b stays parked in WaitWorkerAnswer.
	if err := h.e.ReplyWorker(h.ctx, taskID, Actor{By: OwnerRole}, "Use X-Api-Key", qA.ID, ""); err != nil {
		t.Fatalf("reply qA: %v", err)
	}
	run := h.run()
	if run == nil || len(run.State.Cursors) != 2 {
		t.Fatalf("expected 2 cursors, got %+v", run)
	}
	if run.State.Cursors[0].Wait == nil || run.State.Cursors[0].Wait.Kind != WaitTurn || run.State.Cursors[0].Wait.Role != "role_a" {
		t.Fatalf("cursor 0 (role_a) should have resumed WaitTurn, got %+v", run.State.Cursors[0].Wait)
	}
	if run.State.Cursors[1].Wait == nil || run.State.Cursors[1].Wait.Kind != WaitWorkerAnswer || run.State.Cursors[1].Wait.Role != "role_b" {
		t.Fatalf("cursor 1 (role_b) must remain parked in WaitWorkerAnswer, got %+v", run.State.Cursors[1].Wait)
	}
	newJobA := h.s.jobs[run.State.Cursors[0].Wait.JobID]
	if newJobA == nil || !strings.Contains(newJobA.Spec.Prompt, "Use X-Api-Key") {
		t.Fatalf("resumed role_a prompt missing answer: %+v", newJobA)
	}

	// Now only qB remains, so replying without questionId auto-matches qB and resumes role_b.
	if err := h.e.ReplyWorker(h.ctx, taskID, Actor{By: OwnerRole}, "Use idx_users_email", "", ""); err != nil {
		t.Fatalf("reply remaining qB: %v", err)
	}
	run = h.run()
	if run.State.Cursors[1].Wait == nil || run.State.Cursors[1].Wait.Kind != WaitTurn || run.State.Cursors[1].Wait.Role != "role_b" {
		t.Fatalf("cursor 1 (role_b) should have resumed WaitTurn, got %+v", run.State.Cursors[1].Wait)
	}
	newJobB := h.s.jobs[run.State.Cursors[1].Wait.JobID]
	if newJobB == nil || !strings.Contains(newJobB.Spec.Prompt, "Use idx_users_email") {
		t.Fatalf("resumed role_b prompt missing answer: %+v", newJobB)
	}
	tc, err = h.s.Context(h.ctx, taskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tc.PendingWorkerQuestions) != 0 {
		t.Fatalf("expected 0 pending worker questions after answering both, got %+v", tc.PendingWorkerQuestions)
	}
}

func countEventsOfType(events []Event, typ string) int {
	n := 0
	for _, ev := range events {
		if ev.Type == typ {
			n++
		}
	}
	return n
}

func TestWorkerQuestionWithoutOwnerNeedsInputAndNotifiesOnce(t *testing.T) {
	h := newTableHarness(t, "Todo", "")
	h.reconcile()
	h.workspace()

	worker := h.workJob()
	h.deliver(worker, "question", "Should empty cells be quoted?")

	h.wantStatus(StatusNeedsInput)
	if detail := h.s.status[taskID][1]; !strings.Contains(detail, "waits for your answer") {
		t.Fatalf("status detail = %q, want role waits for your answer", detail)
	}
	if got := countEventsOfType(h.s.events[taskID], EventWorkerQuestionNeedsInput); got != 1 {
		t.Fatalf("worker question needs-input events = %d, want 1 (events: %v)", got, h.eventTypes())
	}

	// Sweeping again must not emit duplicate notifications.
	h.reconcile()
	if got := countEventsOfType(h.s.events[taskID], EventWorkerQuestionNeedsInput); got != 1 {
		t.Fatalf("duplicate notification after sweep: got %d, want 1", got)
	}
}

func TestWorkerQuestionOwnerMediationLifecycleAndFallbacks(t *testing.T) {
	t.Run("owner finishes handled without answering", func(t *testing.T) {
		h := newTableHarness(t, "Todo", "boss")
		h.reconcile()
		h.workspace()

		worker := h.workJob()
		if _, err := h.e.Deliver(h.ctx, worker.Spec.Token, "question", "Use RFC 4180 escaping?"); err != nil {
			t.Fatalf("deliver question: %v", err)
		}
		worker.Status, worker.SessionID = JobCompleted, "sess-worker"
		h.reconcile()

		// While the owner is actively mediating, status is working and no human escalation event fires.
		h.wantStatus(StatusWorking)
		if detail := h.s.status[taskID][1]; detail != "owner is evaluating a worker question" {
			t.Fatalf("status detail while owner busy = %q", detail)
		}
		if got := countEventsOfType(h.s.events[taskID], EventWorkerQuestionNeedsInput); got != 0 {
			t.Fatalf("unexpected early notification while owner busy: %d", got)
		}

		// Owner finishes handled without calling reply-worker.
		ownerTurn := h.ownerJob()
		h.deliver(ownerTurn, OwnerHandled, "Reviewed the note.")

		h.wantStatus(StatusNeedsInput)
		if detail := h.s.status[taskID][1]; !strings.Contains(detail, "waits for your answer") {
			t.Fatalf("status detail after owner ignored question = %q", detail)
		}
		if got := countEventsOfType(h.s.events[taskID], EventWorkerQuestionNeedsInput); got != 1 {
			t.Fatalf("expected 1 needs-input event after owner finished without answering, got %d", got)
		}

		h.reconcile()
		if got := countEventsOfType(h.s.events[taskID], EventWorkerQuestionNeedsInput); got != 1 {
			t.Fatalf("duplicate notification after sweep: got %d", got)
		}
	})

	t.Run("owner escalates avoids duplicate notification", func(t *testing.T) {
		h := newTableHarness(t, "Todo", "boss")
		h.reconcile()
		h.workspace()

		worker := h.workJob()
		h.deliver(worker, "question", "Which format?")
		ownerTurn := h.ownerJob()
		h.deliver(ownerTurn, OwnerEscalate, "Please choose CSV or JSON.")

		h.wantStatus(StatusNeedsInput)
		if detail := h.s.status[taskID][1]; detail != "Please choose CSV or JSON." {
			t.Fatalf("status detail = %q, want owner ask summary", detail)
		}
		if got := countEventsOfType(h.s.events[taskID], EventWorkerQuestionNeedsInput); got != 0 {
			t.Fatalf("owner escalate already notified; expected 0 extra worker question events, got %d", got)
		}
	})

	t.Run("owner archived falls back to needs input and human reply resumes worker", func(t *testing.T) {
		h := newTableHarness(t, "Todo", "boss")
		h.s.agents["boss"].Archived = true
		h.reconcile()
		h.workspace()

		worker := h.workJob()
		h.deliver(worker, "question", "Include header row?")

		h.wantStatus(StatusNeedsInput)
		if got := countEventsOfType(h.s.events[taskID], EventWorkerQuestionNeedsInput); got != 1 {
			t.Fatalf("expected 1 needs-input event when owner archived, got %d", got)
		}

		tc, err := h.s.Context(h.ctx, taskID)
		if err != nil || len(tc.PendingWorkerQuestions) != 1 {
			t.Fatalf("pending questions = %+v, err=%v", tc, err)
		}
		qid := tc.PendingWorkerQuestions[0].ID

		// Person replies directly: worker resumes and archived owner must not re-raise Ask.
		if err := h.e.ReplyWorker(h.ctx, taskID, Person("u1"), "Yes, include headers.", qid, ""); err != nil {
			t.Fatalf("ReplyWorker: %v", err)
		}
		h.wantStatus(StatusWorking)
		resumed := h.workJob()
		if !strings.Contains(resumed.Spec.Prompt, "Yes, include headers.") {
			t.Fatalf("resumed prompt missing answer: %s", resumed.Spec.Prompt)
		}
	})

	t.Run("owner at max turns falls back to needs input and notifies once", func(t *testing.T) {
		h := newTableHarness(t, "Todo", "boss")
		h.reconcile()
		h.workspace()

		tc, err := h.s.Context(h.ctx, taskID)
		if err != nil {
			t.Fatal(err)
		}
		tc.Owner = &OwnerState{AgentID: "boss", Turns: ownerMaxTurns}
		if err := h.s.SaveContext(h.ctx, tc); err != nil {
			t.Fatal(err)
		}

		worker := h.workJob()
		h.deliver(worker, "question", "Should we keep trailing newlines?")

		h.wantStatus(StatusNeedsInput)
		if got := countEventsOfType(h.s.events[taskID], EventWorkerQuestionNeedsInput); got != 1 {
			t.Fatalf("expected 1 needs-input event at owner max turns, got %d", got)
		}
	})
}
