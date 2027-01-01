package engine

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/gump/cotask/server/internal/workflow"
)

func (o *op) role(name string) *RoleState {
	rs := o.tc.Roles[name]
	if rs == nil {
		rs = &RoleState{}
		o.tc.Roles[name] = rs
	}
	return rs
}

// absorb copies what a finished or running job learned about the session.
func absorb(rs *RoleState, job *Job) {
	if job != nil && job.SessionID != "" {
		rs.SessionID = job.SessionID
	}
}

// startAgent begins a launch or message step: it checks the binding of the
// role, waits for the role's previous turn, prepares the workspace, then
// starts the first turn.
func (o *op) startAgent(c *Cursor, step *workflow.Step) (result, error) {
	agentID := o.binding.RoleAgents[step.Role]
	if agentID == "" {
		return attn(AttentionConfig, "the role %q is not bound to an agent in this project", step.Role), nil
	}
	agent, err := o.tx.Agent(o.ctx, agentID)
	if errors.Is(err, ErrNotFound) {
		return attn(AttentionConfig, "the agent of the role %q no longer exists", step.Role), nil
	}
	if err != nil {
		return result{}, err
	}
	if agent.Archived {
		return attn(AttentionConfig, "the agent %s of the role %q is archived", agent.Name, step.Role), nil
	}
	if o.tc.Workspace != nil && o.tc.Workspace.StorageKey != "" && o.tc.Workspace.ProjectID != o.task.ProjectID {
		// Workspace belongs to a different project scope: detach, enqueue
		// cleanup, and clear role session bindings so the new project starts fresh.
		if err := o.reconcilePendingCleanups(step.ID, true); err != nil {
			return result{}, err
		}
		o.clearRoleSessions()
	}
	switch {
	case o.tc.Workspace == nil:
		// Only a workspace ties the task to a machine. Without one, the task
		// follows the agent, for example after the role got another agent.
		o.tc.DaemonID, o.tc.UserID = agent.DaemonID, agent.UserID
	case o.tc.DaemonID != agent.DaemonID, o.tc.UserID != "" && o.tc.UserID != agent.UserID:
		if strings.HasPrefix(o.run.WorkflowID, workflow.DirectWorkPrefix) {
			// Direct agent reassignment across machines/users: enqueue safe
			// best-effort cleanup of the old workspace on its previous machine,
			// detach it, invalidate old role sessions, and reprovision on the
			// newly assigned agent's machine.
			if err := o.reconcilePendingCleanups(step.ID, true); err != nil {
				return result{}, err
			}
			o.clearRoleSessions()
			o.tc.DaemonID, o.tc.UserID = agent.DaemonID, agent.UserID
		} else {
			return attn(AttentionConfig, "the agent of the role %q is on a different machine than the workspace of this task", step.Role), nil
		}
	}

	rs := o.role(step.Role)
	sameBinding := rs.AgentID == agentID &&
		(o.tc.Workspace == nil || o.tc.Workspace.StorageKey == "" ||
			(rs.StorageKey == o.tc.Workspace.StorageKey && rs.ProjectID == o.task.ProjectID))
	if rs.AgentID != agentID || o.tc.Workspace == nil || !sameBinding {
		// A session belongs to the agent, project, and workspace allocation that opened it.
		rs.AgentID = agentID
		rs.SessionID = ""
		rs.StorageKey = ""
		rs.ProjectID = ""
	}
	if rs.JobID != "" {
		job, err := o.tx.Job(o.ctx, rs.JobID)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return result{}, err
		}
		if job != nil && job.Active() {
			c.Wait = &Wait{Kind: WaitBusy, Role: step.Role, Since: o.e.Now()}
			return wait(), nil
		}
		if sameBinding && o.tc.Workspace != nil {
			absorb(rs, job)
		}
	}

	if o.tc.Workspace == nil {
		return o.startWorkspace(c, step)
	}
	return o.startTurn(c, step, 1)
}

func (o *op) clearRoleSessions() {
	if o.tc == nil {
		return
	}
	for _, rs := range o.tc.Roles {
		if rs != nil {
			rs.SessionID = ""
			rs.StorageKey = ""
			rs.ProjectID = ""
		}
	}
}

// WorkspaceStorageKey derives a globally unique, filesystem-safe storage key
// from the immutable task ID and a unique allocation ID so closing and
// reopening a task never reuses a previous key.
func WorkspaceStorageKey(taskID, allocID string) string {
	sanitize := func(s string) string {
		var b strings.Builder
		for i := 0; i < len(s); i++ {
			c := s[i]
			if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' {
				b.WriteByte(c)
			} else {
				b.WriteByte('_')
			}
		}
		return b.String()
	}
	base := sanitize(taskID)
	if base == "" {
		base = "task"
	}
	suffix := strings.ToLower(sanitize(allocID))
	if suffix == "" {
		suffix = "alloc"
	}
	return fmt.Sprintf("%s-%s", base, suffix)
}

func (o *op) resolveContextUser(daemonID string) string {
	if o.tc == nil {
		return ""
	}
	if strings.TrimSpace(o.tc.UserID) != "" {
		return o.tc.UserID
	}
	if strings.TrimSpace(daemonID) == "" {
		return ""
	}
	if uid, err := o.tx.MachineUser(o.ctx, o.task.ID, daemonID); err == nil && uid != "" {
		o.tc.UserID = uid
		return uid
	}
	return ""
}

func (o *op) startWorkspace(c *Cursor, step *workflow.Step) (result, error) {
	o.tc.ProvisionGen++
	storageKey := WorkspaceStorageKey(o.task.ID, o.e.NewID())
	op := &WorkspaceOp{Op: "provision", TaskID: o.task.ID, Name: o.task.Identifier, StorageKey: storageKey}
	userID := o.resolveContextUser(o.tc.DaemonID)
	if o.task.ProjectID != "" {
		repo, err := o.tx.Repo(o.ctx, o.task.ProjectID, userID, o.tc.DaemonID)
		if err != nil {
			return result{}, err
		}
		if repo != nil {
			op.Root, op.URL, op.Base = repo.Root, repo.URL, repo.Base
			op.SparsePaths = append([]string(nil), repo.SparsePaths...)
			op.ExecutionMode = repo.ExecutionMode
			if op.ExecutionMode == "" {
				op.ExecutionMode = "worktree"
			}
			if op.ExecutionMode != "in_place" {
				op.Branch = "cotask/" + strings.ToLower(o.task.Identifier)
			}
		} else {
			// An empty directory is correct only for a project without a
			// repository. A path that is set for a different machine means that
			// the path of this machine is missing.
			elsewhere, err := o.tx.HasRepo(o.ctx, o.task.ProjectID)
			if err != nil {
				return result{}, err
			}
			if elsewhere {
				return attn(AttentionConfig, "the project has no repository path for the machine of the agent of the role %q; set it on the Workflow page", step.Role), nil
			}
		}
		resources, err := o.tx.ProjectResourcesForDaemon(o.ctx, o.task.ProjectID, userID, o.tc.DaemonID)
		if err != nil {
			return result{}, err
		}
		op.Resources = resources
	}
	// Persist the allocation record before enqueueing so even a failed,
	// canceled, or late-completing provision gets idempotent cleanup on close.
	o.tc.PendingCleanups = append(o.tc.PendingCleanups, PendingWorkspaceCleanup{
		StorageKey:    storageKey,
		DaemonID:      o.tc.DaemonID,
		UserID:        userID,
		Branch:        op.Branch,
		Root:          op.Root,
		URL:           op.URL,
		ExecutionMode: op.ExecutionMode,
	})
	jobID, err := o.tx.Enqueue(o.ctx, JobSpec{
		Kind: JobWorkspace, TaskID: o.task.ID, RunID: o.run.ID, StepID: step.ID,
		DaemonID: o.tc.DaemonID, UserID: userID, Workspace: op,
	})
	if errors.Is(err, ErrNoAgent) {
		o.tc.PendingCleanups = o.tc.PendingCleanups[:len(o.tc.PendingCleanups)-1]
		return attn(AttentionConfig, "%v", err), nil
	}
	if err != nil {
		o.tc.PendingCleanups = o.tc.PendingCleanups[:len(o.tc.PendingCleanups)-1]
		return result{}, err
	}
	o.tc.PendingCleanups[len(o.tc.PendingCleanups)-1].ProvisionJobID = jobID
	c.Wait = &Wait{Kind: WaitWorkspace, JobID: jobID, Role: step.Role, Since: o.e.Now()}
	return wait(), nil
}

func (o *op) pollWorkspace(c *Cursor, step *workflow.Step) (result, error) {
	job, err := o.tx.Job(o.ctx, c.Wait.JobID)
	if err != nil {
		return result{}, err
	}
	if job.Active() {
		return wait(), nil
	}
	if job.Status != JobCompleted {
		reason := o.redact(lastLine(job.Error))
		if reason == "" {
			reason = "the job was stopped"
		}
		return attn(AttentionFailed, "the workspace could not be prepared: %s", reason), nil
	}
	var ws Workspace
	if err := json.Unmarshal([]byte(job.Output), &ws); err != nil || ws.Path == "" {
		return attn(AttentionFailed, "the daemon did not report the workspace path"), nil
	}
	var expectedKey string
	for i := len(o.tc.PendingCleanups) - 1; i >= 0; i-- {
		if o.tc.PendingCleanups[i].ProvisionJobID == c.Wait.JobID && o.tc.PendingCleanups[i].StorageKey != "" {
			expectedKey = o.tc.PendingCleanups[i].StorageKey
			break
		}
	}
	if ws.StorageKey == "" || (expectedKey != "" && ws.StorageKey != expectedKey) {
		return attn(AttentionFailed, "the daemon reported an unverified or mismatched workspace storage key"), nil
	}
	ws.ProjectID = o.task.ProjectID
	o.tc.Workspace = &ws
	for i := len(o.tc.PendingCleanups) - 1; i >= 0; i-- {
		if o.tc.PendingCleanups[i].StorageKey == ws.StorageKey || o.tc.PendingCleanups[i].ProvisionJobID == c.Wait.JobID {
			o.tc.PendingCleanups[i].Path = ws.Path
			o.tc.PendingCleanups[i].Branch = ws.Branch
			if ws.ExecutionMode != "" {
				o.tc.PendingCleanups[i].ExecutionMode = ws.ExecutionMode
			}
			break
		}
	}
	// Never emit raw host filesystem paths in shared room events across any mode.
	if err := o.event(EventWorkspace, map[string]any{"path": "", "branch": ws.Branch, "base": ws.Base}); err != nil {
		return result{}, err
	}
	c.Wait = nil
	return o.startTurn(c, step, 1)
}

// startTurn queues one turn of the step's role. attempt counts the turns of
// this step, the first one included.
func (o *op) startTurn(c *Cursor, step *workflow.Step, attempt int) (result, error) {
	def := o.binding.Def
	rs := o.role(step.Role)

	if o.tc.Workspace != nil && o.tc.Workspace.StorageKey != "" {
		if rs.StorageKey != o.tc.Workspace.StorageKey || rs.ProjectID != o.task.ProjectID {
			rs.SessionID = ""
		}
		rs.StorageKey = o.tc.Workspace.StorageKey
		rs.ProjectID = o.task.ProjectID
	}

	priorSession := rs.SessionID
	if step.FreshSession {
		priorSession = ""
	}
	var prompt string
	if step.Skill != "" {
		// A step of the state table: the engine writes the prompt around
		// the skill of the state.
		text, problem, err := o.skillPrompt(step, priorSession != "" || attempt > 1)
		if err != nil {
			return result{}, err
		}
		if problem != "" {
			return attn(AttentionConfig, "%s", problem), nil
		}
		prompt = text
	} else {
		// A launch continues an existing session with the resume prompt.
		text := def.PromptText(step.Prompt, step.PromptRef)
		if step.Kind == workflow.KindLaunch && (priorSession != "" || attempt > 1) {
			if resume := def.PromptText(step.ResumePrompt, step.ResumePromptRef); resume != "" {
				text = resume
			}
		}
		rendered, err := workflow.RenderString(text, o.env(c))
		if err != nil {
			return fail("%v", err), nil
		}
		prompt = rendered
	}
	var b strings.Builder
	b.WriteString(strings.TrimSpace(prompt))

	if step.Skill == "" {
		if ov := FormatProjectOverview(o.task.ProjectDescription, o.task.ProjectResources); ov != "" {
			b.WriteString("\n\n" + ov)
		}
		if strings.HasPrefix(o.run.WorkflowID, workflow.DirectWorkPrefix) {
			if files, ferr := o.filesSection(); ferr == nil && files != "" {
				b.WriteString("\n" + files)
			}
		}
		if ws := o.tc.Workspace; ws != nil && (ws.ManifestPath != "" || len(ws.Resources) > 1 || ws.ExecutionMode == "in_place" || strings.HasPrefix(o.run.WorkflowID, workflow.DirectWorkPrefix)) {
			b.WriteString("\n" + formatWorkspaceSection(ws))
		}
	}

	if attempt > 1 && step.Expect != nil {
		fmt.Fprintf(&b, "\n\nYour last turn ended without the delivery %q. The run cannot continue without it.", step.Expect.Delivery)
	}
	if o.tc.Note != "" {
		b.WriteString("\n\n" + strings.TrimSpace(o.tc.Note))
		o.tc.Note = ""
	}
	msgs, err := o.tx.MessagesAfter(o.ctx, o.task.ID, o.tc.ReadSeq)
	if err != nil {
		return result{}, err
	}
	steerSeqs := o.tc.excludedSteerSeqs()
	var fresh []Message
	for _, m := range msgs {
		o.tc.ReadSeq = m.Seq
		if steerSeqs[m.Seq] {
			continue
		}
		fresh = append(fresh, m)
	}
	o.tc.pruneConsumedSteers(o.tc.ReadSeq)
	if len(fresh) > 0 {
		b.WriteString("\n\n## New messages in the room\n")
		for _, m := range fresh {
			who := personName(m.Author)
			switch m.By {
			case OwnerRole:
				who = "The owner of the task"
			case "agent":
				who = "An agent"
			}
			b.WriteString("\n" + who + ":\n" + strings.TrimSpace(m.Text) + "\n")
		}
	}
	if step.Expect != nil {
		b.WriteString("\n\n" + completionSection(step.Expect))
	}

	token, err := newToken()
	if err != nil {
		return result{}, err
	}
	env := o.jobEnv(step.Role)
	env["COTASK_TURN_TOKEN"] = token
	jobID, err := o.tx.Enqueue(o.ctx, JobSpec{
		Kind: JobTurn, TaskID: o.task.ID, RunID: o.run.ID, StepID: step.ID, Role: step.Role,
		DaemonID: o.tc.DaemonID, AgentID: rs.AgentID,
		Prompt: b.String(), PriorSessionID: priorSession, Token: token,
		WorkDir: o.tc.Workspace.Path, Env: env,
	})
	if err != nil {
		return result{}, err
	}
	rs.JobID = jobID
	o.run.State.Turns++
	c.Wait = &Wait{Kind: WaitTurn, JobID: jobID, Role: step.Role, Token: token, Attempts: attempt, Since: o.e.Now()}
	if err := o.event(EventTurnStarted, map[string]any{
		"role": step.Role, "agentId": rs.AgentID, "jobId": jobID, "stepId": step.ID, "attempt": attempt,
	}); err != nil {
		return result{}, err
	}
	return wait(), nil
}

// pollTurn checks a step that waits for a turn. With an expect, only the
// delivery of this turn completes the step; the agent process can still run
// or can have ended.
func (o *op) pollTurn(c *Cursor, step *workflow.Step) (result, error) {
	w := c.Wait
	rs := o.role(step.Role)
	job, err := o.tx.Job(o.ctx, w.JobID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return result{}, err
	}
	absorb(rs, job)

	if exp := step.Expect; exp != nil {
		if d, ok := o.tc.Deliveries[exp.Delivery]; ok && d.Token == w.Token {
			o.tc.clearJobPendingSteers(w.JobID)
			if d.Incomplete {
				return attn(AttentionIncomplete, "the delivery %q is incomplete: %s", exp.Delivery, strings.Join(d.Problems, "; ")), nil
			}
			outcome := "success"
			if len(exp.Verdicts) > 0 {
				outcome = d.Verdict
			}
			return done(outcome, map[string]any{"verdict": d.Verdict, "body": d.Body}), nil
		}
	}

	if limit := turnTimeout(step); o.timedOut(w, limit) {
		if job != nil && job.Active() {
			if err := o.tx.CancelJob(o.ctx, job.ID); err != nil {
				return result{}, err
			}
		}
		o.tc.clearJobPendingSteers(w.JobID)
		if err := o.turnFinished(step, w, "timeout", ""); err != nil {
			return result{}, err
		}
		policy := ""
		if step.Expect != nil {
			policy = step.Expect.OnTimeout
		}
		switch policy {
		case "skip":
			return done("timeout", nil), nil
		case "cancel":
			if err := o.cancelRun(fmt.Sprintf("the turn of %s did not end in %d minute(s)", step.Role, limit)); err != nil {
				return result{}, err
			}
			o.tc.ParkedState, o.tc.ParkedReason = o.task.State, ParkedCancelled
			return result{kind: resStop}, nil
		}
		return attn(AttentionTimeout, "the turn of %s did not end in %d minute(s)", step.Role, limit), nil
	}

	if job == nil {
		o.tc.clearJobPendingSteers(w.JobID)
		return attn(AttentionFailed, "the job of the turn of %s is missing", step.Role), nil
	}
	if job.Active() {
		return wait(), nil
	}
	o.tc.clearJobPendingSteers(w.JobID)
	redactedErr := o.redact(lastLine(job.Error))
	if err := o.turnFinished(step, w, job.Status, redactedErr); err != nil {
		return result{}, err
	}

	limit := o.binding.Def.Roles[step.Role].Attempts()
	switch {
	case step.Expect == nil && job.Status == JobCompleted:
		return done("success", map[string]any{"output": job.Output}), nil
	case job.Status == JobCancelled:
		return attn(AttentionTurns, "the turn of %s was stopped", step.Role), nil
	case w.Attempts < limit:
		return o.startTurn(c, step, w.Attempts+1)
	case step.Expect != nil && job.Status != JobFailed:
		return attn(AttentionTurns, "%s ended %d turn(s) without the delivery %q", step.Role, w.Attempts, step.Expect.Delivery), nil
	default:
		return attn(AttentionTurns, "the last of %d turn(s) of %s failed: %s", w.Attempts, step.Role, redactedErr), nil
	}
}

func (o *op) turnFinished(step *workflow.Step, w *Wait, status, reason string) error {
	payload := map[string]any{"role": step.Role, "jobId": w.JobID, "stepId": step.ID, "status": status}
	if status == JobFailed && reason != "" {
		payload["reason"] = o.redact(reason)
	}
	return o.event(EventTurnFinished, payload)
}

// turnTimeout returns the turn limit of a step in minutes. The limit of the
// delivery contract wins over the limit of the step.
func turnTimeout(step *workflow.Step) int {
	if step.Expect != nil && step.Expect.TimeoutMinutes > 0 {
		return step.Expect.TimeoutMinutes
	}
	return step.TimeoutMinutes
}

// completionSection tells the agent how to deliver. The engine writes it, so
// that the command always agrees with the delivery contract of the step.
func completionSection(exp *workflow.Expect) string {
	var b strings.Builder
	b.WriteString("## Completion\n\n")
	fmt.Fprintf(&b, "This turn is complete only after you deliver %q with this command:\n\n", exp.Delivery)
	cmd := "cotask deliver"
	if len(exp.Verdicts) > 0 {
		cmd += " --verdict <" + strings.Join(exp.Verdicts, "|") + ">"
	}
	b.WriteString("```bash\n" + cmd + " - <<'COTASK_EOF'\n")
	if len(exp.Sections) > 0 {
		for _, s := range exp.Sections {
			b.WriteString(s + "\n...\n")
		}
	} else {
		b.WriteString("...\n")
	}
	b.WriteString("COTASK_EOF\n```\n")
	switch exp.Format {
	case "json":
		b.WriteString("\nThe body must be valid JSON.")
	case "text":
	default:
		if len(exp.Sections) > 0 {
			b.WriteString("\nEach heading must be on its own line, spelled as shown.")
		}
	}
	if len(exp.Verdicts) > 0 {
		b.WriteString("\nChoose one verdict: " + strings.Join(exp.Verdicts, ", ") + ".")
		for _, v := range exp.Verdicts {
			if help := exp.Help[v]; help != "" {
				fmt.Fprintf(&b, "\n- `%s`: %s.", v, help)
			}
		}
	}
	b.WriteString("\nThe command prints an error if the delivery is not accepted. Repair it and run the command again.")
	return b.String()
}

func newToken() (string, error) {
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// skillPrompt writes the prompt of a step of the state table: the task, the
// skill of the state, the last result (the handoff from the handler before),
// and the workspace. problem is set when the configuration is not usable.
func (o *op) skillPrompt(step *workflow.Step, resume bool) (prompt, problem string, err error) {
	skill, err := o.tx.Skill(o.ctx, o.task.ID, step.Skill)
	if errors.Is(err, ErrNotFound) {
		return "", fmt.Sprintf("the skill of the state %s no longer exists", o.task.State), nil
	}
	if err != nil {
		return "", "", err
	}
	var b strings.Builder
	if resume {
		fmt.Fprintf(&b, "Task **%s** is in the state %q again and it is your turn.\n", o.task.Identifier, o.task.State)
	} else {
		fmt.Fprintf(&b, "You work on task **%s**: %s. The task is in the state %q of the project %s.\n",
			o.task.Identifier, o.task.Title, o.task.State, o.task.ProjectName)
	}
	if ov := FormatProjectOverview(o.task.ProjectDescription, o.task.ProjectResources); ov != "" {
		b.WriteString("\n" + ov + "\n")
	}
	b.WriteString("\n## Task\n\n")
	if desc := strings.TrimSpace(o.task.Description); desc != "" {
		b.WriteString(desc + "\n")
	} else {
		b.WriteString("The task has no description. The title is the requirement.\n")
	}
	files, err := o.filesSection()
	if err != nil {
		return "", "", err
	}
	b.WriteString(files)
	fmt.Fprintf(&b, "\n## Your instructions (%s)\n\n%s\n", skill.Name, strings.TrimSpace(skill.Content))
	if d, ok := o.tc.Deliveries[workflow.ResultDelivery]; ok && strings.TrimSpace(d.Body) != "" {
		fmt.Fprintf(&b, "\n## Last result\n\nFrom %s, with the verdict `%s`:\n\n%s\n", o.roleName(d.Role), d.Verdict, strings.TrimSpace(d.Body))
	}
	if ws := o.tc.Workspace; ws != nil {
		b.WriteString(formatWorkspaceSection(ws))
	}
	return b.String(), "", nil
}

// roleName returns a name for a role that a person understands: the name of
// the agent for a role of the state table.
func (o *op) roleName(role string) string {
	if role == OwnerRole {
		return "the owner"
	}
	id, ok := strings.CutPrefix(role, workflow.RolePrefix)
	if !ok {
		return role
	}
	if agent, err := o.tx.Agent(o.ctx, id); err == nil {
		return agent.Name
	}
	return "an agent"
}

// filesSection lists the files of the task for a prompt, or returns "".
func (o *op) filesSection() (string, error) {
	files, err := o.tx.Files(o.ctx, o.task.ID)
	if err != nil || len(files) == 0 {
		return "", err
	}
	var b strings.Builder
	b.WriteString("\n## Files of the task\n\n")
	for _, f := range files {
		fmt.Fprintf(&b, "- `%s` %s (%s, %d bytes)\n", f.ID, fence(f.Name), f.ContentType, f.Size)
	}
	b.WriteString("\nDownload one with `cotask files get <id>`. Add one with `cotask attach <file>`.\n")
	return b.String(), nil
}
