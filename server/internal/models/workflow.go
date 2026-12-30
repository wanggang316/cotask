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
	// The line of the state in the state table.
	Handler     string  `json:"handler"` // "" | agent | owner
	AgentID     *string `json:"agentId"`
	SkillID     *string `json:"skillId"`
	NextStateID *string `json:"nextStateId"`
	BackStateID *string `json:"backStateId"`
}

// PullRequest is a pull request that belongs to a task.
type PullRequest struct {
	ID        string `json:"id"`
	TaskID    string `json:"taskId"`
	Repo      string `json:"repo"`
	Number    int    `json:"number"`
	URL       string `json:"url"`
	Title     string `json:"title"`
	State     string `json:"state"` // open | closed | merged
	Draft     bool   `json:"draft"`
	HeadRef   string `json:"headRef"`
	BaseRef   string `json:"baseRef"`
	HeadSHA   string `json:"headSha"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	// Checks is the result of the checks of the head commit: "", pending,
	// success or failure. FailedChecks names the checks that failed.
	Checks       string   `json:"checks"`
	FailedChecks []string `json:"failedChecks"`
	// Live is true when a webhook keeps the state current.
	Live      bool      `json:"live"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Attachment is a file of a task, or of the channel of a project (TaskID
// is empty then).
type Attachment struct {
	ID          string    `json:"id"`
	TaskID      string    `json:"taskId"`
	ProjectID   string    `json:"projectId,omitempty"`
	Name        string    `json:"name"`
	ContentType string    `json:"contentType"`
	Size        int64     `json:"size"`
	CreatedBy   string    `json:"createdBy"` // user | owner | agent
	CreatedAt   time.Time `json:"createdAt"`
	// StorageKey is where the content is. It never leaves the server.
	StorageKey string `json:"-"`
}

// Skill is a text of instructions that a handler or the owner follows.
type Skill struct {
	ID          string    `json:"id"`
	Slug        string    `json:"slug"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Content     string    `json:"content"`
	Builtin     bool      `json:"builtin"`
	CreatedBy   *string   `json:"createdBy"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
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

// ProjectRepo is the repository of a project on one machine. A machine is a
// daemon id of one user: two users can send the same daemon id.
type ProjectRepo struct {
	ProjectID  string `json:"projectId"`
	UserID     string `json:"userId"`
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
	// Author is the person who made the event; nil for an event of an agent,
	// of the workflow or of an integration.
	Author *Author `json:"author,omitempty"`
}

// Author is a person who made a room event. Name is the email of a user
// without a name. A client draws the avatar from the id and the name.
type Author struct {
	ID   string `json:"id"`
	Name string `json:"name"`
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
	// AgentProvider is the provider of the agent, for its brand mark.
	AgentProvider string `json:"agentProvider"`
	// Label is what the role does, for a role of the state table: the names
	// of the skills of its states, or "Owner".
	Label string `json:"label"`
}

// RoomOwner is the owner of the task of a room.
type RoomOwner struct {
	AgentID   string `json:"agentId"`
	AgentName string `json:"agentName"`
	Working   bool   `json:"working"`
	JobID     string `json:"jobId"`
	// Ask is set while the owner waits for the person.
	Ask *RoomOwnerAsk `json:"ask"`
}

// RoomOwnerAsk is what the owner needs from the person.
type RoomOwnerAsk struct {
	Status      string               `json:"status"` // waiting | escalate
	Text        string               `json:"text"`
	Options     []string             `json:"options,omitempty"`
	Recommended int                  `json:"recommended,omitempty"`
	Questions   []StructuredQuestion `json:"questions,omitempty"`
}

// RoomWorkerQuestion is a pending question raised by a workflow handler.
type RoomWorkerQuestion struct {
	ID       string    `json:"id"`
	Role     string    `json:"role"`
	StepID   string    `json:"stepId"`
	Question string    `json:"question"`
	AskedAt  time.Time `json:"askedAt"`
}

// Room is the state of one task's room without its timeline.
type Room struct {
	TaskID                 string               `json:"taskId"`
	Status                 string               `json:"status"`
	Detail                 string               `json:"detail"`
	Parked                 string               `json:"parked"` // "", cancelled, failed, finished
	Run                    *RoomRun             `json:"run"`
	Roles                  []RoomRole           `json:"roles"`
	Owner                  *RoomOwner           `json:"owner"`
	PendingWorkerQuestions []RoomWorkerQuestion `json:"pendingWorkerQuestions,omitempty"`
	HygieneWarnings        []string             `json:"hygieneWarnings,omitempty"`
	Workspace              *struct {
		Path   string `json:"path"`
		Branch string `json:"branch"`
		Base   string `json:"base"`
	} `json:"workspace"`
	LastSeq int64 `json:"lastSeq"`
}

// GitHubInstallation is one installation of the GitHub App of this server on
// an account of GitHub.
type GitHubInstallation struct {
	ID          int64  `json:"id"`
	Account     string `json:"account"`
	AccountType string `json:"accountType"` // User | Organization
	AvatarURL   string `json:"avatarUrl"`
	// AllRepos is true when the App has access to all repositories of the
	// account. Repos are the repositories that the server knows.
	AllRepos  bool      `json:"allRepos"`
	Suspended bool      `json:"suspended"`
	Repos     []string  `json:"repos"`
	ManageURL string    `json:"manageUrl"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}
