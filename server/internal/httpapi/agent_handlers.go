package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

const agentKey ctxKey = "agent"

// agentFrom returns the agent of an /agents/{id} route, which teamAgent
// found and allowed.
func agentFrom(ctx context.Context) *models.Agent {
	v, _ := ctx.Value(agentKey).(*models.Agent)
	return v
}

// teamAgent finds the agent of the route in the team of the request, and
// refuses a user who may not manage it. An agent of another team is not
// found.
func (a *API) teamAgent(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ag, err := a.store.GetAgent(r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "id"))
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		if !canManageAgent(r.Context(), ag) {
			writeErr(w, http.StatusForbidden, "only the owner of the agent, or an owner or admin of the team, can do this")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), agentKey, ag)))
	})
}

var errAgentForbidden = errors.New("you can bind only your own agents, or as an owner or admin an agent that is shared with the team")

// mayBindAgents tells if the user may bind each of the agents (an empty id
// binds none) to the work of the team of the request. It writes the
// response when not: 404 for an agent that is not in the team, 403 for an
// agent that the user may not bind.
func (a *API) mayBindAgents(w http.ResponseWriter, r *http.Request, ids ...string) bool {
	for _, id := range ids {
		if id == "" {
			continue
		}
		ag, err := a.store.GetAgent(r.Context(), teamIDFrom(r.Context()), id)
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "the agent does not exist in this team")
			return false
		}
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return false
		}
		if !canBindAgent(r.Context(), ag) {
			writeErr(w, http.StatusForbidden, errAgentForbidden.Error())
			return false
		}
	}
	return true
}

// withCanBind sets the field that tells the client if the user may bind
// the agent.
func withCanBind(ctx context.Context, ag *models.Agent) *models.Agent {
	ag.CanBind = canBindAgent(ctx, ag)
	return ag
}

// handleListAgents lists the agents of the user in the team. An owner or an
// admin, who manages every agent of the team, sees them all.
func (a *API) handleListAgents(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	includeArchived := r.URL.Query().Get("includeArchived") == "true"
	agents, err := a.store.ListAgents(ctx, teamIDFrom(ctx), userIDFrom(ctx), canManageTeam(ctx), includeArchived)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	for i := range agents {
		withCanBind(ctx, &agents[i])
	}
	writeJSON(w, http.StatusOK, agents)
}

func (a *API) handleGetAgent(w http.ResponseWriter, r *http.Request) {
	ag, err := a.store.GetAgent(r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, withCanBind(r.Context(), ag))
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
	Visibility         *string   `json:"visibility"`
}

func (req agentRequest) input() store.AgentInput {
	return store.AgentInput{
		Name: req.Name, Description: req.Description, Instructions: req.Instructions,
		RuntimeID: req.RuntimeID, Model: req.Model, ThinkingLevel: req.ThinkingLevel,
		CustomArgs: req.CustomArgs, MaxConcurrentTasks: req.MaxConcurrentTasks, Visibility: req.Visibility,
	}
}

// handleCreateAgent adds an agent of the user in the team, on a runtime of
// the user.
func (a *API) handleCreateAgent(w http.ResponseWriter, r *http.Request) {
	var req agentRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	ctx := r.Context()
	ag, err := a.store.CreateAgent(ctx, teamIDFrom(ctx), userIDFrom(ctx), req.input())
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, withCanBind(ctx, ag))
}

func (a *API) handleUpdateAgent(w http.ResponseWriter, r *http.Request) {
	var req agentRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Visibility != nil && !canShareAgent(r.Context(), agentFrom(r.Context())) {
		writeErr(w, http.StatusForbidden, "only the owner of the agent can change who may bind it")
		return
	}
	ag, err := a.store.UpdateAgent(r.Context(), teamIDFrom(r.Context()), agentFrom(r.Context()).ID, req.input())
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, withCanBind(r.Context(), ag))
}

// handleArchiveAgent stops an agent from taking work. Its queued and running
// jobs are cancelled, so the runs that waited for them ask for attention.
func (a *API) handleArchiveAgent(w http.ResponseWriter, r *http.Request) {
	ended, err := a.store.ArchiveAgent(r.Context(), teamIDFrom(r.Context()), agentFrom(r.Context()).ID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	a.reconcileEndedJobs(r, ended)
	a.handleGetAgent(w, r)
}

func (a *API) handleRestoreAgent(w http.ResponseWriter, r *http.Request) {
	if err := a.store.RestoreAgent(r.Context(), teamIDFrom(r.Context()), agentFrom(r.Context()).ID); err != nil {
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
	env, err := a.store.GetAgentEnv(r.Context(), teamIDFrom(r.Context()), agentFrom(r.Context()).ID)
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
	if err := a.store.SetAgentEnv(r.Context(), teamIDFrom(r.Context()), agentFrom(r.Context()).ID, req.Env); err != nil {
		writeStoreErr(w, err)
		return
	}
	a.handleGetAgent(w, r)
}

func (a *API) handleListAgentJobs(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	jobs, err := a.store.ListAgentJobs(r.Context(), agentFrom(r.Context()).ID, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, jobs)
}

// handleCancelAgentJobs stops everything an agent runs or has queued.
func (a *API) handleCancelAgentJobs(w http.ResponseWriter, r *http.Request) {
	ended, err := a.store.CancelAgentJobs(r.Context(), agentFrom(r.Context()).ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	a.reconcileEndedJobs(r, ended)
	a.handleGetAgent(w, r)
}

func (a *API) handleAgentUsage(w http.ResponseWriter, r *http.Request) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	usage, err := a.store.AgentUsage(r.Context(), agentFrom(r.Context()).ID, days)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, usage)
}

// handleListRuntimes lists the runtimes of the user. Runtimes and machines
// belong to their user only, whatever the role of the user in a team.
func (a *API) handleListRuntimes(w http.ResponseWriter, r *http.Request) {
	runtimes, err := a.store.ListRuntimes(r.Context(), userIDFrom(r.Context()))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, runtimes)
}

func (a *API) reconcileEndedJobs(r *http.Request, ended *store.EndedJobs) {
	for taskID := range ended.Tasks {
		a.reconcile(r, taskID)
	}
	for projectID := range ended.Projects {
		a.reconcileBot(r, projectID)
	}
}
