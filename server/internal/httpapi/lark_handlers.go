package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/gump/cotask/server/internal/lark"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/secretbox"
	"github.com/gump/cotask/server/internal/store"
)

func (a *API) larkWebhookURL() string {
	return a.cfg.AppURL + "/api/lark/events"
}

func (a *API) handleListLarkBindings(w http.ResponseWriter, r *http.Request) {
	bindings, err := a.store.ListLarkBindings(r.Context(), teamIDFrom(r.Context()))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	url := a.larkWebhookURL()
	for i := range bindings {
		bindings[i].WebhookURL = url
	}
	writeJSON(w, http.StatusOK, bindings)
}

type larkCreateRequest struct {
	Name              string  `json:"name"`
	AppID             string  `json:"appId"`
	AppSecret         string  `json:"appSecret"`
	VerificationToken string  `json:"verificationToken"`
	EncryptKey        string  `json:"encryptKey"`
	DefaultChatID     string  `json:"defaultChatId"`
	Region            string  `json:"region"`
	AgentID           *string `json:"agentId"`
	ProjectID         *string `json:"projectId"`
}

func (a *API) handleCreateLarkBinding(w http.ResponseWriter, r *http.Request) {
	var req larkCreateRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	req.AppID = strings.TrimSpace(req.AppID)
	req.AppSecret = strings.TrimSpace(req.AppSecret)
	if req.AppID == "" || req.AppSecret == "" {
		writeErr(w, http.StatusBadRequest, "appId and appSecret are required")
		return
	}
	if strings.TrimSpace(req.VerificationToken) == "" {
		writeErr(w, http.StatusBadRequest, "verificationToken is required")
		return
	}
	region := req.Region
	if region == "" {
		region = "feishu"
	}
	if region != "feishu" && region != "lark" {
		writeErr(w, http.StatusBadRequest, "region must be feishu or lark")
		return
	}
	if req.AgentID != nil && strings.TrimSpace(*req.AgentID) == "" {
		req.AgentID = nil
	}
	if req.ProjectID != nil && strings.TrimSpace(*req.ProjectID) == "" {
		req.ProjectID = nil
	}
	if req.AgentID != nil {
		trimmed := strings.TrimSpace(*req.AgentID)
		req.AgentID = &trimmed
		if !a.mayAnswerLarkWith(w, r, trimmed) {
			return
		}
	}
	if req.ProjectID != nil {
		trimmed := strings.TrimSpace(*req.ProjectID)
		req.ProjectID = &trimmed
		if !a.validateLarkProjectAgent(w, r, trimmed, req.AgentID) {
			return
		}
	}
	if a.larkKey == nil {
		writeErr(w, http.StatusInternalServerError, "lark secret key is not configured")
		return
	}

	// Validate credentials and resolve the bot identity.
	botOpenID, err := a.lark.GetBotInfo(r.Context(), region, req.AppID, req.AppSecret)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "failed to validate lark credentials: "+err.Error())
		return
	}

	enc, err := secretbox.Seal(a.larkKey, []byte(req.AppSecret))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "failed to encrypt app secret")
		return
	}

	binding, err := a.store.CreateLarkBinding(r.Context(), userIDFrom(r.Context()), teamIDFrom(r.Context()), store.LarkBindingInput{
		Name:               strings.TrimSpace(req.Name),
		AppID:              req.AppID,
		AppSecretEncrypted: enc,
		VerificationToken:  strings.TrimSpace(req.VerificationToken),
		EncryptKey:         strings.TrimSpace(req.EncryptKey),
		BotOpenID:          botOpenID,
		DefaultChatID:      strings.TrimSpace(req.DefaultChatID),
		Region:             region,
		AgentID:            req.AgentID,
		ProjectID:          req.ProjectID,
	})
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			writeErr(w, http.StatusConflict, "a binding for that appId already exists")
			return
		}
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	binding.WebhookURL = a.larkWebhookURL()
	writeJSON(w, http.StatusCreated, binding)
}

// mayAnswerLarkWith tells if the agent may answer the messages of a binding
// that the user of the request creates. The messages run in a chat of that
// user, and a chat takes only an agent that the user owns, so an agent that
// is shared with the team is not enough. It writes the response when not:
// 404 for an agent that is not in the team, 403 for an agent of another user.
func (a *API) mayAnswerLarkWith(w http.ResponseWriter, r *http.Request, agentID string) bool {
	ag, err := a.store.GetAgent(r.Context(), teamIDFrom(r.Context()), agentID)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "the agent does not exist in this team")
		return false
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return false
	}
	if ag.OwnerID != userIDFrom(r.Context()) {
		writeErr(w, http.StatusForbidden, "a Lark binding can use only your own agent")
		return false
	}
	return true
}

// validateLarkProjectAgent confirms that projectID is an active project in the
// team whose configured bot agent matches agentID.
func (a *API) validateLarkProjectAgent(w http.ResponseWriter, r *http.Request, projectID string, agentID *string) bool {
	if agentID == nil || strings.TrimSpace(*agentID) == "" {
		writeErr(w, http.StatusBadRequest, "a pinned project requires an agentId")
		return false
	}
	p, err := a.store.GetProject(r.Context(), teamIDFrom(r.Context()), projectID)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusBadRequest, "the project does not exist in this team")
		return false
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return false
	}
	if p.Status != models.ProjectActive {
		writeErr(w, http.StatusBadRequest, "the project is archived")
		return false
	}
	if p.BotAgentID == nil || *p.BotAgentID != *agentID {
		writeErr(w, http.StatusBadRequest, "the selected agent is not the bot of this project")
		return false
	}
	return true
}

func (a *API) handleUpdateLarkBinding(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	teamID := teamIDFrom(r.Context())
	cur, err := a.store.GetLarkBinding(r.Context(), teamID, id)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	var raw map[string]json.RawMessage
	if err := decode(r, &raw); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	var namePtr *string
	var agentPatch **string
	var projectPatch **string
	for k, v := range raw {
		switch k {
		case "name":
			var s string
			if err := json.Unmarshal(v, &s); err != nil {
				writeErr(w, http.StatusBadRequest, "name must be a string")
				return
			}
			s = strings.TrimSpace(s)
			namePtr = &s
		case "agentId":
			var s *string
			if err := json.Unmarshal(v, &s); err != nil {
				writeErr(w, http.StatusBadRequest, "agentId must be a string or null")
				return
			}
			s = emptyToNil(s)
			agentPatch = &s
		case "projectId":
			var s *string
			if err := json.Unmarshal(v, &s); err != nil {
				writeErr(w, http.StatusBadRequest, "projectId must be a string or null")
				return
			}
			s = emptyToNil(s)
			projectPatch = &s
		default:
			writeErr(w, http.StatusBadRequest, "unknown field "+k)
			return
		}
	}
	effAgent := cur.AgentID
	if agentPatch != nil {
		effAgent = *agentPatch
		if effAgent != nil && !a.mayAnswerLarkWith(w, r, *effAgent) {
			return
		}
	}
	effProject := cur.ProjectID
	if projectPatch != nil {
		effProject = *projectPatch
	}
	if effProject != nil {
		if !a.validateLarkProjectAgent(w, r, *effProject, effAgent) {
			return
		}
	}
	updated, err := a.store.UpdateLarkBinding(r.Context(), teamID, id, namePtr, agentPatch, projectPatch)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	updated.WebhookURL = a.larkWebhookURL()
	writeJSON(w, http.StatusOK, updated)
}

func (a *API) handleDeleteLarkBinding(w http.ResponseWriter, r *http.Request) {
	if err := a.store.DeleteLarkBinding(r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "id")); err != nil {
		writeStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleLarkEvents is the PUBLIC inbound webhook (no JWT). It decrypts the
// envelope when needed, answers url_verification, dedups by event id, and
// best-effort enqueues inbound messages to the bound agent. It always returns
// 200 quickly so the platform does not retry.
func (a *API) handleLarkEvents(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))

	payload := body
	var outer struct {
		Encrypt string `json:"encrypt"`
	}
	_ = json.Unmarshal(body, &outer)
	if outer.Encrypt != "" {
		pt, ok := a.decryptLark(r.Context(), outer.Encrypt)
		if !ok {
			larkAck(w)
			return
		}
		payload = pt
	}

	var ev struct {
		Type      string `json:"type"`
		Challenge string `json:"challenge"`
		Token     string `json:"token"`
		Schema    string `json:"schema"`
		Header    struct {
			EventID   string `json:"event_id"`
			EventType string `json:"event_type"`
			AppID     string `json:"app_id"`
			Token     string `json:"token"`
		} `json:"header"`
		Event json.RawMessage `json:"event"`
	}
	_ = json.Unmarshal(payload, &ev)

	if ev.Type == "url_verification" {
		writeJSON(w, http.StatusOK, map[string]string{"challenge": ev.Challenge})
		return
	}

	var row *store.LarkBindingRow
	switch {
	case ev.Header.AppID != "":
		row, _ = a.store.GetLarkBindingByAppID(r.Context(), ev.Header.AppID)
	case ev.Token != "":
		row, _ = a.store.GetLarkBindingByToken(r.Context(), ev.Token)
	case ev.Header.Token != "":
		row, _ = a.store.GetLarkBindingByToken(r.Context(), ev.Header.Token)
	}
	// The binding finds the team; a binding of no team takes no event.
	if row == nil || row.TeamID == "" {
		larkAck(w)
		return
	}

	if ev.Header.EventID != "" {
		isNew, err := a.store.DedupLarkInbound(r.Context(), row.AppID, ev.Header.EventID)
		if err == nil && !isNew {
			larkAck(w)
			return
		}
	}

	if ev.Header.EventType == "im.message.receive_v1" && row.AgentID != nil {
		a.enqueueLarkMessage(r.Context(), row, ev.Event)
	}
	larkAck(w)
}

func larkAck(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, map[string]any{})
}

// decryptLark tries each active binding's encrypt key until one decrypts the
// envelope to valid JSON (the app_id is itself encrypted, so we cannot route
// first).
func (a *API) decryptLark(ctx context.Context, encrypted string) ([]byte, bool) {
	rows, err := a.store.ListLarkBindingRows(ctx)
	if err != nil {
		return nil, false
	}
	for _, row := range rows {
		if row.EncryptKey == "" {
			continue
		}
		if pt, err := lark.Decrypt(row.EncryptKey, encrypted); err == nil && json.Valid(pt) {
			return pt, true
		}
	}
	return nil, false
}

// enqueueLarkMessage lands an inbound text message on the bound agent's session.
func (a *API) enqueueLarkMessage(ctx context.Context, row *store.LarkBindingRow, raw json.RawMessage) {
	if row.AgentID == nil {
		return
	}
	var msg struct {
		Message struct {
			ChatID      string `json:"chat_id"`
			ThreadID    string `json:"thread_id"`
			RootID      string `json:"root_id"`
			Content     string `json:"content"`
			MessageType string `json:"message_type"`
			Mentions    []struct {
				Key  string `json:"key"`
				Name string `json:"name"`
				ID   struct {
					OpenID  string `json:"open_id"`
					UnionID string `json:"union_id"`
					UserID  string `json:"user_id"`
				} `json:"id"`
			} `json:"mentions"`
		} `json:"message"`
	}
	if err := json.Unmarshal(raw, &msg); err != nil {
		return
	}
	text := extractLarkText(msg.Message.Content, msg.Message.MessageType)
	if text == "" {
		return
	}
	threadID := msg.Message.ThreadID
	if threadID == "" {
		threadID = msg.Message.RootID
	}
	if msg.Message.ChatID != "" {
		projectID, ambiguous, stalePin, err := a.store.ResolveLarkProject(ctx, row.TeamID, *row.AgentID, row.ProjectID)
		if err != nil {
			slog.Warn("lark: resolve project for mute check", "err", err)
			return
		}
		if stalePin {
			// Pinned project is archived or no longer served by this agent;
			// fail closed without mutating mutes or delivering messages.
			slog.Warn("lark: pinned project no longer matches binding agent", "binding", row.ID)
			return
		}
		if ambiguous {
			// Multiple projects share this agent without a pinned binding project;
			// fail closed when any sharing project muted this thread and refuse
			// destructive cross-project unmuting.
			if muted, merr := a.store.AnySharedAgentProjectMuted(ctx, row.TeamID, *row.AgentID, msg.Message.ChatID, threadID); merr != nil || muted {
				return
			}
		} else {
			muted, merr := a.store.IsLarkThreadMutedForProject(ctx, row.TeamID, projectID, msg.Message.ChatID, threadID)
			if merr != nil {
				slog.Warn("lark: check thread mute", "err", merr)
				return
			}
			if muted {
				mentionedBot := false
				if strings.TrimSpace(row.BotOpenID) != "" {
					for _, m := range msg.Message.Mentions {
						if m.ID.OpenID != "" && m.ID.OpenID == row.BotOpenID {
							mentionedBot = true
							break
						}
					}
				}
				if !mentionedBot {
					return
				}
				_ = a.store.UnmuteLarkThreadForProject(ctx, row.TeamID, projectID, msg.Message.ChatID, threadID)
			}
		}
	}
	sessionID, err := a.store.FindOrCreateAgentSession(ctx, row.UserID, *row.AgentID, "Lark")
	if err != nil {
		slog.Error("lark: find/create session", "err", err)
		return
	}
	if _, err := a.store.SendChatMessage(ctx, row.UserID, sessionID, text); err != nil {
		slog.Error("lark: enqueue chat turn", "err", err)
	}
}

// extractLarkText pulls plain text from a Lark message content blob.
func extractLarkText(content, messageType string) string {
	if content == "" {
		return ""
	}
	if messageType != "" && messageType != "text" {
		return ""
	}
	var parsed struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal([]byte(content), &parsed); err != nil {
		return ""
	}
	return strings.TrimSpace(parsed.Text)
}
