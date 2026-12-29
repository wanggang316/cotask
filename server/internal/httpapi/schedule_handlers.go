package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/schedule"
	"github.com/gump/cotask/server/internal/store"
)

func isShellPrecheck(cmd string) bool {
	c := strings.TrimSpace(cmd)
	return c != "" && !strings.HasPrefix(c, "builtin:")
}

type precheckApproval struct {
	AgentID       string
	RuntimeID     string
	DaemonID      string
	OwnerID       string
	Repo          string
	WorkdirPolicy string
}

// authorizeShellPrecheck enforces explicit runtime-owner authorization and
// binds an approved shell precheck command to its exact agent, runtime,
// daemon, owner, and working-directory policy.
func (a *API) authorizeShellPrecheck(r *http.Request, projectID string, agentID *string, precheckCmd string) (precheckApproval, int, string) {
	if !isShellPrecheck(precheckCmd) {
		return precheckApproval{}, 0, ""
	}
	by := a.actor(r)
	if by.By == engine.BotRole || by.By == engine.OwnerRole {
		return precheckApproval{}, http.StatusForbidden, "only the owner of the target agent runtime can approve a shell precheck"
	}
	if agentID == nil || strings.TrimSpace(*agentID) == "" {
		return precheckApproval{}, http.StatusBadRequest, "shell precheckCmd requires an explicit agentId owned by you"
	}
	aid := strings.TrimSpace(*agentID)
	rtID, daemonID, ownerID, repoRoot, policy, err := a.store.AgentRuntimeBinding(r.Context(), teamIDFrom(r.Context()), projectID, aid)
	if errors.Is(err, store.ErrNotFound) {
		return precheckApproval{}, http.StatusBadRequest, "the agent is not an agent of the team"
	}
	if errors.Is(err, store.ErrInvalid) {
		return precheckApproval{}, http.StatusConflict, err.Error()
	}
	if err != nil {
		return precheckApproval{}, http.StatusInternalServerError, err.Error()
	}
	if ownerID != userIDFrom(r.Context()) {
		return precheckApproval{}, http.StatusForbidden, "only the owner of the selected agent runtime can configure a shell precheck"
	}
	return precheckApproval{
		AgentID:       aid,
		RuntimeID:     rtID,
		DaemonID:      daemonID,
		OwnerID:       ownerID,
		Repo:          repoRoot,
		WorkdirPolicy: policy,
	}, 0, ""
}

// maxTriggers bounds the triggers of one schedule.
const maxTriggers = 10

type triggerRequest struct {
	Cron     string `json:"cron"`
	Timezone string `json:"timezone"`
	Enabled  *bool  `json:"enabled"`
}

type scheduleCreateRequest struct {
	ProjectID          string           `json:"projectId"`
	Name               string           `json:"name"`
	Instructions       string           `json:"instructions"`
	AgentID            *string          `json:"agentId"`
	Mode               string           `json:"mode"`
	InitialStateID     *string          `json:"initialStateId"`
	TitleTemplate      string           `json:"titleTemplate"`
	PrecheckCmd        string           `json:"precheckCmd"`
	PrecheckTimeoutSec *int             `json:"precheckTimeoutSec"`
	RunsIn             string           `json:"runsIn"`
	ResultsTo          string           `json:"resultsTo"`
	Triggers           []triggerRequest `json:"triggers"`
}

// triggerInputs validates the triggers of a request and computes their next
// run times after now. A paused schedule waits for none.
func triggerInputs(reqs []triggerRequest, active bool, now time.Time) ([]store.TriggerInput, error) {
	if len(reqs) == 0 {
		return nil, errors.New("a schedule needs at least one trigger")
	}
	if len(reqs) > maxTriggers {
		return nil, fmt.Errorf("a schedule has at most %d triggers", maxTriggers)
	}
	out := make([]store.TriggerInput, 0, len(reqs))
	for _, tr := range reqs {
		zone := strings.TrimSpace(tr.Timezone)
		if zone == "" {
			zone = "UTC"
		}
		spec, err := schedule.Parse(tr.Cron, zone)
		if err != nil {
			return nil, err
		}
		in := store.TriggerInput{Cron: strings.TrimSpace(tr.Cron), Timezone: zone, Enabled: tr.Enabled == nil || *tr.Enabled}
		if in.Enabled && active {
			next := spec.After(now)
			in.NextRunAt = &next
		}
		out = append(out, in)
	}
	return out, nil
}

// checkScheduleAgent checks that the user of the request can make the agent
// work for the team.
func (a *API) checkScheduleAgent(r *http.Request, agentID *string) error {
	if agentID == nil {
		return nil
	}
	ag, err := a.store.GetAgent(r.Context(), teamIDFrom(r.Context()), *agentID)
	if err != nil {
		return errors.New("the agent is not an agent of the team")
	}
	if !canBindAgent(r.Context(), ag) {
		return errors.New("you cannot make this agent work for the team")
	}
	return nil
}

// checkMode checks the mode of a schedule and its agent. A run_only
// schedule wakes the bot of the project and takes no agent unless it binds an
// explicit runtime for a shell precheck command.
func checkMode(mode string, agentID *string, precheckCmd string) error {
	switch mode {
	case "", models.ScheduleCreateTask:
		return nil
	case models.ScheduleRunOnly:
		if agentID != nil && !isShellPrecheck(precheckCmd) {
			return errors.New("a run_only schedule wakes the bot of the project; leave the agent empty")
		}
		return nil
	}
	return fmt.Errorf("invalid mode %q", mode)
}

func (a *API) handleListSchedules(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	archived := r.URL.Query().Get("archived") == "true"
	list, err := a.store.ListSchedules(ctx, teamIDFrom(ctx), r.URL.Query().Get("projectId"), archived)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if list == nil {
		list = []models.Schedule{}
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *API) handleCreateSchedule(w http.ResponseWriter, r *http.Request) {
	var req scheduleCreateRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	switch {
	case req.Name == "":
		writeErr(w, http.StatusBadRequest, "name is required")
		return
	case req.ProjectID == "":
		writeErr(w, http.StatusBadRequest, "projectId is required")
		return
	}
	agentID, stateID := emptyToNil(req.AgentID), emptyToNil(req.InitialStateID)
	precheckCmd := strings.TrimSpace(req.PrecheckCmd)
	if err := checkMode(req.Mode, agentID, precheckCmd); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	precheckTimeout := 30
	if req.PrecheckTimeoutSec != nil {
		if *req.PrecheckTimeoutSec < 1 || *req.PrecheckTimeoutSec > 300 {
			writeErr(w, http.StatusBadRequest, "precheckTimeoutSec must be between 1 and 300")
			return
		}
		precheckTimeout = *req.PrecheckTimeoutSec
	}
	approval, errStatus, errMsg := a.authorizeShellPrecheck(r, req.ProjectID, agentID, precheckCmd)
	if errStatus != 0 {
		writeErr(w, errStatus, errMsg)
		return
	}
	if err := a.checkScheduleAgent(r, agentID); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	triggers, err := triggerInputs(req.Triggers, true, time.Now())
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.RunsIn != "" && req.RunsIn != "channel" && req.RunsIn != "new" && req.RunsIn != "new_chat" {
		writeErr(w, http.StatusBadRequest, "runsIn must be channel or new_chat")
		return
	}
	if req.ResultsTo != "" && req.ResultsTo != "channel" && req.ResultsTo != "none" && req.ResultsTo != "quiet" {
		writeErr(w, http.StatusBadRequest, "resultsTo must be channel or none")
		return
	}
	ctx := r.Context()
	sc, err := a.store.CreateSchedule(ctx, teamIDFrom(ctx), store.ScheduleInput{
		ProjectID:             req.ProjectID,
		Name:                  req.Name,
		Instructions:          req.Instructions,
		AgentID:               agentID,
		Mode:                  req.Mode,
		InitialStateID:        stateID,
		TitleTemplate:         strings.TrimSpace(req.TitleTemplate),
		PrecheckCmd:           precheckCmd,
		PrecheckTimeoutSec:    precheckTimeout,
		PrecheckAgentID:       approval.AgentID,
		PrecheckRuntimeID:     approval.RuntimeID,
		PrecheckDaemonID:      approval.DaemonID,
		PrecheckOwnerID:       approval.OwnerID,
		PrecheckRepo:          approval.Repo,
		PrecheckWorkdirPolicy: approval.WorkdirPolicy,
		RunsIn:                req.RunsIn,
		ResultsTo:             req.ResultsTo,
		CreatedBy:             userIDFrom(ctx),
	}, triggers)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, sc)
}

// teamSchedule returns the schedule of a /schedules/{id} route.
func (a *API) teamSchedule(w http.ResponseWriter, r *http.Request) (*models.Schedule, bool) {
	sc, err := a.store.GetSchedule(r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return nil, false
	}
	return sc, true
}

// manageableSchedule returns the schedule of the route when the user of the
// request can change it: its creator, or an owner or an admin of the team.
func (a *API) manageableSchedule(w http.ResponseWriter, r *http.Request) (*models.Schedule, bool) {
	sc, ok := a.teamSchedule(w, r)
	if !ok {
		return nil, false
	}
	if !canManageCreated(r.Context(), sc.CreatedBy) {
		writeErr(w, http.StatusForbidden, "only the creator of the schedule, or an owner or an admin of the team, can change it")
		return nil, false
	}
	return sc, true
}

func (a *API) handleGetSchedule(w http.ResponseWriter, r *http.Request) {
	if sc, ok := a.teamSchedule(w, r); ok {
		writeJSON(w, http.StatusOK, sc)
	}
}

func (a *API) handleUpdateSchedule(w http.ResponseWriter, r *http.Request) {
	sc, ok := a.manageableSchedule(w, r)
	if !ok {
		return
	}
	var raw map[string]json.RawMessage
	if err := decode(r, &raw); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	bad := func(msg string) { writeErr(w, http.StatusBadRequest, msg) }
	var p store.SchedulePatch
	str := func(msg json.RawMessage) (string, bool) {
		var v string
		return v, json.Unmarshal(msg, &v) == nil
	}
	optional := func(msg json.RawMessage) (*string, bool) {
		var v *string
		if err := json.Unmarshal(msg, &v); err != nil {
			return nil, false
		}
		return emptyToNil(v), true
	}
	status := sc.Status
	var triggers []triggerRequest
	for key, msg := range raw {
		switch key {
		case "name":
			v, ok := str(msg)
			if v = strings.TrimSpace(v); !ok || v == "" {
				bad("name cannot be empty")
				return
			}
			p.Name = &v
		case "instructions":
			v, ok := str(msg)
			if !ok {
				bad("instructions must be a string")
				return
			}
			p.Instructions = &v
		case "titleTemplate":
			v, ok := str(msg)
			if !ok {
				bad("titleTemplate must be a string")
				return
			}
			v = strings.TrimSpace(v)
			p.TitleTemplate = &v
		case "precheckCmd":
			v, ok := str(msg)
			if !ok {
				bad("precheckCmd must be a string")
				return
			}
			v = strings.TrimSpace(v)
			p.PrecheckCmd = &v
		case "precheckTimeoutSec":
			var v int
			if err := json.Unmarshal(msg, &v); err != nil || v < 1 || v > 300 {
				bad("precheckTimeoutSec must be between 1 and 300")
				return
			}
			p.PrecheckTimeoutSec = &v
		case "runsIn":
			v, ok := str(msg)
			if !ok || (v != "channel" && v != "new" && v != "new_chat") {
				bad("runsIn must be channel or new_chat")
				return
			}
			p.RunsIn = &v
		case "resultsTo":
			v, ok := str(msg)
			if !ok || (v != "channel" && v != "none" && v != "quiet") {
				bad("resultsTo must be channel or none")
				return
			}
			p.ResultsTo = &v
		case "initialStateId":
			v, ok := optional(msg)
			if !ok {
				bad("initialStateId must be a state id or null")
				return
			}
			p.InitialStateID = &v
		case "agentId":
			v, ok := optional(msg)
			if !ok {
				bad("agentId must be an agent id or null")
				return
			}
			p.AgentID = &v
		case "status":
			v, ok := str(msg)
			if !ok || (v != models.ScheduleActive && v != models.SchedulePaused) {
				bad("status must be active or paused")
				return
			}
			status = v
		case "triggers":
			if err := json.Unmarshal(msg, &triggers); err != nil {
				bad("triggers must be a list of {cron, timezone, enabled}")
				return
			}
			if triggers == nil {
				triggers = []triggerRequest{}
			}
		default:
			bad("unknown field " + strconv.Quote(key))
			return
		}
	}
	if sc.Status == models.ScheduleArchived {
		writeErr(w, http.StatusConflict, "the schedule is archived")
		return
	}
	effCmd := sc.PrecheckCmd
	if p.PrecheckCmd != nil {
		effCmd = *p.PrecheckCmd
	}
	effAgent := sc.AgentID
	if p.AgentID != nil {
		effAgent = *p.AgentID
	} else if p.PrecheckCmd != nil && !isShellPrecheck(effCmd) && sc.Mode == models.ScheduleRunOnly && sc.AgentID != nil {
		// Clearing or switching a run_only shell precheck to a builtin gate
		// releases the runtime agent binding in the same request.
		var nilAgent *string
		p.AgentID = &nilAgent
		effAgent = nil
	}
	if p.AgentID != nil || p.PrecheckCmd != nil {
		if err := checkMode(sc.Mode, effAgent, effCmd); err != nil {
			bad(err.Error())
			return
		}
		if isShellPrecheck(effCmd) {
			approval, errStatus, errMsg := a.authorizeShellPrecheck(r, sc.ProjectID, effAgent, effCmd)
			if errStatus != 0 {
				writeErr(w, errStatus, errMsg)
				return
			}
			p.PrecheckAgentID = &approval.AgentID
			p.PrecheckRuntimeID = &approval.RuntimeID
			p.PrecheckDaemonID = &approval.DaemonID
			p.PrecheckOwnerID = &approval.OwnerID
			p.PrecheckRepo = &approval.Repo
			p.PrecheckWorkdirPolicy = &approval.WorkdirPolicy
		} else {
			empty := ""
			p.PrecheckAgentID = &empty
			p.PrecheckRuntimeID = &empty
			p.PrecheckDaemonID = &empty
			p.PrecheckOwnerID = &empty
			p.PrecheckRepo = &empty
			p.PrecheckWorkdirPolicy = &empty
		}
		if p.AgentID != nil {
			if err := a.checkScheduleAgent(r, *p.AgentID); err != nil {
				bad(err.Error())
				return
			}
		}
	}
	now := time.Now()
	active := status == models.ScheduleActive
	if status != sc.Status {
		p.Status = &status
		empty := ""
		p.PausedReason = &empty
	}
	if triggers != nil {
		in, err := triggerInputs(triggers, active, now)
		if err != nil {
			bad(err.Error())
			return
		}
		p.Triggers = &in
	} else if status != sc.Status {
		// A schedule that resumes waits for the next run time from now: it
		// does not catch up the runs of its pause. A paused one waits for none.
		p.Next = map[string]*time.Time{}
		for _, tr := range sc.Triggers {
			var next *time.Time
			if active && tr.Enabled {
				if spec, err := schedule.Parse(tr.Cron, tr.Timezone); err == nil {
					n := spec.After(now)
					next = &n
				}
			}
			p.Next[tr.ID] = next
		}
	}
	out, err := a.store.UpdateSchedule(r.Context(), teamIDFrom(r.Context()), sc.ID, p)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// handleDeleteSchedule archives the schedule: it stops, and its runs stay.
func (a *API) handleDeleteSchedule(w http.ResponseWriter, r *http.Request) {
	sc, ok := a.manageableSchedule(w, r)
	if !ok {
		return
	}
	archived := models.ScheduleArchived
	next := map[string]*time.Time{}
	for _, tr := range sc.Triggers {
		next[tr.ID] = nil
	}
	if _, err := a.store.UpdateSchedule(r.Context(), teamIDFrom(r.Context()), sc.ID, store.SchedulePatch{Status: &archived, Next: next}); err != nil {
		writeStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleRunSchedule runs the schedule now, without its triggers. It also
// runs a paused schedule, to try it.
func (a *API) handleRunSchedule(w http.ResponseWriter, r *http.Request) {
	sc, ok := a.manageableSchedule(w, r)
	if !ok {
		return
	}
	if sc.Status == models.ScheduleArchived {
		writeErr(w, http.StatusConflict, "the schedule is archived")
		return
	}
	user := userIDFrom(r.Context())
	run, err := a.fireSchedule(r.Context(), sc, nil, nil, &user, time.Now())
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, run)
}

func (a *API) handleListScheduleRuns(w http.ResponseWriter, r *http.Request) {
	sc, ok := a.teamSchedule(w, r)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	runs, err := a.store.ListScheduleRuns(r.Context(), sc.ID, limit)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, runs)
}

// handlePreviewSchedule returns the next run times of a cron expression in a
// time zone, for the editor of a schedule.
func (a *API) handlePreviewSchedule(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	zone := q.Get("timezone")
	if zone == "" {
		zone = "UTC"
	}
	spec, err := schedule.Parse(q.Get("cron"), zone)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	n, _ := strconv.Atoi(q.Get("count"))
	if n <= 0 || n > 20 {
		n = 5
	}
	writeJSON(w, http.StatusOK, map[string]any{"times": spec.Next(time.Now(), n)})
}
