package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

// The devices of the user that receive pushes; see docs/plans/ios-push.md.

type deviceRequest struct {
	Token       string `json:"token"`
	Environment string `json:"environment"` // development | production
	BundleID    string `json:"bundleId"`
}

type deviceResponse struct {
	// Enabled is false when the server sends no pushes; the device is then
	// not stored.
	Enabled bool `json:"enabled"`
}

// handleRegisterDevice registers the APNs token of a device of the user, or
// refreshes it.
func (a *API) handleRegisterDevice(w http.ResponseWriter, r *http.Request) {
	var req deviceRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !a.cfg.PushEnabled() {
		writeJSON(w, http.StatusOK, deviceResponse{Enabled: false})
		return
	}
	if err := a.store.RegisterPushDevice(r.Context(), userIDFrom(r.Context()), req.Token, req.Environment, req.BundleID); err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, deviceResponse{Enabled: true})
}

// handleRemoveDevice removes a device of the user, such as at sign-out.
func (a *API) handleRemoveDevice(w http.ResponseWriter, r *http.Request) {
	if err := a.store.RemovePushDevice(r.Context(), userIDFrom(r.Context()), chi.URLParam(r, "token")); err != nil {
		writeStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
