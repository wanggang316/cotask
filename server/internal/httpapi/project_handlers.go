package httpapi

import (
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

type projectCreateRequest struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Color       string `json:"color"`
	Icon        string `json:"icon"`
	RepoURL       string `json:"repoUrl"`
	RepoBranch    string `json:"repoBranch"`
	PRMergePolicy string `json:"prMergePolicy"`
}

func (a *API) handleListProjects(w http.ResponseWriter, r *http.Request) {
	includeArchived := r.URL.Query().Get("includeArchived") == "true"
	projects, err := a.store.ListProjects(r.Context(), teamIDFrom(r.Context()), includeArchived)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if scope := ownerScope(r); scope.TaskID != "" {
		// The CLI resolves a project key before it creates a follow-up.
		for _, project := range projects {
			if project.ID == scope.ProjectID {
				writeJSON(w, http.StatusOK, []models.Project{project})
				return
			}
		}
		writeJSON(w, http.StatusOK, []models.Project{})
		return
	}
	writeJSON(w, http.StatusOK, projects)
}

func (a *API) handleCreateProject(w http.ResponseWriter, r *http.Request) {
	var req projectCreateRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Key = strings.ToUpper(strings.TrimSpace(req.Key))
	if req.Name == "" {
		writeErr(w, http.StatusBadRequest, "name is required")
		return
	}
	if req.Key == "" {
		req.Key = deriveKey(req.Name)
	}
	if !validKey(req.Key) {
		writeErr(w, http.StatusBadRequest, "key must be 1-6 letters/digits")
		return
	}
	req.Icon = strings.TrimSpace(req.Icon)
	if !models.ValidProjectIcon(req.Icon) {
		writeErr(w, http.StatusBadRequest, "unknown project icon")
		return
	}
	if strings.TrimSpace(req.RepoURL) != "" || strings.TrimSpace(req.RepoBranch) != "" {
		if !canManageTeam(r.Context()) {
			writeForbidden(w)
			return
		}
	}
	repoURL, err := models.NormalizeRepoURL(req.RepoURL)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	policy := strings.TrimSpace(req.PRMergePolicy)
	if policy != "" && !models.ValidPRMergePolicy(policy) {
		writeErr(w, http.StatusBadRequest, "prMergePolicy must be done, wake_owner, or none")
		return
	}
	if policy != "" && policy != models.PRMergePolicyDone && !canManageTeam(r.Context()) {
		writeForbidden(w)
		return
	}
	p, err := a.store.CreateProject(r.Context(), teamIDFrom(r.Context()), store.ProjectInput{
		Key:           req.Key,
		Name:          req.Name,
		Description:   req.Description,
		Color:         req.Color,
		Icon:          req.Icon,
		RepoURL:       repoURL,
		RepoBranch:    strings.TrimSpace(req.RepoBranch),
		PRMergePolicy: policy,
		CreatedBy:     userIDFrom(r.Context()),
	})
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			writeErr(w, http.StatusConflict, "a project with that key already exists")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (a *API) handleGetProject(w http.ResponseWriter, r *http.Request) {
	p, err := a.store.GetProject(r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

type projectUpdateRequest struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Color       *string `json:"color"`
	Icon        *string `json:"icon"`
	Status      *string `json:"status"`
	// RepoURL is the repository of the project; "" removes it.
	RepoURL    *string `json:"repoUrl"`
	RepoBranch *string `json:"repoBranch"`
	// OwnerAgentID is the agent that owns the tasks; "" removes the owner.
	OwnerAgentID  *string `json:"ownerAgentId"`
	OwnerMayMerge *bool   `json:"ownerMayMerge"`
	// BotAgentID is the agent that is the bot of the project; "" removes the
	// bot.
	BotAgentID *string `json:"botAgentId"`
	// PRMergePolicy is done, wake_owner, or none.
	PRMergePolicy *string `json:"prMergePolicy"`
}

func (a *API) handleUpdateProject(w http.ResponseWriter, r *http.Request) {
	var req projectUpdateRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	// Shared repository, owner, bot, and PR policy settings require team management rights.
	if req.OwnerAgentID != nil || req.OwnerMayMerge != nil || req.BotAgentID != nil || req.PRMergePolicy != nil ||
		req.RepoURL != nil || req.RepoBranch != nil {
		if !canManageTeam(r.Context()) {
			writeForbidden(w)
			return
		}
	}
	if req.Name != nil || req.Description != nil || req.Color != nil || req.Icon != nil || req.Status != nil {
		if !a.mayManageProject(w, r) {
			return
		}
	}
	fields := map[string]any{}
	if req.Name != nil {
		if strings.TrimSpace(*req.Name) == "" {
			writeErr(w, http.StatusBadRequest, "name cannot be empty")
			return
		}
		fields["name"] = strings.TrimSpace(*req.Name)
	}
	if req.Description != nil {
		fields["description"] = *req.Description
	}
	if req.Color != nil {
		fields["color"] = *req.Color
	}
	if req.Icon != nil {
		icon := strings.TrimSpace(*req.Icon)
		if !models.ValidProjectIcon(icon) {
			writeErr(w, http.StatusBadRequest, "unknown project icon")
			return
		}
		fields["icon"] = icon
	}
	if req.RepoURL != nil {
		url, err := models.NormalizeRepoURL(*req.RepoURL)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		fields["repo_url"] = url
	}
	if req.RepoBranch != nil {
		fields["repo_branch"] = strings.TrimSpace(*req.RepoBranch)
	}
	if req.Status != nil {
		st := models.ProjectStatus(*req.Status)
		if st != models.ProjectActive && st != models.ProjectArchived {
			writeErr(w, http.StatusBadRequest, "status must be 'active' or 'archived'")
			return
		}
		fields["status"] = string(st)
	}
	if req.OwnerAgentID != nil {
		if *req.OwnerAgentID == "" {
			fields["owner_agent_id"], fields["owner_since"] = nil, nil
		} else {
			cur, err := a.store.GetProject(r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "id"))
			if err != nil {
				writeStoreErr(w, err)
				return
			}
			// The agent that is the owner already stays without a check.
			if cur.OwnerAgentID == nil || *cur.OwnerAgentID != *req.OwnerAgentID {
				if !a.mayBindAgents(w, r, *req.OwnerAgentID) {
					return
				}
			}
			fields["owner_agent_id"] = *req.OwnerAgentID
			fields["owner_since"] = time.Now().UTC().Format(time.RFC3339Nano)
		}
	}
	if req.OwnerMayMerge != nil {
		fields["owner_may_merge"] = *req.OwnerMayMerge
	}
	if req.PRMergePolicy != nil {
		pol := strings.TrimSpace(*req.PRMergePolicy)
		if !models.ValidPRMergePolicy(pol) {
			writeErr(w, http.StatusBadRequest, "prMergePolicy must be done, wake_owner, or none")
			return
		}
		fields["pr_merge_policy"] = pol
	}
	if req.BotAgentID != nil {
		if *req.BotAgentID == "" {
			fields["bot_agent_id"], fields["bot_since"] = nil, nil
		} else {
			cur, err := a.store.GetProject(r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "id"))
			if err != nil {
				writeStoreErr(w, err)
				return
			}
			if cur.BotAgentID == nil || *cur.BotAgentID != *req.BotAgentID {
				if !a.mayBindAgents(w, r, *req.BotAgentID) {
					return
				}
				fields["bot_agent_id"] = *req.BotAgentID
				fields["bot_since"] = time.Now().UTC().Format(time.RFC3339Nano)
			}
		}
	}
	p, err := a.store.UpdateProject(r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "id"), fields)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (a *API) handleDeleteProject(w http.ResponseWriter, r *http.Request) {
	if !a.mayManageProject(w, r) {
		return
	}
	if err := a.store.DeleteProject(r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "id")); err != nil {
		writeStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// deriveKey builds a 3-letter uppercase key from a project name.
func deriveKey(name string) string {
	var b strings.Builder
	for _, r := range name {
		if (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			if b.Len() >= 3 {
				break
			}
		}
	}
	key := strings.ToUpper(b.String())
	if key == "" {
		key = "PRJ"
	}
	return key
}

func validKey(key string) bool {
	if len(key) < 1 || len(key) > 6 {
		return false
	}
	for _, r := range key {
		if !((r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
			return false
		}
	}
	return true
}

// mayManageProject writes the error and returns false unless the user may
// change or delete the project of the route.
func (a *API) mayManageProject(w http.ResponseWriter, r *http.Request) bool {
	p, err := a.store.GetProject(r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return false
	}
	if !canManageCreated(r.Context(), p.CreatedBy) {
		writeForbidden(w)
		return false
	}
	return true
}
