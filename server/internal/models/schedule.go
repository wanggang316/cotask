package models

import "time"

// The modes of a schedule: what a run does.
const (
	// ScheduleCreateTask: each run creates a task in the project. The state
	// table of the project decides who works on it.
	ScheduleCreateTask = "create_task"
	// ScheduleRunOnly: each run gives an agent one turn without a task. Not
	// available yet.
	ScheduleRunOnly = "run_only"
)

// The status of a schedule.
const (
	ScheduleActive   = "active"
	SchedulePaused   = "paused"
	ScheduleArchived = "archived"
)

// The status of a run of a schedule.
const (
	RunPending   = "pending"   // the server is starting the run
	RunRunning   = "running"   // its task is not done or canceled yet
	RunCompleted = "completed" // its task is done
	RunCanceled  = "canceled"  // its task was canceled or deleted
	RunSkipped   = "skipped"   // the run did not start; Reason says why
	RunFailed    = "failed"    // the run could not start; Reason says why
)

// Schedule starts work in a project at the times of its triggers.
type Schedule struct {
	ID           string `json:"id"`
	TeamID       string `json:"teamId"`
	ProjectID    string `json:"projectId"`
	Name         string `json:"name"`
	Instructions string `json:"instructions"`
	// AgentID is the agent of a run_only schedule; nil means the bot of the
	// project.
	AgentID *string `json:"agentId"`
	Mode    string  `json:"mode"`
	// InitialStateID is the state of a created task; nil means the first
	// todo state of the project.
	InitialStateID *string `json:"initialStateId"`
	// TitleTemplate makes the title of a created task. It can use {{name}},
	// {{date}} and {{time}}, in the time zone of the trigger.
	TitleTemplate string `json:"titleTemplate"`
	// PrecheckCmd is an optional gate (builtin:* or shell command) skipped on manual runs.
	PrecheckCmd           string `json:"precheckCmd"`
	PrecheckTimeoutSec    int    `json:"precheckTimeoutSec"`
	PrecheckAgentID       string `json:"-"`
	PrecheckRuntimeID     string `json:"-"`
	PrecheckDaemonID      string `json:"-"`
	PrecheckOwnerID       string `json:"-"`
	PrecheckRepo          string `json:"-"`
	PrecheckWorkdirPolicy string `json:"-"`
	RunsIn                string `json:"runsIn"`    // channel | new
	ResultsTo             string `json:"resultsTo"` // channel | quiet
	Revision              int    `json:"revision"`
	Status                string `json:"status"`
	// PausedReason says why the server paused the schedule; empty when a
	// person paused it.
	PausedReason  string            `json:"pausedReason"`
	FailureStreak int               `json:"failureStreak"`
	CreatedBy     *string           `json:"createdBy"`
	LastRunAt     *time.Time        `json:"lastRunAt"`
	CreatedAt     time.Time         `json:"createdAt"`
	UpdatedAt     time.Time         `json:"updatedAt"`
	Triggers      []ScheduleTrigger `json:"triggers"`
	// NextRunAt is the earliest next run of the enabled triggers of an active
	// schedule.
	NextRunAt *time.Time   `json:"nextRunAt"`
	LastRun   *ScheduleRun `json:"lastRun"`
}

// ScheduleTrigger is a cron expression in an IANA time zone.
type ScheduleTrigger struct {
	ID          string     `json:"id"`
	Kind        string     `json:"kind"` // cron
	Cron        string     `json:"cron"`
	Timezone    string     `json:"timezone"`
	Enabled     bool       `json:"enabled"`
	NextRunAt   *time.Time `json:"nextRunAt"`
	LastFiredAt *time.Time `json:"lastFiredAt"`
}

// ScheduleRun is one run of a schedule.
type ScheduleRun struct {
	ID         string     `json:"id"`
	ScheduleID string     `json:"scheduleId"`
	TriggerID  *string    `json:"triggerId"`
	Source     string     `json:"source"` // schedule | manual
	PlannedAt  *time.Time `json:"plannedAt"`
	Status     string     `json:"status"`
	TaskID     *string    `json:"taskId"`
	// TaskIdentifier is the identifier of the task, e.g. ENG-12.
	TaskIdentifier string     `json:"taskIdentifier"`
	Reason         string     `json:"reason"`
	StartedBy        *string    `json:"startedBy"`
	ExpectedRevision int        `json:"-"`
	RequiresPrecheck bool       `json:"-"`
	PrecheckJobID    *string    `json:"-"`
	PrecheckDeadline *time.Time `json:"-"`
	PrecheckSnapshot string     `json:"-"`
	CreatedAt        time.Time  `json:"createdAt"`
	CompletedAt      *time.Time `json:"completedAt"`
}
