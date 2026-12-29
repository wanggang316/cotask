package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/gump/cotask/server/internal/workflow"
)

// Deliver accepts the result that a role submits during a turn. The token
// identifies the turn. Only the delivery of the turn that a step waits for
// counts. A matching owner retry returns an empty task ID so that callers
// acknowledge it without running post-commit actions again.
func (e *Engine) Deliver(ctx context.Context, token, verdict, body string) (taskID string, err error) {
	return e.DeliverWithAsk(ctx, token, verdict, body, nil, 0, nil)
}

// DeliverWithAsk accepts a turn delivery that may include structured owner
// decision questions and quick-reply options.
func (e *Engine) DeliverWithAsk(ctx context.Context, token, verdict, body string, options []string, recommended int, questions []StructuredQuestion) (taskID string, err error) {
	err = e.store.EngineTx(ctx, func(tx Tx) error {
		ref, err := tx.JobByToken(ctx, token)
		if err != nil {
			return err
		}
		taskID = ref.TaskID
		o, err := e.load(ctx, tx, ref.TaskID)
		if err != nil {
			return err
		}
		if ref.Role == OwnerRole {
			verdict, body = strings.TrimSpace(verdict), strings.TrimSpace(body)
			replay, err := o.checkOwnerDelivery(ref, verdict, body)
			if err != nil {
				return err
			}
			if replay {
				taskID = ""
				return nil
			}
			if err := o.ownerReply(ref, verdict, body, options, recommended, questions); err != nil {
				return err
			}
			return o.finishOp()
		}
		if o.run == nil || o.run.ID != ref.RunID {
			return ErrNoActiveRun
		}
		c, step := o.waitingTurn(ref)
		if c == nil || step.Expect == nil {
			return ErrNotExpecting
		}
		if strings.TrimSpace(body) == "" {
			return &IncompleteError{Problems: []string{"the body is empty"}}
		}
		// Built-in worker question mediation: park the handler cursor in
		// WaitWorkerAnswer and wake the task owner before escalating to a person.
		// Workflows that explicitly declare "question" in Expect.Verdicts keep
		// their own branching behavior.
		if strings.EqualFold(strings.TrimSpace(verdict), "question") && !slices.Contains(step.Expect.Verdicts, "question") {
			o.tc.PendingWorkerQuestion = &WorkerQuestion{
				StepID:   step.ID,
				Role:     ref.Role,
				JobID:    ref.JobID,
				Question: strings.TrimSpace(body),
				AskedAt:  e.Now(),
			}
			c.Wait = &Wait{Kind: WaitWorkerAnswer, Role: ref.Role, Since: e.Now()}
			if err := o.event(EventDelivery, map[string]any{
				"role": ref.Role, "name": step.Expect.Delivery, "verdict": "question", "body": body,
				"stepId": step.ID,
			}); err != nil {
				return err
			}
			return o.finishOp()
		}
		problems := checkDelivery(step.Expect, verdict, body)
		if len(problems) > 0 && step.Expect.Strict {
			return &IncompleteError{Problems: problems}
		}

		o.tc.Deliveries[step.Expect.Delivery] = Delivery{
			Body: body, Verdict: verdict, Role: ref.Role,
			RunID: o.run.ID, StepID: step.ID, Token: token,
			Incomplete: len(problems) > 0, Problems: problems, At: e.Now(),
		}
		if len(problems) == 0 {
			o.run.State.Delivered = true
		}
		if err := o.event(EventDelivery, map[string]any{
			"role": ref.Role, "name": step.Expect.Delivery, "verdict": verdict, "body": body,
			"stepId": step.ID, "incomplete": len(problems) > 0, "problems": problems,
		}); err != nil {
			return err
		}
		// A complete delivery during attention lets the run continue.
		if o.run.Status == RunAttention && len(problems) == 0 {
			if a := o.run.State.Attention; a != nil && a.StepID == step.ID && a.Kind != AttentionStep {
				o.run.Status, o.run.State.Attention = RunRunning, nil
			}
		}
		return o.finishOp()
	})
	if err == nil && taskID != "" {
		e.changed(taskID)
	}
	return taskID, err
}

// waitingTurn returns the cursor and step that wait for the turn of ref.
func (o *op) waitingTurn(ref *JobRef) (*Cursor, *workflow.Step) {
	for i := range o.run.State.Cursors {
		c := &o.run.State.Cursors[i]
		if c.StepID == ref.StepID && c.Wait != nil && c.Wait.Kind == WaitTurn && c.Wait.JobID == ref.JobID {
			return c, o.ix.Step(c.StepID)
		}
	}
	return nil, nil
}

// checkDelivery lists what a delivery misses against its contract.
func checkDelivery(exp *workflow.Expect, verdict, body string) []string {
	var problems []string
	if len(exp.Verdicts) > 0 {
		ok := false
		for _, v := range exp.Verdicts {
			if v == verdict {
				ok = true
			}
		}
		if !ok {
			problems = append(problems, fmt.Sprintf("the verdict must be one of %s", strings.Join(exp.Verdicts, ", ")))
		}
	}
	if exp.Format == "json" {
		if !json.Valid([]byte(body)) {
			problems = append(problems, "the body is not valid JSON")
		}
		return problems
	}
	lines := map[string]bool{}
	for _, line := range strings.Split(body, "\n") {
		lines[strings.TrimSpace(line)] = true
	}
	for _, section := range exp.Sections {
		if !lines[strings.TrimSpace(section)] {
			problems = append(problems, fmt.Sprintf("the section %q is missing", section))
		}
	}
	return problems
}

// Resolve actions.
const (
	ResolveRetry  = "retry"
	ResolveAccept = "accept"
	ResolveSkip   = "skip"
	ResolveCancel = "cancel"
	// ResolveRestart ends the run and starts the workflow again from its
	// first step. The roles continue their sessions, and the next turn gets
	// the messages that the person wrote in the meantime.
	ResolveRestart = "restart"
)

// Resolve applies a person's decision to a run that needs attention, or to a
// task that is parked after a failed or finished run.
func (e *Engine) Resolve(ctx context.Context, taskID string, by Actor, action, verdict string) error {
	err := e.store.EngineTx(ctx, func(tx Tx) error {
		o, err := e.load(ctx, tx, taskID)
		if err != nil {
			return err
		}
		if err := o.resolve(by, action, verdict); err != nil {
			return err
		}
		return o.finishOp()
	})
	if err == nil {
		e.changed(taskID)
	}
	return err
}

func (o *op) resolve(by Actor, action, verdict string) error {
	resolved := func() error { return o.event(EventResolved, by.Stamp(map[string]any{"action": action})) }
	// A decision on the run answers what the owner asked.
	if o.tc != nil && o.tc.Owner != nil {
		o.tc.Owner.Ask = nil
	}
	if o.run == nil {
		// A parked task: retry starts the workflow again.
		if action == ResolveRetry && o.tc != nil && o.tc.ParkedState != "" {
			o.tc.ParkedState, o.tc.ParkedReason = "", ""
			return resolved()
		}
		return ErrNoActiveRun
	}

	if action == ResolveRestart {
		if err := resolved(); err != nil {
			return err
		}
		if o.tc != nil {
			o.tc.ParkedState, o.tc.ParkedReason = "", ""
		}
		// settle starts a new run, because the task is still in a state of
		// the workflow and a cancelled run does not park it.
		return o.cancelRun("restarted by a person")
	}

	if action == ResolveCancel {
		if err := resolved(); err != nil {
			return err
		}
		if err := o.cancelRun("cancelled by a person"); err != nil {
			return err
		}
		if o.tc != nil {
			o.tc.ParkedState, o.tc.ParkedReason = o.task.State, ParkedCancelled
		}
		return nil
	}

	a := o.run.State.Attention
	if o.run.Status != RunAttention || a == nil {
		return ErrInvalidAction
	}
	var c *Cursor
	for i := range o.run.State.Cursors {
		if o.run.State.Cursors[i].StepID == a.StepID {
			c = &o.run.State.Cursors[i]
		}
	}
	step := o.ix.Step(a.StepID)
	if c == nil || step == nil {
		return ErrInvalidAction
	}

	switch action {
	case ResolveRetry:
		// An attention step is a decision of the workflow; a retry would
		// only raise it again.
		if a.Kind == AttentionStep {
			return ErrInvalidAction
		}
		if c.Wait != nil && c.Wait.JobID != "" {
			if err := o.tx.CancelJob(o.ctx, c.Wait.JobID); err != nil {
				return err
			}
		}
		c.Wait = nil
		if step.Kind == workflow.KindWhile {
			delete(o.run.State.Loops, step.ID)
		}
		if a.Kind == AttentionLoop && o.tc != nil {
			o.tc.Backs = nil
		}
	case ResolveAccept:
		if a.Kind != AttentionIncomplete || step.Expect == nil {
			return ErrInvalidAction
		}
		d := o.tc.Deliveries[step.Expect.Delivery]
		if verdict != "" {
			d.Verdict = verdict
		}
		if len(step.Expect.Verdicts) > 0 {
			ok := false
			for _, v := range step.Expect.Verdicts {
				if v == d.Verdict {
					ok = true
				}
			}
			if !ok {
				return fmt.Errorf("%w: choose a verdict from %s", ErrInvalidAction, strings.Join(step.Expect.Verdicts, ", "))
			}
		}
		d.Incomplete, d.Problems = false, nil
		o.tc.Deliveries[step.Expect.Delivery] = d
		o.run.State.Delivered = true
	case ResolveSkip:
		if c.Wait != nil && c.Wait.JobID != "" {
			if err := o.tx.CancelJob(o.ctx, c.Wait.JobID); err != nil {
				return err
			}
		}
		o.record(step, "skipped", nil)
		o.run.Status, o.run.State.Attention = RunRunning, nil
		if err := resolved(); err != nil {
			return err
		}
		return o.next(c, step)
	default:
		return ErrInvalidAction
	}
	o.run.Status, o.run.State.Attention = RunRunning, nil
	return resolved()
}

// PostMessage records a message that a person wrote in the room, then
// reconciles, because a step can wait for it.
func (e *Engine) PostMessage(ctx context.Context, taskID, text string) error {
	return e.PostMessageBy(ctx, taskID, Actor{By: "user"}, text)
}

// PostMessageBy records a message of a person or of the owner.
func (e *Engine) PostMessageBy(ctx context.Context, taskID string, by Actor, text string) error {
	return e.Emit(ctx, taskID, Event{Type: EventMessage, Payload: by.Stamp(map[string]any{"text": text})})
}

// AnswerOwnerAsk records a person's structured answer(s) to an open owner ask,
// posts a readable reply in the room, and wakes the owner once all questions
// in the ask batch are answered.
func (e *Engine) AnswerOwnerAsk(ctx context.Context, taskID string, by Actor, answers []QuestionAnswer) (allAnswered bool, err error) {
	err = e.store.EngineTx(ctx, func(tx Tx) error {
		o, err := e.load(ctx, tx, taskID)
		if err != nil {
			return err
		}
		if o.tc == nil || o.tc.Owner == nil || o.tc.Owner.Ask == nil {
			return ErrNotExpecting
		}
		all, summary, err := applyStructuredAnswers(o.tc.Owner.Ask.Questions, answers, by.UserID, e.Now())
		if err != nil {
			return err
		}
		allAnswered = all
		payload := by.Stamp(map[string]any{"text": summary, "answers": answers})
		if err := o.event(EventMessage, payload); err != nil {
			return err
		}
		if all {
			o.tc.Owner.Ask = nil
			return o.finishOp()
		}
		return o.save()
	})
	if err == nil {
		e.changed(taskID)
	}
	return allAnswered, err
}

// PostMessageOnce writes a message of a person in the room once per client
// id (ADR 0017): a repeat changes nothing and wakes no one. An empty id
// writes the message every time.
func (e *Engine) PostMessageOnce(ctx context.Context, taskID string, by Actor, text, clientID string) error {
	if clientID == "" {
		return e.PostMessageBy(ctx, taskID, by, text)
	}
	ev := Event{Type: EventMessage, Payload: by.Stamp(map[string]any{"text": text, "clientId": clientID})}
	wrote := false
	err := e.store.EngineTx(ctx, func(tx Tx) error {
		// Check and append in the same transaction.
		found, err := tx.HasRoomMessage(ctx, taskID, by.UserID, clientID)
		if err != nil || found {
			return err
		}
		if err := tx.AppendEvent(ctx, taskID, ev); err != nil {
			return err
		}
		wrote = true
		return e.reconcile(ctx, tx, taskID)
	})
	if err == nil && wrote {
		e.changed(taskID)
	}
	return err
}

// Emit appends an event to the room of a task and reconciles the task.
func (e *Engine) Emit(ctx context.Context, taskID string, ev Event) error {
	err := e.store.EngineTx(ctx, func(tx Tx) error {
		if err := tx.AppendEvent(ctx, taskID, ev); err != nil {
			return err
		}
		return e.reconcile(ctx, tx, taskID)
	})
	if err == nil {
		e.changed(taskID)
	}
	return err
}

// Check the grant before comparing receipts. Knowing a previously accepted
// body must not let a retired turn acknowledge another request.
func (o *op) checkOwnerDelivery(ref *JobRef, verdict, body string) (bool, error) {
	if o.tc == nil || o.tc.Owner == nil {
		return false, ErrNotExpecting
	}
	os := o.tc.Owner
	if os.JobID != ref.JobID || !os.sameProject(o.task) {
		return false, ErrNotExpecting
	}
	set, err := o.tx.Settings(o.ctx, os.ProjectID)
	if err != nil {
		return false, err
	}
	if set.OwnerAgentID != os.AgentID || set.OwnerGeneration != os.Generation {
		return false, ErrNotExpecting
	}
	job, err := o.tx.Job(o.ctx, ref.JobID)
	if err != nil {
		return false, err
	}
	if !job.Active() {
		return false, ErrNotExpecting
	}
	if !os.Replied {
		return false, nil
	}
	events, err := o.tx.EventsAfter(o.ctx, o.task.ID, os.ReadSeq)
	if err != nil {
		return false, err
	}
	for _, ev := range events {
		if (ev.Type == EventMessage || ev.Type == EventQuiet) && ev.Payload["by"] == OwnerRole && ev.Payload["jobId"] == ref.JobID {
			if ev.Payload["status"] == verdict && ev.Payload["text"] == body {
				return true, nil
			}
			break
		}
	}
	return false, ErrNotExpecting
}

// SteerRoom sends a live mid-turn steer message to a running workflow handler,
// optionally interrupting and restarting the turn in its saved session, or
// reopens a parked/idle role session without creating a duplicate task.
func (e *Engine) SteerRoom(ctx context.Context, taskID string, by Actor, text, role string, interrupt, reopen bool) (mode string, err error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", &IncompleteError{Problems: []string{"steer message cannot be empty"}}
	}
	role = strings.TrimSpace(role)
	err = e.store.EngineTx(ctx, func(tx Tx) error {
		o, err := e.load(ctx, tx, taskID)
		if err != nil {
			return err
		}
		if o.tc == nil {
			o.tc = &Context{TaskID: taskID, Roles: map[string]*RoleState{}, Deliveries: map[string]Delivery{}}
		}
		payload := by.Stamp(map[string]any{"text": text, "steer": true})
		if role != "" {
			payload["role"] = role
		}
		if err := tx.AppendEvent(ctx, taskID, Event{Type: EventMessage, Payload: payload}); err != nil {
			return err
		}
		evs, err := tx.EventsAfter(ctx, taskID, 0)
		if err != nil {
			return err
		}
		var steerSeq int64
		if len(evs) > 0 {
			steerSeq = evs[len(evs)-1].Seq
		}

		// Locate active handler cursor if a run is active.
		var targetCursor *Cursor
		if o.run != nil {
			for i := range o.run.State.Cursors {
				c := &o.run.State.Cursors[i]
				if c.Wait == nil || c.Wait.Kind != WaitTurn {
					continue
				}
				if role == "" || strings.EqualFold(c.Wait.Role, role) {
					targetCursor = c
					break
				}
			}
		}

		switch {
		case targetCursor != nil && interrupt:
			if targetCursor.Wait.JobID != "" {
				if job, jerr := tx.Job(ctx, targetCursor.Wait.JobID); jerr == nil {
					absorb(o.role(targetCursor.Wait.Role), job)
				}
				if err := tx.CancelJob(ctx, targetCursor.Wait.JobID); err != nil {
					return err
				}
			}
			targetCursor.Wait = nil
			o.tc.PendingSteers = nil
			mode = "interrupted"
			return o.finishOp()
		case targetCursor != nil:
			o.tc.PendingSteers = append(o.tc.PendingSteers, PendingSteer{
				Seq:   steerSeq,
				JobID: targetCursor.Wait.JobID,
				Role:  targetCursor.Wait.Role,
				Text:  text,
			})
			mode = "steered"
			return tx.SaveContext(ctx, o.tc)
		case reopen || o.tc.ParkedState != "":
			o.tc.ParkedState, o.tc.ParkedReason = "", ""
			mode = "reopened"
			return o.finishOp()
		default:
			mode = "queued"
			return o.finishOp()
		}
	})
	if err == nil {
		e.changed(taskID)
	}
	return mode, err
}

// RoomSteerInputs returns unacknowledged live steer messages for a running
// handler job on taskID.
func (e *Engine) RoomSteerInputs(ctx context.Context, taskID, jobID string) ([]BotInput, error) {
	var out []BotInput
	err := e.store.EngineTx(ctx, func(tx Tx) error {
		tc, err := tx.Context(ctx, taskID)
		if err != nil || tc == nil {
			return err
		}
		for _, s := range tc.PendingSteers {
			if s.JobID == jobID && !s.Acked {
				out = append(out, BotInput{
					Seq:  s.Seq,
					Text: "Live steer message:\n" + fence(s.Text),
				})
			}
		}
		return nil
	})
	return out, err
}

// AcceptRoomSteerInputs acknowledges live steer messages delivered to jobID.
func (e *Engine) AcceptRoomSteerInputs(ctx context.Context, taskID, jobID string, seqs []int64) error {
	changed := false
	err := e.store.EngineTx(ctx, func(tx Tx) error {
		tc, err := tx.Context(ctx, taskID)
		if err != nil {
			return err
		}
		if tc == nil {
			return ErrNotExpecting
		}
		hasAnyForJob := false
		bySeq := map[int64]int{}
		for i, s := range tc.PendingSteers {
			if s.JobID == jobID {
				hasAnyForJob = true
				bySeq[s.Seq] = i
			}
		}
		if !hasAnyForJob {
			return ErrNotExpecting
		}
		var problems []string
		for _, seq := range seqs {
			idx, ok := bySeq[seq]
			if !ok {
				problems = append(problems, fmt.Sprintf("%d is not a pending steer for this turn", seq))
				continue
			}
			if !tc.PendingSteers[idx].Acked {
				tc.PendingSteers[idx].Acked = true
				changed = true
			}
		}
		if len(problems) > 0 {
			return &IncompleteError{Problems: problems}
		}
		if !changed {
			return nil
		}
		return tx.SaveContext(ctx, tc)
	})
	if err == nil && changed {
		e.changed(taskID)
	}
	return err
}

// ReplyWorker delivers an answer from the task owner (or a person) to a
// workflow handler parked in WaitWorkerAnswer, resuming the worker's saved
// session immediately.
func (e *Engine) ReplyWorker(ctx context.Context, taskID string, by Actor, answer string) error {
	answer = strings.TrimSpace(answer)
	if answer == "" {
		return &IncompleteError{Problems: []string{"answer cannot be empty"}}
	}
	err := e.store.EngineTx(ctx, func(tx Tx) error {
		o, err := e.load(ctx, tx, taskID)
		if err != nil {
			return err
		}
		if o.run == nil || o.tc == nil || o.tc.PendingWorkerQuestion == nil {
			return ErrNotExpecting
		}
		wq := o.tc.PendingWorkerQuestion
		payload := by.Stamp(map[string]any{
			"text":        answer,
			"workerReply": true,
			"role":        wq.Role,
		})
		if err := tx.AppendEvent(ctx, taskID, Event{Type: EventMessage, Payload: payload}); err != nil {
			return err
		}
		o.tc.PendingWorkerQuestion = nil
		if o.tc.Owner != nil {
			o.tc.Owner.Ask = nil
		}
		for i := range o.run.State.Cursors {
			c := &o.run.State.Cursors[i]
			if c.StepID == wq.StepID && c.Wait != nil && c.Wait.Kind == WaitWorkerAnswer {
				c.Wait = nil
				break
			}
		}
		return o.finishOp()
	})
	if err == nil {
		e.changed(taskID)
	}
	return err
}
