package models

import "time"

const (
	WaitKindEvent   = "event"
	WaitKindWatchPR = "watch_pr"

	WaitStatusActive   = "active"
	WaitStatusFired    = "fired"
	WaitStatusExpired  = "expired"
	WaitStatusCanceled = "canceled"
)

// EventWait is an event-driven trigger (one-shot wait or bounded watch-pr loop)
// that wakes a task owner or project bot when a matching event or deadline occurs.
type EventWait struct {
	ID               string            `json:"id"`
	ProjectID        string            `json:"projectId"`
	TaskID           *string           `json:"taskId,omitempty"`
	Kind             string            `json:"kind"` // event | watch_pr
	EventPattern     string            `json:"eventPattern"`
	Filter           map[string]string `json:"filter,omitempty"`
	Instruction      string            `json:"instruction"`
	DeadlineAt       *time.Time        `json:"deadlineAt,omitempty"`
	Status           string            `json:"status"` // active | fired | expired | canceled
	MaxAttempts      int               `json:"maxAttempts"`
	AttemptCount     int               `json:"attemptCount"`
	LastEventSummary string            `json:"lastEventSummary,omitempty"`
	CreatedRole      string            `json:"createdRole"`
	CreatedBy        *string           `json:"createdBy,omitempty"`
	CreatedAt        time.Time         `json:"createdAt"`
	UpdatedAt        time.Time         `json:"updatedAt"`
}
