package httpapi

import (
	"context"
	"database/sql"
	"fmt"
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

type createWaitRequest struct {
	EventPattern string            `json:"eventPattern"`
	Filter       map[string]string `json:"filter"`
	Instruction  string            `json:"instruction"`
	DeadlineAt   *string           `json:"deadlineAt"`
	TaskID       *string           `json:"taskId"`
	MaxAttempts  int               `json:"maxAttempts"`
}

func parseOptionalDeadline(raw *string) (*time.Time, error) {
	if raw == nil || strings.TrimSpace(*raw) == "" {
		return nil, nil
	}
	s := strings.TrimSpace(*raw)
	if d, err := time.ParseDuration(s); err == nil {
		if d <= 0 {
			return nil, fmt.Errorf("deadline duration must be positive")
		}
		t := time.Now().UTC().Add(d)
		return &t, nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil, fmt.Errorf("deadlineAt must be RFC3339 or a duration (e.g. 2h)")
	}
	u := t.UTC()
	return &u, nil
}

func (a *API) handleListProjectWaits(w http.ResponseWriter, r *http.Request) {
	projectID := chi.URLParam(r, "id")
	taskID := strings.TrimSpace(r.URL.Query().Get("taskId"))
	includeAll := r.URL.Query().Get("all") == "true"
	list, err := a.store.ListEventWaits(r.Context(), projectID, taskID, includeAll)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *API) handleCreateProjectWait(w http.ResponseWriter, r *http.Request) {
	var req createWaitRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid request body")
		return
	}
	deadline, err := parseOptionalDeadline(req.DeadlineAt)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	projectID := chi.URLParam(r, "id")
	var taskID *string
	if req.TaskID != nil && strings.TrimSpace(*req.TaskID) != "" {
		t, err := a.store.TeamTask(r.Context(), teamIDFrom(r.Context()), strings.TrimSpace(*req.TaskID))
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		if t.ProjectID == nil || *t.ProjectID != projectID {
			writeErr(w, http.StatusBadRequest, "task does not belong to this project")
			return
		}
		taskID = &t.ID
	}
	by := a.actor(r)
	wait, err := a.store.CreateEventWait(r.Context(), store.EventWaitInput{
		ProjectID:    projectID,
		TaskID:       taskID,
		Kind:         models.WaitKindEvent,
		EventPattern: req.EventPattern,
		Filter:       req.Filter,
		Instruction:  req.Instruction,
		DeadlineAt:   deadline,
		MaxAttempts:  req.MaxAttempts,
		CreatedRole:  by.By,
		CreatedBy:    userIDFrom(r.Context()),
	})
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	a.hub.Publish(channelTopic(projectID), "changed", map[string]string{"projectId": projectID})
	if taskID != nil {
		a.hub.Publish(roomTopic(*taskID), "changed", map[string]string{"taskId": *taskID})
	}
	writeJSON(w, http.StatusCreated, wait)
}

func (a *API) handleCancelProjectWait(w http.ResponseWriter, r *http.Request) {
	projectID := chi.URLParam(r, "id")
	wid := chi.URLParam(r, "wid")
	if err := a.store.CancelEventWait(r.Context(), wid, projectID, ""); err != nil {
		writeStoreErr(w, err)
		return
	}
	a.hub.Publish(channelTopic(projectID), "changed", map[string]string{"projectId": projectID})
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) handleListTaskWaits(w http.ResponseWriter, r *http.Request) {
	taskID := taskIDFrom(r)
	includeAll := r.URL.Query().Get("all") == "true"
	list, err := a.store.ListEventWaits(r.Context(), "", taskID, includeAll)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (a *API) handleCancelTaskWait(w http.ResponseWriter, r *http.Request) {
	taskID := taskIDFrom(r)
	wid := chi.URLParam(r, "wid")
	if err := a.store.CancelEventWait(r.Context(), wid, "", taskID); err != nil {
		writeStoreErr(w, err)
		return
	}
	a.hub.Publish(roomTopic(taskID), "changed", map[string]string{"taskId": taskID})
	w.WriteHeader(http.StatusNoContent)
}

type watchPRRequest struct {
	PRNumber    int     `json:"prNumber"`
	Repo        string  `json:"repo"`
	MaxAttempts int     `json:"maxAttempts"`
	Instruction string  `json:"instruction"`
	DeadlineAt  *string `json:"deadlineAt"`
}

func (a *API) handleWatchPR(w http.ResponseWriter, r *http.Request) {
	var req watchPRRequest
	// Body is optional when watching the task's only open PR with defaults.
	_ = decode(r, &req)

	deadline, err := parseOptionalDeadline(req.DeadlineAt)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	task, err := a.store.GetTask(r.Context(), taskIDFrom(r))
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	if task.ProjectID == nil || *task.ProjectID == "" {
		writeErr(w, http.StatusBadRequest, "task must belong to a project to watch a pull request")
		return
	}

	var targetPR *models.PullRequest
	for i := range task.PullRequests {
		pr := &task.PullRequests[i]
		if req.PRNumber > 0 && pr.Number == req.PRNumber && (req.Repo == "" || strings.EqualFold(pr.Repo, req.Repo)) {
			targetPR = pr
			break
		}
		if req.PRNumber == 0 && pr.State == "open" && targetPR == nil {
			targetPR = pr
		}
	}
	filter := map[string]string{}
	if targetPR != nil {
		filter["repo"] = targetPR.Repo
		filter["prNumber"] = strconv.Itoa(targetPR.Number)
	} else {
		if req.Repo != "" {
			filter["repo"] = req.Repo
		}
		if req.PRNumber > 0 {
			filter["prNumber"] = strconv.Itoa(req.PRNumber)
		}
	}

	maxAttempts := req.MaxAttempts
	if maxAttempts == 0 {
		maxAttempts = 2
	}
	if maxAttempts < 1 || maxAttempts > 2 {
		writeErr(w, http.StatusBadRequest, "maxAttempts must be between 1 and 2")
		return
	}
	instr := strings.TrimSpace(req.Instruction)
	if instr == "" {
		instr = "Watch pull request for CI failures, merge conflicts, and review comments; remediate up to attempt budget, otherwise escalate."
	}
	by := a.actor(r)
	wait, err := a.store.CreateEventWait(r.Context(), store.EventWaitInput{
		ProjectID:    *task.ProjectID,
		TaskID:       &task.ID,
		Kind:         models.WaitKindWatchPR,
		EventPattern: "pr.ci_finished,pr.conflicted,pr.review,pr.comment,pr.merged,pr.closed",
		Filter:       filter,
		Instruction:  instr,
		DeadlineAt:   deadline,
		MaxAttempts:  maxAttempts,
		CreatedRole:  by.By,
		CreatedBy:    userIDFrom(r.Context()),
	})
	if err != nil {
		writeStoreErr(w, err)
		return
	}

	// Automatically set waiting_note on the task when none is set so task status reflects the PR wait.
	if strings.TrimSpace(task.WaitingNote) == "" && !task.Status.Terminal() {
		note := "Watching pull request"
		if targetPR != nil {
			note = fmt.Sprintf("Watching PR %s#%d", targetPR.Repo, targetPR.Number)
		} else if req.PRNumber > 0 {
			note = fmt.Sprintf("Watching PR #%d", req.PRNumber)
		}
		_, _, _ = a.store.UpdateTask(ownerWriteContext(r), task.ID, by.By, map[string]any{"waiting_note": note}, nil)
		a.reconcile(r, task.ID)
	}
	a.hub.Publish(roomTopic(task.ID), "changed", map[string]string{"taskId": task.ID})
	writeJSON(w, http.StatusCreated, wait)
}

// waitPostCommit tracks in-memory notifications and reconciliations to nudge
// after an atomic webhook transaction commits.
type waitPostCommit struct {
	reconcileTasks    []string
	reconcileProjects []string
	publishRooms      []string
	publishProjects   []string
}

func (p *waitPostCommit) apply(ctx context.Context, a *API) {
	seenTask := map[string]bool{}
	for _, tid := range p.reconcileTasks {
		if tid == "" || seenTask[tid] {
			continue
		}
		seenTask[tid] = true
		if err := a.engine.Reconcile(ctx, tid); err != nil {
			slog.Warn("reconcile wait task", "task", tid, "err", err)
		}
	}
	seenProj := map[string]bool{}
	for _, pid := range p.reconcileProjects {
		if pid == "" || seenProj[pid] {
			continue
		}
		seenProj[pid] = true
		if err := a.engine.ReconcileBotChat(ctx, pid, ""); err != nil {
			slog.Warn("reconcile wait bot", "project", pid, "err", err)
		}
	}
	seenRoomPub := map[string]bool{}
	for _, tid := range p.publishRooms {
		if tid == "" || seenRoomPub[tid] {
			continue
		}
		seenRoomPub[tid] = true
		a.hub.Publish(roomTopic(tid), "changed", map[string]string{"taskId": tid})
	}
	seenProjPub := map[string]bool{}
	for _, pid := range p.publishProjects {
		if pid == "" || seenProjPub[pid] {
			continue
		}
		seenProjPub[pid] = true
		a.hub.Publish(channelTopic(pid), "changed", map[string]string{"projectId": pid})
	}
}

func (a *API) resolveTrustedRequester(ctx context.Context, teamID, projectID, eventType, requesterLogin string) (bool, error) {
	interpersonal := eventType == "pr.review" || eventType == "pr.comment"
	if !interpersonal && strings.TrimSpace(requesterLogin) == "" {
		return true, nil
	}
	if strings.TrimSpace(requesterLogin) == "" {
		return false, nil
	}
	return a.store.IsTrustedGitHubLogin(ctx, teamID, projectID, requesterLogin)
}

// dispatchEventWaitsTx matches active event waits and writes durable wake or
// escalation events inside tx, collecting best-effort post-commit nudges in pc.
func (a *API) dispatchEventWaitsTx(
	ctx context.Context,
	tx *sql.Tx,
	pc *waitPostCommit,
	projectID, taskID, eventType string,
	attrs map[string]string,
	summary string,
	requesterLogin string,
	trusted bool,
) error {
	if projectID == "" {
		return nil
	}
	matches, err := store.MatchAndConsumeEventWaitsTx(ctx, tx, projectID, taskID, eventType, attrs, summary, trusted)
	if err != nil {
		slog.Warn("match event waits", "project", projectID, "event", eventType, "err", err)
		return err
	}
	for _, m := range matches {
		w := m.Wait
		fencedSummary := engine.Fence(summary)
		switch m.Action {
		case "escalate_untrusted":
			msg := fmt.Sprintf(
				"watch-pr paused for human review: unauthorized GitHub user %q triggered %s (attempt budget %d/%d preserved; do not auto-remediate without owner approval).\n%s",
				requesterLogin, eventType, w.AttemptCount, w.MaxAttempts, fencedSummary,
			)
			if err := escalateWatchPRToHumanTx(ctx, tx, pc, w, msg); err != nil {
				return err
			}
		case "escalate_budget":
			msg := fmt.Sprintf(
				"watch-pr attempt budget exhausted (%d/%d) on %s. Human intervention is required.\n%s",
				w.AttemptCount, w.MaxAttempts, eventType, fencedSummary,
			)
			if err := escalateWatchPRToHumanTx(ctx, tx, pc, w, msg); err != nil {
				return err
			}
		case "remediate":
			instr := fmt.Sprintf(
				"watch-pr remediation attempt %d/%d triggered by %s.\nEvent:\n%s\nInstruction: %s",
				w.AttemptCount, w.MaxAttempts, eventType, fencedSummary, w.Instruction,
			)
			if err := wakeWaitTargetTx(ctx, tx, pc, w, eventType, instr); err != nil {
				return err
			}
		case "settled":
			instr := fmt.Sprintf(
				"watch-pr settled by %s.\nEvent:\n%s\nInstruction: %s",
				eventType, fencedSummary, w.Instruction,
			)
			if err := wakeWaitTargetTx(ctx, tx, pc, w, eventType, instr); err != nil {
				return err
			}
		default:
			instr := fmt.Sprintf(
				"Event wait matched (%s).\nEvent:\n%s\nInstruction: %s",
				eventType, fencedSummary, w.Instruction,
			)
			if err := wakeWaitTargetTx(ctx, tx, pc, w, eventType, instr); err != nil {
				return err
			}
		}
	}
	return nil
}

func wakeWaitTargetTx(ctx context.Context, tx *sql.Tx, pc *waitPostCommit, w models.EventWait, eventType, instruction string) error {
	if w.TaskID != nil && *w.TaskID != "" {
		payload := map[string]any{
			"wakeupId":    w.ID,
			"eventType":   eventType,
			"instruction": instruction,
			"by":          "system",
			"last":        w.Status != models.WaitStatusActive,
		}
		if err := store.AppendRoomEventTx(ctx, tx, *w.TaskID, engine.Event{Type: engine.EventWakeup, Payload: payload}); err != nil {
			return err
		}
		pc.reconcileTasks = append(pc.reconcileTasks, *w.TaskID)
		pc.publishRooms = append(pc.publishRooms, *w.TaskID)
		return nil
	}
	ev := engine.Event{Type: engine.ChannelNotice, Payload: map[string]any{
		"text":      instruction,
		"waitId":    w.ID,
		"eventType": eventType,
	}}
	if err := store.AppendChannelEventTx(ctx, tx, w.ProjectID, "", ev); err != nil {
		return err
	}
	pc.reconcileProjects = append(pc.reconcileProjects, w.ProjectID)
	pc.publishProjects = append(pc.publishProjects, w.ProjectID)
	return nil
}

// escalateWatchPRToHumanTx records passive human-only escalation events inside
// tx. Neither EventExternalEscalation nor ChannelExternalEscalation wakes
// Owner or Bot sweeps.
func escalateWatchPRToHumanTx(ctx context.Context, tx *sql.Tx, pc *waitPostCommit, w models.EventWait, text string) error {
	if w.TaskID != nil && *w.TaskID != "" {
		if err := store.AppendRoomEventTx(ctx, tx, *w.TaskID, engine.Event{
			Type: engine.EventExternalEscalation,
			Payload: map[string]any{
				"by":       "system",
				"status":   "escalate",
				"waitId":   w.ID,
				"text":     text,
				"noWakeup": true,
			},
		}); err != nil {
			return err
		}
		pc.publishRooms = append(pc.publishRooms, *w.TaskID)
	}
	if err := store.AppendChannelEventTx(ctx, tx, w.ProjectID, "", engine.Event{
		Type: engine.ChannelExternalEscalation,
		Payload: map[string]any{
			"text":     text,
			"waitId":   w.ID,
			"escalate": true,
		},
	}); err != nil {
		return err
	}
	pc.publishProjects = append(pc.publishProjects, w.ProjectID)
	return nil
}

func (a *API) wakeWaitTarget(ctx context.Context, w models.EventWait, eventType, instruction string) error {
	if w.TaskID != nil && *w.TaskID != "" {
		payload := map[string]any{
			"wakeupId":    w.ID,
			"eventType":   eventType,
			"instruction": instruction,
			"by":          "system",
			"last":        w.Status != models.WaitStatusActive,
		}
		if err := a.engine.Emit(ctx, *w.TaskID, engine.Event{Type: engine.EventWakeup, Payload: payload}); err != nil {
			slog.Warn("wake wait task", "wait", w.ID, "task", *w.TaskID, "err", err)
			return err
		}
		return nil
	}
	ev := engine.Event{Type: engine.ChannelNotice, Payload: map[string]any{
		"text":      instruction,
		"waitId":    w.ID,
		"eventType": eventType,
	}}
	if err := a.engine.AppendChannelEvent(ctx, w.ProjectID, ev); err != nil {
		slog.Warn("wake wait bot", "wait", w.ID, "project", w.ProjectID, "err", err)
		return err
	}
	return nil
}
