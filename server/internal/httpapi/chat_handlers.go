package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gump/cotask/server/internal/models"
)

// ── Sessions ────────────────────────────────────────────────────────────────

type createSessionRequest struct {
	AgentID string `json:"agentId"`
	Title   string `json:"title"`
}

func (a *API) handleCreateChatSession(w http.ResponseWriter, r *http.Request) {
	var req createSessionRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(req.AgentID) == "" {
		writeErr(w, http.StatusBadRequest, "agentId is required")
		return
	}
	cs, err := a.store.CreateChatSession(r.Context(), userIDFrom(r.Context()), req.AgentID, strings.TrimSpace(req.Title))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, cs)
}

func (a *API) handleListChatSessions(w http.ResponseWriter, r *http.Request) {
	sessions, err := a.store.ListChatSessions(r.Context(), userIDFrom(r.Context()))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sessions)
}

func (a *API) handleGetChatSession(w http.ResponseWriter, r *http.Request) {
	cs, err := a.store.GetChatSession(r.Context(), userIDFrom(r.Context()), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cs)
}

type updateSessionRequest struct {
	Title string `json:"title"`
}

func (a *API) handleUpdateChatSession(w http.ResponseWriter, r *http.Request) {
	var req updateSessionRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	cs, err := a.store.UpdateChatSession(r.Context(), userIDFrom(r.Context()), chi.URLParam(r, "id"), strings.TrimSpace(req.Title))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cs)
}

func (a *API) handleDeleteChatSession(w http.ResponseWriter, r *http.Request) {
	if err := a.store.DeleteChatSession(r.Context(), userIDFrom(r.Context()), chi.URLParam(r, "id")); err != nil {
		writeStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ── Messages ────────────────────────────────────────────────────────────────

func (a *API) handleListChatMessages(w http.ResponseWriter, r *http.Request) {
	msgs, err := a.store.ListChatMessages(r.Context(), userIDFrom(r.Context()), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, msgs)
}

type sendMessageRequest struct {
	Content string `json:"content"`
}

func (a *API) handleSendChatMessage(w http.ResponseWriter, r *http.Request) {
	var req sendMessageRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(req.Content) == "" {
		writeErr(w, http.StatusBadRequest, "content is required")
		return
	}
	clientID := chi.URLParam(r, "clientId")
	if !validClientID(clientID) {
		writeErr(w, http.StatusBadRequest, "invalid client id")
		return
	}
	res, err := a.store.SendChatMessageOnce(r.Context(), userIDFrom(r.Context()), chi.URLParam(r, "id"), req.Content, clientID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	status := http.StatusCreated
	if res.Replayed {
		status = http.StatusOK
	}
	writeJSON(w, status, map[string]any{
		"messageId": res.MessageID,
		"taskId":    res.TaskID,
		"createdAt": res.CreatedAt,
	})
}

// handleChatReceipt tells whether the server has the message of a client
// id in a session (ADR 0017).
func (a *API) handleChatReceipt(w http.ResponseWriter, r *http.Request) {
	clientID := chi.URLParam(r, "clientId")
	if !validClientID(clientID) || clientID == "" {
		writeErr(w, http.StatusBadRequest, "invalid client id")
		return
	}
	res, err := a.store.ChatReceipt(r.Context(), userIDFrom(r.Context()), chi.URLParam(r, "id"), clientID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if res == nil {
		writeJSON(w, http.StatusOK, map[string]any{"accepted": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"accepted": true, "messageId": res.MessageID, "taskId": res.TaskID, "createdAt": res.CreatedAt,
	})
}

type pendingTaskResponse struct {
	TaskID    *string    `json:"taskId,omitempty"`
	Status    *string    `json:"status,omitempty"`
	CreatedAt *time.Time `json:"createdAt,omitempty"`
}

func (a *API) handlePendingTask(w http.ResponseWriter, r *http.Request) {
	userID := userIDFrom(r.Context())
	sessionID := chi.URLParam(r, "id")
	if _, err := a.store.GetChatSession(r.Context(), userID, sessionID); err != nil {
		writeStoreErr(w, err)
		return
	}
	t, err := a.store.PendingTaskForSession(r.Context(), userID, sessionID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if t == nil {
		writeJSON(w, http.StatusOK, pendingTaskResponse{})
		return
	}
	created := t.CreatedAt
	writeJSON(w, http.StatusOK, pendingTaskResponse{TaskID: &t.ID, Status: &t.Status, CreatedAt: &created})
}

func (a *API) handleMarkChatRead(w http.ResponseWriter, r *http.Request) {
	if err := a.store.MarkChatRead(r.Context(), userIDFrom(r.Context()), chi.URLParam(r, "id")); err != nil {
		writeStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ── Task timeline (chat side) ───────────────────────────────────────────────

func (a *API) handleTaskMessages(w http.ResponseWriter, r *http.Request) {
	// -1 and not 0: older daemons numbered the first entry 0.
	msgs, err := a.store.ListTaskMessages(r.Context(), userIDFrom(r.Context()), chi.URLParam(r, "id"), -1)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, msgs)
}

func (a *API) handleCancelTask(w http.ResponseWriter, r *http.Request) {
	userID, jobID := userIDFrom(r.Context()), chi.URLParam(r, "id")
	if err := a.store.CancelTask(r.Context(), userID, jobID); err != nil {
		writeStoreErr(w, err)
		return
	}
	// A stopped turn of a run changes what the run waits for.
	if taskID, err := a.store.JobRoomTask(r.Context(), userID, jobID); err == nil {
		a.reconcile(r, taskID)
	}
	w.WriteHeader(http.StatusNoContent)
}

// ── SSE stream ──────────────────────────────────────────────────────────────

// handleChatStream serves a session's live execution stream. It authenticates
// from the Authorization header or a ?token= query param (EventSource cannot
// set headers), replays persisted timeline entries after Last-Event-ID, then
// forwards live hub events until the client disconnects.
func (a *API) handleChatStream(w http.ResponseWriter, r *http.Request) {
	token := bearerToken(r)
	if token == "" {
		token = r.URL.Query().Get("token")
	}
	userID, err := a.authenticate(r.Context(), token)
	if err != nil {
		writeAuthErr(w, err)
		return
	}
	sessionID := chi.URLParam(r, "id")
	if _, err := a.store.GetChatSession(r.Context(), userID, sessionID); err != nil {
		writeStoreErr(w, err)
		return
	}

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	_ = rc.Flush()

	ctx := r.Context()

	// The stream is per-session, but progress is published per-task. Track the
	// current task and resubscribe when a newer chat turn enqueues a new task,
	// so multi-turn conversations (and streams opened before the first send)
	// keep streaming live. seq is per-task, so the replay cursor resets on each
	// switch.
	var (
		curTaskID string
		lastSeq   int
		sub       <-chan hubEvent
		unsub     func()
	)
	defer func() {
		if unsub != nil {
			unsub()
		}
	}()

	// switchTask points the stream at taskID, replaying persisted timeline
	// entries the client has not yet seen (from fromSeq) before going live.
	switchTask := func(taskID string, fromSeq int) {
		if unsub != nil {
			unsub()
			unsub = nil
			sub = nil
		}
		curTaskID = taskID
		lastSeq = fromSeq
		if taskID == "" {
			return
		}
		ch, cancel := a.hub.Subscribe(taskID)
		unsub = cancel
		sub = ch
		if msgs, err := a.store.ListTaskMessages(ctx, userID, taskID, lastSeq); err == nil {
			for _, m := range msgs {
				writeSSE(w, rc, strconv.Itoa(m.Seq), "task_message", m)
				if m.Seq > lastSeq {
					lastSeq = m.Seq
				}
			}
		}
	}

	if t, err := a.store.LatestTaskForSession(ctx, userID, sessionID); err == nil && t != nil {
		switchTask(t.ID, parseLastEventID(r))
	}

	poll := time.NewTicker(2 * time.Second)
	defer poll.Stop()
	ka := time.NewTicker(15 * time.Second)
	defer ka.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-sub:
			if !ok {
				sub = nil
				continue
			}
			id := ev.ID
			if ev.Event == "task_message" {
				if tm, ok := ev.Data.(models.TaskMessage); ok {
					if tm.Seq <= lastSeq {
						continue
					}
					lastSeq = tm.Seq
					id = strconv.Itoa(tm.Seq)
				}
			}
			writeSSE(w, rc, id, ev.Event, ev.Data)
		case <-poll.C:
			// A newer chat turn enqueues a new task; follow it live.
			if t, err := a.store.LatestTaskForSession(ctx, userID, sessionID); err == nil && t != nil && t.ID != curTaskID {
				switchTask(t.ID, 0)
			}
		case <-ka.C:
			if _, err := io.WriteString(w, ":keepalive\n\n"); err != nil {
				return
			}
			_ = rc.Flush()
		}
	}
}

func parseLastEventID(r *http.Request) int {
	v := r.Header.Get("Last-Event-ID")
	if v == "" {
		v = r.URL.Query().Get("lastEventId")
	}
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0
	}
	return n
}

// writeSSE writes one id/event/data frame and flushes.
func writeSSE(w io.Writer, rc *http.ResponseController, id, event string, data any) {
	var buf bytes.Buffer
	if id != "" {
		buf.WriteString("id: ")
		buf.WriteString(id)
		buf.WriteByte('\n')
	}
	buf.WriteString("event: ")
	buf.WriteString(event)
	buf.WriteByte('\n')
	b, err := json.Marshal(data)
	if err != nil {
		b = []byte("null")
	}
	buf.WriteString("data: ")
	buf.Write(b)
	buf.WriteString("\n\n")
	if _, err := w.Write(buf.Bytes()); err != nil {
		return
	}
	_ = rc.Flush()
}
