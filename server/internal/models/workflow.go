package models

import (
	"encoding/json"
	"time"
)

// ProjectState is one state of a project's board. Its category is one of the
// five TaskStatus values.
type ProjectState struct {
	ID        string     `json:"id"`
	ProjectID string     `json:"projectId"`
	Name      string     `json:"name"`
	Category  TaskStatus `json:"category"`
	Position  float64    `json:"position"`
	CreatedAt time.Time  `json:"createdAt"`
}

// Workflow is a library entry at its current version.
type Workflow struct {
	ID          string          `json:"id"`
	Slug        string          `json:"slug"`
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Version     int             `json:"version"`
	VersionID   string          `json:"versionId"`
	Definition  json.RawMessage `json:"definition"`
	CreatedAt   time.Time       `json:"createdAt"`
	UpdatedAt   time.Time       `json:"updatedAt"`
}

// ProjectWorkflow is a workflow that a project enables, with the project's
// role bindings and input values.
type ProjectWorkflow struct {
	ProjectID  string            `json:"projectId"`
	WorkflowID string            `json:"workflowId"`
	Slug       string            `json:"slug"`
	Name       string            `json:"name"`
	Position   float64           `json:"position"`
	RoleAgents map[string]string `json:"roleAgents"`
	Inputs     map[string]any    `json:"inputs"`
}

// ProjectRepo is the repository of a project on the machine of one daemon.
type ProjectRepo struct {
	ProjectID  string `json:"projectId"`
	DaemonID   string `json:"daemonId"`
	Root       string `json:"root"`
	BaseBranch string `json:"baseBranch"`
}

// RoomEvent is one entry of a room's timeline.
type RoomEvent struct {
	TaskID    string          `json:"taskId"`
	Seq       int64           `json:"seq"`
	Type      string          `json:"type"`
	RunID     *string         `json:"runId"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt time.Time       `json:"createdAt"`
}

// RoomRun is the active run of a room, as a client needs it.
type RoomRun struct {
	ID        string    `json:"id"`
	Workflow  string    `json:"workflow"`
	Status    string    `json:"status"`
	StepID    string    `json:"stepId"`
	WaitKind  string    `json:"waitKind"`
	Role      string    `json:"role"`
	JobID     string    `json:"jobId"`
	Attention *RoomAttn `json:"attention"`
	StartedAt time.Time `json:"startedAt"`
	// Waiting says why the job that the run waits for has not started, when
	// it is still in the queue: the machine is offline, or the agent is at
	// its limit. Empty when the job runs.
	Waiting string `json:"waiting"`
}

// RoomAttn tells a person why the run waits and which actions apply.
type RoomAttn struct {
	Kind     string   `json:"kind"`
	Reason   string   `json:"reason"`
	StepID   string   `json:"stepId"`
	Actions  []string `json:"actions"`
	Verdicts []string `json:"verdicts"`
}

// RoomRole is one role of the room's workflows with its bound agent.
type RoomRole struct {
	Role      string `json:"role"`
	AgentID   string `json:"agentId"`
	AgentName string `json:"agentName"`
}

// Room is the state of one task's room without its timeline.
type Room struct {
	TaskID    string     `json:"taskId"`
	Status    string     `json:"status"`
	Detail    string     `json:"detail"`
	Parked    string     `json:"parked"` // "", cancelled, failed, finished
	Run       *RoomRun   `json:"run"`
	Roles     []RoomRole `json:"roles"`
	Workspace *struct {
		Path   string `json:"path"`
		Branch string `json:"branch"`
		Base   string `json:"base"`
	} `json:"workspace"`
	LastSeq int64 `json:"lastSeq"`
}
