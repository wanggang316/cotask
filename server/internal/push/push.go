// Package push sends the queued pushes of the inbox to the devices of their
// people. See docs/plans/ios-push.md.
package push

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/gump/cotask/server/internal/apns"
	"github.com/gump/cotask/server/internal/store"
)

// MaxAttempts is how many times a push is tried before it is dropped.
const MaxAttempts = 5

// Sender sends one notification; *apns.Client is one.
type Sender interface {
	Send(ctx context.Context, n apns.Notification) error
}

// Store is the part of the store that the worker uses.
type Store interface {
	DuePushes(ctx context.Context, limit int) ([]store.PushJob, error)
	FinishPush(ctx context.Context, id string) error
	RetryPush(ctx context.Context, id string, attempts int, at time.Time) error
	ForgetPushDevice(ctx context.Context, token string) error
	PushQueued() <-chan struct{}
}

// Worker sends the queue.
type Worker struct {
	Store  Store
	Sender Sender
	// Interval is how often the worker looks at the queue without a signal.
	Interval time.Duration
}

// Payload is the JSON body of a push.
type Payload struct {
	APS            APS    `json:"aps"`
	TeamID         string `json:"teamId"`
	TaskID         string `json:"taskId"`
	NotificationID string `json:"notificationId,omitempty"`
}

// APS is the part of the payload that iOS reads.
type APS struct {
	Alert    Alert  `json:"alert"`
	Sound    string `json:"sound,omitempty"`
	Badge    *int   `json:"badge,omitempty"`
	ThreadID string `json:"thread-id,omitempty"`
}

// Alert is the text of a push.
type Alert struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

// PayloadOf makes the payload of a job.
func PayloadOf(j store.PushJob) Payload {
	badge := j.Badge
	return Payload{
		APS: APS{
			Alert:    Alert{Title: j.Title, Body: j.Body},
			Sound:    "default",
			Badge:    &badge,
			ThreadID: j.TaskID,
		},
		TeamID:         j.TeamID,
		TaskID:         j.TaskID,
		NotificationID: j.NotificationID,
	}
}

// Run sends the queue until ctx ends.
func (w *Worker) Run(ctx context.Context) {
	interval := w.Interval
	if interval <= 0 {
		interval = 30 * time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		w.Flush(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-w.Store.PushQueued():
		}
	}
}

// Flush sends the pushes that are due now.
func (w *Worker) Flush(ctx context.Context) {
	for ctx.Err() == nil {
		jobs, err := w.Store.DuePushes(ctx, 50)
		if err != nil {
			slog.Warn("push: queue", "err", err)
			return
		}
		if len(jobs) == 0 {
			return
		}
		for _, j := range jobs {
			w.send(ctx, j)
		}
		if len(jobs) < 50 {
			return
		}
	}
}

// send sends one job to each device of its person. It is done when one
// device got it, or no device can; else it is tried again later.
func (w *Worker) send(ctx context.Context, j store.PushJob) {
	payload := PayloadOf(j)
	delivered, retry := false, false
	for _, d := range j.Devices {
		err := w.Sender.Send(ctx, apns.Notification{
			DeviceToken: d.Token,
			Development: d.Environment == store.PushDevelopment,
			CollapseID:  j.TaskID,
			Payload:     payload,
		})
		if err == nil {
			delivered = true
			continue
		}
		var e *apns.Error
		switch {
		case errors.As(err, &e) && e.DeadToken():
			slog.Info("push: device removed", "user", j.UserID, "reason", e.Reason)
			if err := w.Store.ForgetPushDevice(ctx, d.Token); err != nil {
				slog.Warn("push: forget device", "err", err)
			}
		case errors.As(err, &e) && !e.Retryable():
			slog.Warn("push: refused", "user", j.UserID, "task", j.TaskID, "status", e.Status, "reason", e.Reason)
		default:
			slog.Warn("push: send", "user", j.UserID, "task", j.TaskID, "err", err)
			retry = true
		}
	}
	attempts := j.Attempts + 1
	if delivered || !retry || attempts >= MaxAttempts {
		if !delivered && retry {
			slog.Warn("push: dropped", "user", j.UserID, "task", j.TaskID, "attempts", attempts)
		}
		if err := w.Store.FinishPush(ctx, j.ID); err != nil {
			slog.Warn("push: finish", "err", err)
		}
		return
	}
	// 30 s, 1 min, 2 min, 4 min.
	backoff := 30 * time.Second << (attempts - 1)
	if err := w.Store.RetryPush(ctx, j.ID, attempts, time.Now().Add(backoff)); err != nil {
		slog.Warn("push: retry", "err", err)
	}
}
