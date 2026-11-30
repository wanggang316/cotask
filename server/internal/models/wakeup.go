package models

import "time"

// The status of a wakeup of a task.
const (
	WakeupActive   = "active"   // it waits for its next time
	WakeupDone     = "done"     // it fired for the last time
	WakeupCanceled = "canceled" // a person or an agent canceled it, or the task ended
)

// Wakeup brings the owner of a task back to the task at a time, once or on a
// cron until an end date, with an instruction.
type Wakeup struct {
	ID          string `json:"id"`
	TaskID      string `json:"taskId"`
	Instruction string `json:"instruction"`
	// Cron is empty for a wakeup that fires once.
	Cron        string     `json:"cron"`
	Timezone    string     `json:"timezone"`
	Until       *time.Time `json:"until"`
	Status      string     `json:"status"`
	NextRunAt   *time.Time `json:"nextRunAt"`
	LastFiredAt *time.Time `json:"lastFiredAt"`
	FireCount   int        `json:"fireCount"`
	// CreatedRole is who set it: user, owner, agent or bot.
	CreatedRole string    `json:"createdRole"`
	CreatedBy   *string   `json:"createdBy"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}
