package httpapi

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
)

// The inbox: the notifications of the user in the team of the request.

func (a *API) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	list, err := a.store.ListNotifications(r.Context(), teamIDFrom(r.Context()), userIDFrom(r.Context()),
		r.URL.Query().Get("snoozed") == "true")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *API) handleNotificationCount(w http.ResponseWriter, r *http.Request) {
	c, err := a.store.CountUnread(r.Context(), teamIDFrom(r.Context()), userIDFrom(r.Context()))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (a *API) notificationDone(w http.ResponseWriter, err error) {
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleReadNotification(w http.ResponseWriter, r *http.Request) {
	a.notificationDone(w, a.store.MarkNotificationRead(r.Context(), teamIDFrom(r.Context()),
		userIDFrom(r.Context()), chi.URLParam(r, "nid"), true))
}

func (a *API) handleUnreadNotification(w http.ResponseWriter, r *http.Request) {
	a.notificationDone(w, a.store.MarkNotificationRead(r.Context(), teamIDFrom(r.Context()),
		userIDFrom(r.Context()), chi.URLParam(r, "nid"), false))
}

func (a *API) handleArchiveNotification(w http.ResponseWriter, r *http.Request) {
	a.notificationDone(w, a.store.ArchiveNotification(r.Context(), teamIDFrom(r.Context()),
		userIDFrom(r.Context()), chi.URLParam(r, "nid")))
}

// handleSnoozeNotification snoozes a notification until a time, or ends the
// snooze when the time is empty.
func (a *API) handleSnoozeNotification(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Until string `json:"until"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	var until time.Time
	if req.Until != "" {
		t, err := time.Parse(time.RFC3339, req.Until)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "until must be an RFC 3339 time")
			return
		}
		until = t
	}
	a.notificationDone(w, a.store.SnoozeNotification(r.Context(), teamIDFrom(r.Context()),
		userIDFrom(r.Context()), chi.URLParam(r, "nid"), until))
}

func (a *API) handleReadAllNotifications(w http.ResponseWriter, r *http.Request) {
	a.notificationDone(w, a.store.MarkAllNotificationsRead(r.Context(), teamIDFrom(r.Context()), userIDFrom(r.Context())))
}

func (a *API) handleArchiveReadNotifications(w http.ResponseWriter, r *http.Request) {
	a.notificationDone(w, a.store.ArchiveReadNotifications(r.Context(), teamIDFrom(r.Context()), userIDFrom(r.Context())))
}

type subscriptionBody struct {
	Subscribed bool `json:"subscribed"`
}

func (a *API) handleGetSubscription(w http.ResponseWriter, r *http.Request) {
	on, err := a.store.Subscribed(r.Context(), taskIDFrom(r), userIDFrom(r.Context()))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, subscriptionBody{Subscribed: on})
}

// handleSetSubscription makes the user follow the task or stop following it.
func (a *API) handleSetSubscription(w http.ResponseWriter, r *http.Request) {
	var req subscriptionBody
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := a.store.SetSubscribed(r.Context(), taskIDFrom(r), userIDFrom(r.Context()), req.Subscribed); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, req)
}
