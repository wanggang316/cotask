// Package models defines the cotask domain types shared across the store,
// HTTP handlers and CLI. JSON tags mirror the public API contract that the
// web, iOS and CLI clients depend on.
package models

import "time"

// TaskStatus is the Linear-style workflow state of a task.
type TaskStatus string

const (
	StatusBacklog    TaskStatus = "backlog"
	StatusTodo       TaskStatus = "todo"
	StatusInProgress TaskStatus = "in_progress"
	StatusDone       TaskStatus = "done"
	StatusCanceled   TaskStatus = "canceled"
)

// ValidStatuses is the canonical ordered list of workflow states.
var ValidStatuses = []TaskStatus{StatusBacklog, StatusTodo, StatusInProgress, StatusDone, StatusCanceled}

func (s TaskStatus) Valid() bool {
	for _, v := range ValidStatuses {
		if v == s {
			return true
		}
	}
	return false
}

// Done reports whether the status is a terminal completed-ish state.
func (s TaskStatus) Terminal() bool { return s == StatusDone || s == StatusCanceled }

// Priority follows Linear's 0..4 scale (none, low, medium, high, urgent).
type Priority int

const (
	PriorityNone Priority = iota
	PriorityLow
	PriorityMedium
	PriorityHigh
	PriorityUrgent
)

func (p Priority) Valid() bool { return p >= PriorityNone && p <= PriorityUrgent }

// ProjectStatus is the lifecycle state of a project.
type ProjectStatus string

const (
	ProjectActive   ProjectStatus = "active"
	ProjectArchived ProjectStatus = "archived"
)

type User struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Name      string    `json:"name"`
	AvatarURL string    `json:"avatarUrl,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type Project struct {
	ID          string        `json:"id"`
	TeamID      string        `json:"teamId"`
	Key         string        `json:"key"`
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Color       string        `json:"color"`
	Icon        string        `json:"icon"`
	Status      ProjectStatus `json:"status"`
	TaskCounter int           `json:"taskCounter"`
	// OwnerAgentID is the agent that owns the tasks of the project.
	OwnerAgentID *string `json:"ownerAgentId"`
	// OwnerMayMerge lets the owner move a task out of a state it handles.
	OwnerMayMerge bool `json:"ownerMayMerge"`
	// BotAgentID is the agent that is the bot of the project.
	BotAgentID *string `json:"botAgentId"`
	// RepoURL is the git repository of the project, for example
	// https://github.com/owner/name. A machine without a path of its own for
	// the repository clones it. Empty: no repository by URL.
	RepoURL string `json:"repoUrl"`
	// RepoBranch is the base branch of RepoURL; empty is the default branch.
	RepoBranch string `json:"repoBranch"`
	// CreatedBy is the user who created the project.
	CreatedBy *string   `json:"createdBy"`
	Position  float64   `json:"position"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// LastActivityAt is the latest of UpdatedAt, of the update of one of the
	// tasks of the project and of an event of its channel. Read only.
	LastActivityAt time.Time `json:"lastActivityAt"`
}

type Label struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Color     string    `json:"color"`
	CreatedAt time.Time `json:"createdAt"`
}

type Task struct {
	ID          string     `json:"id"`
	TeamID      string     `json:"teamId"`
	Number      int        `json:"number"`
	Identifier  string     `json:"identifier"`
	Title       string     `json:"title"`
	Description string     `json:"description"`
	Status      TaskStatus `json:"status"` // category of the state
	StateID     *string    `json:"stateId"`
	State       string     `json:"state"` // state name; empty without a project
	RoomStatus  string     `json:"roomStatus"`
	RoomDetail  string     `json:"roomDetail"`
	Priority    Priority   `json:"priority"`
	ProjectID   *string    `json:"projectId"`
	ParentID    *string    `json:"parentId"`
	AssigneeID  *string    `json:"assigneeId"`
	CreatedBy   *string    `json:"createdBy"`
	Estimate    *int       `json:"estimate"`
	DueDate     *string    `json:"dueDate"`
	Position    float64    `json:"position"`
	Labels      []Label    `json:"labels"`
	// PullRequests are the pull requests of the task, newest first.
	PullRequests []PullRequest `json:"pullRequests"`
	CreatedAt    time.Time     `json:"createdAt"`
	UpdatedAt    time.Time     `json:"updatedAt"`
	CompletedAt  *time.Time    `json:"completedAt"`
}
