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
	var cb *store.CloseBlockersError
	if errors.As(err, &cb) {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":    cb.Error(),
			"blockers": cb.Blockers,
		})
		return
	}
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not found")
	case errors.Is(err, store.ErrInvalidState), errors.Is(err, store.ErrInvalid):
		writeErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, store.ErrConflict), errors.Is(err, store.ErrStateInUse):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

// --- states ---

func (a *API) handleListStates(w http.ResponseWriter, r *http.Request) {
	states, err := a.store.ListStates(r.Context(), teamIDFrom(r.Context()), r.URL.Query().Get("projectId"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, states)
}

func (a *API) handleListProjectStates(w http.ResponseWriter, r *http.Request) {
	states, err := a.store.ListStates(r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "id"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, states)
}

type stateRequest struct {
	Name        *string  `json:"name"`
	Category    *string  `json:"category"`
	Position    *float64 `json:"position"`
	Force       bool     `json:"force"`
	CloseReason string   `json:"closeReason"`
	// The line of the state in the state table. "" clears a field.
	Handler     *string `json:"handler"`
	AgentID     *string `json:"agentId"`
	SkillID     *string `json:"skillId"`
	NextStateID *string `json:"nextStateId"`
	BackStateID *string `json:"backStateId"`
}

// line returns the state table fields of the request, and if it has any.
func (req stateRequest) line() (store.StateLine, bool) {
	l := store.StateLine{
		Handler: req.Handler, AgentID: req.AgentID, SkillID: req.SkillID,
		NextStateID: req.NextStateID, BackStateID: req.BackStateID,
	}
	return l, req.Handler != nil || req.AgentID != nil || req.SkillID != nil || req.NextStateID != nil || req.BackStateID != nil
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
	line, hasLine := req.line()
	if hasLine && line.AgentID != nil && *line.AgentID != "" {
		cur, err := a.store.GetState(r.Context(), chi.URLParam(r, "id"))
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		// The agent that handles the state already stays without a check.
		if cur.AgentID == nil || *cur.AgentID != *line.AgentID {
			if !a.mayBindAgents(w, r, *line.AgentID) {
				return
			}
		}
	}
	if req.Force && strings.TrimSpace(req.CloseReason) == "" {
		writeErr(w, http.StatusBadRequest, "closeReason is required when force is true")
		return
	}
	st, err := a.store.UpdateStateWithOpts(r.Context(), chi.URLParam(r, "id"), req.Name, category, req.Position, req.Force, req.CloseReason)
	if err != nil {
		writeRuleErr(w, err)
		return
	}
	if hasLine {
		if st, err = a.store.SetStateLine(r.Context(), st.ID, line); err != nil {
			writeRuleErr(w, err)
			return
		}
		// Tasks that rest in the state now have a handler.
		a.sweepSoon(r)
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
	list, err := a.store.ListWorkflows(r.Context(), teamIDFrom(r.Context()))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *API) handleGetWorkflow(w http.ResponseWriter, r *http.Request) {
	wf, err := a.store.GetWorkflow(r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "id"))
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
		cur, err := a.store.GetWorkflow(r.Context(), teamIDFrom(r.Context()), id)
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
	wf, err := a.store.SaveWorkflow(r.Context(), teamIDFrom(r.Context()), req.Slug, res.Definition)
	if err != nil {
		writeRuleErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, wf)
}

func (a *API) handleDeleteWorkflow(w http.ResponseWriter, r *http.Request) {
	if err := a.store.DeleteWorkflow(r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "id")); err != nil {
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
	if !a.mayBindAgents(w, r, a.newRoleAgents(r, projectID, chi.URLParam(r, "wid"), req.RoleAgents)...) {
		return
	}
	if err := a.store.SetProjectWorkflow(r.Context(), projectID, chi.URLParam(r, "wid"), req.RoleAgents, req.Inputs); err != nil {
		writeRuleErr(w, err)
		return
	}
	a.sweepSoon(r)
	a.handleListProjectWorkflows(w, r)
}

// newRoleAgents returns the agents of the roles that the workflow of the
// project does not have yet. An agent that a role has already stays
// without a check.
func (a *API) newRoleAgents(r *http.Request, projectID, workflowID string, roles map[string]string) []string {
	bound := map[string]bool{}
	if list, err := a.store.ListProjectWorkflows(r.Context(), projectID); err == nil {
		for _, pw := range list {
			if pw.WorkflowID == workflowID {
				for _, id := range pw.RoleAgents {
					bound[id] = true
				}
			}
		}
	}
	var ids []string
	for _, id := range roles {
		if !bound[id] {
			ids = append(ids, id)
		}
	}
	return ids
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
	if !a.mayBindAgents(w, r, req.AgentID) {
		return
	}
	projectID := chi.URLParam(r, "id")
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
	// Bot, scan, and owner tokens never see any user's local directory paths.
	if isBotTurn(r) || ownerScope(r).TaskID != "" {
		writeJSON(w, http.StatusOK, []models.ProjectRepo{})
		return
	}
	list, err := a.store.ListProjectReposForUser(r.Context(), chi.URLParam(r, "id"), userIDFrom(r.Context()))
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
	if isBotTurn(r) || ownerScope(r).TaskID != "" {
		writeForbidden(w)
		return
	}
	var req projectRepoRequest
	if err := decode(r, &req); err != nil || strings.TrimSpace(req.DaemonID) == "" {
		writeErr(w, http.StatusBadRequest, "daemonId is required")
		return
	}
	callerUserID := userIDFrom(r.Context())
	daemonID := strings.TrimSpace(req.DaemonID)
	owned, err := a.store.UserOwnsDaemon(r.Context(), callerUserID, daemonID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !owned {
		writeErr(w, http.StatusForbidden, "the daemon does not belong to the caller")
		return
	}
	projectID := chi.URLParam(r, "id")
	if err := a.store.SetProjectRepo(r.Context(), models.ProjectRepo{
		ProjectID: projectID, UserID: callerUserID, DaemonID: daemonID, Root: req.Root, BaseBranch: req.BaseBranch,
	}); err != nil {
		writeRuleErr(w, err)
		return
	}
	a.handleListProjectRepos(w, r)
}

// --- state table ---

// handleInstallTable gives a project the standard state table: the owner
// makes the request clear, an agent builds, an agent reviews, the owner
// accepts, an agent merges.
func (a *API) handleInstallTable(w http.ResponseWriter, r *http.Request) {
	var req installTemplatesRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !a.mayBindAgents(w, r, req.AgentID) {
		return
	}
	projectID := chi.URLParam(r, "id")
	if err := a.store.InstallStandardTable(r.Context(), projectID, req.AgentID); err != nil {
		writeRuleErr(w, err)
		return
	}
	a.sweepSoon(r)
	a.handleListProjectStates(w, r)
}

// --- skills ---

func (a *API) handleListSkills(w http.ResponseWriter, r *http.Request) {
	list, err := a.store.ListSkills(r.Context(), teamIDFrom(r.Context()))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, list)
}

type skillRequest struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Content     *string `json:"content"`
}

func (a *API) handleCreateSkill(w http.ResponseWriter, r *http.Request) {
	var req skillRequest
	if err := decode(r, &req); err != nil || req.Name == nil {
		writeErr(w, http.StatusBadRequest, "name is required")
		return
	}
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	sk, err := a.store.CreateSkill(r.Context(), teamIDFrom(r.Context()), userIDFrom(r.Context()), *req.Name, str(req.Description), str(req.Content))
	if err != nil {
		writeRuleErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, sk)
}

func (a *API) handleGetSkill(w http.ResponseWriter, r *http.Request) {
	sk, err := a.store.GetSkill(r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sk)
}

func (a *API) handleUpdateSkill(w http.ResponseWriter, r *http.Request) {
	var req skillRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if !a.mayManageSkill(w, r) {
		return
	}
	sk, err := a.store.UpdateSkill(r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "id"), req.Name, req.Description, req.Content)
	if err != nil {
		writeRuleErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sk)
}

func (a *API) handleDeleteSkill(w http.ResponseWriter, r *http.Request) {
	if !a.mayManageSkill(w, r) {
		return
	}
	if err := a.store.DeleteSkill(r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "id")); err != nil {
		writeRuleErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// mayManageSkill writes the error and returns false unless the user may
// change or delete the skill of the route.
func (a *API) mayManageSkill(w http.ResponseWriter, r *http.Request) bool {
	sk, err := a.store.GetSkill(r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return false
	}
	if !canManageCreated(r.Context(), sk.CreatedBy) {
		writeForbidden(w)
		return false
	}
	return true
}
