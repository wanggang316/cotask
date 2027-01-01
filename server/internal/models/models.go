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

	PRMergePolicyDone      = "done"
	PRMergePolicyWakeOwner = "wake_owner"
	PRMergePolicyNone      = "none"
)

func ValidPRMergePolicy(policy string) bool {
	return policy == PRMergePolicyDone || policy == PRMergePolicyWakeOwner || policy == PRMergePolicyNone
}

// EffectivePRMergePolicy resolves the effective pull request merge policy from
// the project's pr_merge_policy (default "done" when project-less or unset)
// and the task's optional close_on_merge override.
func EffectivePRMergePolicy(projectPolicy string, hasProject bool, closeOnMerge *bool) string {
	base := PRMergePolicyDone
	if hasProject && ValidPRMergePolicy(projectPolicy) {
		base = projectPolicy
	}
	if closeOnMerge != nil {
		if *closeOnMerge {
			return PRMergePolicyDone
		}
		if base == PRMergePolicyWakeOwner {
			return PRMergePolicyWakeOwner
		}
		return PRMergePolicyNone
	}
	return base
}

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
	// PRMergePolicy controls what happens when a pull request of a task merges:
	// done (default), wake_owner, or none.
	PRMergePolicy string `json:"prMergePolicy"`
	// CreatedBy is the user who created the project.
	CreatedBy *string   `json:"createdBy"`
	Position  float64   `json:"position"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	// LastActivityAt is the latest of UpdatedAt, of the update of one of the
	// tasks of the project and of an event of its channel. Read only.
	LastActivityAt time.Time `json:"lastActivityAt"`
	// BotStatus is what the bot of the project does: idle, working,
	// needs_input or error. Empty when the project has no bot. Read only.
	BotStatus string `json:"botStatus,omitempty"`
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
	Version     int64      `json:"version"`
	DoneMeans   string     `json:"doneMeans"`
	WaitingNote string     `json:"waitingNote"`
	WaitingSince *time.Time `json:"waitingSince,omitempty"`
	CloseReason string     `json:"closeReason,omitempty"`
	Status      TaskStatus `json:"status"` // category of the state
	StateID     *string    `json:"stateId"`
	State       string     `json:"state"` // state name; empty without a project
	RoomStatus  string     `json:"roomStatus"`
	RoomDetail  string     `json:"roomDetail"`
	Priority    Priority   `json:"priority"`
	ProjectID       *string `json:"projectId"`
	ParentID        *string `json:"parentId"`
	AssigneeID       *string `json:"assigneeId"`
	AssigneeAgentID  *string `json:"assigneeAgentId"`
	DirectAgentArmed bool    `json:"-"`
	CloseOnMerge     *bool   `json:"closeOnMerge"`
	CreatedBy       *string `json:"createdBy"`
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

// NotificationActor is who made the activity of a notification: a person, an
// agent, or the system (a workflow, GitHub).
type NotificationActor struct {
	Kind      string `json:"kind"` // user | agent | system
	ID        string `json:"id"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatarUrl,omitempty"`
	// Provider is the provider of the runtime of an agent.
	Provider string `json:"provider,omitempty"`
}

// NotificationTask is the task of a notification, as a row of the inbox
// shows it.
type NotificationTask struct {
	ID         string     `json:"id"`
	Identifier string     `json:"identifier"`
	Title      string     `json:"title"`
	Status     TaskStatus `json:"status"`
	State      string     `json:"state"`
	Priority   Priority   `json:"priority"`
	ProjectID  *string    `json:"projectId"`
	// RoomStatus is the status of the agents of the task: idle, working,
	// needs_input, error or done. The inbox groups its rows by it.
	RoomStatus string `json:"roomStatus"`
}

// Notification is one row of the inbox of a person: the latest activity of a
// task that the person follows.
type Notification struct {
	ID     string            `json:"id"`
	TaskID string            `json:"taskId"`
	Type   string            `json:"type"`
	Actor  NotificationActor `json:"actor"`
	// Text is the text of the activity: a message, the reason of a wait, the
	// new state, the pull request.
	Text string           `json:"text"`
	Task NotificationTask `json:"task"`
	// CreatedAt is the time of the activity; SortAt the time the row shows at,
	// later than CreatedAt after a snooze.
	CreatedAt    time.Time  `json:"createdAt"`
	SortAt       time.Time  `json:"sortAt"`
	SnoozedUntil *time.Time `json:"snoozedUntil"`
	ReadAt       *time.Time `json:"readAt"`
}

// StructuredQuestion is one decision question with optional quick-reply choices
// asked by a project bot or task owner.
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

// QuestionAnswer records a person's answer to one structured question.
type QuestionAnswer struct {
	QuestionID string   `json:"questionId"`
	Values     []string `json:"values,omitempty"`
	FreeText   string   `json:"freeText,omitempty"`
}
