package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/store"
)

func (a *API) handleGetBotSettings(w http.ResponseWriter, r *http.Request) {
	s, err := a.store.GetBotSettings(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s)
}

type updateBotSettingsRequest struct {
	CodeWorkMode         *string `json:"codeWorkMode"`
	AskMode              *string `json:"askMode"`
	DefaultModel         *string `json:"defaultModel"`
	DefaultThinkingLevel *string `json:"defaultThinkingLevel"`
}

func (a *API) handleUpdateBotSettings(w http.ResponseWriter, r *http.Request) {
	by := a.actor(r)
	if by.By != engine.BotRole && !canManageTeam(r.Context()) {
		writeForbidden(w)
		return
	}
	var req updateBotSettingsRequest
	if err := decodeStrictRequest(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}
	if req.CodeWorkMode == nil && req.AskMode == nil && req.DefaultModel == nil && req.DefaultThinkingLevel == nil {
		writeErr(w, http.StatusBadRequest, "at least one settings field is required")
		return
	}
	projectID := chi.URLParam(r, "id")
	out, err := a.store.UpdateBotSettings(r.Context(), projectID, store.BotSettingsPatch{
		CodeWorkMode:         req.CodeWorkMode,
		AskMode:              req.AskMode,
		DefaultModel:         req.DefaultModel,
		DefaultThinkingLevel: req.DefaultThinkingLevel,
	})
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	a.hub.Publish(channelTopic(projectID), "changed", map[string]string{"projectId": projectID})
	writeJSON(w, http.StatusOK, out)
}

func (a *API) handleListBotWork(w http.ResponseWriter, r *http.Request) {
	includeAll := r.URL.Query().Get("all") == "true"
	items, err := a.store.ListBotWork(r.Context(), chi.URLParam(r, "id"), includeAll)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (a *API) handleForgetBotWork(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ChatID string `json:"chatId"`
	}
	_ = decode(r, &req)
	projectID := chi.URLParam(r, "id")
	chatID := strings.TrimSpace(req.ChatID)
	if chatID == "" {
		chatID = strings.TrimSpace(r.URL.Query().Get("chatId"))
	}
	if err := a.engine.ForgetBotWork(r.Context(), projectID, chatID, a.actor(r)); err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "forgotten", "chatId": chatID})
}

func (a *API) handleListBotChats(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	chats, err := a.store.ListBotChats(r.Context(), chi.URLParam(r, "id"), status)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, chats)
}

func (a *API) handleCreateBotChat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title     string `json:"title"`
		ResultsTo string `json:"resultsTo"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	projectID := chi.URLParam(r, "id")
	chat, err := a.store.CreateBotChat(r.Context(), projectID, req.Title, req.ResultsTo, userIDFrom(r.Context()))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	a.hub.Publish(channelTopic(projectID), "changed", map[string]string{"projectId": projectID})
	writeJSON(w, http.StatusCreated, chat)
}

func (a *API) handleCloseBotChat(w http.ResponseWriter, r *http.Request) {
	projectID := chi.URLParam(r, "id")
	chatID := chi.URLParam(r, "chatId")
	if err := a.engine.CloseBotChat(r.Context(), projectID, chatID); err != nil {
		writeEngineErr(w, err)
		return
	}
	chat, err := a.store.GetBotChat(r.Context(), projectID, chatID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	a.hub.Publish(channelTopic(projectID), "changed", map[string]string{"projectId": projectID})
	writeJSON(w, http.StatusOK, chat)
}

func (a *API) handleOpenBotChat(w http.ResponseWriter, r *http.Request) {
	projectID := chi.URLParam(r, "id")
	chatID := chi.URLParam(r, "chatId")
	chat, err := a.store.SetBotChatStatus(r.Context(), projectID, chatID, "open")
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	a.hub.Publish(channelTopic(projectID), "changed", map[string]string{"projectId": projectID})
	writeJSON(w, http.StatusOK, chat)
}

func (a *API) handleNewBotChat(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ChatID string `json:"chatId"`
	}
	_ = decode(r, &req)
	projectID := chi.URLParam(r, "id")
	chatID := strings.TrimSpace(req.ChatID)
	if chatID == "" {
		chatID = strings.TrimSpace(r.URL.Query().Get("chatId"))
	}
	if err := a.engine.ResetBotChat(r.Context(), projectID, chatID, a.actor(r)); err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "reset", "chatId": chatID})
}

func (a *API) handleListMutedThreads(w http.ResponseWriter, r *http.Request) {
	list, err := a.store.ListMutedThreads(r.Context(), teamIDFrom(r.Context()), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *API) handleMuteThread(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Source         string `json:"source"`
		ExternalChatID string `json:"externalChatId"`
		ThreadID       string `json:"threadId"`
		Reason         string `json:"reason"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	projectID := chi.URLParam(r, "id")
	by := a.actor(r)
	mt, err := a.store.MuteThread(r.Context(), teamIDFrom(r.Context()), &projectID, req.Source, req.ExternalChatID, req.ThreadID, req.Reason, by.By)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, mt)
}

func (a *API) handleDeleteMutedThread(w http.ResponseWriter, r *http.Request) {
	projectID := chi.URLParam(r, "id")
	if err := a.store.DeleteMutedThread(r.Context(), teamIDFrom(r.Context()), projectID, chi.URLParam(r, "mid")); err != nil {
		writeStoreErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// --- Live handler steering & worker question mediation ---

func (a *API) handleSteerRoom(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Text      string `json:"text"`
		Role      string `json:"role"`
		Interrupt bool   `json:"interrupt"`
		Reopen    bool   `json:"reopen"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	mode, err := a.engine.SteerRoom(r.Context(), taskIDFrom(r), a.actor(r), req.Text, req.Role, req.Interrupt, req.Reopen)
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": mode})
}

func (a *API) handleReplyWorker(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Answer     string `json:"answer"`
		QuestionID string `json:"questionId"`
		Role       string `json:"role"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if err := a.engine.ReplyWorker(r.Context(), taskIDFrom(r), a.actor(r), req.Answer, req.QuestionID, req.Role); err != nil {
		var amb *engine.AmbiguousWorkerQuestionError
		if errors.As(err, &amb) {
			ids := make([]string, len(amb.Pending))
			for i, q := range amb.Pending {
				ids[i] = q.ID
			}
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":              amb.Error(),
				"pendingQuestionIds": ids,
				"pendingQuestions":   amb.Pending,
			})
			return
		}
		writeEngineErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "replied"})
}
