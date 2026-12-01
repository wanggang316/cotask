package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/gump/cotask/server/internal/store"
)

// handleCreateConnectCode makes the code of a connect command. The web app
// puts it in the command that a person copies to a machine.
func (a *API) handleCreateConnectCode(w http.ResponseWriter, r *http.Request) {
	code, expires, err := a.store.CreateConnectCode(r.Context(), userIDFrom(r.Context()), store.ConnectCodeTTL)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"code": code, "expiresAt": expires.Format(time.RFC3339)})
}

// handleDaemonConnect exchanges a connect code for the token of a machine.
// The code is the authorization: the request has no bearer.
func (a *API) handleDaemonConnect(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code       string `json:"code"`
		DaemonID   string `json:"daemonId"`
		DeviceName string `json:"deviceName"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	req.DaemonID = strings.TrimSpace(req.DaemonID)
	if req.Code == "" || req.DaemonID == "" {
		writeErr(w, http.StatusBadRequest, "code and daemonId are required")
		return
	}
	token, userID, err := a.store.ConnectMachine(r.Context(), req.Code, req.DaemonID, strings.TrimSpace(req.DeviceName))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusUnauthorized, "the connect command is not valid: it was used or it expired; copy a new one from the web app")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	user, err := a.store.GetUser(r.Context(), userID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": token, "user": user})
}

// handleDisconnectMachine revokes the token of a machine.
func (a *API) handleDisconnectMachine(w http.ResponseWriter, r *http.Request) {
	if err := a.store.DisconnectMachine(r.Context(), userIDFrom(r.Context()), chi.URLParam(r, "daemonId")); err != nil {
		writeStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleRenameMachine gives a machine of the user a name. The name stays when
// the daemon registers again. An empty name goes back to the device name.
func (a *API) handleRenameMachine(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	name := strings.TrimSpace(req.Name)
	if utf8.RuneCountInString(name) > store.MaxMachineNameLen {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("the name is longer than %d characters", store.MaxMachineNameLen))
		return
	}
	userID := userIDFrom(r.Context())
	if err := a.store.RenameMachine(r.Context(), userID, chi.URLParam(r, "daemonId"), name); err != nil {
		writeStoreErr(w, err)
		return
	}
	runtimes, err := a.store.ListRuntimes(r.Context(), userID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, runtimes)
}
