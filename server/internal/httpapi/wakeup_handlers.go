package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/schedule"
	"github.com/gump/cotask/server/internal/store"
)

// maxWakeupAhead bounds how far ahead a wakeup can be.
const maxWakeupAhead = 366 * 24 * time.Hour

// maxInstruction bounds the instruction of a wakeup, in characters.
const maxInstruction = 4000

type wakeupRequest struct {
	Instruction string `json:"instruction"`
	// At is the time of a wakeup that fires once.
	At *time.Time `json:"at"`
	// Cron and Until make a wakeup that fires on the cron, in the time zone,
	// until the end date.
	Cron     string     `json:"cron"`
	Timezone string     `json:"timezone"`
	Until    *time.Time `json:"until"`
}

// wakeupInput validates a request and computes the first time of the wakeup.
func wakeupInput(req wakeupRequest, now time.Time) (store.WakeupInput, error) {
	in := store.WakeupInput{Instruction: strings.TrimSpace(req.Instruction), Cron: strings.TrimSpace(req.Cron)}
	if len([]rune(in.Instruction)) > maxInstruction {
		return in, fmt.Errorf("the instruction has at most %d characters", maxInstruction)
	}
	switch {
	case req.At != nil && in.Cron != "":
		return in, errors.New("give at or cron, not both")
	case req.At != nil:
		at := req.At.UTC()
		if !at.After(now) {
			return in, errors.New("the time of the wakeup has passed")
		}
		if at.Sub(now) > maxWakeupAhead {
			return in, errors.New("a wakeup is at most one year ahead")
		}
		in.NextRunAt, in.Timezone = at, "UTC"
		if z := strings.TrimSpace(req.Timezone); z != "" {
			if _, err := schedule.Location(z); err != nil {
				return in, err
			}
			in.Timezone = z
		}
		return in, nil
	case in.Cron != "":
		zone := strings.TrimSpace(req.Timezone)
		if zone == "" {
			zone = "UTC"
		}
		spec, err := schedule.Parse(in.Cron, zone)
		if err != nil {
			return in, err
		}
		if req.Until == nil {
			return in, errors.New("a wakeup on a cron needs an end date (until)")
		}
		until := req.Until.UTC()
		if until.Sub(now) > maxWakeupAhead {
			return in, errors.New("the end date is at most one year ahead")
		}
		next := spec.After(now)
		if next.IsZero() || next.After(until) {
			return in, errors.New("the cron does not run before the end date")
		}
		in.Timezone, in.Until, in.NextRunAt = zone, &until, next
		return in, nil
	}
	return in, errors.New("give the time of the wakeup (at) or a cron and an end date")
}

func (a *API) handleListWakeups(w http.ResponseWriter, r *http.Request) {
	list, err := a.store.ListWakeups(r.Context(), taskIDFrom(r), r.URL.Query().Get("all") == "true")
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *API) handleCreateWakeup(w http.ResponseWriter, r *http.Request) {
	var req wakeupRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	ctx := r.Context()
	t, err := a.store.GetTask(ctx, taskIDFrom(r))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if t.Status == models.StatusDone || t.Status == models.StatusCanceled {
		writeErr(w, http.StatusBadRequest, "the task is "+string(t.Status)+"; a wakeup needs an open task")
		return
	}
	in, err := wakeupInput(req, time.Now())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	in.TaskID, in.CreatedRole, in.CreatedBy = t.ID, a.actor(r).By, userIDFrom(ctx)
	wk, err := a.store.CreateWakeup(ownerWriteContext(r), in)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, wk)
}

func (a *API) handleCancelWakeup(w http.ResponseWriter, r *http.Request) {
	wk, err := a.store.CancelWakeup(ownerWriteContext(r), taskIDFrom(r), chi.URLParam(r, "wid"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wk)
}
