package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

// roomTopic is the hub key of a room's change notifications.
func roomTopic(taskID string) string { return "room:" + taskID }

// reconcile runs the engine for a task after a fact about it changed. The
// change itself is already stored, so a failure here is logged and the next
// sweep tries again.
func (a *API) reconcile(r *http.Request, taskID string) {
	if taskID == "" {
		return
	}
	if err := a.engine.Reconcile(r.Context(), taskID); err != nil && !errors.Is(err, engine.ErrNotFound) {
		slog.Warn("reconcile", "task", taskID, "err", err)
	}
}

// RunSweeper reconciles every task that can have work at an interval, until
// ctx ends. It covers what no request triggers: timeouts, wait steps, and a
// task that was in a trigger state before its workflow was enabled.
func (a *API) RunSweeper(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.relayOwners(ctx, "")
			if err := a.engine.Sweep(ctx); err != nil {
				slog.Warn("sweep", "err", err)
			}
			if err := a.engine.SweepBots(ctx); err != nil {
				slog.Warn("sweep bots", "err", err)
			}
			if _, err := a.store.SweepOrphanBotScans(ctx, time.Now().UTC()); err != nil {
				slog.Warn("sweep orphan bot scans", "err", err)
			}
		}
	}
}

func writeEngineErr(w http.ResponseWriter, err error) {
	var incomplete *engine.IncompleteError
	switch {
	case errors.Is(err, store.ErrForbidden):
		writeStoreErr(w, err)
	case errors.As(err, &incomplete):
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, engine.ErrNotFound), errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not found")
	case errors.Is(err, engine.ErrNoActiveRun), errors.Is(err, engine.ErrNotExpecting), errors.Is(err, engine.ErrInvalidAction):
		writeErr(w, http.StatusConflict, err.Error())
	default:
		writeErr(w, http.StatusInternalServerError, err.Error())
	}
}

// actor names who makes a request: "user" for a person, with the id of the
// user, "owner" for the owner of a task during its turn, "agent" for a
// handler during its turn. The CLI sends the token of the turn when an agent
// runs it.
func (a *API) actor(r *http.Request) engine.Actor {
	role, _, ok := a.store.TurnActor(r.Context(), r.Header.Get("X-Cotask-Turn-Token"))
	switch {
	case !ok:
		return engine.Person(userIDFrom(r.Context()))
	case role == engine.OwnerRole:
		return engine.Actor{By: engine.OwnerRole}
	case role == engine.BotRole:
		return engine.Actor{By: engine.BotRole}
	default:
		return engine.Actor{By: "agent"}
	}
}

func (a *API) handleGetRoom(w http.ResponseWriter, r *http.Request) {
	room, err := a.store.GetRoom(r.Context(), taskIDFrom(r))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, room)
}

func (a *API) handleListRoomEvents(w http.ResponseWriter, r *http.Request) {
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	events, err := a.store.ListRoomEvents(r.Context(), taskIDFrom(r), after)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, events)
}

type roomMessageRequest struct {
	Text string `json:"text"`
}

func (a *API) handlePostRoomMessage(w http.ResponseWriter, r *http.Request) {
	var req roomMessageRequest
	if err := decode(r, &req); err != nil || strings.TrimSpace(req.Text) == "" {
		writeErr(w, http.StatusBadRequest, "text is required")
		return
	}
	clientID := chi.URLParam(r, "clientId")
	if !validClientID(clientID) {
		writeErr(w, http.StatusBadRequest, "invalid client id")
		return
	}
	by := a.actor(r)
	if clientID != "" && by.UserID == "" {
		writeErr(w, http.StatusBadRequest, "only a person sends a message with a client id")
		return
	}
	if err := a.engine.PostMessageOnce(ownerWriteContext(r), taskIDFrom(r), by, strings.TrimSpace(req.Text), clientID); err != nil {
		writeEngineErr(w, err)
		return
	}
	if clientID != "" {
		a.handleRoomReceipt(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleRoomReceipt tells whether the room has the message of the caller
// with a client id, and returns it (ADR 0017).
func (a *API) handleRoomReceipt(w http.ResponseWriter, r *http.Request) {
	clientID := chi.URLParam(r, "clientId")
	if clientID == "" || !validClientID(clientID) {
		writeErr(w, http.StatusBadRequest, "invalid client id")
		return
	}
	event, err := a.store.RoomReceipt(r.Context(), taskIDFrom(r), userIDFrom(r.Context()), clientID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"accepted": event != nil, "event": event})
}

type roomResolveRequest struct {
	Action  string `json:"action"`
	Verdict string `json:"verdict"`
}

func (a *API) handleResolveRoom(w http.ResponseWriter, r *http.Request) {
	var req roomResolveRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := a.engine.Resolve(ownerWriteContext(r), taskIDFrom(r), a.actor(r), req.Action, req.Verdict); err != nil {
		writeEngineErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleAnswerOwnerAsk(w http.ResponseWriter, r *http.Request) {
	var req answerAskRequest
	if err := decode(r, &req); err != nil || len(req.Answers) == 0 {
		writeErr(w, http.StatusBadRequest, "answers are required")
		return
	}
	allAnswered, err := a.engine.AnswerOwnerAsk(ownerWriteContext(r), taskIDFrom(r), engine.Person(userIDFrom(r.Context())), toEngineAnswers(req.Answers))
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"allAnswered": allAnswered})
}

// handleRoomStream is a long-lived SSE stream that tells a client when the
// room of a task changed. The client then reads the room and the events
// after the seq it has. Auth is by header or ?token=, as for the chat stream;
// the team is in the header or in ?team=.
func (a *API) handleRoomStream(w http.ResponseWriter, r *http.Request) {
	token := bearerToken(r)
	if token == "" {
		token = r.URL.Query().Get("token")
	}
	userID, err := a.authenticate(r.Context(), token)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	team, err := a.requestTeam(r, userID)
	if err != nil {
		writeTeamErr(w, err)
		return
	}
	task, err := a.store.TeamTask(r.Context(), team.ID, chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	taskID := task.ID

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	_ = rc.Flush()

	sub, unsub := a.hub.Subscribe(roomTopic(taskID))
	defer unsub()
	ka := time.NewTicker(15 * time.Second)
	defer ka.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-sub:
			if !ok {
				return
			}
			writeSSE(w, rc, "", ev.Event, ev.Data)
		case <-ka.C:
			if _, err := io.WriteString(w, ":keepalive\n\n"); err != nil {
				return
			}
			_ = rc.Flush()
		}
	}
}

type deliverRequest struct {
	Verdict string `json:"verdict"`
	Body    string `json:"body"`
	// The answers that a person can pick, for a question of the bot or owner.
	Options     []string                    `json:"options"`
	Recommended int                         `json:"recommended"`
	Questions   []models.StructuredQuestion `json:"questions"`
}

// handleDeliver accepts the delivery of a turn. The bearer token is the turn
// token that the engine gave to the agent's process, not a user token: it
// authorizes exactly one thing, the delivery of that turn.
func (a *API) handleDeliver(w http.ResponseWriter, r *http.Request) {
	token := bearerToken(r)
	if token == "" {
		writeErr(w, http.StatusUnauthorized, "missing turn token")
		return
	}
	var req deliverRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	qs := engineQuestionsFromModel(req.Questions)
	if bt, err := a.store.BotTurnOf(r.Context(), token); err == nil && bt != nil {
		if bt.Role == engine.BotScanRole {
			if err := a.engine.DeliverBotScan(r.Context(), token, strings.TrimSpace(req.Verdict), req.Body); err != nil {
				writeEngineErr(w, err)
				return
			}
			writeJSON(w, http.StatusOK, map[string]string{"status": "accepted"})
			return
		}
		_, err := a.engine.DeliverBot(r.Context(), token, engine.BotDelivery{
			Verdict: strings.TrimSpace(req.Verdict), Body: req.Body, Options: req.Options, Recommended: req.Recommended, Questions: qs,
		})
		if err != nil {
			writeEngineErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "accepted"})
		return
	}
	taskID, err := a.engine.DeliverWithAsk(r.Context(), token, strings.TrimSpace(req.Verdict), req.Body, req.Options, req.Recommended, qs)
	if err != nil {
		if errors.Is(err, engine.ErrNotFound) {
			writeErr(w, http.StatusUnauthorized, "the turn token is not valid")
			return
		}
		writeEngineErr(w, err)
		return
	}
	if taskID != "" {
		a.relayOwners(r.Context(), taskID)
		a.linkPullRequests(r, taskID, req.Body)
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "accepted"})
}

func (a *API) relayOwners(ctx context.Context, task string) {
	if err := a.store.RelayOwners(ctx, task, func(project string) { a.engine.OnBotChange(project, false) }); err != nil {
		slog.Warn("relay owner delivery", "task", task, "err", err)
	}
}
