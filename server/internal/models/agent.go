package models

import (
	"encoding/json"
	"time"
)

// Runtime is a local agent backend (e.g. claude, codex) registered by the
// daemon running on a user's machine. Presence is derived from LastSeenAt.
type Runtime struct {
	ID       string `json:"id"`
	DaemonID string `json:"daemonId"`
	// Name is the name of the machine: the name that a person gave it, or
	// else DeviceName.
	Name string `json:"name"`
	// DeviceName is the name that the daemon reports for its machine.
	DeviceName string `json:"deviceName"`
	// DeviceKind is the kind of the machine that the daemon reports:
	// macbook | mac-mini | imac | mac-studio | mac-pro | mac | laptop | pc |
	// server, or empty when it is not known.
	DeviceKind string `json:"deviceKind"`
	// DeviceOS is macos | linux | windows, or empty.
	DeviceOS string `json:"deviceOs"`
	Provider string `json:"provider"` // claude | codex | cursor | opencode
	Version  string `json:"version"`
	Status   string `json:"status"` // online | offline
	// Connected: the machine has a token from a connect command, which a
	// person can revoke.
	Connected  bool       `json:"connected"`
	LastSeenAt *time.Time `json:"lastSeenAt"`
	CreatedAt  time.Time  `json:"createdAt"`
	UpdatedAt  time.Time  `json:"updatedAt"`
}

// The visibility of an agent decides who can bind it to the work of a team.
const (
	// AgentPrivate: only the owner of the agent binds it.
	AgentPrivate = "private"
	// AgentTeam: the owners and admins of the team bind it too.
	AgentTeam = "team"
)

// Agent is a configured persona bound to a runtime. It belongs to a user (its
// owner, whose machine runs it) in one team.
type Agent struct {
	ID         string `json:"id"`
	TeamID     string `json:"teamId"`
	OwnerID    string `json:"ownerId"`
	Visibility string `json:"visibility"` // private | team
	// CanBind tells the user of the request if the user may bind the agent
	// to the work of the team.
	CanBind            bool      `json:"canBind"`
	RuntimeID          string    `json:"runtimeId"`
	Name               string    `json:"name"`
	Description        string    `json:"description"`
	Instructions       string    `json:"instructions"`
	Model              string    `json:"model"`
	ThinkingLevel      string    `json:"thinkingLevel"`
	CustomArgs         []string  `json:"customArgs"`
	MaxConcurrentTasks int       `json:"maxConcurrentTasks"`
	CreatedAt          time.Time `json:"createdAt"`
	UpdatedAt          time.Time `json:"updatedAt"`
	// ArchivedAt is set for an agent that no longer takes work. Its jobs and
	// its configuration stay.
	ArchivedAt *time.Time `json:"archivedAt"`
	// EnvKeys are the names of the agent's environment variables. The values
	// are only on the env endpoint.
	EnvKeys []string `json:"envKeys"`
	// Joined from the runtime for convenience.
	Provider      string `json:"provider"`
	RuntimeStatus string `json:"runtimeStatus"` // online | offline
	RuntimeName   string `json:"runtimeName"`
	DaemonID      string `json:"daemonId"`
	// MachineKind and MachineOS are the DeviceKind and DeviceOS of the runtime.
	MachineKind string `json:"machineKind"`
	MachineOS   string `json:"machineOs"`
	// Derived from the job queue.
	Status       string `json:"status"` // archived | offline | working | idle
	RunningTasks int    `json:"runningTasks"`
	QueuedTasks  int    `json:"queuedTasks"`
}

// AgentJob is one job of an agent, for its activity list.
type AgentJob struct {
	ID             string     `json:"id"`
	Kind           string     `json:"kind"`
	Status         string     `json:"status"`
	Role           string     `json:"role"`
	TaskID         *string    `json:"taskId"`         // the task whose room it belongs to
	TaskIdentifier string     `json:"taskIdentifier"` // e.g. ENG-12
	TaskTitle      string     `json:"taskTitle"`
	Team           *JobTeam   `json:"team"` // the team of the task; nil for a chat
	ChatSessionID  *string    `json:"chatSessionId"`
	FailureReason  string     `json:"failureReason"`
	InputTokens    int        `json:"inputTokens"`
	OutputTokens   int        `json:"outputTokens"`
	CreatedAt      time.Time  `json:"createdAt"`
	StartedAt      *time.Time `json:"startedAt"`
	CompletedAt    *time.Time `json:"completedAt"`
}

// JobTeam names the team of the task of a job, for a link to its room.
type JobTeam struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
}

// AgentUsage sums the work of an agent over a period.
type AgentUsage struct {
	Days             int `json:"days"`
	Turns            int `json:"turns"`
	Completed        int `json:"completed"`
	Failed           int `json:"failed"`
	InputTokens      int `json:"inputTokens"`
	OutputTokens     int `json:"outputTokens"`
	CacheReadTokens  int `json:"cacheReadTokens"`
	CacheWriteTokens int `json:"cacheWriteTokens"`
}

// AgentTask is a unit of work for an agent runtime (one chat turn).
type AgentTask struct {
	ID             string     `json:"id"`
	AgentID        string     `json:"agentId"`
	RuntimeID      string     `json:"runtimeId"`
	ChatSessionID  *string    `json:"chatSessionId"`
	Status         string     `json:"status"` // queued|dispatched|running|completed|failed|cancelled
	Prompt         string     `json:"prompt"`
	PriorSessionID *string    `json:"priorSessionId"`
	WorkDir        *string    `json:"workDir"`
	Output         string     `json:"output"`
	Error          string     `json:"error"`
	FailureReason  string     `json:"failureReason"`
	CreatedAt      time.Time  `json:"createdAt"`
	CompletedAt    *time.Time `json:"completedAt"`
}

// TaskMessage is one entry in an agent's streamed execution timeline.
type TaskMessage struct {
	TaskID    string          `json:"taskId"`
	Seq       int             `json:"seq"`
	Type      string          `json:"type"` // text|thinking|tool_use|tool_result|error
	Tool      string          `json:"tool"`
	Content   string          `json:"content"`
	Input     json.RawMessage `json:"input,omitempty"`
	Output    string          `json:"output"`
	CreatedAt time.Time       `json:"createdAt"`
}

// TaskUsage records token consumption for a task.
type TaskUsage struct {
	Provider         string `json:"provider"`
	Model            string `json:"model"`
	InputTokens      int    `json:"inputTokens"`
	OutputTokens     int    `json:"outputTokens"`
	CacheReadTokens  int    `json:"cacheReadTokens"`
	CacheWriteTokens int    `json:"cacheWriteTokens"`
}

// ── Daemon protocol (shared by the server handlers and the CLI daemon) ──────

// RegisterRequest is sent by the daemon on startup to register its runtimes.
type RegisterRequest struct {
	DaemonID   string            `json:"daemonId"`
	DeviceName string            `json:"deviceName"`
	DeviceKind string            `json:"deviceKind,omitempty"`
	DeviceOS   string            `json:"deviceOs,omitempty"`
	CLIVersion string            `json:"cliVersion"`
	Runtimes   []RuntimeRegister `json:"runtimes"`
}

type RuntimeRegister struct {
	Provider string `json:"provider"`
	Version  string `json:"version"`
	Name     string `json:"name"`
}

type RegisterResponse struct {
	Runtimes []Runtime `json:"runtimes"`
}

// HeartbeatRequest keeps a daemon's runtimes marked online.
type HeartbeatRequest struct {
	RuntimeIDs []string `json:"runtimeIds"`
}

type HeartbeatResponse struct {
	Status       string   `json:"status"`
	GoneRuntimes []string `json:"goneRuntimes"`
}

// ClaimResponse returns the next queued task for a runtime, or nil.
type ClaimResponse struct {
	Task *ClaimedTask `json:"task"`
}

// ClaimedTask is the fully-resolved work item handed to the daemon.
type ClaimedTask struct {
	ID             string   `json:"id"`
	AgentID        string   `json:"agentId"`
	Provider       string   `json:"provider"`
	Prompt         string   `json:"prompt"`
	Instructions   string   `json:"instructions"`
	Model          string   `json:"model"`
	ThinkingLevel  string   `json:"thinkingLevel"`
	CustomArgs     []string `json:"customArgs"`
	PriorSessionID string   `json:"priorSessionId"`
	WorkDir        string   `json:"workDir"`

	// Kind is turn (default), exec or workspace. A job of a run carries the
	// environment for its process; exec adds a script, workspace an operation.
	Kind       string            `json:"kind"`
	Role       string            `json:"role,omitempty"`
	Env        map[string]string `json:"env,omitempty"`
	Script     string            `json:"script,omitempty"`
	TimeoutSec int               `json:"timeoutSec,omitempty"`
	DeadlineAt string            `json:"deadlineAt,omitempty"`
	IsPrecheck bool              `json:"isPrecheck,omitempty"`
	Scratch    bool              `json:"scratch,omitempty"`
	ReadOnly         bool                `json:"readOnly,omitempty"`
	ScanMode         string              `json:"scanMode,omitempty"`
	Workspace        *WorkspaceOp        `json:"workspace,omitempty"`
	ProjectResources []WorkspaceResource `json:"projectResources,omitempty"`

	// AcceptsInput is set for a turn that takes new messages of people
	// while it runs. The daemon reads them from the input endpoint of the
	// task.
	AcceptsInput bool `json:"acceptsInput,omitempty"`
}

// WorkspaceResource is a resolved project resource delivered to the daemon
// for workspace provisioning or task execution.
type WorkspaceResource struct {
	ID            string   `json:"id"`
	Kind          string   `json:"kind"` // git_repo | local_directory
	Name          string   `json:"name"`
	RepoURL       string   `json:"repoUrl,omitempty"`
	BaseBranch    string   `json:"baseBranch,omitempty"`
	SparsePaths   []string `json:"sparsePaths,omitempty"`
	LocalPath     string   `json:"localPath,omitempty"`
	ExecutionMode string   `json:"executionMode,omitempty"` // worktree | in_place
	IsPrimary     bool     `json:"isPrimary,omitempty"`
}

// TurnInput is a message of a person for a turn that runs. Text is the
// message as the agent reads it.
type TurnInput struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// TurnInputsResponse lists the inputs that the running turn did not accept
// yet.
type TurnInputsResponse struct {
	Inputs []TurnInput `json:"inputs"`
}

// TurnInputAck names the inputs that the agent accepted.
type TurnInputAck struct {
	IDs []string `json:"ids"`
}

// WorkspaceOp asks the daemon to prepare or remove the working directory of
// a task.
type WorkspaceOp struct {
	Op   string `json:"op"` // provision | cleanup
	Root string `json:"root,omitempty"`
	// URL is the repository to clone when the machine has no Root of it.
	URL           string              `json:"url,omitempty"`
	Base          string              `json:"base,omitempty"`
	Branch        string              `json:"branch,omitempty"`
	Path          string              `json:"path,omitempty"`
	Name          string              `json:"name,omitempty"`
	TaskID        string              `json:"taskId,omitempty"`
	StorageKey    string              `json:"storageKey,omitempty"`
	SparsePaths   []string            `json:"sparsePaths,omitempty"`
	ExecutionMode string              `json:"executionMode,omitempty"` // worktree | in_place
	Resources     []WorkspaceResource `json:"resources,omitempty"`
}

// TaskMessageBatch is a flush of streamed timeline entries.
type TaskMessageBatch struct {
	Messages []TaskMessageInput `json:"messages"`
}

type TaskMessageInput struct {
	Seq     int             `json:"seq"`
	Type    string          `json:"type"`
	Tool    string          `json:"tool"`
	Content string          `json:"content"`
	Input   json.RawMessage `json:"input,omitempty"`
	Output  string          `json:"output"`
}

// SessionRequest pins the agent runtime resume pointer onto the task's session.
type SessionRequest struct {
	SessionID string `json:"sessionId"`
	WorkDir   string `json:"workDir"`
}

// CompleteRequest finalizes a task with the agent's output.
type CompleteRequest struct {
	Output    string      `json:"output"`
	SessionID string      `json:"sessionId"`
	WorkDir   string      `json:"workDir"`
	Usage     []TaskUsage `json:"usage"`
}

// FailRequest finalizes a task with an error.
type FailRequest struct {
	Error         string `json:"error"`
	FailureReason string `json:"failureReason"`
	SessionID     string `json:"sessionId"`
	WorkDir       string `json:"workDir"`
}

// StatusResponse reports a task's current status for cancel polling.
type StatusResponse struct {
	Status string `json:"status"`
}
