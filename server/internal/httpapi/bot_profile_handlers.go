package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/store"
)

func (a *API) handleGetBotCharter(w http.ResponseWriter, r *http.Request) {
	ch, err := a.store.GetBotCharter(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ch)
}

type updateBotCharterRequest struct {
	Purpose             *string   `json:"purpose"`
	HowIWork            *string   `json:"howIWork"`
	NeverRules          *string   `json:"neverRules"`
	TrustedGitHubLogins *[]string `json:"trustedGithubLogins"`
	OnboardingState     *string   `json:"onboardingState"`
}

func (a *API) handleUpdateBotCharter(w http.ResponseWriter, r *http.Request) {
	by := a.actor(r)
	if by.By != engine.BotRole && !canManageTeam(r.Context()) {
		writeForbidden(w)
		return
	}
	var req updateBotCharterRequest
	if err := decodeStrictRequest(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body: "+err.Error())
		return
	}
	if req.Purpose == nil && req.HowIWork == nil && req.NeverRules == nil && req.TrustedGitHubLogins == nil && req.OnboardingState == nil {
		writeErr(w, http.StatusBadRequest, "at least one charter field is required")
		return
	}
	projectID := chi.URLParam(r, "id")
	ch, err := a.store.UpdateBotCharter(r.Context(), projectID, store.BotCharterPatch{
		Purpose:             req.Purpose,
		HowIWork:            req.HowIWork,
		NeverRules:          req.NeverRules,
		TrustedGitHubLogins: req.TrustedGitHubLogins,
		OnboardingState:     req.OnboardingState,
	}, userIDFrom(r.Context()))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	a.hub.Publish(channelTopic(projectID), "changed", map[string]string{"projectId": projectID})
	writeJSON(w, http.StatusOK, ch)
}

func (a *API) handleGetBotMemory(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	snap, err := a.store.ListBotMemory(r.Context(), chi.URLParam(r, "id"), r.URL.Query().Get("q"), limit)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

type addMemoryFactRequest struct {
	Content   string `json:"content"`
	SourceRef string `json:"sourceRef"`
}

func (a *API) handleAddBotMemoryFact(w http.ResponseWriter, r *http.Request) {
	var req addMemoryFactRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	projectID := chi.URLParam(r, "id")
	by := a.actor(r)
	fact, err := a.store.AddBotMemoryFact(r.Context(), projectID, req.Content, req.SourceRef, by.By, userIDFrom(r.Context()))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	a.hub.Publish(channelTopic(projectID), "changed", map[string]string{"projectId": projectID})
	writeJSON(w, http.StatusCreated, fact)
}

type forgetMemoryFactRequest struct {
	ReplaceWith string `json:"replaceWith"`
	Reason      string `json:"reason"`
}

func (a *API) handleForgetBotMemoryFact(w http.ResponseWriter, r *http.Request) {
	var req forgetMemoryFactRequest
	// Body is optional on DELETE.
	_ = decode(r, &req)
	projectID := chi.URLParam(r, "id")
	factID := chi.URLParam(r, "mid")
	by := a.actor(r)
	replacement, err := a.store.ForgetBotMemoryFact(r.Context(), projectID, factID, req.ReplaceWith, by.By, userIDFrom(r.Context()))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	a.hub.Publish(channelTopic(projectID), "changed", map[string]string{"projectId": projectID})
	if replacement != nil {
		writeJSON(w, http.StatusOK, map[string]any{"forgotten": factID, "replacement": replacement})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"forgotten": factID})
}

func (a *API) handleGetBotMemoryTopic(w http.ResponseWriter, r *http.Request) {
	topic, err := a.store.GetBotMemoryTopic(r.Context(), chi.URLParam(r, "id"), chi.URLParam(r, "slug"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, topic)
}

type upsertMemoryTopicRequest struct {
	Title     string `json:"title"`
	Content   string `json:"content"`
	SourceRef string `json:"sourceRef"`
}

func (a *API) handleUpsertBotMemoryTopic(w http.ResponseWriter, r *http.Request) {
	var req upsertMemoryTopicRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	projectID := chi.URLParam(r, "id")
	slug := strings.TrimSpace(chi.URLParam(r, "slug"))
	by := a.actor(r)
	topic, err := a.store.UpsertBotMemoryTopic(r.Context(), projectID, slug, req.Title, req.Content, req.SourceRef, by.By, userIDFrom(r.Context()))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	a.hub.Publish(channelTopic(projectID), "changed", map[string]string{"projectId": projectID})
	writeJSON(w, http.StatusOK, topic)
}

func (a *API) handleDeleteBotMemoryTopic(w http.ResponseWriter, r *http.Request) {
	projectID := chi.URLParam(r, "id")
	slug := strings.TrimSpace(chi.URLParam(r, "slug"))
	by := a.actor(r)
	if err := a.store.DeleteBotMemoryTopic(r.Context(), projectID, slug, by.By, userIDFrom(r.Context())); err != nil {
		writeStoreErr(w, err)
		return
	}
	a.hub.Publish(channelTopic(projectID), "changed", map[string]string{"projectId": projectID})
	w.WriteHeader(http.StatusNoContent)
}
