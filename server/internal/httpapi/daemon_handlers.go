package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

func (a *API) handleDaemonRegister(w http.ResponseWriter, r *http.Request) {
	var req models.RegisterRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	userID := userIDFrom(r.Context())
	runtimes, err := a.store.RegisterDaemon(r.Context(), userID, req)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	// A daemon registers when it starts. The jobs it had claimed before are
	// gone with its old process: fail them, so that their runs can retry and
	// their agents are free again.
	ended, err := a.store.FailOrphanJobs(r.Context(), userID, req.DaemonID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	a.reconcileEndedJobs(r, ended)
	writeJSON(w, http.StatusOK, models.RegisterResponse{Runtimes: runtimes})
}

// handleDaemonAddRuntimes adds the agent CLIs that a running daemon found
// after its registration. Unlike a registration it does not fail the jobs of
// the daemon: they still run.
func (a *API) handleDaemonAddRuntimes(w http.ResponseWriter, r *http.Request) {
	var req models.RegisterRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	runtimes, err := a.store.RegisterDaemon(r.Context(), userIDFrom(r.Context()), req)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, models.RegisterResponse{Runtimes: runtimes})
}

func (a *API) handleDaemonHeartbeat(w http.ResponseWriter, r *http.Request) {
	var req models.HeartbeatRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	gone, err := a.store.HeartbeatRuntimes(r.Context(), userIDFrom(r.Context()), req.RuntimeIDs)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, models.HeartbeatResponse{Status: "ok", GoneRuntimes: gone})
}

func (a *API) handleDaemonClaim(w http.ResponseWriter, r *http.Request) {
	task, quarantined, err := a.store.ClaimTaskWithQuarantine(r.Context(), userIDFrom(r.Context()), chi.URLParam(r, "rid"))
	for _, q := range quarantined {
		slog.Warn("claim: quarantined malformed job", "task", q.TaskID, "err", q.Error)
		a.hub.Publish(q.TaskID, "error", map[string]any{
			"taskId":        q.TaskID,
			"failureReason": q.FailureReason,
			"error":         q.Error,
			"messageId":     q.MessageID,
		})
		a.reconcile(r, q.RoomTaskID)
		if q.BotProjectID != "" {
			if rerr := a.engine.ReconcileBotChat(r.Context(), q.BotProjectID, q.BotChatID); rerr != nil && !errors.Is(rerr, engine.ErrNotFound) {
				slog.Warn("reconcile bot", "project", q.BotProjectID, "chat", q.BotChatID, "err", rerr)
			}
		}
	}
	var failed *store.JobFailedError
	if errors.As(err, &failed) {
		// The job could not run and is failed; its run tells why.
		slog.Warn("claim", "err", err)
		a.reconcile(r, failed.RoomTaskID)
		writeJSON(w, http.StatusOK, models.ClaimResponse{})
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, models.ClaimResponse{Task: task})
}

func (a *API) handleDaemonStart(w http.ResponseWriter, r *http.Request) {
	tid := chi.URLParam(r, "tid")
	if err := a.store.StartTask(r.Context(), userIDFrom(r.Context()), tid); err != nil {
		writeStoreErr(w, err)
		return
	}
	// Carry the task id so the web's pending-task cache (keyed on it for the
	// running indicator, live timeline and cancel control) is not clobbered.
	a.hub.Publish(tid, "status", map[string]any{"taskId": tid, "status": "running"})
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleDaemonSession(w http.ResponseWriter, r *http.Request) {
	var req models.SessionRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := a.store.SetTaskSession(r.Context(), userIDFrom(r.Context()), chi.URLParam(r, "tid"), req.SessionID, req.WorkDir); err != nil {
		writeStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleDaemonMessages(w http.ResponseWriter, r *http.Request) {
	tid := chi.URLParam(r, "tid")
	var req models.TaskMessageBatch
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	msgs, err := a.store.AddTaskMessages(r.Context(), userIDFrom(r.Context()), tid, req.Messages)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	for _, m := range msgs {
		a.hub.Publish(tid, "task_message", m)
	}
	a.publishBotOutput(r, tid, msgs)
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleDaemonStatus(w http.ResponseWriter, r *http.Request) {
	status, err := a.store.TaskStatus(r.Context(), userIDFrom(r.Context()), chi.URLParam(r, "tid"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, models.StatusResponse{Status: status})
}

// handleDaemonInputs lists live mid-turn inputs for a running bot turn (Home
// Channel or topic chat) or a steered workflow handler turn.
func (a *API) handleDaemonInputs(w http.ResponseWriter, r *http.Request) {
	tid := chi.URLParam(r, "tid")
	target, err := a.store.GetJobTarget(r.Context(), userIDFrom(r.Context()), tid)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	out := models.TurnInputsResponse{Inputs: []models.TurnInput{}}
	switch {
	case target.Role == engine.BotRole && target.ProjectID != "":
		inputs, err := a.engine.BotInputsForChat(r.Context(), target.ProjectID, target.ChatID, tid)
		if err != nil {
			writeEngineErr(w, err)
			return
		}
		for _, in := range inputs {
			out.Inputs = append(out.Inputs, models.TurnInput{ID: strconv.FormatInt(in.Seq, 10), Text: in.Text})
		}
	case target.RoomTaskID != "" && target.Role != engine.OwnerRole:
		inputs, err := a.engine.RoomSteerInputs(r.Context(), target.RoomTaskID, tid)
		if err != nil {
			writeEngineErr(w, err)
			return
		}
		for _, in := range inputs {
			out.Inputs = append(out.Inputs, models.TurnInput{ID: strconv.FormatInt(in.Seq, 10), Text: in.Text})
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// handleDaemonAckInputs records the inputs that the agent of a running turn
// accepted. A turn that ended or has no matching input refuses them with 409.
func (a *API) handleDaemonAckInputs(w http.ResponseWriter, r *http.Request) {
	tid := chi.URLParam(r, "tid")
	var req models.TurnInputAck
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	seqs := make([]int64, 0, len(req.IDs))
	for _, id := range req.IDs {
		seq, err := strconv.ParseInt(id, 10, 64)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "invalid input id "+strconv.Quote(id))
			return
		}
		seqs = append(seqs, seq)
	}
	target, err := a.store.GetJobTarget(r.Context(), userIDFrom(r.Context()), tid)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	switch {
	case target.Role == engine.BotRole && target.ProjectID != "":
		if err := a.engine.AcceptBotInputsForChat(r.Context(), target.ProjectID, target.ChatID, tid, seqs); err != nil {
			writeEngineErr(w, err)
			return
		}
	case target.RoomTaskID != "" && target.Role != engine.OwnerRole:
		if err := a.engine.AcceptRoomSteerInputs(r.Context(), target.RoomTaskID, tid, seqs); err != nil {
			writeEngineErr(w, err)
			return
		}
	default:
		writeErr(w, http.StatusConflict, "the job takes no input")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type usageRequest struct {
	Usage []models.TaskUsage `json:"usage"`
}

func (a *API) handleDaemonUsage(w http.ResponseWriter, r *http.Request) {
	var req usageRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := a.store.AddTaskUsage(r.Context(), userIDFrom(r.Context()), chi.URLParam(r, "tid"), req.Usage); err != nil {
		writeStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleDaemonComplete(w http.ResponseWriter, r *http.Request) {
	tid := chi.URLParam(r, "tid")
	userID := userIDFrom(r.Context())
	var req models.CompleteRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	res, err := a.store.CompleteTask(r.Context(), userID, tid, req.Output, req.SessionID, req.WorkDir)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if len(req.Usage) > 0 {
		_ = a.store.AddTaskUsage(r.Context(), userID, tid, req.Usage)
	}
	a.hub.Publish(tid, "done", map[string]any{
		"taskId":    tid,
		"messageId": res.MessageID,
		"elapsedMs": res.ElapsedMs,
	})
	a.reconcile(r, res.RoomTaskID)
	if res.BotProjectID != "" {
		if err := a.engine.ReconcileBotChat(r.Context(), res.BotProjectID, res.BotChatID); err != nil && !errors.Is(err, engine.ErrNotFound) {
			slog.Warn("reconcile bot", "project", res.BotProjectID, "chat", res.BotChatID, "err", err)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleDaemonFail(w http.ResponseWriter, r *http.Request) {
	tid := chi.URLParam(r, "tid")
	var req models.FailRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	res, err := a.store.FailTask(r.Context(), userIDFrom(r.Context()), tid, req.Error, req.FailureReason, req.SessionID, req.WorkDir)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	a.hub.Publish(tid, "error", map[string]any{
		"taskId":        tid,
		"failureReason": req.FailureReason,
		"error":         req.Error,
		"messageId":     res.MessageID,
	})
	a.reconcile(r, res.RoomTaskID)
	if res.BotProjectID != "" {
		if err := a.engine.ReconcileBotChat(r.Context(), res.BotProjectID, res.BotChatID); err != nil && !errors.Is(err, engine.ErrNotFound) {
			slog.Warn("reconcile bot", "project", res.BotProjectID, "chat", res.BotChatID, "err", err)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
