package httpapi

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/gump/cotask/server/internal/store"
)

func (a *API) handleListAgents(w http.ResponseWriter, r *http.Request) {
	includeArchived := r.URL.Query().Get("includeArchived") == "true"
	agents, err := a.store.ListAgents(r.Context(), userIDFrom(r.Context()), includeArchived)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, agents)
}

func (a *API) handleGetAgent(w http.ResponseWriter, r *http.Request) {
	ag, err := a.store.GetAgent(r.Context(), userIDFrom(r.Context()), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ag)
}

// agentRequest carries the fields of an agent. An absent field is left
// unchanged on update.
type agentRequest struct {
	Name               *string   `json:"name"`
	Description        *string   `json:"description"`
	Instructions       *string   `json:"instructions"`
	RuntimeID          *string   `json:"runtimeId"`
	Model              *string   `json:"model"`
	ThinkingLevel      *string   `json:"thinkingLevel"`
	CustomArgs         *[]string `json:"customArgs"`
	MaxConcurrentTasks *int      `json:"maxConcurrentTasks"`
}

func (req agentRequest) input() store.AgentInput {
	return store.AgentInput{
		Name: req.Name, Description: req.Description, Instructions: req.Instructions,
		RuntimeID: req.RuntimeID, Model: req.Model, ThinkingLevel: req.ThinkingLevel,
		CustomArgs: req.CustomArgs, MaxConcurrentTasks: req.MaxConcurrentTasks,
	}
}

func (a *API) handleCreateAgent(w http.ResponseWriter, r *http.Request) {
	var req agentRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	ag, err := a.store.CreateAgent(r.Context(), userIDFrom(r.Context()), req.input())
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, ag)
}

func (a *API) handleUpdateAgent(w http.ResponseWriter, r *http.Request) {
	var req agentRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	ag, err := a.store.UpdateAgent(r.Context(), userIDFrom(r.Context()), chi.URLParam(r, "id"), req.input())
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ag)
}

// handleArchiveAgent stops an agent from taking work. Its queued and running
// jobs are cancelled, so the runs that waited for them ask for attention.
func (a *API) handleArchiveAgent(w http.ResponseWriter, r *http.Request) {
	userID, id := userIDFrom(r.Context()), chi.URLParam(r, "id")
	tasks, err := a.store.ArchiveAgent(r.Context(), userID, id)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	for _, taskID := range tasks {
		a.reconcile(r, taskID)
	}
	a.handleGetAgent(w, r)
}

func (a *API) handleRestoreAgent(w http.ResponseWriter, r *http.Request) {
	if err := a.store.RestoreAgent(r.Context(), userIDFrom(r.Context()), chi.URLParam(r, "id")); err != nil {
		writeStoreErr(w, err)
		return
	}
	a.handleGetAgent(w, r)
}

type agentEnvBody struct {
	Env map[string]string `json:"env"`
}

// handleGetAgentEnv is the only place that returns the values of an agent's
// environment variables. Every other response carries their names only.
func (a *API) handleGetAgentEnv(w http.ResponseWriter, r *http.Request) {
	env, err := a.store.GetAgentEnv(r.Context(), userIDFrom(r.Context()), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, agentEnvBody{Env: env})
}

func (a *API) handleSetAgentEnv(w http.ResponseWriter, r *http.Request) {
	var req agentEnvBody
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := a.store.SetAgentEnv(r.Context(), userIDFrom(r.Context()), chi.URLParam(r, "id"), req.Env); err != nil {
		writeStoreErr(w, err)
		return
	}
	a.handleGetAgent(w, r)
}

func (a *API) handleListAgentJobs(w http.ResponseWriter, r *http.Request) {
	userID, id := userIDFrom(r.Context()), chi.URLParam(r, "id")
	if _, err := a.store.GetAgent(r.Context(), userID, id); err != nil {
		writeStoreErr(w, err)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	jobs, err := a.store.ListAgentJobs(r.Context(), userID, id, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, jobs)
}

// handleCancelAgentJobs stops everything an agent runs or has queued.
func (a *API) handleCancelAgentJobs(w http.ResponseWriter, r *http.Request) {
	userID, id := userIDFrom(r.Context()), chi.URLParam(r, "id")
	if _, err := a.store.GetAgent(r.Context(), userID, id); err != nil {
		writeStoreErr(w, err)
		return
	}
	tasks, err := a.store.CancelAgentJobs(r.Context(), userID, id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	for _, taskID := range tasks {
		a.reconcile(r, taskID)
	}
	a.handleGetAgent(w, r)
}

func (a *API) handleAgentUsage(w http.ResponseWriter, r *http.Request) {
	userID, id := userIDFrom(r.Context()), chi.URLParam(r, "id")
	if _, err := a.store.GetAgent(r.Context(), userID, id); err != nil {
		writeStoreErr(w, err)
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	usage, err := a.store.AgentUsage(r.Context(), userID, id, days)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, usage)
}

func (a *API) handleListRuntimes(w http.ResponseWriter, r *http.Request) {
	runtimes, err := a.store.ListRuntimes(r.Context(), userIDFrom(r.Context()))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, runtimes)
}
