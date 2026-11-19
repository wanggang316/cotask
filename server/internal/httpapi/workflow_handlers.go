package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
	"github.com/gump/cotask/server/internal/workflow"
)

// writeRuleErr maps the errors of the state and workflow rules.
func writeRuleErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrInvalidState):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, store.ErrConflict), errors.Is(err, store.ErrStateInUse):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

// --- states ---

func (a *API) handleListStates(w http.ResponseWriter, r *http.Request) {
	states, err := a.store.ListStates(r.Context(), r.URL.Query().Get("projectId"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, states)
}

func (a *API) handleListProjectStates(w http.ResponseWriter, r *http.Request) {
	states, err := a.store.ListStates(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, states)
}

type stateRequest struct {
	Name     *string  `json:"name"`
	Category *string  `json:"category"`
	Position *float64 `json:"position"`
}

func (req stateRequest) category() (*models.TaskStatus, bool) {
	if req.Category == nil {
		return nil, true
	}
	c := models.TaskStatus(*req.Category)
	return &c, c.Valid()
}

func (a *API) handleCreateState(w http.ResponseWriter, r *http.Request) {
	var req stateRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	category, ok := req.category()
	if req.Name == nil || strings.TrimSpace(*req.Name) == "" || category == nil || !ok {
		writeErr(w, http.StatusBadRequest, "name and a valid category are required")
		return
	}
	projectID := chi.URLParam(r, "id")
	if _, err := a.store.GetProject(r.Context(), projectID); err != nil {
		writeStoreErr(w, err)
		return
	}
	st, err := a.store.CreateState(r.Context(), projectID, *req.Name, *category)
	if err != nil {
		writeRuleErr(w, err)
		return
	}
	if req.Position != nil {
		if st, err = a.store.UpdateState(r.Context(), st.ID, nil, nil, req.Position); err != nil {
			writeRuleErr(w, err)
			return
		}
	}
	writeJSON(w, http.StatusCreated, st)
}

func (a *API) handleUpdateState(w http.ResponseWriter, r *http.Request) {
	var req stateRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	category, ok := req.category()
	if !ok || (req.Name != nil && strings.TrimSpace(*req.Name) == "") {
		writeErr(w, http.StatusBadRequest, "invalid name or category")
		return
	}
	st, err := a.store.UpdateState(r.Context(), chi.URLParam(r, "id"), req.Name, category, req.Position)
	if err != nil {
		writeRuleErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (a *API) handleDeleteState(w http.ResponseWriter, r *http.Request) {
	if err := a.store.DeleteState(r.Context(), chi.URLParam(r, "id")); err != nil {
		writeRuleErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- workflows ---

func (a *API) handleListWorkflows(w http.ResponseWriter, r *http.Request) {
	list, err := a.store.ListWorkflows(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *API) handleGetWorkflow(w http.ResponseWriter, r *http.Request) {
	wf, err := a.store.GetWorkflow(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wf)
}

// workflowRequest carries a workflow as YAML, with its prompt files, or as
// the canonical definition.
type workflowRequest struct {
	Slug       string            `json:"slug"`
	YAML       string            `json:"yaml"`
	Prompts    map[string]string `json:"prompts"`
	Definition json.RawMessage   `json:"definition"`
}

type validateResponse struct {
	Valid      bool                 `json:"valid"`
	Issues     workflow.Issues      `json:"issues"`
	Definition *workflow.Definition `json:"definition,omitempty"`
}

// parseWorkflow reads the definition of a request and validates it. A parse
// error is reported as one issue, so that a client shows both the same way.
func parseWorkflow(req workflowRequest) validateResponse {
	var def *workflow.Definition
	var err error
	switch {
	case strings.TrimSpace(req.YAML) != "":
		def, err = workflow.ParseYAML([]byte(req.YAML), func(ref string) (string, error) {
			text, ok := req.Prompts[ref]
			if !ok {
				return "", errors.New("the prompt file is not in the request")
			}
			return text, nil
		})
	case len(req.Definition) > 0:
		def, err = workflow.ParseJSON(req.Definition)
	default:
		err = errors.New("send yaml or definition")
	}
	if err != nil {
		return validateResponse{Issues: workflow.Issues{{Code: "PARSE_ERROR", Message: err.Error()}}}
	}
	issues := workflow.Validate(def)
	if issues == nil {
		issues = workflow.Issues{}
	}
	return validateResponse{Valid: len(issues) == 0, Issues: issues, Definition: def}
}

func (a *API) handleValidateWorkflow(w http.ResponseWriter, r *http.Request) {
	var req workflowRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	writeJSON(w, http.StatusOK, parseWorkflow(req))
}

// handleSaveWorkflow creates a workflow, or adds a version to it. An invalid
// definition is refused with its issues.
func (a *API) handleSaveWorkflow(w http.ResponseWriter, r *http.Request) {
	var req workflowRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if id := chi.URLParam(r, "id"); id != "" {
		cur, err := a.store.GetWorkflow(r.Context(), id)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		req.Slug = cur.Slug
	}
	if strings.TrimSpace(req.Slug) == "" {
		writeErr(w, http.StatusBadRequest, "slug is required")
		return
	}
	res := parseWorkflow(req)
	if !res.Valid {
		writeJSON(w, http.StatusUnprocessableEntity, res)
		return
	}
	wf, err := a.store.SaveWorkflow(r.Context(), req.Slug, res.Definition)
	if err != nil {
		writeRuleErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wf)
}

func (a *API) handleDeleteWorkflow(w http.ResponseWriter, r *http.Request) {
	if err := a.store.DeleteWorkflow(r.Context(), chi.URLParam(r, "id")); err != nil {
		writeRuleErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- project bindings ---

func (a *API) handleListProjectWorkflows(w http.ResponseWriter, r *http.Request) {
	list, err := a.store.ListProjectWorkflows(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type projectWorkflowRequest struct {
	RoleAgents map[string]string `json:"roleAgents"`
	Inputs     map[string]any    `json:"inputs"`
}

func (a *API) handleSetProjectWorkflow(w http.ResponseWriter, r *http.Request) {
	var req projectWorkflowRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	projectID := chi.URLParam(r, "id")
	if err := a.store.SetProjectWorkflow(r.Context(), projectID, chi.URLParam(r, "wid"), req.RoleAgents, req.Inputs); err != nil {
		writeRuleErr(w, err)
		return
	}
	a.sweepSoon(r)
	a.handleListProjectWorkflows(w, r)
}

func (a *API) handleRemoveProjectWorkflow(w http.ResponseWriter, r *http.Request) {
	if err := a.store.RemoveProjectWorkflow(r.Context(), chi.URLParam(r, "id"), chi.URLParam(r, "wid")); err != nil {
		writeRuleErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type installTemplatesRequest struct {
	AgentID string `json:"agentId"`
}

// handleInstallTemplates gives a project the workflows that ship with cotask
// and the states they need.
func (a *API) handleInstallTemplates(w http.ResponseWriter, r *http.Request) {
	var req installTemplatesRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	projectID := chi.URLParam(r, "id")
	if _, err := a.store.GetProject(r.Context(), projectID); err != nil {
		writeStoreErr(w, err)
		return
	}
	if err := a.store.InstallTemplates(r.Context(), projectID, req.AgentID); err != nil {
		writeRuleErr(w, err)
		return
	}
	a.sweepSoon(r)
	a.handleListProjectWorkflows(w, r)
}

// sweepSoon reconciles after a change of the bindings, because tasks that
// already are in a trigger state now have a workflow.
func (a *API) sweepSoon(r *http.Request) {
	_ = a.engine.Sweep(r.Context())
}

func (a *API) handleListProjectRepos(w http.ResponseWriter, r *http.Request) {
	list, err := a.store.ListProjectRepos(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type projectRepoRequest struct {
	DaemonID   string `json:"daemonId"`
	Root       string `json:"root"`
	BaseBranch string `json:"baseBranch"`
}

func (a *API) handleSetProjectRepo(w http.ResponseWriter, r *http.Request) {
	var req projectRepoRequest
	if err := decode(r, &req); err != nil || strings.TrimSpace(req.DaemonID) == "" {
		writeErr(w, http.StatusBadRequest, "daemonId is required")
		return
	}
	projectID := chi.URLParam(r, "id")
	if err := a.store.SetProjectRepo(r.Context(), models.ProjectRepo{
		ProjectID: projectID, DaemonID: req.DaemonID, Root: req.Root, BaseBranch: req.BaseBranch,
	}); err != nil {
		writeRuleErr(w, err)
		return
	}
	a.handleListProjectRepos(w, r)
}
