package httpapi

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

const isBotTurnKey ctxKey = "isBotTurn"

func isBotTurn(r *http.Request) bool {
	v, _ := r.Context().Value(isBotTurnKey).(bool)
	return v
}

type projectResourceCreateRequest struct {
	Kind          string   `json:"kind"`
	Name          string   `json:"name"`
	RepoURL       string   `json:"repoUrl"`
	BaseBranch    string   `json:"baseBranch"`
	SparsePaths   []string `json:"sparsePaths"`
	UserID        *string  `json:"userId"`
	DaemonID      string   `json:"daemonId"`
	LocalPath     string   `json:"localPath"`
	ExecutionMode string   `json:"executionMode"`
	IsPrimary     *bool    `json:"isPrimary"`
	Position      *int     `json:"position"`
}

type projectResourceUpdateRequest struct {
	Kind          *string   `json:"kind"`
	Name          *string   `json:"name"`
	RepoURL       *string   `json:"repoUrl"`
	BaseBranch    *string   `json:"baseBranch"`
	SparsePaths   *[]string `json:"sparsePaths"`
	UserID        *string   `json:"userId"`
	DaemonID      *string   `json:"daemonId"`
	LocalPath     *string   `json:"localPath"`
	ExecutionMode *string   `json:"executionMode"`
	IsPrimary     *bool     `json:"isPrimary"`
	Position      *int      `json:"position"`
}

// handleListProjectResources returns all git_repo resources of the project
// plus only the caller's own local_directory resources. Bot turns never see
// any user's local_path.
func (a *API) handleListProjectResources(w http.ResponseWriter, r *http.Request) {
	projectID := chi.URLParam(r, "id")
	includeLocal := !isBotTurn(r) && ownerScope(r).TaskID == ""
	list, err := a.store.ListProjectResources(r.Context(), projectID, userIDFrom(r.Context()), includeLocal)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *API) handleCreateProjectResource(w http.ResponseWriter, r *http.Request) {
	var req projectResourceCreateRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	projectID := chi.URLParam(r, "id")
	callerUserID := userIDFrom(r.Context())

	switch req.Kind {
	case models.ResourceKindGitRepo:
		if !canManageTeam(r.Context()) {
			writeForbidden(w)
			return
		}
	case models.ResourceKindLocalDirectory:
		if req.UserID != nil && strings.TrimSpace(*req.UserID) != "" && strings.TrimSpace(*req.UserID) != callerUserID {
			writeErr(w, http.StatusForbidden, "cannot manage local directories for another user")
			return
		}
		daemonID := strings.TrimSpace(req.DaemonID)
		if daemonID == "" {
			writeErr(w, http.StatusBadRequest, "daemonId is required for local_directory resources")
			return
		}
		owned, err := a.store.UserOwnsDaemon(r.Context(), callerUserID, daemonID)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if !owned {
			writeErr(w, http.StatusForbidden, "the daemon does not belong to the caller")
			return
		}
	default:
		writeErr(w, http.StatusBadRequest, "kind must be git_repo or local_directory")
		return
	}

	userID := ""
	daemonID := ""
	if req.Kind == models.ResourceKindLocalDirectory {
		userID = callerUserID
		daemonID = strings.TrimSpace(req.DaemonID)
	}
	res, err := a.store.CreateProjectResource(r.Context(), projectID, store.ProjectResourceInput{
		Kind:          req.Kind,
		Name:          req.Name,
		RepoURL:       req.RepoURL,
		BaseBranch:    req.BaseBranch,
		SparsePaths:   req.SparsePaths,
		UserID:        userID,
		DaemonID:      daemonID,
		LocalPath:     req.LocalPath,
		ExecutionMode: req.ExecutionMode,
		IsPrimary:     req.IsPrimary,
		Position:      req.Position,
	})
	if err != nil {
		writeRuleErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, res)
}

func (a *API) handleUpdateProjectResource(w http.ResponseWriter, r *http.Request) {
	var req projectResourceUpdateRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	projectID := chi.URLParam(r, "id")
	resourceID := chi.URLParam(r, "resourceId")
	callerUserID := userIDFrom(r.Context())

	cur, err := a.store.GetProjectResource(r.Context(), projectID, resourceID)
	if err != nil {
		writeRuleErr(w, err)
		return
	}
	if req.Kind != nil && *req.Kind != cur.Kind {
		writeErr(w, http.StatusBadRequest, "resource kind cannot be changed")
		return
	}

	switch cur.Kind {
	case models.ResourceKindGitRepo:
		if !canManageTeam(r.Context()) {
			writeForbidden(w)
			return
		}
	case models.ResourceKindLocalDirectory:
		if cur.UserID == nil || *cur.UserID != callerUserID {
			writeErr(w, http.StatusForbidden, "cannot modify another user's local directory")
			return
		}
		if req.UserID != nil && strings.TrimSpace(*req.UserID) != "" && strings.TrimSpace(*req.UserID) != callerUserID {
			writeErr(w, http.StatusForbidden, "cannot reassign local directory to another user")
			return
		}
		effectiveDaemonID := ""
		if req.DaemonID != nil {
			effectiveDaemonID = strings.TrimSpace(*req.DaemonID)
		} else if cur.DaemonID != nil {
			effectiveDaemonID = strings.TrimSpace(*cur.DaemonID)
		}
		if effectiveDaemonID == "" {
			writeErr(w, http.StatusBadRequest, "daemonId is required for local_directory resources")
			return
		}
		owned, err := a.store.UserOwnsDaemon(r.Context(), callerUserID, effectiveDaemonID)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if !owned {
			writeErr(w, http.StatusForbidden, "the daemon does not belong to the caller")
			return
		}
	}

	res, err := a.store.UpdateProjectResource(r.Context(), projectID, resourceID, store.ProjectResourcePatch{
		Name:          req.Name,
		RepoURL:       req.RepoURL,
		BaseBranch:    req.BaseBranch,
		SparsePaths:   req.SparsePaths,
		DaemonID:      req.DaemonID,
		LocalPath:     req.LocalPath,
		ExecutionMode: req.ExecutionMode,
		IsPrimary:     req.IsPrimary,
		Position:      req.Position,
	})
	if err != nil {
		writeRuleErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (a *API) handleDeleteProjectResource(w http.ResponseWriter, r *http.Request) {
	projectID := chi.URLParam(r, "id")
	resourceID := chi.URLParam(r, "resourceId")
	callerUserID := userIDFrom(r.Context())

	cur, err := a.store.GetProjectResource(r.Context(), projectID, resourceID)
	if err != nil {
		writeRuleErr(w, err)
		return
	}
	switch cur.Kind {
	case models.ResourceKindGitRepo:
		if !canManageTeam(r.Context()) {
			writeForbidden(w)
			return
		}
	case models.ResourceKindLocalDirectory:
		if cur.UserID == nil || *cur.UserID != callerUserID {
			writeErr(w, http.StatusForbidden, "cannot delete another user's local directory")
			return
		}
	}
	if err := a.store.DeleteProjectResource(r.Context(), projectID, resourceID); err != nil {
		writeRuleErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
