package httpapi

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/store"
)

// ── Proactive Look-Around & Suggestions ─────────────────────────────────────

func (a *API) handleGetLookAround(w http.ResponseWriter, r *http.Request) {
	cfg, err := a.store.GetLookAround(r.Context(), chi.URLParam(r, "id"))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (a *API) handleUpdateLookAround(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Enabled     *bool   `json:"enabled"`
		IntervalMin *int    `json:"intervalMin"`
		Focus       *string `json:"focus"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	projectID := chi.URLParam(r, "id")
	cfg, err := a.store.UpdateLookAround(r.Context(), projectID, store.LookAroundPatch{
		Enabled:     req.Enabled,
		IntervalMin: req.IntervalMin,
		Focus:       req.Focus,
	})
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	a.hub.Publish(channelTopic(projectID), "changed", map[string]string{"projectId": projectID})
	writeJSON(w, http.StatusOK, cfg)
}

func (a *API) handleRunLookAround(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Focus string `json:"focus"`
	}
	_ = decode(r, &req)
	projectID := chi.URLParam(r, "id")
	cfg, err := a.store.GetLookAround(r.Context(), projectID)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	focus := strings.TrimSpace(req.Focus)
	if focus == "" {
		focus = cfg.Focus
	}
	jobID, err := a.engine.TriggerLookAround(r.Context(), projectID, focus)
	if err != nil {
		writeEngineErr(w, err)
		return
	}
	_ = a.store.AdvanceLookAround(r.Context(), projectID, time.Now().UTC(), cfg.IntervalMin)
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "queued", "jobId": jobID})
}

func (a *API) handleListBotSuggestions(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status == "" {
		status = "open"
	}
	list, err := a.store.ListBotSuggestions(r.Context(), chi.URLParam(r, "id"), status)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *API) handleAddBotSuggestion(w http.ResponseWriter, r *http.Request) {
	var req struct {
		DedupeKey    string              `json:"dedupeKey"`
		Title        string              `json:"title"`
		Rationale    string              `json:"rationale"`
		ProposedTask models.ProposedTask `json:"proposedTask"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	projectID := chi.URLParam(r, "id")
	res, err := a.store.AddBotSuggestion(r.Context(), projectID, store.SuggestionInput{
		DedupeKey:    req.DedupeKey,
		Title:        req.Title,
		Rationale:    req.Rationale,
		ProposedTask: req.ProposedTask,
	})
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if res.Created {
		a.hub.Publish(channelTopic(projectID), "changed", map[string]string{"projectId": projectID})
		writeJSON(w, http.StatusCreated, res)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (a *API) handleAcceptBotSuggestion(w http.ResponseWriter, r *http.Request) {
	projectID := chi.URLParam(r, "id")
	sugID := chi.URLParam(r, "sid")
	sug, task, err := a.store.AcceptBotSuggestion(r.Context(), teamIDFrom(r.Context()), projectID, sugID, userIDFrom(r.Context()))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	a.hub.Publish(channelTopic(projectID), "changed", map[string]string{"projectId": projectID})
	a.reconcile(r, task.ID)
	writeJSON(w, http.StatusCreated, map[string]any{"suggestion": sug, "task": task})
}

func (a *API) handleDismissBotSuggestion(w http.ResponseWriter, r *http.Request) {
	projectID := chi.URLParam(r, "id")
	sugID := chi.URLParam(r, "sid")
	sug, err := a.store.DismissBotSuggestion(r.Context(), projectID, sugID, userIDFrom(r.Context()))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	a.hub.Publish(channelTopic(projectID), "changed", map[string]string{"projectId": projectID})
	writeJSON(w, http.StatusOK, sug)
}

func (a *API) handleSnoozeBotSuggestion(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Until string `json:"until"`
		Days  int    `json:"days"`
	}
	_ = decode(r, &req)
	until := time.Now().UTC().Add(7 * 24 * time.Hour)
	if strings.TrimSpace(req.Until) != "" {
		parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(req.Until))
		if err != nil {
			writeErr(w, http.StatusBadRequest, "until must be RFC3339")
			return
		}
		until = parsed
	} else if req.Days > 0 {
		until = time.Now().UTC().Add(time.Duration(req.Days) * 24 * time.Hour)
	}
	projectID := chi.URLParam(r, "id")
	sugID := chi.URLParam(r, "sid")
	sug, err := a.store.SnoozeBotSuggestion(r.Context(), projectID, sugID, until, userIDFrom(r.Context()))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	a.hub.Publish(channelTopic(projectID), "changed", map[string]string{"projectId": projectID})
	writeJSON(w, http.StatusOK, sug)
}

// ── Cross-Bot Discovery & Typed Mail ────────────────────────────────────────

func (a *API) handleListTeamBots(w http.ResponseWriter, r *http.Request) {
	list, err := a.store.ListTeamBots(r.Context(), teamIDFrom(r.Context()))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *API) handleListMail(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	_, scopeProj, _, scopeTask, _ := a.mailCaller(r)
	list, err := a.store.ListAgentMail(r.Context(), teamIDFrom(r.Context()), store.MailFilter{
		ScopeProjectID: scopeProj,
		ScopeTaskID:    scopeTask,
		ProjectID:      strings.TrimSpace(r.URL.Query().Get("projectId")),
		TaskID:         strings.TrimSpace(r.URL.Query().Get("taskId")),
		Kind:           strings.TrimSpace(r.URL.Query().Get("kind")),
		Status:         strings.TrimSpace(r.URL.Query().Get("status")),
		Limit:          limit,
	})
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *API) mailCaller(r *http.Request) (role, projectID, chatID, taskID, userID string) {
	token := r.Header.Get("X-Cotask-Turn-Token")
	if bt, err := a.store.BotTurnOf(r.Context(), token); err == nil && bt != nil {
		return bt.Role, bt.ProjectID, bt.ChatID, "", bt.RequesterID
	}
	if scope, ok := r.Context().Value(ownerTaskKey).(store.OwnerScope); ok && scope.TaskID != "" {
		return engine.OwnerRole, scope.ProjectID, "", scope.TaskID, ""
	}
	return "user", "", "", "", userIDFrom(r.Context())
}

func (a *API) resolveTeamProject(ctx context.Context, teamID, idOrKey string) (*models.Project, error) {
	idOrKey = strings.TrimSpace(idOrKey)
	if idOrKey == "" {
		return nil, nil
	}
	if p, err := a.store.GetProject(ctx, teamID, idOrKey); err == nil {
		return p, nil
	}
	projects, err := a.store.ListProjects(ctx, teamID, false)
	if err != nil {
		return nil, err
	}
	for i := range projects {
		if strings.EqualFold(projects[i].Key, idOrKey) {
			return &projects[i], nil
		}
	}
	return nil, store.ErrNotFound
}

func (a *API) handleSendMail(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind        string `json:"kind"`
		ToProjectID string `json:"toProjectId"`
		ToChatID    string `json:"toChatId"`
		ToTaskID    string `json:"toTaskId"`
		Subject     string `json:"subject"`
		Body        string `json:"body"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	kind := strings.ToLower(strings.TrimSpace(req.Kind))
	if kind != "handoff" && kind != "question" && kind != "status" {
		writeErr(w, http.StatusBadRequest, "kind must be handoff, question, or status")
		return
	}
	body := strings.TrimSpace(req.Body)
	if body == "" {
		writeErr(w, http.StatusBadRequest, "body is required")
		return
	}
	subject := strings.TrimSpace(req.Subject)
	teamID := teamIDFrom(r.Context())
	fromRole, fromProj, fromChat, fromTask, fromUser := a.mailCaller(r)

	if strings.TrimSpace(req.ToTaskID) != "" && strings.TrimSpace(req.ToChatID) != "" {
		writeErr(w, http.StatusBadRequest, "cannot specify both toTaskId and toChatId")
		return
	}
	var targetTask *models.Task
	var targetProject *models.Project
	var err error
	if strings.TrimSpace(req.ToTaskID) != "" {
		targetTask, err = a.store.TeamTask(r.Context(), teamID, strings.TrimSpace(req.ToTaskID))
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		if targetTask.ProjectID != nil && *targetTask.ProjectID != "" {
			targetProject, _ = a.store.GetProject(r.Context(), teamID, *targetTask.ProjectID)
		}
	}
	if strings.TrimSpace(req.ToProjectID) != "" {
		explicitProj, perr := a.resolveTeamProject(r.Context(), teamID, req.ToProjectID)
		if perr != nil {
			writeStoreErr(w, perr)
			return
		}
		if targetTask != nil && (targetTask.ProjectID == nil || *targetTask.ProjectID != explicitProj.ID) {
			writeErr(w, http.StatusBadRequest, "toTaskId does not belong to toProjectId")
			return
		}
		targetProject = explicitProj
	}
	if targetTask == nil && targetProject == nil {
		writeErr(w, http.StatusBadRequest, "toProjectId or toTaskId is required")
		return
	}

	toProjID := ""
	if targetProject != nil {
		toProjID = targetProject.ID
	}
	toTaskID := ""
	if targetTask != nil {
		toTaskID = targetTask.ID
	}

	// Status mail requires an open target task, refuses if caller owes a reply,
	// records passively on the task room, and does not wake the recipient.
	if kind == "status" {
		if targetTask == nil {
			writeErr(w, http.StatusBadRequest, "status mail requires an open toTaskId")
			return
		}
		if targetTask.Status.Terminal() {
			writeErr(w, http.StatusBadRequest, "cannot send status mail to a terminal task")
			return
		}
		owesReply, err := a.store.HasUnrepliedInboundMail(r.Context(), teamID, fromProj, fromTask, toProjID, toTaskID)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		if owesReply {
			writeErr(w, http.StatusConflict, "cannot send status mail while you owe a reply to an open question or handoff from this recipient")
			return
		}
		mail, err := a.store.CreateAgentMailWithEvent(r.Context(), store.MailInput{
			TeamID: teamID, Kind: kind,
			FromRole: fromRole, FromProjectID: fromProj, FromChatID: fromChat, FromTaskID: fromTask, FromUserID: fromUser,
			ToProjectID: toProjID, ToTaskID: toTaskID,
			Subject: subject, Body: body, Status: "closed",
		}, func(tx *sql.Tx, m *models.AgentMail) error {
			return store.AppendRoomEventTx(r.Context(), tx, targetTask.ID, engine.Event{
				Type: engine.EventMailStatus,
				Payload: map[string]any{
					"mailId":        m.ID,
					"kind":          "status",
					"fromRole":      fromRole,
					"fromProjectId": fromProj,
					"fromTaskId":    fromTask,
					"subject":       subject,
					"body":          body,
				},
			})
		})
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		a.hub.Publish(roomTopic(targetTask.ID), "changed", map[string]string{"taskId": targetTask.ID})
		writeJSON(w, http.StatusCreated, mail)
		return
	}

	// Validate/open topic chat, insert mail, and queue the wake event in one
	// atomic write transaction so closed/missing chats fail before persistence
	// and transient failures never leave orphan topic chats or unsent notices.
	toChatID := strings.TrimSpace(req.ToChatID)
	mail, err := a.store.CreateAgentMailAtomic(r.Context(), store.MailInput{
		TeamID: teamID, Kind: kind,
		FromRole: fromRole, FromProjectID: fromProj, FromChatID: fromChat, FromTaskID: fromTask, FromUserID: fromUser,
		ToProjectID: toProjID, ToChatID: toChatID, ToTaskID: toTaskID,
		Subject: subject, Body: body, Status: "open",
	}, func(tx *sql.Tx, m *models.AgentMail) error {
		noticeText := formatMailNotice(m)
		if targetTask != nil {
			return store.AppendRoomEventTx(r.Context(), tx, targetTask.ID, engine.Event{
				Type: engine.EventWakeup,
				Payload: map[string]any{
					"wakeupId":    "mail:" + m.ID,
					"mailId":      m.ID,
					"mailKind":    m.Kind,
					"subject":     m.Subject,
					"instruction": noticeText,
					"by":          fromRole,
				},
			})
		}
		if targetProject != nil {
			resolvedChatID := ""
			if m.ToChatID != nil {
				resolvedChatID = *m.ToChatID
			}
			return store.AppendChannelEventTx(r.Context(), tx, targetProject.ID, resolvedChatID, engine.Event{
				Type: engine.ChannelNotice,
				Payload: map[string]any{
					"text":          noticeText,
					"mailId":        m.ID,
					"mailKind":      m.Kind,
					"subject":       m.Subject,
					"fromRole":      fromRole,
					"fromProjectId": fromProj,
					"fromChatId":    fromChat,
					"fromTaskId":    fromTask,
				},
			})
		}
		return nil
	})
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	// Wake the recipient after atomic commit of mail + notice.
	if targetTask != nil {
		_ = a.engine.Reconcile(r.Context(), targetTask.ID)
		a.hub.Publish(roomTopic(targetTask.ID), "changed", map[string]string{"taskId": targetTask.ID})
	} else if targetProject != nil {
		resolvedChatID := ""
		if mail.ToChatID != nil {
			resolvedChatID = *mail.ToChatID
		}
		_ = a.engine.ReconcileBotChat(r.Context(), targetProject.ID, resolvedChatID)
		a.hub.Publish(channelTopic(targetProject.ID), "changed", map[string]string{"projectId": targetProject.ID})
	}
	writeJSON(w, http.StatusCreated, mail)
}

func (a *API) handleReplyMail(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Body string `json:"body"`
	}
	if err := decode(r, &req); err != nil || strings.TrimSpace(req.Body) == "" {
		writeErr(w, http.StatusBadRequest, "body is required")
		return
	}
	teamID := teamIDFrom(r.Context())
	mailID := chi.URLParam(r, "id")
	byRole, byProj, _, byTask, byUser := a.mailCaller(r)
	var byUserPtr *string
	if byUser != "" {
		byUserPtr = &byUser
	}
	replyBody := strings.TrimSpace(req.Body)
	mail, replyChatID, err := a.store.AppendMailReplyWithEvent(r.Context(), teamID, mailID, store.MailCallerScope{
		Role:      byRole,
		ProjectID: byProj,
		TaskID:    byTask,
		UserID:    byUser,
	}, models.MailReply{
		Body:     replyBody,
		ByRole:   byRole,
		ByUserID: byUserPtr,
	}, func(tx *sql.Tx, m *models.AgentMail, targetChatID string, originClosed bool) error {
		replyNotice := fmt.Sprintf("Mail reply to %s (%s): %s\n\n%s", m.Kind, m.ID, engine.Fence(m.Subject), engine.Fence(replyBody))
		if m.FromTaskID != nil && *m.FromTaskID != "" {
			return store.AppendRoomEventTx(r.Context(), tx, *m.FromTaskID, engine.Event{
				Type: engine.EventWakeup,
				Payload: map[string]any{
					"wakeupId":    "mail-reply:" + m.ID,
					"mailId":      m.ID,
					"mailKind":    "reply",
					"subject":     m.Subject,
					"instruction": replyNotice,
					"by":          byRole,
				},
			})
		}
		if m.FromProjectID != nil && *m.FromProjectID != "" {
			if originClosed && m.FromChatID != nil && *m.FromChatID != "" {
				replyNotice = fmt.Sprintf("(Originating topic chat %s was closed; routed to Home Channel.)\n\n%s", *m.FromChatID, replyNotice)
			}
			return store.AppendChannelEventTx(r.Context(), tx, *m.FromProjectID, targetChatID, engine.Event{
				Type: engine.ChannelNotice,
				Payload: map[string]any{
					"text":       replyNotice,
					"mailId":     m.ID,
					"mailKind":   "reply",
					"subject":    m.Subject,
					"fromRole":   byRole,
					"fromChatId": targetChatID,
				},
			})
		}
		return nil
	})
	if err != nil {
		writeStoreErr(w, err)
		return
	}

	if mail.FromTaskID != nil && *mail.FromTaskID != "" {
		_ = a.engine.Reconcile(r.Context(), *mail.FromTaskID)
		a.hub.Publish(roomTopic(*mail.FromTaskID), "changed", map[string]string{"taskId": *mail.FromTaskID})
	} else if mail.FromProjectID != nil && *mail.FromProjectID != "" {
		_ = a.engine.ReconcileBotChat(r.Context(), *mail.FromProjectID, replyChatID)
		a.hub.Publish(channelTopic(*mail.FromProjectID), "changed", map[string]string{"projectId": *mail.FromProjectID})
	}
	writeJSON(w, http.StatusOK, mail)
}

func formatMailNotice(m *models.AgentMail) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Cross-agent %s mail [%s]", m.Kind, m.ID)
	if m.Subject != "" {
		fmt.Fprintf(&b, ":\n%s", engine.Fence(m.Subject))
	}
	fmt.Fprintf(&b, "\nFrom: %s", m.FromRole)
	if m.FromProjectID != nil && *m.FromProjectID != "" {
		fmt.Fprintf(&b, " (project %s)", *m.FromProjectID)
	}
	if m.FromTaskID != nil && *m.FromTaskID != "" {
		fmt.Fprintf(&b, " (task %s)", *m.FromTaskID)
	}
	fmt.Fprintf(&b, "\n\n%s", engine.Fence(m.Body))
	if m.Kind == "question" || m.Kind == "handoff" {
		fmt.Fprintf(&b, "\n\nReply with: `cotask mail reply %s --body \"<answer>\"`", m.ID)
	}
	return b.String()
}
