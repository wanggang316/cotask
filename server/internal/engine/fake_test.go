package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/workflow"
)

// fakeStore is an in-memory Tx. It copies every record through JSON on the
// way in and out, as a database does, so that a test fails when the engine
// relies on shared pointers or on state that does not survive a save.
type fakeStore struct {
	t        *testing.T
	tasks    map[string]*Task
	states   map[string]string // state name (lower) -> category
	bindings []Binding
	contexts map[string]string // task id -> JSON
	status   map[string][2]string
	runs     map[string]*Run
	runOrder []string
	jobs     map[string]*fakeJob
	jobOrder []string
	events   map[string][]Event
	agents   map[string]*Agent
	noAgent  bool             // a job without an agent finds no agent on the machine
	repos            map[string]*Repo // user id + "/" + daemon id -> repo
	localPaths       []string
	recordedCleanups map[string]WorkspaceCleanupRecord
	seq      int
	table    []workflow.Row // the state table; set by newTableHarness
	skills   map[string]*Skill
	settings Settings
	files    []File
	users    map[string]string // user id -> name
}

type fakeJob struct {
	Job
	Spec JobSpec
}

func newFakeStore(t *testing.T) *fakeStore {
	s := &fakeStore{
		t:        t,
		tasks:    map[string]*Task{},
		states:   map[string]string{},
		contexts: map[string]string{},
		status:   map[string][2]string{},
		runs:     map[string]*Run{},
		jobs:     map[string]*fakeJob{},
		events:   map[string][]Event{},
		agents:   map[string]*Agent{},
		repos:    map[string]*Repo{},
		skills:   map[string]*Skill{},
		users:    map[string]string{},
	}
	for _, st := range workflow.TemplateStates {
		s.states[strings.ToLower(st.Name)] = st.Category
	}
	return s
}

func (s *fakeStore) EngineTx(ctx context.Context, fn func(Tx) error) error { return fn(s) }

func (s *fakeStore) Task(_ context.Context, id string) (*Task, error) {
	t, ok := s.tasks[id]
	if !ok {
		return nil, ErrNotFound
	}
	cp := *t
	return &cp, nil
}

// generated compiles the state table, as the store does.
func (s *fakeStore) generated() []Binding {
	var out []Binding
	for _, u := range workflow.Compile(s.table) {
		out = append(out, Binding{WorkflowID: u.ID, VersionID: u.ID, Slug: u.Def.Name, Def: u.Def, RoleAgents: u.RoleAgents})
	}
	return out
}

func (s *fakeStore) Bindings(_ context.Context, projectID string) ([]Binding, error) {
	if workflow.HasHandlers(s.table) {
		return s.generated(), nil
	}
	return s.bindings, nil
}

func (s *fakeStore) Skill(_ context.Context, _, id string) (*Skill, error) {
	sk, ok := s.skills[id]
	if !ok {
		return nil, ErrNotFound
	}
	return sk, nil
}

func (s *fakeStore) Table(context.Context, string) ([]workflow.Row, error) { return s.table, nil }

func (s *fakeStore) Settings(context.Context, string) (*Settings, error) {
	set := s.settings
	return &set, nil
}

func (s *fakeStore) Files(context.Context, string) ([]File, error) { return s.files, nil }

func (s *fakeStore) EventsAfter(_ context.Context, taskID string, seq int64) ([]RoomEvent, error) {
	var out []RoomEvent
	for i, ev := range s.events[taskID] {
		if int64(i+1) > seq {
			payload := ev.Payload
			if payload == nil {
				payload = map[string]any{}
			}
			out = append(out, RoomEvent{Seq: int64(i + 1), Type: ev.Type, Payload: payload, At: time.Now(), Author: s.author(payload)})
		}
	}
	return out, nil
}

func (s *fakeStore) Binding(_ context.Context, versionID, _ string) (*Binding, error) {
	if strings.HasPrefix(versionID, workflow.GeneratedPrefix) {
		for _, b := range s.generated() {
			if b.VersionID == versionID {
				return &b, nil
			}
		}
		return &Binding{WorkflowID: versionID, VersionID: versionID, Def: &workflow.Definition{Name: "removed"}}, nil
	}
	for i := range s.bindings {
		if s.bindings[i].VersionID == versionID {
			return &s.bindings[i], nil
		}
	}
	return nil, ErrNotFound
}

func (s *fakeStore) Context(_ context.Context, taskID string) (*Context, error) {
	raw, ok := s.contexts[taskID]
	if !ok {
		return nil, nil
	}
	c := &Context{TaskID: taskID}
	if err := json.Unmarshal([]byte(raw), c); err != nil {
		return nil, err
	}
	if c.Roles == nil {
		c.Roles = map[string]*RoleState{}
	}
	if c.Deliveries == nil {
		c.Deliveries = map[string]Delivery{}
	}
	st := s.status[taskID]
	c.Status, c.StatusDetail = st[0], st[1]
	return c, nil
}

func (s *fakeStore) SaveContext(_ context.Context, c *Context) error {
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	s.contexts[c.TaskID] = string(raw)
	s.status[c.TaskID] = [2]string{c.Status, c.StatusDetail}
	return nil
}

func (s *fakeStore) DeleteContext(_ context.Context, taskID string) error {
	delete(s.contexts, taskID)
	delete(s.status, taskID)
	return nil
}

func (s *fakeStore) ActiveRun(_ context.Context, taskID string) (*Run, error) {
	for _, id := range s.runOrder {
		if r := s.runs[id]; r.TaskID == taskID && r.Status.Active() {
			return copyRun(r), nil
		}
	}
	return nil, nil
}

func (s *fakeStore) SaveRun(_ context.Context, r *Run) error {
	if _, ok := s.runs[r.ID]; !ok {
		s.runOrder = append(s.runOrder, r.ID)
	}
	s.runs[r.ID] = copyRun(r)
	return nil
}

func copyRun(r *Run) *Run {
	cp := *r
	raw, err := json.Marshal(r.State)
	if err != nil {
		panic(err)
	}
	cp.State = RunState{}
	if err := json.Unmarshal(raw, &cp.State); err != nil {
		panic(err)
	}
	return &cp
}

func (s *fakeStore) Job(_ context.Context, id string) (*Job, error) {
	j, ok := s.jobs[id]
	if !ok {
		return nil, ErrNotFound
	}
	cp := j.Job
	return &cp, nil
}

func (s *fakeStore) JobByToken(_ context.Context, token string) (*JobRef, error) {
	for _, id := range s.jobOrder {
		j := s.jobs[id]
		if j.Spec.Token == token && token != "" {
			return &JobRef{JobID: id, TaskID: j.Spec.TaskID, RunID: j.Spec.RunID, StepID: j.Spec.StepID, Role: j.Spec.Role}, nil
		}
	}
	return nil, ErrNotFound
}

func (s *fakeStore) Enqueue(_ context.Context, spec JobSpec) (string, error) {
	if s.noAgent && spec.AgentID == "" {
		return "", fmt.Errorf("%w: no agent of the team is on the machine", ErrNoAgent)
	}
	s.seq++
	id := fmt.Sprintf("job-%d", s.seq)
	s.jobs[id] = &fakeJob{Job: Job{ID: id, Kind: spec.Kind, Status: JobQueued}, Spec: spec}
	s.jobOrder = append(s.jobOrder, id)
	return id, nil
}

func (s *fakeStore) ExpireTurn(context.Context, string, time.Time) (bool, error) { return false, nil }

func (s *fakeStore) CancelJob(_ context.Context, id string) error {
	if j, ok := s.jobs[id]; ok && j.Active() {
		j.Status = JobCancelled
	}
	return nil
}

func (s *fakeStore) Agent(_ context.Context, id string) (*Agent, error) {
	a, ok := s.agents[id]
	if !ok {
		return nil, ErrNotFound
	}
	return a, nil
}

func (s *fakeStore) MachineUser(_ context.Context, _ string, _ string) (string, error) {
	return "", nil
}

func (s *fakeStore) Repo(_ context.Context, _, userID, daemonID string) (*Repo, error) {
	return s.repos[userID+"/"+daemonID], nil
}

func (s *fakeStore) HasRepo(context.Context, string) (bool, error) {
	return len(s.repos) > 0, nil
}

func (s *fakeStore) ProjectResourcesForDaemon(context.Context, string, string, string) ([]WorkspaceResource, error) {
	return nil, nil
}

func (s *fakeStore) AllProjectLocalPaths(context.Context, string) ([]string, error) {
	return append([]string(nil), s.localPaths...), nil
}

func (s *fakeStore) RecordWorkspaceCleanup(_ context.Context, rec WorkspaceCleanupRecord) error {
	if s.recordedCleanups == nil {
		s.recordedCleanups = map[string]WorkspaceCleanupRecord{}
	}
	s.recordedCleanups[rec.StorageKey] = rec
	return nil
}

func (s *fakeStore) EnqueueOrReuseWorkspaceCleanup(ctx context.Context, rec WorkspaceCleanupRecord, stepID string) (string, bool, error) {
	if s.recordedCleanups == nil {
		s.recordedCleanups = map[string]WorkspaceCleanupRecord{}
	}
	existing, has := s.recordedCleanups[rec.StorageKey]
	checkJobID := ""
	if has && existing.CleanupJobID != "" {
		checkJobID = existing.CleanupJobID
	} else if rec.CleanupJobID != "" {
		checkJobID = rec.CleanupJobID
	}
	if checkJobID != "" {
		if j, ok := s.jobs[checkJobID]; ok {
			if j.Status == JobCompleted {
				return "", true, nil
			}
			if j.Active() {
				return checkJobID, false, nil
			}
		}
	}
	wsOp := &WorkspaceOp{
		Op:            "cleanup",
		TaskID:        rec.TaskID,
		Path:          rec.WorkspacePath,
		Branch:        rec.Branch,
		Name:          rec.Identifier,
		StorageKey:    rec.StorageKey,
		Root:          rec.RepoRoot,
		URL:           rec.RepoURL,
		ExecutionMode: rec.ExecutionMode,
		Resources:     rec.Resources,
	}
	jobID, err := s.Enqueue(ctx, JobSpec{
		Kind: JobWorkspace, TaskID: rec.TaskID, StepID: stepID,
		DaemonID: rec.DaemonID, UserID: rec.UserID, Workspace: wsOp,
	})
	rec.CleanupJobID = jobID
	s.recordedCleanups[rec.StorageKey] = rec
	if err != nil {
		return "", false, err
	}
	return jobID, false, nil
}

func (s *fakeStore) SweepWorkspaceCleanups(context.Context) error { return nil }

func (s *fakeStore) SetTaskState(_ context.Context, taskID, state string) error {
	cat, ok := s.states[strings.ToLower(state)]
	if !ok {
		return ErrUnknownState
	}
	t := s.tasks[taskID]
	for _, st := range workflow.TemplateStates {
		if strings.EqualFold(st.Name, state) {
			state = st.Name
		}
	}
	t.State, t.Category = state, cat
	return nil
}

func (s *fakeStore) AppendEvent(_ context.Context, taskID string, ev Event) error {
	s.events[taskID] = append(s.events[taskID], ev)
	return nil
}

func (s *fakeStore) HasRoomMessage(_ context.Context, taskID, userID, clientID string) (bool, error) {
	for _, ev := range s.events[taskID] {
		if ev.Type == EventMessage && ev.Payload["userId"] == userID && ev.Payload["clientId"] == clientID {
			return true, nil
		}
	}
	return false, nil
}

func (s *fakeStore) MessageAfter(ctx context.Context, taskID string, seq int64) (*Message, error) {
	msgs, _ := s.MessagesAfter(ctx, taskID, seq)
	if len(msgs) == 0 {
		return nil, nil
	}
	return &msgs[0], nil
}

func (s *fakeStore) MessagesAfter(_ context.Context, taskID string, seq int64) ([]Message, error) {
	var out []Message
	for i, ev := range s.events[taskID] {
		if ev.Type == EventMessage && int64(i+1) > seq {
			text, _ := ev.Payload["text"].(string)
			by, _ := ev.Payload["by"].(string)
			uid, _ := ev.Payload["userId"].(string)
			out = append(out, Message{Seq: int64(i + 1), Text: text, By: by, UserID: uid, Author: s.author(ev.Payload)})
		}
	}
	return out, nil
}

// author is the name of the user of an event, as the store joins it.
func (s *fakeStore) author(payload map[string]any) string {
	id, _ := payload["userId"].(string)
	return s.users[id]
}

func (s *fakeStore) SweepTaskIDs(context.Context) ([]string, error) {
	var ids []string
	for id := range s.tasks {
		ids = append(ids, id)
	}
	return ids, nil
}

// --- test harness ---

type harness struct {
	t     *testing.T
	s     *fakeStore
	e     *Engine
	now   time.Time
	ctx   context.Context
	runID int
}

const taskID = "task-1"

// newHarness creates one task in the given state, in a project that enables
// the given workflows with every role bound to an agent of its own name.
func newHarness(t *testing.T, state string, defs ...*workflow.Definition) *harness {
	t.Helper()
	s := newFakeStore(t)
	h := &harness{t: t, s: s, ctx: context.Background(), now: time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)}
	h.e = New(s)
	h.e.Now = func() time.Time { return h.now }
	h.e.NewID = func() string { h.runID++; return fmt.Sprintf("run-%d", h.runID) }

	s.tasks[taskID] = &Task{
		ID: taskID, Identifier: "ENG-42", Title: "Add CSV export", Description: "Export the list as CSV.",
		State: state, Category: s.states[strings.ToLower(state)], Labels: []string{"web"},
		ProjectID: "proj-1", ProjectKey: "ENG", ProjectName: "Engineering",
	}
	for i, def := range defs {
		if issues := workflow.Validate(def); len(issues) > 0 {
			t.Fatalf("workflow %s is invalid: %v", def.Name, issues.Err())
		}
		b := Binding{
			WorkflowID: "wf-" + def.Name, VersionID: fmt.Sprintf("ver-%s-%d", def.Name, i), Slug: def.Name,
			Def: def, RoleAgents: map[string]string{},
		}
		for role := range def.Roles {
			b.RoleAgents[role] = "agent-" + role
			s.agents["agent-"+role] = &Agent{ID: "agent-" + role, Name: role, DaemonID: "daemon-1", UserID: "user-1"}
		}
		s.bindings = append(s.bindings, b)
	}
	return h
}

func templates(t *testing.T, slugs ...string) []*workflow.Definition {
	t.Helper()
	all, err := workflow.Templates()
	if err != nil {
		t.Fatal(err)
	}
	var out []*workflow.Definition
	for _, slug := range slugs {
		for _, tp := range all {
			if tp.Slug == slug {
				out = append(out, tp.Definition)
			}
		}
	}
	if len(out) != len(slugs) {
		t.Fatalf("templates %v: found %d", slugs, len(out))
	}
	return out
}

func yamlDef(t *testing.T, src string) *workflow.Definition {
	t.Helper()
	def, err := workflow.ParseYAML([]byte(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	return def
}

func (h *harness) reconcile() {
	h.t.Helper()
	if err := h.e.Reconcile(h.ctx, taskID); err != nil {
		h.t.Fatalf("reconcile: %v", err)
	}
}

func (h *harness) task() *Task { return h.s.tasks[taskID] }

func (h *harness) run() *Run {
	r, _ := h.s.ActiveRun(h.ctx, taskID)
	return r
}

func (h *harness) lastRun() *Run {
	if len(h.s.runOrder) == 0 {
		return nil
	}
	return h.s.runs[h.s.runOrder[len(h.s.runOrder)-1]]
}

func (h *harness) tc() *Context {
	c, _ := h.s.Context(h.ctx, taskID)
	return c
}

func (h *harness) status() string { return h.s.status[taskID][0] }

// queued returns the jobs that a daemon could claim, oldest first.
func (h *harness) queued() []*fakeJob {
	var out []*fakeJob
	for _, id := range h.s.jobOrder {
		if j := h.s.jobs[id]; j.Active() {
			out = append(out, j)
		}
	}
	return out
}

// theJob returns the single queued job and fails if there is not exactly one
// of the kind.
func (h *harness) theJob(kind JobKind) *fakeJob {
	h.t.Helper()
	q := h.queued()
	if len(q) != 1 || q[0].Kind != kind {
		var got []string
		for _, j := range q {
			got = append(got, string(j.Kind)+":"+j.Spec.Role)
		}
		h.t.Fatalf("want one queued %s job, got %v (run %+v)", kind, got, h.lastRun())
	}
	return q[0]
}

// complete ends a job as a daemon does, then reconciles.
func (h *harness) complete(j *fakeJob, output string) {
	h.t.Helper()
	j.Status, j.Output = JobCompleted, output
	if j.Kind == JobTurn {
		j.SessionID = "session-" + j.Spec.Role
	}
	h.reconcile()
}

func (h *harness) failJob(j *fakeJob, msg string) {
	h.t.Helper()
	j.Status, j.Error = JobFailed, msg
	h.reconcile()
}

// workspace completes the queued workspace job with a git worktree.
func (h *harness) workspace() {
	h.t.Helper()
	ws := h.theJob(JobWorkspace)
	key := ""
	if ws.Spec.Workspace != nil {
		key = ws.Spec.Workspace.StorageKey
	}
	h.complete(ws, fmt.Sprintf(`{"path":"/ws/ENG-42","branch":"cotask/eng-42","base":"main","git":true,"storageKey":%q}`, key))
}

// deliver submits a delivery for a turn job and ends the job.
func (h *harness) deliver(j *fakeJob, verdict, body string) {
	h.t.Helper()
	if _, err := h.e.Deliver(h.ctx, j.Spec.Token, verdict, body); err != nil {
		h.t.Fatalf("deliver: %v", err)
	}
	j.Status, j.SessionID = JobCompleted, "session-"+j.Spec.Role
	h.reconcile()
}

// standardRows is the standard state table with one agent for the build and
// the merge, and one for the review.
func standardRows() []workflow.Row {
	return []workflow.Row{
		{StateID: "s-backlog", State: "Backlog", Category: "backlog", Handler: workflow.HandlerOwner, SkillID: "clarify", Next: "Todo"},
		{StateID: "s-todo", State: "Todo", Category: "todo", Handler: workflow.HandlerAgent, AgentID: "coder", SkillID: "implement", Next: "In Review"},
		{StateID: "s-progress", State: "In Progress", Category: "in_progress", Handler: workflow.HandlerAgent, AgentID: "coder", SkillID: "implement", Next: "In Review"},
		{StateID: "s-review", State: "In Review", Category: "in_progress", Handler: workflow.HandlerAgent, AgentID: "critic", SkillID: "review", Next: "Reviewed", Back: "In Progress"},
		{StateID: "s-reviewed", State: "Reviewed", Category: "in_progress", Handler: workflow.HandlerOwner, SkillID: "accept", Next: "Merging", Back: "In Progress"},
		{StateID: "s-merging", State: "Merging", Category: "in_progress", Handler: workflow.HandlerAgent, AgentID: "coder", SkillID: "land", Next: "Done", Back: "In Progress"},
		{StateID: "s-done", State: "Done", Category: "done"},
		{StateID: "s-canceled", State: "Canceled", Category: "canceled"},
	}
}

// newTableHarness creates one task in the given state, in a project with the
// standard state table. owner is the owner agent of the project, or "".
func newTableHarness(t *testing.T, state, owner string) *harness {
	t.Helper()
	h := newHarness(t, state)
	h.s.table = standardRows()
	for _, id := range []string{"coder", "critic", "boss"} {
		h.s.agents[id] = &Agent{ID: id, Name: id, DaemonID: "daemon-1", UserID: "user-1"}
	}
	for _, id := range []string{"clarify", "implement", "review", "accept", "land", "owner"} {
		h.s.skills[id] = &Skill{ID: id, Name: id, Content: "Follow the " + id + " skill."}
	}
	h.s.settings = Settings{OwnerAgentID: owner, OwnerMayMerge: true}
	return h
}

// say records a message of the person and reconciles.
func (h *harness) say(text string) {
	h.t.Helper()
	if err := h.e.PostMessage(h.ctx, taskID, text); err != nil {
		h.t.Fatalf("say: %v", err)
	}
}

// ownerJob returns the queued turn of the owner.
func (h *harness) ownerJob() *fakeJob {
	h.t.Helper()
	var found *fakeJob
	for _, j := range h.queued() {
		if j.Spec.Role == OwnerRole {
			if found != nil {
				h.t.Fatal("more than one owner turn is queued")
			}
			found = j
		}
	}
	if found == nil {
		h.t.Fatalf("no owner turn is queued (events %v)", h.eventTypes())
	}
	return found
}

// noOwnerJob fails when a turn of the owner is queued.
func (h *harness) noOwnerJob() {
	h.t.Helper()
	for _, j := range h.queued() {
		if j.Spec.Role == OwnerRole {
			h.t.Fatalf("an owner turn is queued, and none was expected:\n%s", j.Spec.Prompt)
		}
	}
}

// workJob returns the queued turn of a handler.
func (h *harness) workJob() *fakeJob {
	h.t.Helper()
	var found *fakeJob
	for _, j := range h.queued() {
		if j.Kind == JobTurn && j.Spec.Role != OwnerRole {
			found = j
		}
	}
	if found == nil {
		h.t.Fatalf("no handler turn is queued (events %v)", h.eventTypes())
	}
	return found
}

// move is a move of the task by a person, as the HTTP layer does it.
func (h *harness) move(state string) {
	h.t.Helper()
	from := h.task().State
	if err := h.s.SetTaskState(h.ctx, taskID, state); err != nil {
		h.t.Fatal(err)
	}
	ev := Event{Type: EventStateChanged, Payload: map[string]any{"from": from, "to": state, "by": "user"}}
	if err := h.e.Emit(h.ctx, taskID, ev); err != nil {
		h.t.Fatal(err)
	}
}

func (h *harness) eventTypes() []string {
	var out []string
	for _, ev := range h.s.events[taskID] {
		out = append(out, ev.Type)
	}
	return out
}

func (h *harness) wantState(state string) {
	h.t.Helper()
	if got := h.task().State; got != state {
		h.t.Fatalf("task state: got %q want %q (events %v)", got, state, h.eventTypes())
	}
}

func (h *harness) wantStatus(status string) {
	h.t.Helper()
	if got := h.status(); got != status {
		h.t.Fatalf("room status: got %q want %q (detail %q)", got, status, h.s.status[taskID][1])
	}
}

func (h *harness) wantAttention(kind string) *Attention {
	h.t.Helper()
	r := h.run()
	if r == nil || r.Status != RunAttention || r.State.Attention == nil {
		h.t.Fatalf("want attention %s, got run %+v", kind, r)
	}
	if r.State.Attention.Kind != kind {
		h.t.Fatalf("attention kind: got %q want %q (%s)", r.State.Attention.Kind, kind, r.State.Attention.Reason)
	}
	return r.State.Attention
}

const handoff = "## PR\nhttps://example.test/pr/1\n## Verification\ngo test ok.\n## Adjacent issues\nNone.\n"
const review = "## Standards\nNone.\n## Spec\nAC1 met.\n"
