// Package engine drives the room of a task. For one task it finds the
// workflow that the task's state triggers, starts a run of it, and moves the
// run's cursors step by step. It contains no workflow, no state name and no
// SQL: definitions come from package workflow and all reads and writes go
// through the Tx port, inside one transaction for each call.
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/gump/cotask/server/internal/workflow"
)

// Errors that callers map to user-facing responses.
var (
	ErrNotFound      = errors.New("not found")
	ErrUnknownState  = errors.New("the project has no such state")
	ErrNoActiveRun   = errors.New("the task has no active run")
	ErrNotExpecting  = errors.New("no step is waiting for this delivery")
	ErrInvalidAction = errors.New("the action does not apply to the run")
	// ErrNoAgent: a job that needs only a machine finds no agent of the
	// task's team that belongs to the user of that machine.
	ErrNoAgent = errors.New("no agent can run the job")
)

// IncompleteError reports the problems of a delivery that a strict step
// rejected. The agent can repair them and deliver again.
type IncompleteError struct{ Problems []string }

func (e *IncompleteError) Error() string {
	msg := "the delivery is incomplete"
	for _, p := range e.Problems {
		msg += "; " + p
	}
	return msg
}

// RunStatus is the lifecycle of a run.
type RunStatus string

const (
	RunRunning   RunStatus = "running"
	RunAttention RunStatus = "attention"
	RunCompleted RunStatus = "completed"
	RunFailed    RunStatus = "failed"
	RunCancelled RunStatus = "cancelled"
)

// Active reports whether the run can still move.
func (s RunStatus) Active() bool { return s == RunRunning || s == RunAttention }

// Wait kinds: what a cursor is blocked on.
const (
	WaitWorkspace = "workspace" // a workspace job
	WaitTurn      = "turn"      // a turn job, or its delivery
	WaitBusy      = "busy"      // the role's previous turn is still running
	WaitExec      = "exec"      // an exec job
	WaitRetry     = "retry"     // an exec step that reported "pending"
	WaitUntil        = "until"         // a wait step's expression
	WaitInput        = "input"         // a message from a person
	WaitWorkerAnswer = "worker_answer" // a handler question awaiting owner mediation
)

// Attention kinds: why a run needs a person, which decides the resolve
// actions that apply.
const (
	AttentionStep       = "step"                // an attention step
	AttentionTurns      = "turns"               // the turn limit of a step
	AttentionTimeout    = "timeout"             // a step or wait timed out
	AttentionIncomplete = "incomplete_delivery" // a delivery misses parts
	AttentionLoop       = "loop"                // a while reached its limit
	AttentionFailed     = "failed"              // a step failed after a delivery
	AttentionConfig     = "config"              // the project binding is incomplete
)

// Parked reasons: why no new run starts while the task stays in its state.
const (
	ParkedCancelled = "cancelled"
	ParkedFailed    = "failed"
	ParkedFinished  = "finished"
)

// Room status values. See RoomStatus.
const (
	StatusIdle       = "idle"
	StatusWorking    = "working"
	StatusWaiting    = "waiting"
	StatusNeedsInput = "needs_input"
	StatusError      = "error"
	StatusDone       = "done"
)

// Run is one execution of a workflow version on one task.
type Run struct {
	ID         string
	TaskID     string
	WorkflowID string
	VersionID  string
	Workflow   string // slug, for display
	Status     RunStatus
	State      RunState
	StartedAt  time.Time
	FinishedAt *time.Time
}

// RunState is the part of a run that the engine persists as one document.
type RunState struct {
	Cursors   []Cursor              `json:"cursors"`
	Vars      map[string]any        `json:"vars"`
	Inputs    map[string]any        `json:"inputs"`
	Steps     map[string]StepResult `json:"steps"`
	Loops     map[string]int        `json:"loops"`
	Attention *Attention            `json:"attention,omitempty"`
	// Delivered is set after the run accepted a delivery. A later failure
	// then asks for attention and does not fail the run, because a restart
	// would make an agent redo work it already handed over.
	Delivered bool `json:"delivered,omitempty"`
	// Interrupt is set when the task left the workflow's states and the
	// workflow asks to finish the current step first.
	Interrupt bool `json:"interrupt,omitempty"`
	// Turns counts the turns the run started.
	Turns int `json:"turns,omitempty"`
}

// Cursor points to the step where one branch of a run waits. A run holds a
// set of cursors; the engine creates one today.
type Cursor struct {
	StepID string `json:"stepId"`
	Wait   *Wait  `json:"wait,omitempty"`
	// Reenter marks a while step that the cursor came back to from its last
	// child: only the loop condition is checked again, not the step's if.
	Reenter bool `json:"reenter,omitempty"`
}

// Wait records what a cursor is blocked on.
type Wait struct {
	Kind     string    `json:"kind"`
	JobID    string    `json:"jobId,omitempty"`
	Role     string    `json:"role,omitempty"`
	Token    string    `json:"token,omitempty"`
	Attempts int       `json:"attempts,omitempty"`
	Since    time.Time `json:"since"`
}

// StepResult is what a finished step leaves for expressions.
type StepResult struct {
	Outcome string         `json:"outcome"`
	Outputs map[string]any `json:"outputs,omitempty"`
}

// Attention is the reason a run waits for a person.
type Attention struct {
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
	StepID string `json:"stepId,omitempty"`
	// State is the task state when the run entered attention. A move to a
	// different trigger state of the same workflow restarts the workflow.
	State string `json:"state,omitempty"`
}

// PendingSteer is a live steering message queued for a running handler turn.
type PendingSteer struct {
	Seq   int64  `json:"seq"`
	JobID string `json:"jobId"`
	Role  string `json:"role,omitempty"`
	Text  string `json:"text"`
	Acked bool   `json:"acked,omitempty"`
}

// WorkerQuestion records a question raised by a workflow handler via verdict
// "question" while waiting for the task owner (or a person) to reply.
type WorkerQuestion struct {
	ID       string    `json:"id"`
	RunID    string    `json:"runId,omitempty"`
	StepID   string    `json:"stepId"`
	Role     string    `json:"role"`
	JobID    string    `json:"jobId"`
	Question string    `json:"question"`
	AskedAt  time.Time `json:"askedAt"`
	Notified bool      `json:"notified,omitempty"`
}

// AmbiguousWorkerQuestionError is returned when multiple parallel cursors are
// waiting for a worker answer and reply-worker did not specify questionId/role.
type AmbiguousWorkerQuestionError struct {
	Pending []WorkerQuestion
}

func (e *AmbiguousWorkerQuestionError) Error() string {
	return "multiple worker questions are pending; specify questionId or role"
}

// Context is the long-lived state of one task: its workspace, the agent
// session of each role and its accepted deliveries. It lives across runs.
type Context struct {
	TaskID   string `json:"-"`
	DaemonID string `json:"daemonId,omitempty"`
	// UserID is the user whose machine DaemonID is: two users can send the
	// same daemon id, so the id alone does not name a machine.
	UserID     string                `json:"userId,omitempty"`
	Workspace  *Workspace            `json:"workspace,omitempty"`
	Roles      map[string]*RoleState `json:"roles"`
	Deliveries map[string]Delivery   `json:"deliveries"`
	Note       string                `json:"note,omitempty"`
	ReadSeq    int64                 `json:"readSeq,omitempty"` // last room message given to a step
	// Owner is the session of the task's owner and what it has seen.
	Owner *OwnerState `json:"owner,omitempty"`
	// PendingSteers holds live mid-turn steer messages for active handler jobs.
	PendingSteers []PendingSteer `json:"pendingSteers,omitempty"`
	// ConsumedSteerSeqs retains room message seqs that were acknowledged as live
	// steers or delivered via interrupt so they are never replayed until ReadSeq
	// advances past them.
	ConsumedSteerSeqs []int64 `json:"consumedSteerSeqs,omitempty"`
	// PendingWorkerQuestion is preserved for backward compatibility when reading
	// legacy single-question contexts; new turns write PendingWorkerQuestions.
	PendingWorkerQuestion *WorkerQuestion `json:"pendingWorkerQuestion,omitempty"`
	// PendingWorkerQuestions holds concurrent questions raised by parallel
	// workflow cursors awaiting owner mediation.
	PendingWorkerQuestions []WorkerQuestion `json:"pendingWorkerQuestions,omitempty"`
	// Backs counts how many times the task went back from each state.
	Backs            map[string]int            `json:"backs,omitempty"`
	ParkedState      string                    `json:"parkedState,omitempty"`
	ParkedReason     string                    `json:"parkedReason,omitempty"`
	ParkedWorkflowID string                    `json:"parkedWorkflowId,omitempty"`
	// DirectResumeSeq records the highest user room message seq already
	// consumed to trigger a direct-agent resume/retry so a single message
	// can never drive an infinite retry loop.
	DirectResumeSeq int64 `json:"directResumeSeq,omitempty"`
	// ProvisionGen increments on every workspace provision so each attempt
	// gets a unique StorageKey (<safeTaskID>-g<gen>).
	ProvisionGen int `json:"provisionGen,omitempty"`
	// PendingCleanups tracks provisioned or in-flight workspace allocations
	// that must be cleaned up idempotently on close or cross-machine move.
	PendingCleanups []PendingWorkspaceCleanup `json:"pendingCleanups,omitempty"`
	Status          string                    `json:"-"` // room status, stored in its own column
	StatusDetail    string                    `json:"-"`
	extra           map[string]json.RawMessage // unknown JSON fields preserved across round-trips
}

// PendingWorkspaceCleanup records a daemon-side workspace allocation (including
// one whose provision job failed, was canceled, or completed late) so cleanup
// remains idempotent and never leaks orphaned scratch/meta/secondary trees.
type PendingWorkspaceCleanup struct {
	StorageKey     string `json:"storageKey"`
	DaemonID       string `json:"daemonId"`
	UserID         string `json:"userId,omitempty"`
	Path           string `json:"path,omitempty"`
	Branch         string `json:"branch,omitempty"`
	Root           string `json:"root,omitempty"`
	URL            string `json:"url,omitempty"`
	ExecutionMode  string `json:"executionMode,omitempty"`
	ProvisionJobID string `json:"provisionJobId,omitempty"`
	CleanupJobID   string `json:"cleanupJobId,omitempty"`
}

// OwnerState is the owner's part of a task context. The owner is not a step
// of a run: events of the room wake it for one turn.
type OwnerState struct {
	// TransferPending keeps unfinished input visible to the sweep until
	// the destination owner reconciles, even without a workflow.
	TransferPending bool   `json:"transferPending,omitempty"`
	AgentID         string `json:"agentId,omitempty"`
	SessionID       string `json:"sessionId,omitempty"`
	WorkDir         string `json:"workDir,omitempty"` // the owner's own directory on its daemon
	JobID           string `json:"jobId,omitempty"`   // the running turn
	Token           string `json:"token,omitempty"`
	Replied         bool   `json:"replied,omitempty"` // the running turn delivered its reply
	// ReadSeq is the last room event that an owner turn received. PrevSeq is
	// the value before the running turn, to give the events again to a
	// second attempt.
	ReadSeq  int64                      `json:"readSeq,omitempty"`
	PrevSeq  int64                      `json:"prevSeq,omitempty"`
	Attempts int                        `json:"attempts,omitempty"` // attempts of the running turn
	Turns    int                        `json:"turns,omitempty"`    // all turns on this task
	extra    map[string]json.RawMessage // unknown JSON fields preserved across round-trips
	// Handled counts the takeovers for each problem. A problem that comes
	// back goes to the person.
	Handled map[string]int `json:"handled,omitempty"`
	// Ask is set while the owner waits for the person.
	Ask *OwnerAsk `json:"ask,omitempty"`

	// The turn keeps the grant and project it started with.
	ProjectID          string `json:"projectId,omitempty"`
	Generation         int64  `json:"generation,omitempty"`
	TransferGeneration int64  `json:"transferGeneration,omitempty"`
}

// StructuredQuestion is one structured decision prompt with optional choices.
type StructuredQuestion struct {
	ID          string   `json:"id"`
	Question    string   `json:"question"`
	Options     []string `json:"options,omitempty"`
	Recommended int      `json:"recommended"` // 0-based index, or -1 when unset
	Multi       bool     `json:"multi,omitempty"`
	Answer      []string `json:"answer,omitempty"`
	AnsweredBy  string   `json:"answeredBy,omitempty"`
	AnsweredAt  string   `json:"answeredAt,omitempty"`
}

// QuestionAnswer is one answer submitted by a person for a StructuredQuestion.
type QuestionAnswer struct {
	QuestionID string   `json:"questionId"`
	Values     []string `json:"values,omitempty"`
	FreeText   string   `json:"freeText,omitempty"`
}

// OwnerAsk is what the owner needs from the person.
type OwnerAsk struct {
	Failed      bool                       `json:"failed,omitempty"`
	Status      string                     `json:"status"` // waiting | escalate
	Text        string                     `json:"text"`
	State       string                     `json:"state"` // the task state when the owner asked
	Options     []string                   `json:"options,omitempty"`
	Recommended int                        `json:"recommended,omitempty"`
	Questions   []StructuredQuestion       `json:"questions,omitempty"`
	extra       map[string]json.RawMessage // unknown JSON fields preserved across round-trips
}

// Owner reply statuses.
const (
	OwnerHandled  = "handled"
	OwnerWaiting  = "waiting"
	OwnerEscalate = "escalate"
	OwnerQuiet    = "quiet"
)

// OwnerRole is the role name of the owner's jobs and messages.
const OwnerRole = "owner"

// Workspace is the working directory of a task context on one daemon.
type Workspace struct {
	Path          string                `json:"path"`
	Branch        string                `json:"branch,omitempty"`
	Base          string                `json:"base,omitempty"`
	Git           bool                  `json:"git,omitempty"`
	ProjectID     string                `json:"projectId,omitempty"`
	ExecutionMode string                `json:"executionMode,omitempty"`
	StorageKey    string                `json:"storageKey,omitempty"`
	ManifestPath  string                `json:"manifestPath,omitempty"`
	Resources     []ProvisionedResource `json:"resources,omitempty"`
}

// ProjectResourceSummary is prompt-safe metadata for a project resource.
// It intentionally omits any user-specific local directory path.
type ProjectResourceSummary struct {
	ID            string
	Kind          string // git_repo | local_directory
	Name          string
	RepoURL       string
	BaseBranch    string
	SparsePaths   []string
	ExecutionMode string // worktree | in_place
	IsPrimary     bool
}

// WorkspaceResource is a resolved project resource handed to a daemon.
type WorkspaceResource struct {
	ID            string   `json:"id"`
	Kind          string   `json:"kind"`
	Name          string   `json:"name"`
	RepoURL       string   `json:"repoUrl,omitempty"`
	BaseBranch    string   `json:"baseBranch,omitempty"`
	SparsePaths   []string `json:"sparsePaths,omitempty"`
	LocalPath     string   `json:"localPath,omitempty"`
	ExecutionMode string   `json:"executionMode,omitempty"`
	IsPrimary     bool     `json:"isPrimary,omitempty"`
}

// ProvisionedResource records the daemon-resolved directory for one resource.
type ProvisionedResource struct {
	ID            string   `json:"id"`
	Kind          string   `json:"kind"`
	Name          string   `json:"name"`
	Path          string   `json:"path"`
	RepoURL       string   `json:"repoUrl,omitempty"`
	BaseBranch    string   `json:"baseBranch,omitempty"`
	Branch        string   `json:"branch,omitempty"`
	SparsePaths   []string `json:"sparsePaths,omitempty"`
	ExecutionMode string   `json:"executionMode,omitempty"`
	IsPrimary     bool     `json:"isPrimary,omitempty"`
}

// RoleState is the agent session of one role in a task context.
type RoleState struct {
	AgentID    string `json:"agentId,omitempty"`
	SessionID  string `json:"sessionId,omitempty"`
	ProjectID  string `json:"projectId,omitempty"`
	StorageKey string `json:"storageKey,omitempty"`
	JobID      string `json:"jobId,omitempty"` // the role's last turn job
}

// Delivery is the latest result a role submitted under one name.
type Delivery struct {
	Body       string    `json:"body"`
	Verdict    string    `json:"verdict,omitempty"`
	Role       string    `json:"role,omitempty"`
	RunID      string    `json:"runId"`
	StepID     string    `json:"stepId"`
	Token      string    `json:"token"`
	Incomplete bool      `json:"incomplete,omitempty"`
	Problems   []string  `json:"problems,omitempty"`
	At         time.Time `json:"at"`
}

// Task is the engine's view of a task.
type Task struct {
	TransferGeneration int64

	ID          string
	Identifier  string
	Title       string
	Description string
	DoneMeans   string
	WaitingNote string
	Version     int64
	State       string // state name; empty for a task without a project
	Category    string
	Labels      []string
	Priority             int
	ProjectID            string
	ProjectKey           string
	ProjectName          string
	ProjectDescription   string
	ProjectResources     []ProjectResourceSummary
	ProjectPRMergePolicy string
	AssigneeAgentID      string
	DirectAgentArmed     bool
	CloseOnMerge         *bool
	ParentID             string
}

// Binding is one workflow that a project enables, at its current version.
type Binding struct {
	WorkflowID string
	VersionID  string
	Slug       string
	Def        *workflow.Definition
	RoleAgents map[string]string // role -> agent id
	Inputs     map[string]any
}

// Agent is what the engine needs to know about a bound agent.
type Agent struct {
	ID       string
	Name     string
	DaemonID string
	UserID   string // the owner of the agent and of its machine
	// Provider is the provider of the runtime of the agent: claude, codex…
	Provider string
	Online   bool
	Archived bool
}

// Skill is a text of instructions for a handler or the owner.
type Skill struct {
	ID      string
	Name    string
	Content string
}

// Settings are the owner settings of a project.
type Settings struct {
	OwnerGeneration int64
	OwnerAgentID    string
	// OwnerMayMerge lets the owner move a task out of a state it handles.
	OwnerMayMerge bool
	// OwnerSince is when the project got its owner. The owner does not see
	// older room events of a task that it never worked on.
	OwnerSince time.Time
}

// File is a file of a task.
type File struct {
	ID          string
	Name        string
	ContentType string
	Size        int64
}

// RoomEvent is a stored event of a room, as the owner reads it.
type RoomEvent struct {
	Seq     int64
	Type    string
	Payload map[string]any
	At      time.Time
	// Author is the name of the person who made the event, when a person
	// made it.
	Author string
}

// Repo is the repository of a project on one daemon.
type Repo struct {
	Root string
	// URL is the repository that the daemon clones when Root is empty.
	URL           string
	Base          string
	SparsePaths   []string
	ExecutionMode string // worktree | in_place
}

// JobKind is the kind of work a daemon executes.
type JobKind string

const (
	JobTurn      JobKind = "turn"
	JobExec      JobKind = "exec"
	JobWorkspace JobKind = "workspace"
)

// Job statuses, as the daemon protocol reports them.
const (
	JobQueued     = "queued"
	JobDispatched = "dispatched"
	JobRunning    = "running"
	JobCompleted  = "completed"
	JobFailed     = "failed"
	JobCancelled  = "cancelled"
)

// Job is the engine's view of a queued or finished job.
type Job struct {
	ID        string
	Kind      JobKind
	Status    string
	Output    string
	Error     string
	SessionID string
	WorkDir   string
}

// Active reports whether a daemon can still work on the job.
func (j *Job) Active() bool {
	return j.Status == JobQueued || j.Status == JobDispatched || j.Status == JobRunning
}

// JobSpec describes a job to queue.
type JobSpec struct {
	Kind     JobKind
	TaskID   string
	RunID    string
	StepID   string
	Role     string
	DaemonID string // every job of a task context goes to this daemon
	UserID   string // the user of the daemon, for a job without an agent
	AgentID  string // turn only

	Prompt         string // turn
	PriorSessionID string // turn
	Token          string // turn: authorizes the delivery

	WorkDir string            // turn, exec
	Env     map[string]string // turn, exec
	Script  string            // exec

	Workspace *WorkspaceOp // workspace
}

// WorkspaceOp is the payload of a workspace job.
type WorkspaceOp struct {
	Op            string              `json:"op"` // provision | cleanup
	Root          string              `json:"root,omitempty"`
	URL           string              `json:"url,omitempty"` // repository to clone without a Root
	Base          string              `json:"base,omitempty"`
	Branch        string              `json:"branch,omitempty"`
	Path          string              `json:"path,omitempty"`
	Name          string              `json:"name,omitempty"`       // display/branch identifier
	TaskID        string              `json:"taskId,omitempty"`     // immutable task ID for branch ownership
	StorageKey    string              `json:"storageKey,omitempty"` // globally unique immutable allocation key
	SparsePaths   []string            `json:"sparsePaths,omitempty"`
	ExecutionMode string              `json:"executionMode,omitempty"`
	Resources     []WorkspaceResource `json:"resources,omitempty"`
}

// JobRef locates the step that a turn token belongs to.
type JobRef struct {
	JobID     string
	TaskID    string
	ProjectID string // a turn of the bot of a project
	ChatID    string // a topic chat turn of a project bot
	RunID     string
	StepID    string
	Role      string
}

// Event is one entry of a room's timeline.
type Event struct {
	Type    string
	RunID   string
	Payload map[string]any
}

// Event types.
const (
	EventMessage      = "message"
	EventRunStarted   = "run_started"
	EventRunFinished  = "run_finished"
	EventTurnStarted  = "turn_started"
	EventTurnFinished = "turn_finished"
	EventDelivery     = "delivery"
	EventAttention    = "attention"
	EventResolved     = "resolved"
	EventStateChanged = "state_changed"
	EventInputAsked   = "input_requested"
	EventExec         = "exec"
	EventWorkspace    = "workspace"
	EventSubtask      = "subtask"    // a sub-task reached a terminal state
	EventAttachment   = "attachment" // a file was added to the task
	EventPullRequest  = "pull_request"
	EventWakeup             = "wakeup"              // a wakeup of the task fired
	EventQuiet              = "quiet"               // the owner had nothing to report to people
	EventMailStatus               = "mail_status"                 // passive cross-bot or role status note; never wakes
	EventExternalEscalation       = "external_escalation"         // passive human-only escalation (e.g., untrusted PR actor); never wakes owner
	EventWorkerQuestionNeedsInput = "worker_question_needs_input" // worker question escalated to a person when no owner mediates
	// EventFieldChanged records a change of one field of the task other than
	// its state: priority, assignee, labels, project, due date, estimate,
	// title, or the status of a task without a project.
	EventFieldChanged = "field_changed"
)

// Message is a text that a person wrote in the room.
type Message struct {
	Seq    int64
	Text   string
	By     string // user | owner
	UserID string // non-empty when written by an authenticated user
	// Author is the name of the person who wrote a message of a user.
	Author string
}

// Actor is who acts in a room: "user" for a person, with the id of that
// user, or "owner" or "agent" during a turn.
type Actor struct {
	By     string
	UserID string
}

// Person is the actor for a user.
func Person(userID string) Actor { return Actor{By: "user", UserID: userID} }

// Stamp adds the actor to the payload of an event.
func (a Actor) Stamp(payload map[string]any) map[string]any {
	if payload == nil {
		payload = map[string]any{}
	}
	if a.By != "" {
		payload["by"] = a.By
	}
	if a.UserID != "" {
		payload["userId"] = a.UserID
	}
	return payload
}

// WorkspaceCleanupRecord persists a daemon workspace cleanup intent
// independently of task_contexts and tasks so hard deletion or ErrNoAgent
// never loses cleanup retries.
type WorkspaceCleanupRecord struct {
	StorageKey    string
	TaskID        string
	TeamID        string
	Identifier    string
	ProjectID     string
	UserID        string
	DaemonID      string
	WorkspacePath string
	Branch        string
	RepoRoot      string
	RepoURL       string
	ExecutionMode string
	Resources     []WorkspaceResource
	CleanupJobID  string
}

// Tx is the port of the engine. An implementation runs every call of one
// engine operation in the same transaction.
type Tx interface {
	Task(ctx context.Context, taskID string) (*Task, error)
	// HasRoomMessage tells whether the room has the message of a person
	// with a client id.
	HasRoomMessage(ctx context.Context, taskID, userID, clientID string) (bool, error)
	Bindings(ctx context.Context, projectID string) ([]Binding, error)
	Binding(ctx context.Context, versionID, projectID string) (*Binding, error)

	Context(ctx context.Context, taskID string) (*Context, error)
	SaveContext(ctx context.Context, c *Context) error
	DeleteContext(ctx context.Context, taskID string) error

	ActiveRun(ctx context.Context, taskID string) (*Run, error)
	SaveRun(ctx context.Context, r *Run) error

	Job(ctx context.Context, jobID string) (*Job, error)
	JobByToken(ctx context.Context, token string) (*JobRef, error)
	Enqueue(ctx context.Context, spec JobSpec) (string, error)
	CancelJob(ctx context.Context, jobID string) error
	ExpireTurn(ctx context.Context, jobID string, now time.Time) (bool, error)

	Agent(ctx context.Context, agentID string) (*Agent, error)
	// MachineUser resolves the user who previously ran a job for taskID on
	// daemonID, for legacy contexts that predate Context.UserID.
	MachineUser(ctx context.Context, taskID, daemonID string) (string, error)
	// Repo returns the repository path of a project on the machine of a
	// user; else the repository URL of the project, which the daemon clones;
	// else nil.
	Repo(ctx context.Context, projectID, userID, daemonID string) (*Repo, error)
	// HasRepo tells if the project has a repository path on any machine.
	HasRepo(ctx context.Context, projectID string) (bool, error)
	// ProjectResourcesForDaemon returns all git_repo resources plus local_directory
	// resources strictly matching (projectID, userID, daemonID).
	ProjectResourcesForDaemon(ctx context.Context, projectID, userID, daemonID string) ([]WorkspaceResource, error)
	// AllProjectLocalPaths returns all configured local_directory paths of a
	// project so shared error redaction can scrub them before provision succeeds.
	AllProjectLocalPaths(ctx context.Context, projectID string) ([]string, error)
	// RecordWorkspaceCleanup durably records a pending workspace cleanup intent
	// outside task_contexts so it survives ErrNoAgent and hard task deletion.
	RecordWorkspaceCleanup(ctx context.Context, rec WorkspaceCleanupRecord) error
	// EnqueueOrReuseWorkspaceCleanup atomically reconciles a storage_key in
	// workspace_cleanups: returns completed=true if already cleaned, reuses an
	// existing active cleanup job ID if one is already queued/dispatched/running,
	// or enqueues at most one new cleanup job inside the current transaction.
	EnqueueOrReuseWorkspaceCleanup(ctx context.Context, rec WorkspaceCleanupRecord, stepID string) (jobID string, completed bool, err error)
	// SweepWorkspaceCleanups retries pending workspace_cleanups rows whose
	// cleanup job is missing, failed, or cancelled, and marks completed ones done.
	SweepWorkspaceCleanups(ctx context.Context) error

	// Skill finds a skill of the team of a task by id or slug.
	Skill(ctx context.Context, taskID, idOrSlug string) (*Skill, error)
	// Table returns the state table of a project in board order.
	Table(ctx context.Context, projectID string) ([]workflow.Row, error)
	Settings(ctx context.Context, projectID string) (*Settings, error)
	// Files returns the files of a task, oldest first.
	Files(ctx context.Context, taskID string) ([]File, error)
	// EventsAfter returns the room events of a task after seq, in order.
	EventsAfter(ctx context.Context, taskID string, seq int64) ([]RoomEvent, error)

	SetTaskState(ctx context.Context, taskID, state string) error
	AppendEvent(ctx context.Context, taskID string, ev Event) error
	MessageAfter(ctx context.Context, taskID string, seq int64) (*Message, error)
	MessagesAfter(ctx context.Context, taskID string, seq int64) ([]Message, error)

	// SweepTaskIDs lists the tasks that a periodic sweep must reconcile.
	SweepTaskIDs(ctx context.Context) ([]string, error)
}

// Store opens the transaction of one engine operation.
type Store interface {
	EngineTx(ctx context.Context, fn func(Tx) error) error
}
