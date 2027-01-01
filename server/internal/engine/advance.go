package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/gump/cotask/server/internal/workflow"
)

// retryDelay is how long an exec step that reported "pending" waits before it
// runs again.
const retryDelay = 30 * time.Second

// maxStepsPerAdvance stops a definition that loops without blocking.
const maxStepsPerAdvance = 2000

type resultKind int

const (
	resDone      resultKind = iota // the step ended; record it and move on
	resWait                        // the cursor is blocked
	resEnter                       // enter the child step of a while
	resAttention                   // the run needs a person
	resFail                        // the step failed
	resEnd                         // the run ended here (close)
	resStop                        // the handler already ended the run
)

// result is what a step handler tells the interpreter.
type result struct {
	kind    resultKind
	outcome string
	outputs map[string]any
	child   string
	attn    string // attention kind
	reason  string
}

func done(outcome string, outputs map[string]any) result {
	return result{kind: resDone, outcome: outcome, outputs: outputs}
}
func wait() result { return result{kind: resWait} }
func attn(kind, format string, args ...any) result {
	return result{kind: resAttention, attn: kind, reason: fmt.Sprintf(format, args...)}
}
func fail(format string, args ...any) result {
	return result{kind: resFail, reason: fmt.Sprintf(format, args...)}
}

// advance moves every cursor of the active run until it blocks or the run
// ends.
func (o *op) advance() error {
	for i := 0; i < len(o.run.State.Cursors) && o.run.Status == RunRunning; i++ {
		if err := o.advanceCursor(i); err != nil {
			return err
		}
	}
	return nil
}

func (o *op) advanceCursor(i int) error {
	for n := 0; o.run.Status == RunRunning; n++ {
		if n > maxStepsPerAdvance {
			return o.finish(RunFailed, "the workflow ran too many steps without waiting")
		}
		c := &o.run.State.Cursors[i]
		step := o.ix.Step(c.StepID)
		if step == nil {
			return o.finish(RunFailed, "step "+c.StepID+" is not in the workflow version")
		}

		var res result
		var err error
		switch {
		case c.Wait != nil:
			res, err = o.poll(c, step)
		case step.If != "" && !c.Reenter:
			ok, evalErr := workflow.EvalBool(step.If, o.env(c))
			switch {
			case evalErr != nil:
				res = fail("%v", evalErr)
			case !ok:
				o.record(step, "skipped", nil)
				if err := o.next(c, step); err != nil {
					return err
				}
				continue
			default:
				res, err = o.startStep(c, step)
			}
		default:
			res, err = o.startStep(c, step)
		}
		if err != nil {
			return err
		}

		switch res.kind {
		case resWait, resStop:
			return nil
		case resDone:
			o.record(step, res.outcome, res.outputs)
			if o.run.State.Interrupt {
				return o.cancelRun("the task moved to " + o.task.State)
			}
			err = o.next(c, step)
		case resEnter:
			c.StepID, c.Wait, c.Reenter = res.child, nil, false
		case resAttention:
			err = o.attention(res.attn, step.ID, res.reason)
		case resFail:
			switch {
			case step.ContinueOnError:
				o.record(step, "failure", map[string]any{"error": res.reason})
				err = o.next(c, step)
			case o.run.State.Delivered:
				err = o.attention(AttentionFailed, step.ID, res.reason)
			default:
				err = o.finish(RunFailed, res.reason)
			}
		case resEnd:
			err = o.finish(RunCompleted, "")
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (o *op) record(step *workflow.Step, outcome string, outputs map[string]any) {
	o.run.State.Steps[step.ID] = StepResult{Outcome: outcome, Outputs: outputs}
}

// next moves the cursor to the step that follows: the next sibling, else the
// enclosing while for another check of its condition, else the end.
func (o *op) next(c *Cursor, step *workflow.Step) error {
	c.Wait, c.Reenter = nil, false
	if sib := o.ix.NextSibling(step.ID); sib != nil {
		c.StepID = sib.ID
		return nil
	}
	if parent := o.ix.Parent(step.ID); parent != nil {
		c.StepID, c.Reenter = parent.ID, true
		return nil
	}
	return o.finish(RunCompleted, "")
}

// startStep runs a step that the cursor just reached.
func (o *op) startStep(c *Cursor, step *workflow.Step) (result, error) {
	switch step.Kind {
	case workflow.KindSet:
		return o.stepSet(c, step), nil
	case workflow.KindNote:
		text, err := workflow.RenderString(step.Text, o.env(c))
		if err != nil {
			return fail("%v", err), nil
		}
		if o.tc.Note != "" {
			o.tc.Note += "\n\n"
		}
		o.tc.Note += text
		return done("success", nil), nil
	case workflow.KindAttention:
		text, err := workflow.RenderString(step.Text, o.env(c))
		if err != nil {
			return fail("%v", err), nil
		}
		return attn(AttentionStep, "%s", text), nil
	case workflow.KindTransition:
		return o.stepTransition(c, step)
	case workflow.KindWait:
		c.Wait = &Wait{Kind: WaitUntil, Since: o.e.Now()}
		return o.pollUntil(c, step), nil
	case workflow.KindInput:
		text, err := workflow.RenderString(step.Text, o.env(c))
		if err != nil {
			return fail("%v", err), nil
		}
		if err := o.event(EventInputAsked, map[string]any{"stepId": step.ID, "text": text}); err != nil {
			return result{}, err
		}
		c.Wait = &Wait{Kind: WaitInput, Since: o.e.Now()}
		return o.pollInput(c, step)
	case workflow.KindWhile:
		return o.stepWhile(c, step), nil
	case workflow.KindClose:
		return o.stepClose(step)
	case workflow.KindRun:
		return o.startExec(c, step)
	case workflow.KindLaunch, workflow.KindMessage:
		return o.startAgent(c, step)
	}
	return fail("unknown step kind %q", step.Kind), nil
}

// poll checks a blocked cursor.
func (o *op) poll(c *Cursor, step *workflow.Step) (result, error) {
	switch c.Wait.Kind {
	case WaitUntil:
		return o.pollUntil(c, step), nil
	case WaitInput:
		return o.pollInput(c, step)
	case WaitExec:
		return o.pollExec(c, step)
	case WaitRetry:
		if o.e.Now().Sub(c.Wait.Since) < retryDelay {
			return wait(), nil
		}
		c.Wait = nil
		return o.startExec(c, step)
	case WaitWorkspace:
		return o.pollWorkspace(c, step)
	case WaitBusy:
		c.Wait = nil
		return o.startAgent(c, step)
	case WaitTurn:
		return o.pollTurn(c, step)
	case WaitWorkerAnswer:
		return wait(), nil
	}
	return fail("unknown wait kind %q", c.Wait.Kind), nil
}

func (o *op) stepSet(c *Cursor, step *workflow.Step) result {
	env := o.env(c) // every value sees the state before this step
	next := map[string]any{}
	for key, val := range step.Set {
		if str, ok := val.(string); ok {
			v, err := workflow.Render(str, env)
			if err != nil {
				return fail("%v", err)
			}
			val = v
		}
		next[key] = val
	}
	for key, val := range next {
		o.run.State.Vars[key] = val
	}
	return done("success", nil)
}

func (o *op) stepTransition(c *Cursor, step *workflow.Step) (result, error) {
	env := o.env(c)
	state, err := workflow.RenderString(step.State, env)
	if err != nil {
		return fail("%v", err), nil
	}
	comment, err := workflow.RenderString(step.Comment, env)
	if err != nil {
		return fail("%v", err), nil
	}
	payload := map[string]any{"by": "workflow"}
	if comment != "" {
		payload["comment"] = comment
	}
	if state != "" && !strings.EqualFold(state, o.task.State) {
		from := o.task.State
		if step.Back {
			// Two handlers can send a task to each other without end.
			if o.tc.Backs == nil {
				o.tc.Backs = map[string]int{}
			}
			if o.tc.Backs[from] >= workflow.MaxBackMoves {
				return attn(AttentionLoop, "the task went back from %s %d time(s); the last result says why", from, o.tc.Backs[from]), nil
			}
			o.tc.Backs[from]++
		}
		if err := o.tx.SetTaskState(o.ctx, o.task.ID, state); err != nil {
			if errors.Is(err, ErrUnknownState) {
				return fail("the project has no state %q", state), nil
			}
			return result{}, err
		}
		fresh, err := o.tx.Task(o.ctx, o.task.ID)
		if err != nil {
			return result{}, err
		}
		o.task = fresh
		payload["from"], payload["to"] = from, fresh.State
	}
	if len(payload) > 1 {
		if err := o.event(EventStateChanged, payload); err != nil {
			return result{}, err
		}
	}
	return done("success", nil), nil
}

func (o *op) pollUntil(c *Cursor, step *workflow.Step) result {
	ok, err := workflow.EvalBool(step.Until, o.env(c))
	if err != nil {
		return fail("%v", err)
	}
	if ok {
		return done("success", nil)
	}
	if o.timedOut(c.Wait, step.TimeoutMinutes) {
		return attn(AttentionTimeout, "the wait did not end in %d minute(s)", step.TimeoutMinutes)
	}
	return wait()
}

func (o *op) pollInput(c *Cursor, step *workflow.Step) (result, error) {
	msg, err := o.tx.MessageAfter(o.ctx, o.task.ID, o.tc.ReadSeq)
	if err != nil {
		return result{}, err
	}
	if msg != nil {
		o.tc.ReadSeq = msg.Seq
		return done("received", map[string]any{"text": msg.Text}), nil
	}
	if o.timedOut(c.Wait, step.TimeoutMinutes) {
		return attn(AttentionTimeout, "no message arrived in %d minute(s)", step.TimeoutMinutes), nil
	}
	return wait(), nil
}

func (o *op) stepWhile(c *Cursor, step *workflow.Step) result {
	ok, err := workflow.EvalBool(step.While, o.env(c))
	if err != nil {
		return fail("%v", err)
	}
	if !ok {
		// A later entry, from an outer loop, counts from zero again.
		delete(o.run.State.Loops, step.ID)
		return done("success", nil)
	}
	count := o.run.State.Loops[step.ID] + 1
	if count > step.Iterations() {
		return attn(AttentionLoop, "the loop ran %d time(s) and its condition is still true", step.Iterations())
	}
	o.run.State.Loops[step.ID] = count
	return result{kind: resEnter, child: step.Steps[0].ID}
}

func (o *op) activeProvisionJobIDs() map[string]bool {
	if o.run == nil {
		return nil
	}
	out := map[string]bool{}
	for _, c := range o.run.State.Cursors {
		if c.Wait != nil && c.Wait.Kind == WaitWorkspace && c.Wait.JobID != "" {
			out[c.Wait.JobID] = true
		}
	}
	return out
}

func (o *op) reconcilePendingCleanups(stepID string, detachActive bool) error {
	if o.tc == nil {
		return nil
	}
	if detachActive && o.tc.Workspace != nil {
		ws := o.tc.Workspace
		if ws.StorageKey != "" && o.tc.DaemonID != "" {
			userID := o.resolveContextUser(o.tc.DaemonID)
			found := false
			for i := range o.tc.PendingCleanups {
				if o.tc.PendingCleanups[i].StorageKey == ws.StorageKey {
					if o.tc.PendingCleanups[i].Path == "" {
						o.tc.PendingCleanups[i].Path = ws.Path
					}
					if o.tc.PendingCleanups[i].Branch == "" {
						o.tc.PendingCleanups[i].Branch = ws.Branch
					}
					if o.tc.PendingCleanups[i].ExecutionMode == "" {
						o.tc.PendingCleanups[i].ExecutionMode = ws.ExecutionMode
					}
					found = true
					break
				}
			}
			if !found {
				o.tc.PendingCleanups = append(o.tc.PendingCleanups, PendingWorkspaceCleanup{
					StorageKey:    ws.StorageKey,
					DaemonID:      o.tc.DaemonID,
					UserID:        userID,
					Path:          ws.Path,
					Branch:        ws.Branch,
					ExecutionMode: ws.ExecutionMode,
				})
			}
		}
		// Legacy workspaces without a StorageKey are detached safely without
		// synthesizing a display-name cleanup key.
		o.tc.Workspace = nil
	}

	activeKey := ""
	if o.tc.Workspace != nil {
		activeKey = o.tc.Workspace.StorageKey
	}
	activeProvisions := o.activeProvisionJobIDs()
	runID := ""
	if o.run != nil {
		runID = o.run.ID
	}

	remaining := make([]PendingWorkspaceCleanup, 0, len(o.tc.PendingCleanups))
	seen := map[string]bool{}
	for _, pc := range o.tc.PendingCleanups {
		if pc.StorageKey == "" || pc.DaemonID == "" {
			continue
		}
		if seen[pc.StorageKey] {
			continue
		}
		seen[pc.StorageKey] = true

		// Keep the currently active workspace record untouched.
		if activeKey != "" && pc.StorageKey == activeKey {
			remaining = append(remaining, pc)
			continue
		}
		// Keep any provision record that an active WaitWorkspace cursor still owns
		// so pollWorkspace can promote it (or handle its failure) before cleanup runs.
		if pc.ProvisionJobID != "" && activeProvisions[pc.ProvisionJobID] {
			remaining = append(remaining, pc)
			continue
		}

		// Inspect existing cleanup job status if one was already enqueued.
		if pc.CleanupJobID != "" {
			cj, err := o.tx.Job(o.ctx, pc.CleanupJobID)
			if err == nil && cj != nil {
				if cj.Status == JobCompleted {
					// Cleanup succeeded; retire this record.
					continue
				}
				if cj.Active() {
					// Cleanup is still in flight; keep tracking it.
					remaining = append(remaining, pc)
					continue
				}
			}
			// Failed, cancelled, or missing cleanup job: retry idempotently.
			pc.CleanupJobID = ""
		}

		userID := pc.UserID
		if userID == "" {
			userID = o.resolveContextUser(pc.DaemonID)
		}
		wsOp := &WorkspaceOp{
			Op:            "cleanup",
			TaskID:        o.task.ID,
			Path:          pc.Path,
			Branch:        pc.Branch,
			Name:          o.task.Identifier,
			StorageKey:    pc.StorageKey,
			Root:          pc.Root,
			URL:           pc.URL,
			ExecutionMode: pc.ExecutionMode,
		}
		if o.task.ProjectID != "" {
			if wsOp.Root == "" && wsOp.URL == "" {
				repo, err := o.tx.Repo(o.ctx, o.task.ProjectID, userID, pc.DaemonID)
				if err != nil {
					return err
				}
				if repo != nil {
					wsOp.Root, wsOp.URL = repo.Root, repo.URL
				}
			}
			if resources, rerr := o.tx.ProjectResourcesForDaemon(o.ctx, o.task.ProjectID, userID, pc.DaemonID); rerr == nil {
				wsOp.Resources = resources
			}
		}
		jobID, err := o.tx.Enqueue(o.ctx, JobSpec{
			Kind: JobWorkspace, TaskID: o.task.ID, RunID: runID, StepID: stepID,
			DaemonID: pc.DaemonID, UserID: userID, Workspace: wsOp,
		})
		if err != nil && !errors.Is(err, ErrNoAgent) {
			return err
		}
		if rerr := o.tx.RecordWorkspaceCleanup(o.ctx, WorkspaceCleanupRecord{
			StorageKey:    pc.StorageKey,
			TaskID:        o.task.ID,
			Identifier:    o.task.Identifier,
			ProjectID:     o.task.ProjectID,
			UserID:        userID,
			DaemonID:      pc.DaemonID,
			WorkspacePath: pc.Path,
			Branch:        pc.Branch,
			RepoRoot:      wsOp.Root,
			RepoURL:       wsOp.URL,
			ExecutionMode: pc.ExecutionMode,
			Resources:     wsOp.Resources,
			CleanupJobID:  jobID,
		}); rerr != nil {
			return rerr
		}
		if errors.Is(err, ErrNoAgent) {
			// Durable workspace_cleanups row stays pending with cleanup_job_id = NULL
			// so Engine.Sweep retries once an eligible agent returns on this daemon.
			continue
		}
		pc.CleanupJobID = jobID
		remaining = append(remaining, pc)
	}
	if len(remaining) == 0 {
		o.tc.PendingCleanups = nil
	} else {
		o.tc.PendingCleanups = remaining
	}
	return nil
}

func (o *op) stepClose(step *workflow.Step) (result, error) {
	if err := o.stopJobs(); err != nil {
		return result{}, err
	}
	if err := o.tc.StopOwner(o.ctx, o.tx); err != nil {
		return result{}, err
	}
	if step.Close == workflow.CloseCleanup {
		if err := o.reconcilePendingCleanups(step.ID, true); err != nil {
			return result{}, err
		}
	}
	if o.tc == nil || len(o.tc.PendingCleanups) == 0 {
		if err := o.tx.DeleteContext(o.ctx, o.task.ID); err != nil {
			return result{}, err
		}
		o.tc = nil
		return result{kind: resEnd}, nil
	}
	// Retain the minimal task context until all enqueued cleanup jobs reach
	// JobCompleted so failed cleanups are retried idempotently on sweep.
	o.tc.Roles = map[string]*RoleState{}
	o.tc.Deliveries = map[string]Delivery{}
	o.tc.PendingSteers = nil
	o.tc.PendingWorkerQuestion = nil
	o.tc.PendingWorkerQuestions = nil
	return result{kind: resEnd}, nil
}

// daemon returns the machine that runs the jobs of this task context. The
// first job fixes it: the workspace and the agent sessions live there.
func (o *op) daemon() (string, error) {
	if o.tc.DaemonID != "" {
		return o.tc.DaemonID, nil
	}
	roles := make([]string, 0, len(o.binding.RoleAgents))
	for role := range o.binding.RoleAgents {
		roles = append(roles, role)
	}
	sort.Strings(roles)
	for _, role := range roles {
		agent, err := o.tx.Agent(o.ctx, o.binding.RoleAgents[role])
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return "", err
		}
		o.tc.DaemonID, o.tc.UserID = agent.DaemonID, agent.UserID
		return agent.DaemonID, nil
	}
	return "", nil
}

func (o *op) startExec(c *Cursor, step *workflow.Step) (result, error) {
	daemonID, err := o.daemon()
	if err != nil {
		return result{}, err
	}
	if daemonID == "" {
		return attn(AttentionConfig, "no role of this workflow is bound to an agent, so no machine can run the command"), nil
	}
	env := o.env(c)
	script, err := workflow.RenderString(step.Run, env)
	if err != nil {
		return fail("%v", err), nil
	}
	dir, err := workflow.RenderString(step.WorkingDirectory, env)
	if err != nil {
		return fail("%v", err), nil
	}
	if dir == "" && o.tc.Workspace != nil {
		dir = o.tc.Workspace.Path
	}
	if dir == "" && o.task.ProjectID != "" {
		repo, err := o.tx.Repo(o.ctx, o.task.ProjectID, o.resolveContextUser(daemonID), daemonID)
		if err != nil {
			return result{}, err
		}
		if repo != nil {
			dir = repo.Root
		}
	}
	jobEnv := o.jobEnv("")
	for key, val := range step.Env {
		v, err := workflow.RenderString(val, env)
		if err != nil {
			return fail("%v", err), nil
		}
		jobEnv[key] = v
	}
	jobID, err := o.tx.Enqueue(o.ctx, JobSpec{
		Kind: JobExec, TaskID: o.task.ID, RunID: o.run.ID, StepID: step.ID,
		DaemonID: daemonID, UserID: o.tc.UserID, Script: script, WorkDir: dir, Env: jobEnv,
	})
	if errors.Is(err, ErrNoAgent) {
		return attn(AttentionConfig, "%v", err), nil
	}
	if err != nil {
		return result{}, err
	}
	c.Wait = &Wait{Kind: WaitExec, JobID: jobID, Since: o.e.Now()}
	return wait(), nil
}

func (o *op) pollExec(c *Cursor, step *workflow.Step) (result, error) {
	job, err := o.tx.Job(o.ctx, c.Wait.JobID)
	if err != nil {
		return result{}, err
	}
	if job.Active() {
		if o.timedOut(c.Wait, step.TimeoutMinutes) {
			if err := o.tx.CancelJob(o.ctx, job.ID); err != nil {
				return result{}, err
			}
			return fail("the command did not end in %d minute(s)", step.TimeoutMinutes), nil
		}
		return wait(), nil
	}
	if job.Status != JobCompleted {
		reason := o.redact(lastLine(job.Error))
		if reason == "" {
			reason = "the command was stopped"
		}
		if err := o.event(EventExec, map[string]any{"stepId": step.ID, "outcome": "failure", "detail": reason}); err != nil {
			return result{}, err
		}
		return fail("%s", reason), nil
	}
	outputs := map[string]any{}
	if strings.TrimSpace(job.Output) != "" {
		if err := json.Unmarshal([]byte(job.Output), &outputs); err != nil {
			return fail("the command wrote invalid JSON to $STEP_OUT: %v", err), nil
		}
	}
	outcome, _ := outputs["outcome"].(string)
	if outcome == "" {
		outcome = "success"
	}
	if outcome == "pending" {
		c.Wait = &Wait{Kind: WaitRetry, Since: o.e.Now()}
		return wait(), nil
	}
	detail := o.redactValue(outputs["detail"])
	if err := o.event(EventExec, map[string]any{"stepId": step.ID, "outcome": outcome, "detail": detail}); err != nil {
		return result{}, err
	}
	return done(outcome, outputs), nil
}

// timedOut reports whether a wait is older than the limit. Zero means no
// limit.
func (o *op) timedOut(w *Wait, minutes int) bool {
	return minutes > 0 && o.e.Now().Sub(w.Since) > time.Duration(minutes)*time.Minute
}

// env builds the names that the expressions of the active run can read.
// Every declared delivery, step and role has a record, so that a field of a
// name without a value is nil and not an error.
func (o *op) env(c *Cursor) map[string]any {
	def := o.binding.Def

	labels := make([]any, len(o.task.Labels))
	for i, l := range o.task.Labels {
		labels[i] = l
	}
	workspace := map[string]any{"path": nil, "branch": nil, "base": nil}
	if ws := o.tcWorkspace(); ws != nil {
		workspace["path"] = ws.Path
		if ws.Branch != "" {
			workspace["branch"] = ws.Branch
		}
		if ws.Base != "" {
			workspace["base"] = ws.Base
		}
	}

	deliveries := map[string]any{}
	steps := map[string]any{}
	for _, s := range o.ix.All() {
		rec := map[string]any{"outcome": nil, "outputs": map[string]any{}}
		if r, ok := o.run.State.Steps[s.ID]; ok {
			rec["outcome"] = r.Outcome
			if r.Outputs != nil {
				rec["outputs"] = r.Outputs
			}
		}
		steps[s.ID] = rec
		if s.Expect != nil {
			rec := map[string]any{"verdict": nil, "body": nil}
			if o.tc != nil {
				if d, ok := o.tc.Deliveries[s.Expect.Delivery]; ok && !d.Incomplete {
					rec["body"] = d.Body
					if d.Verdict != "" {
						rec["verdict"] = d.Verdict
					}
				}
			}
			deliveries[s.Expect.Delivery] = rec
		}
	}

	roles := map[string]any{}
	for name := range def.Roles {
		rec := map[string]any{"agent": nil, "session": nil}
		if id := o.binding.RoleAgents[name]; id != "" {
			rec["agent"] = id
		}
		if o.tc != nil {
			if rs := o.tc.Roles[name]; rs != nil && rs.SessionID != "" {
				rec["session"] = rs.SessionID
			}
		}
		roles[name] = rec
	}

	env := map[string]any{
		"inputs": o.run.State.Inputs,
		"state":  o.run.State.Vars,
		"task": map[string]any{
			"id":          o.task.ID,
			"identifier":  o.task.Identifier,
			"title":       o.task.Title,
			"description": o.task.Description,
			"state":       o.task.State,
			"category":    o.task.Category,
			"labels":      labels,
			"priority":    o.task.Priority,
		},
		"project": map[string]any{
			"id":   o.task.ProjectID,
			"key":  o.task.ProjectKey,
			"name": o.task.ProjectName,
		},
		"workspace":  workspace,
		"deliveries": deliveries,
		"steps":      steps,
		"roles":      roles,
	}
	if c != nil {
		if loop := o.ix.EnclosingLoop(c.StepID); loop != nil {
			env["loop"] = map[string]any{"iteration": o.run.State.Loops[loop.ID]}
		} else if step := o.ix.Step(c.StepID); step != nil && step.Kind == workflow.KindWhile {
			env["loop"] = map[string]any{"iteration": o.run.State.Loops[step.ID]}
		}
	}
	return env
}

func (o *op) tcWorkspace() *Workspace {
	if o.tc == nil {
		return nil
	}
	return o.tc.Workspace
}

// jobEnv is the environment that every job of the task receives.
func (o *op) jobEnv(role string) map[string]string {
	env := map[string]string{
		"COTASK_TASK_ID":         o.task.ID,
		"COTASK_TASK_IDENTIFIER": o.task.Identifier,
		"COTASK_TASK_TITLE":      o.task.Title,
		"COTASK_TASK_STATE":      o.task.State,
		"COTASK_PROJECT":         o.task.ProjectKey,
	}
	if o.run != nil {
		env["COTASK_RUN"] = o.run.ID
	}
	if role != "" {
		env["COTASK_ROLE"] = role
	}
	if ws := o.tcWorkspace(); ws != nil {
		env["WORKSPACE"] = ws.Path
		env["WORKSPACE_BRANCH"] = ws.Branch
		env["WORKSPACE_BASE"] = ws.Base
		if ws.ManifestPath != "" {
			env["COTASK_PROJECT_RESOURCES"] = ws.ManifestPath
		}
	}
	return env
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	return strings.TrimSpace(s)
}
