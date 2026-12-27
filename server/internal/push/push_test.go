package push

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gump/cotask/server/internal/apns"
	"github.com/gump/cotask/server/internal/store"
)

type fakeStore struct {
	jobs      []store.PushJob
	finished  []string
	retried   map[string]int
	forgotten []string
}

func (f *fakeStore) DuePushes(context.Context, int) ([]store.PushJob, error) {
	j := f.jobs
	f.jobs = nil
	return j, nil
}
func (f *fakeStore) FinishPush(_ context.Context, id string) error {
	f.finished = append(f.finished, id)
	return nil
}
func (f *fakeStore) RetryPush(_ context.Context, id string, attempts int, _ time.Time) error {
	f.retried[id] = attempts
	return nil
}
func (f *fakeStore) ForgetPushDevice(_ context.Context, token string) error {
	f.forgotten = append(f.forgotten, token)
	return nil
}
func (f *fakeStore) PushQueued() <-chan struct{} { return nil }

type fakeSender struct {
	errs map[string]error
	sent []apns.Notification
}

func (f *fakeSender) Send(_ context.Context, n apns.Notification) error {
	f.sent = append(f.sent, n)
	return f.errs[n.DeviceToken]
}

func job(id string, attempts int, tokens ...string) store.PushJob {
	j := store.PushJob{ID: id, UserID: "u", TeamID: "team", TaskID: "task-" + id, NotificationID: "n",
		Title: "COT-1 · Title", Body: "Owner needs your input", Attempts: attempts, Badge: 2}
	for _, t := range tokens {
		j.Devices = append(j.Devices, store.PushDevice{Token: t, Environment: store.PushProduction})
	}
	return j
}

func TestFlushSendsRetriesAndForgets(t *testing.T) {
	gone := &apns.Error{Status: 410, Reason: "Unregistered"}
	busy := &apns.Error{Status: 503, Reason: "ServiceUnavailable"}
	bad := &apns.Error{Status: 400, Reason: "PayloadTooLarge"}
	st := &fakeStore{retried: map[string]int{}, jobs: []store.PushJob{
		job("ok", 0, "good", "gone"),       // one device got it: done, the dead token is removed
		job("busy", 0, "busy"),             // tried again later
		job("last", MaxAttempts-1, "busy"), // the last attempt: dropped
		job("bad", 0, "bad"),               // refused for good: dropped
		job("net", 1, "net"),               // a network error: tried again
	}}
	s := &fakeSender{errs: map[string]error{"gone": gone, "busy": busy, "bad": bad, "net": errors.New("reset")}}
	w := &Worker{Store: st, Sender: s}
	w.Flush(context.Background())

	if strings.Join(st.finished, ",") != "ok,last,bad" {
		t.Fatalf("finished: %v", st.finished)
	}
	if len(st.retried) != 2 || st.retried["busy"] != 1 || st.retried["net"] != 2 {
		t.Fatalf("retried: %v", st.retried)
	}
	if len(st.forgotten) != 1 || st.forgotten[0] != "gone" {
		t.Fatalf("forgotten: %v", st.forgotten)
	}
	n := s.sent[0]
	if n.CollapseID != "task-ok" || n.Development {
		t.Fatalf("notification: %+v", n)
	}
	b, _ := json.Marshal(n.Payload)
	want := `{"aps":{"alert":{"title":"COT-1 · Title","body":"Owner needs your input"},"sound":"default","badge":2,"thread-id":"task-ok"},"teamId":"team","taskId":"task-ok","notificationId":"n"}`
	if string(b) != want {
		t.Fatalf("payload:\n%s\nwant\n%s", b, want)
	}
}
