package engine

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/gump/cotask/server/internal/workflow"
)

// maxStarts bounds how many runs one Reconcile call can start for a task. A
// chain of workflows (implement, then review-loop) passes through it; a
// configuration that never settles stops here and waits for the next call.
const maxStarts = 4

// Engine reconciles tasks with the workflows of their project.
type Engine struct {
	store Store
	// Now and NewID are replaceable in tests.
	Now   func() time.Time
	NewID func() string
	// OnChange is called after an operation committed changes to a room.
	OnChange func(taskID string)
	// OnBotChange is called after an operation committed changes to the
	// channel of a project.
	OnBotChange func(projectID string, publishStatus bool)
}

// New returns an engine over the store.
func New(store Store) *Engine {
	return &Engine{
		store: store,
		Now:   func() time.Time { return time.Now().UTC() },
		NewID: func() string { return ulid.Make().String() },
	}
}

func (e *Engine) changed(taskID string) {
	if e.OnChange != nil {
		e.OnChange(taskID)
	}
}

// Reconcile makes the active run of a task agree with the workflow that the
// task's state triggers, and moves the run as far as it can go. It is
// idempotent: a second call with no new fact changes nothing.
func (e *Engine) Reconcile(ctx context.Context, taskID string) error {
	err := e.store.EngineTx(ctx, func(tx Tx) error {
		return e.reconcile(ctx, tx, taskID)
	})
	if err == nil {
		e.changed(taskID)
	}
	return err
}

// Sweep reconciles every task that can have work to do and retries any
// persisted workspace_cleanups records (including detached delete/ErrNoAgent
// cleanups). One failing task does not stop the others; the first error is
// returned at the end.
func (e *Engine) Sweep(ctx context.Context) error {
	var first error
	if err := e.store.EngineTx(ctx, func(tx Tx) error {
		return tx.SweepWorkspaceCleanups(ctx)
	}); err != nil {
		first = err
	}
	var ids []string
	if err := e.store.EngineTx(ctx, func(tx Tx) error {
		var err error
		ids, err = tx.SweepTaskIDs(ctx)
		return err
	}); err != nil {
		if first == nil {
			first = err
		}
		return first
	}
	for _, id := range ids {
		if err := e.Reconcile(ctx, id); err != nil && first == nil {
			first = fmt.Errorf("task %s: %w", id, err)
		}
	}
	return first
}

// op is the state of one engine operation on one task.
type op struct {
	e   *Engine
	ctx context.Context
	tx  Tx

	task     *Task
	bindings []Binding
	tc       *Context // task context, nil when the task has none
	run      *Run     // active run, nil when the task has none
	binding  *Binding // the binding of run
	ix       *workflow.Index
}

func (e *Engine) load(ctx context.Context, tx Tx, taskID string) (*op, error) {
	o := &op{e: e, ctx: ctx, tx: tx}
	var err error
	if o.task, err = tx.Task(ctx, taskID); err != nil {
		return nil, err
	}
	if o.task.ProjectID != "" {
		if o.bindings, err = tx.Bindings(ctx, o.task.ProjectID); err != nil {
			return nil, err
		}
	}
	// Synthesize direct: bindings ONLY when the task has no project or its
	// project has zero workflows and zero state-table handlers.
	if o.task.ProjectID == "" || len(o.bindings) == 0 {
		direct, err := o.directBindings()
		if err != nil {
			return nil, err
		}
		o.bindings = direct
	}
	if o.tc, err = tx.Context(ctx, taskID); err != nil {
		return nil, err
	}
	if o.run, err = tx.ActiveRun(ctx, taskID); err != nil {
		return nil, err
	}
	if o.run != nil {
		if err := o.bind(); err != nil {
			return nil, err
		}
	}
	return o, nil
}

func (o *op) directStateGroups() (todo, inProgress, terminal []string, err error) {
	if o.task.ProjectID == "" {
		return []string{"todo"}, []string{"in_progress"}, []string{"done", "canceled"}, nil
	}
	rows, err := o.tx.Table(o.ctx, o.task.ProjectID)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, r := range rows {
		switch r.Category {
		case "todo":
			todo = append(todo, r.State)
		case "in_progress":
			inProgress = append(inProgress, r.State)
		case "done", "canceled":
			terminal = append(terminal, r.State)
		}
	}
	return todo, inProgress, terminal, nil
}

func (o *op) directBindings() ([]Binding, error) {
	todo, inProgress, terminal, err := o.directStateGroups()
	if err != nil {
		return nil, err
	}
	var out []Binding
	if o.task.AssigneeAgentID != "" && o.task.DirectAgentArmed {
		u := workflow.CompileDirectWork(o.task.AssigneeAgentID, todo, inProgress)
		out = append(out, Binding{
			WorkflowID: u.ID, VersionID: u.ID, Slug: u.Def.Name, Def: u.Def,
			RoleAgents: u.RoleAgents, Inputs: map[string]any{},
		})
	}
	cu := workflow.CompileDirectCleanup(terminal)
	out = append(out, Binding{
		WorkflowID: cu.ID, VersionID: cu.ID, Slug: cu.Def.Name, Def: cu.Def,
		RoleAgents: cu.RoleAgents, Inputs: map[string]any{},
	})
	return out, nil
}

func (o *op) directBindingByVersion(versionID string) (*Binding, error) {
	todo, inProgress, terminal, err := o.directStateGroups()
	if err != nil {
		return nil, err
	}
	if versionID == workflow.DirectCleanupID {
		u := workflow.CompileDirectCleanup(terminal)
		return &Binding{
			WorkflowID: u.ID, VersionID: u.ID, Slug: u.Def.Name, Def: u.Def,
			RoleAgents: u.RoleAgents, Inputs: map[string]any{},
		}, nil
	}
	if agentID, ok := strings.CutPrefix(versionID, workflow.DirectWorkPrefix); ok && agentID != "" {
		u := workflow.CompileDirectWork(agentID, todo, inProgress)
		return &Binding{
			WorkflowID: u.ID, VersionID: u.ID, Slug: u.Def.Name, Def: u.Def,
			RoleAgents: u.RoleAgents, Inputs: map[string]any{},
		}, nil
	}
	return &Binding{
		WorkflowID: versionID, VersionID: versionID, Slug: "removed",
		Def:        &workflow.Definition{Name: "removed"},
		RoleAgents: map[string]string{}, Inputs: map[string]any{},
	}, nil
}

// bind loads the definition of the active run. A run keeps the version it
// started with, also when the project later enables a newer one.
func (o *op) bind() error {
	var b *Binding
	var err error
	if strings.HasPrefix(o.run.VersionID, workflow.DirectPrefix) {
		b, err = o.directBindingByVersion(o.run.VersionID)
	} else {
		b, err = o.tx.Binding(o.ctx, o.run.VersionID, o.task.ProjectID)
	}
	if err != nil {
		return err
	}
	o.binding = b
	o.ix = workflow.NewIndex(b.Def)
	return nil
}

// desired returns the enabled workflow that the task's state triggers.
func (o *op) desired() *Binding {
	if o.task.State == "" {
		return nil
	}
	for i := range o.bindings {
		for _, st := range o.bindings[i].Def.On.States {
			if strings.EqualFold(st, o.task.State) {
				return &o.bindings[i]
			}
		}
	}
	return nil
}

func (e *Engine) reconcile(ctx context.Context, tx Tx, taskID string) error {
	o, err := e.load(ctx, tx, taskID)
	if err != nil {
		return err
	}
	return o.finishOp()
}

// finishOp moves the run, gives the owner its turn, notifies people about
// unmediated worker questions, and saves.
func (o *op) finishOp() error {
	if err := o.settle(); err != nil {
		return err
	}
	if err := o.owner(); err != nil {
		return err
	}
	if err := o.notifyUnmediatedWorkerQuestions(); err != nil {
		return err
	}
	return o.save()
}

// notifyUnmediatedWorkerQuestions emits a needs-input event for each pending
// worker question when no owner turn is active to mediate it.
func (o *op) notifyUnmediatedWorkerQuestions() error {
	if o.task.Category == "done" || o.task.Category == "canceled" {
		return nil
	}
	if o.run == nil || o.tc == nil {
		return nil
	}
	if o.tc.Owner != nil && o.tc.Owner.JobID != "" {
		return nil
	}
	o.tc.normalizeWorkerQuestions()
	for i := range o.tc.PendingWorkerQuestions {
		q := &o.tc.PendingWorkerQuestions[i]
		if q.RunID != "" && q.RunID != o.run.ID {
			continue
		}
		if q.ID == "" {
			q.ID = makeWorkerQuestionID(q.StepID, q.JobID)
		}
		if q.Notified {
			continue
		}
		text := strings.TrimSpace(q.Question)
		if text == "" && o.tc.Owner != nil && o.tc.Owner.Ask != nil {
			text = strings.TrimSpace(o.tc.Owner.Ask.Text)
		}
		if err := o.event(EventWorkerQuestionNeedsInput, map[string]any{
			"by":         q.Role,
			"role":       q.Role,
			"stepId":     q.StepID,
			"questionId": q.ID,
			"text":       text,
		}); err != nil {
			return err
		}
		q.Notified = true
	}
	return nil
}

func (o *op) markActiveWorkerQuestionsNotified(notified bool) {
	if o.tc == nil {
		return
	}
	runID := ""
	if o.run != nil {
		runID = o.run.ID
	}
	o.tc.setWorkerQuestionsNotified(runID, notified)
}

func (tc *Context) markSteerConsumed(seq int64) {
	if tc == nil || seq <= 0 {
		return
	}
	for _, existing := range tc.ConsumedSteerSeqs {
		if existing == seq {
			return
		}
	}
	tc.ConsumedSteerSeqs = append(tc.ConsumedSteerSeqs, seq)
}

func (tc *Context) pruneConsumedSteers(readSeq int64) {
	if tc == nil || len(tc.ConsumedSteerSeqs) == 0 {
		return
	}
	kept := tc.ConsumedSteerSeqs[:0]
	for _, seq := range tc.ConsumedSteerSeqs {
		if seq > readSeq {
			kept = append(kept, seq)
		}
	}
	if len(kept) == 0 {
		tc.ConsumedSteerSeqs = nil
		return
	}
	tc.ConsumedSteerSeqs = kept
}

func (tc *Context) clearJobPendingSteers(jobID string) {
	if tc == nil || jobID == "" || len(tc.PendingSteers) == 0 {
		return
	}
	kept := tc.PendingSteers[:0]
	for _, s := range tc.PendingSteers {
		if s.JobID != jobID {
			kept = append(kept, s)
		}
	}
	if len(kept) == 0 {
		tc.PendingSteers = nil
		return
	}
	tc.PendingSteers = kept
}

func (tc *Context) excludedSteerSeqs() map[int64]bool {
	if tc == nil || (len(tc.PendingSteers) == 0 && len(tc.ConsumedSteerSeqs) == 0) {
		return nil
	}
	out := make(map[int64]bool, len(tc.PendingSteers)+len(tc.ConsumedSteerSeqs))
	for _, seq := range tc.ConsumedSteerSeqs {
		if seq > 0 {
			out[seq] = true
		}
	}
	for _, s := range tc.PendingSteers {
		if s.Seq > 0 {
			out[s.Seq] = true
		}
	}
	return out
}

// maybeResumeDirectOnUserMessage resumes a parked or attention-blocked direct
// task when no project owner exists and a person posted a strictly newer
// qualifying room message that has not already triggered a resume or been
// delivered as a live steer.
func (o *op) maybeResumeDirectOnUserMessage() error {
	want := o.desired()
	if want == nil || !strings.HasPrefix(want.WorkflowID, workflow.DirectWorkPrefix) {
		return nil
	}
	if o.task.ProjectID != "" {
		set, err := o.tx.Settings(o.ctx, o.task.ProjectID)
		if err != nil {
			return err
		}
		if set != nil && set.OwnerAgentID != "" {
			return nil
		}
	}
	parked := o.run == nil && o.tc != nil && o.tc.ParkedState != ""
	attention := o.run != nil && o.run.Status == RunAttention &&
		(o.run.State.Attention == nil || o.run.State.Attention.Kind != AttentionConfig)
	if !parked && !attention {
		return nil
	}
	var floorSeq int64
	if o.tc != nil {
		floorSeq = o.tc.ReadSeq
		if o.tc.DirectResumeSeq > floorSeq {
			floorSeq = o.tc.DirectResumeSeq
		}
	}
	msgs, err := o.tx.MessagesAfter(o.ctx, o.task.ID, floorSeq)
	if err != nil {
		return err
	}
	steerSeqs := o.tc.excludedSteerSeqs()
	var maxQualifying int64
	for _, m := range msgs {
		// Require explicit authenticated user authorship; exclude all recorded
		// live steers so acknowledged steers are never replayed after done.
		if m.By == "user" && strings.TrimSpace(m.UserID) != "" && !steerSeqs[m.Seq] {
			if m.Seq > maxQualifying {
				maxQualifying = m.Seq
			}
		}
	}
	if maxQualifying == 0 {
		return nil
	}
	if o.tc == nil {
		o.tc = &Context{TaskID: o.task.ID, Roles: map[string]*RoleState{}, Deliveries: map[string]Delivery{}}
	}
	o.tc.DirectResumeSeq = maxQualifying
	if parked {
		o.tc.ParkedState, o.tc.ParkedReason, o.tc.ParkedWorkflowID = "", "", ""
		return nil
	}
	o.tc.ParkedState, o.tc.ParkedReason, o.tc.ParkedWorkflowID = "", "", ""
	return o.cancelRun("resumed by a message from a person")
}

// settle is the body of Reconcile on a loaded operation.
func (o *op) settle() error {
	// Reconcile any detached/failed/in-flight workspace cleanups first so
	// completed cleanups drop out of PendingCleanups and failed cleanups retry.
	if o.tc != nil && len(o.tc.PendingCleanups) > 0 {
		if err := o.reconcilePendingCleanups("cleanup", false); err != nil {
			return err
		}
		if (o.task.Category == "done" || o.task.Category == "canceled") &&
			o.run == nil && o.tc.Workspace == nil && len(o.tc.PendingCleanups) == 0 &&
			(o.tc.Owner == nil || o.tc.Owner.JobID == "") {
			if err := o.tx.DeleteContext(o.ctx, o.task.ID); err != nil {
				return err
			}
			o.tc = nil
			return nil
		}
	}
	// A task that left the state it was parked in can start runs again.
	if o.tc != nil && o.tc.ParkedState != "" && !strings.EqualFold(o.tc.ParkedState, o.task.State) {
		o.tc.ParkedState, o.tc.ParkedReason, o.tc.ParkedWorkflowID = "", "", ""
	}
	// Reassigning a direct task to a different agent while parked clears parking
	// so the newly assigned agent starts immediately.
	if o.tc != nil && o.tc.ParkedState != "" && o.run == nil {
		if want := o.desired(); want != nil && strings.HasPrefix(want.WorkflowID, workflow.DirectWorkPrefix) && o.tc.ParkedWorkflowID != want.WorkflowID {
			o.tc.ParkedState, o.tc.ParkedReason, o.tc.ParkedWorkflowID = "", "", ""
		}
	}
	if err := o.maybeResumeDirectOnUserMessage(); err != nil {
		return err
	}

	for starts := 0; ; {
		want := o.desired()

		if o.run != nil {
			switch {
			case want != nil && want.WorkflowID != o.run.WorkflowID:
				if err := o.interrupt(); err != nil {
					return err
				}
			case want == nil && strings.HasPrefix(o.run.WorkflowID, workflow.DirectPrefix):
				if err := o.cancelRun("direct agent unassigned or task moved to backlog"); err != nil {
					return err
				}
			case o.run.Status == RunAttention && want != nil && o.run.State.Attention != nil &&
				!strings.EqualFold(o.run.State.Attention.State, o.task.State):
				// A person moved the task to a different trigger state of the
				// same workflow: the workflow starts again.
				if err := o.cancelRun("the task moved to " + o.task.State); err != nil {
					return err
				}
			}
		}

		if o.run != nil && o.run.Status == RunRunning {
			if err := o.advance(); err != nil {
				return err
			}
		}
		if o.run != nil && o.run.Status.Active() {
			return nil // blocked on a job, a person or a condition
		}

		// No active run. The last one, if any, ended in this call.
		ended := o.run
		o.run, o.binding, o.ix = nil, nil, nil
		if ended != nil {
			if err := o.tx.SaveRun(o.ctx, ended); err != nil {
				return err
			}
			// A transition step can have moved the task.
			fresh, err := o.tx.Task(o.ctx, o.task.ID)
			if err != nil {
				return err
			}
			o.task = fresh
			want = o.desired()
			// A run that ended by itself and left the task in its own
			// workflow would start again at once. Park it for a person.
			if o.tc != nil && want != nil && want.WorkflowID == ended.WorkflowID && ended.Status != RunCancelled {
				o.park(ended)
				// If a genuinely unread user message (such as an unacknowledged
				// live steer from the just-ended turn) is waiting, resume once
				// immediately instead of leaving the direct task parked.
				if err := o.maybeResumeDirectOnUserMessage(); err != nil {
					return err
				}
			}
		}

		if want == nil || starts >= maxStarts {
			return nil
		}
		if want.Def.On.Tracked && o.tc == nil {
			return nil
		}
		if o.tc != nil && o.tc.ParkedState != "" {
			return nil
		}
		if err := o.start(want); err != nil {
			return err
		}
		starts++
	}
}

// park stops new runs while the task stays in its state, after a run ended
// without moving the task out of its own workflow.
func (o *op) park(ended *Run) {
	o.tc.ParkedState = o.task.State
	o.tc.ParkedWorkflowID = ended.WorkflowID
	o.tc.ParkedReason = ParkedFinished
	if ended.Status == RunFailed {
		o.tc.ParkedReason = ParkedFailed
	}
}

// start creates a run of the binding at its first step.
func (o *op) start(b *Binding) error {
	if o.tc == nil {
		o.tc = &Context{TaskID: o.task.ID, Roles: map[string]*RoleState{}, Deliveries: map[string]Delivery{}}
	}
	vars := map[string]any{}
	for k, v := range b.Def.State {
		vars[k] = v
	}
	o.run = &Run{
		ID:         o.e.NewID(),
		TaskID:     o.task.ID,
		WorkflowID: b.WorkflowID,
		VersionID:  b.VersionID,
		Workflow:   b.Slug,
		Status:     RunRunning,
		StartedAt:  o.e.Now(),
		State: RunState{
			Cursors: []Cursor{{StepID: b.Def.Steps[0].ID}},
			Vars:    vars,
			Inputs:  resolveInputs(b),
			Steps:   map[string]StepResult{},
			Loops:   map[string]int{},
		},
	}
	o.binding = b
	o.ix = workflow.NewIndex(b.Def)
	return o.event(EventRunStarted, map[string]any{"workflow": b.Slug, "name": b.Def.Name})
}

// resolveInputs merges the project's values over the declared defaults.
func resolveInputs(b *Binding) map[string]any {
	out := map[string]any{}
	for name, in := range b.Def.Inputs {
		out[name] = in.Default
	}
	for name, v := range b.Inputs {
		if _, ok := b.Def.Inputs[name]; ok && v != nil {
			out[name] = v
		}
	}
	return out
}

// interrupt handles a run whose task moved to another workflow's state.
func (o *op) interrupt() error {
	if o.binding.Def.OnInterrupt == workflow.InterruptFinishStep && o.run.Status == RunRunning {
		for _, c := range o.run.State.Cursors {
			if c.Wait != nil && c.Wait.Kind == WaitTurn {
				// advance cancels the run when the current step ends.
				o.run.State.Interrupt = true
				return nil
			}
		}
	}
	return o.cancelRun("the task moved to " + o.task.State)
}

// cancelRun stops the jobs of the active run and ends it as cancelled.
func (o *op) cancelRun(reason string) error {
	if err := o.stopJobs(); err != nil {
		return err
	}
	if err := o.finish(RunCancelled, reason); err != nil {
		return err
	}
	return o.reconcilePendingCleanups("cancel-cleanup", false)
}

// stopJobs cancels every job the active run and the task's roles wait on.
func (o *op) stopJobs() error {
	seen := map[string]bool{}
	cancel := func(id string) error {
		if id == "" || seen[id] {
			return nil
		}
		seen[id] = true
		return o.tx.CancelJob(o.ctx, id)
	}
	if o.run != nil {
		for i := range o.run.State.Cursors {
			if w := o.run.State.Cursors[i].Wait; w != nil {
				if err := cancel(w.JobID); err != nil {
					return err
				}
				if w.Kind == WaitTurn && o.tc != nil {
					o.tc.clearJobPendingSteers(w.JobID)
				}
			}
		}
	}
	if o.tc != nil {
		for _, rs := range o.tc.Roles {
			if err := cancel(rs.JobID); err != nil {
				return err
			}
			o.tc.clearJobPendingSteers(rs.JobID)
		}
	}
	return nil
}

// StopOwner cancels the job and removes its authority to deliver a reply.
// The caller saves or deletes the context in the same transaction.
func (c *Context) StopOwner(ctx context.Context, tx Tx) error {
	if c == nil || c.Owner == nil {
		return nil
	}
	c.Owner.TransferPending = false
	if c.Owner.JobID == "" {
		return nil
	}
	os := c.Owner
	if err := tx.CancelJob(ctx, os.JobID); err != nil {
		return err
	}
	os.JobID, os.Token, os.Replied, os.Attempts = "", "", false, 0
	return nil
}

func (o *op) projectLocalPaths() []string {
	if o.task == nil || o.task.ProjectID == "" {
		return nil
	}
	paths, _ := o.tx.AllProjectLocalPaths(o.ctx, o.task.ProjectID)
	return paths
}

func (o *op) redact(msg string) string {
	return RedactHostPaths(msg, o.tc, o.projectLocalPaths()...)
}

func (o *op) redactValue(v any) any {
	return RedactSharedValue(v, o.tc, o.projectLocalPaths()...)
}

func (o *op) safeJobError(kind JobKind, status, rawErr string) string {
	return SafeDaemonJobError(kind, status, rawErr, o.tc, o.projectLocalPaths()...)
}

// finish ends the active run with a terminal status.
func (o *op) finish(status RunStatus, detail string) error {
	now := o.e.Now()
	o.run.Status = status
	o.run.FinishedAt = &now
	o.run.State.Attention = nil
	for i := range o.run.State.Cursors {
		o.run.State.Cursors[i].Wait = nil
	}
	if o.tc != nil {
		o.tc.PendingWorkerQuestion = nil
		o.tc.PendingWorkerQuestions = nil
	}
	payload := map[string]any{"workflow": o.run.Workflow, "status": string(status)}
	if detail != "" {
		payload["detail"] = o.redact(detail)
	}
	return o.event(EventRunFinished, payload)
}

// attention stops the active run until a person acts.
func (o *op) attention(kind, stepID, reason string) error {
	reason = o.redact(reason)
	o.run.Status = RunAttention
	o.run.State.Attention = &Attention{Kind: kind, Reason: reason, StepID: stepID, State: o.task.State}
	return o.event(EventAttention, map[string]any{"kind": kind, "reason": reason, "stepId": stepID})
}

func (o *op) event(typ string, payload map[string]any) error {
	// Both explicit deliveries and exhausted owner retries can become
	// channel notices. Use the grant at turn start, even after a move.
	if (typ == EventMessage && payload["by"] == OwnerRole && payload["status"] != nil) ||
		(typ == EventAttention && payload["kind"] == OwnerRole) {
		os := o.tc.Owner
		payload["projectId"] = os.ProjectID
		payload["ownerGeneration"] = os.Generation
		payload["transferGeneration"] = os.TransferGeneration
	}
	ev := Event{Type: typ, Payload: payload}
	if o.run != nil {
		ev.RunID = o.run.ID
	}
	return o.tx.AppendEvent(o.ctx, o.task.ID, ev)
}

// save persists the run and the context, with the room status derived from
// them.
func (o *op) save() error {
	if o.run != nil {
		if err := o.tx.SaveRun(o.ctx, o.run); err != nil {
			return err
		}
	}
	if o.tc == nil {
		return nil
	}
	o.tc.Status, o.tc.StatusDetail = o.roomStatus()
	return o.tx.SaveContext(o.ctx, o.tc)
}

// roomStatus derives what a person must know about the room: idle, working,
// needs input, error or done.
func (o *op) roomStatus() (status, detail string) {
	switch o.task.Category {
	case "done":
		return StatusDone, ""
	case "canceled":
		return StatusIdle, ""
	}
	os := o.tc.Owner
	ownerBusy := os != nil && os.JobID != ""
	if os != nil && os.Ask != nil && !ownerBusy {
		return StatusNeedsInput, firstLine(os.Ask.Text)
	}
	if o.run != nil {
		if o.run.Status == RunAttention {
			if ownerBusy {
				return StatusWorking, "the owner takes over"
			}
			if a := o.run.State.Attention; a != nil {
				return StatusNeedsInput, a.Reason
			}
			return StatusNeedsInput, ""
		}
		var workingStatus, workingDetail string
		for _, c := range o.run.State.Cursors {
			if c.Wait == nil {
				continue
			}
			switch c.Wait.Kind {
			case WaitInput:
				// The first input of a run is an invitation, not a question:
				// nothing waits for the person until an agent has spoken.
				if o.run.State.Turns == 0 {
					return StatusIdle, ""
				}
				return StatusNeedsInput, "an agent waits for your reply"
			case WaitUntil, WaitRetry:
				return StatusIdle, ""
			case WaitTurn:
				if workingStatus == "" {
					workingStatus, workingDetail = StatusWorking, o.roleName(c.Wait.Role)+" is working"
				}
			case WaitWorkerAnswer:
				if os != nil && os.Ask != nil {
					return StatusNeedsInput, firstLine(os.Ask.Text)
				}
				if !ownerBusy {
					return StatusNeedsInput, o.workerQuestionDetail(c.Wait.Role)
				}
				if workingStatus == "" {
					workingStatus, workingDetail = StatusWorking, "owner is evaluating a worker question"
				}
			case WaitBusy:
				if workingStatus == "" {
					workingStatus, workingDetail = StatusWorking, o.roleName(c.Wait.Role)+" finishes its last turn"
				}
			case WaitWorkspace:
				if workingStatus == "" {
					workingStatus, workingDetail = StatusWorking, "preparing the workspace"
				}
			case WaitExec:
				if workingStatus == "" {
					workingStatus, workingDetail = StatusWorking, "running a command"
				}
			default:
				if workingStatus == "" {
					workingStatus, workingDetail = StatusWorking, ""
				}
			}
		}
		if workingStatus != "" {
			return workingStatus, workingDetail
		}
		return StatusWorking, ""
	}
	if ownerBusy {
		return StatusWorking, "the owner is working"
	}
	switch o.tc.ParkedReason {
	case ParkedFailed:
		return StatusError, "the last run failed"
	case ParkedFinished:
		return StatusNeedsInput, "the workflow finished but the task is still in " + o.task.State
	case ParkedCancelled:
		return StatusIdle, ""
	}
	// The task rests in a state that no workflow triggers on, after work was
	// done on it: a gate.
	if o.desired() == nil && o.task.Category == "in_progress" {
		return StatusNeedsInput, "waits for you in " + o.task.State
	}
	if wn := strings.TrimSpace(o.task.WaitingNote); wn != "" {
		return StatusWaiting, firstLine(wn)
	}
	return StatusIdle, ""
}

func (o *op) workerQuestionDetail(role string) string {
	if name := strings.TrimSpace(o.roleName(role)); name != "" {
		return name + " waits for your answer"
	}
	return "a worker waits for your answer"
}
