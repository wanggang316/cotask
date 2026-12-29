package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/gump/cotask/server/internal/engine"
	"github.com/gump/cotask/server/internal/models"
	"github.com/gump/cotask/server/internal/schedule"
	"github.com/gump/cotask/server/internal/store"
)

// precheckSnapshot freezes the approved schedule and runtime metadata at the
// moment a shell precheck is dispatched so mid-flight edits or revocations
// prevent stale execution when the precheck finishes.
type precheckSnapshot struct {
	PrecheckCmd   string `json:"precheckCmd"`
	Mode          string `json:"mode"`
	Instructions  string `json:"instructions"`
	RunsIn        string `json:"runsIn"`
	ResultsTo     string `json:"resultsTo"`
	Actor         string `json:"actor"`
	AgentID       string `json:"agentId"`
	RuntimeID     string `json:"runtimeId"`
	DaemonID      string `json:"daemonId"`
	OwnerID       string `json:"ownerId"`
	Repo          string `json:"repo"`
	WorkdirPolicy string `json:"workdirPolicy"`
}

// maxFailures is how many runs of a schedule can fail in a row before the
// server pauses it.
const maxFailures = 5

// defaultTitleTemplate makes the title of a task of a schedule that has no
// template.
const defaultTitleTemplate = "{{name}} · {{date}}"

// RunScheduler starts the runs of the schedules whose time has come, at an
// interval, until ctx ends.
func (a *API) RunScheduler(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		if err := a.TickSchedules(ctx, time.Now()); err != nil && ctx.Err() == nil {
			slog.Warn("schedules", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// TickSchedules starts the runs that are due at now. A trigger that missed
// runs, because the server was down, starts one run for the latest of them
// when it is not older than schedule.CatchUpWindow.
func (a *API) TickSchedules(ctx context.Context, now time.Time) error {
	if err := a.store.SettleRuns(ctx, now); err != nil {
		return err
	}
	var first error
	if err := a.reconcilePrecheckRuns(ctx, now); err != nil && first == nil {
		first = err
	}
	if err := a.store.UnsnoozeDueSuggestions(ctx, now); err != nil && first == nil {
		first = err
	}
	_ = a.store.PruneGitHubDeliveries(ctx, now.Add(-7*24*time.Hour))
	due, err := a.store.DueTriggers(ctx, now)
	if err != nil {
		return err
	}
	for _, d := range due {
		if err := a.tickTrigger(ctx, d, now); err != nil {
			slog.Warn("schedule trigger", "trigger", d.ID, "schedule", d.ScheduleID, "err", err)
			if first == nil {
				first = err
			}
		}
	}
	if err := a.tickWakeups(ctx, now); err != nil && first == nil {
		first = err
	}
	if err := a.tickEventWaits(ctx, now); err != nil && first == nil {
		first = err
	}
	if err := a.tickStaleWaits(ctx, now); err != nil && first == nil {
		first = err
	}
	if err := a.tickLookAround(ctx, now); err != nil && first == nil {
		first = err
	}
	return first
}

// tickLookAround triggers read-only proactive look-around scans for projects
// whose look_around_enabled is true and look_around_next_at <= now.
func (a *API) tickLookAround(ctx context.Context, now time.Time) error {
	due, err := a.store.DueLookAroundProjects(ctx, now)
	if err != nil {
		return err
	}
	var first error
	for _, d := range due {
		// Advance next_at first so an offline agent does not spin every tick.
		if err := a.store.AdvanceLookAround(ctx, d.ProjectID, now, d.IntervalMin); err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		if _, err := a.engine.TriggerLookAround(ctx, d.ProjectID, d.Focus); err != nil && !errors.Is(err, engine.ErrNoAgent) {
			slog.Warn("look-around scan", "project", d.ProjectID, "err", err)
			if first == nil {
				first = err
			}
		}
	}
	return first
}

// tickEventWaits cancels waits attached to ended tasks and wakes targets for
// active waits whose deadline_at has passed.
func (a *API) tickEventWaits(ctx context.Context, now time.Time) error {
	if err := a.store.CancelEndedEventWaits(ctx); err != nil {
		return err
	}
	expired, err := a.store.ExpireDueEventWaits(ctx, now)
	if err != nil {
		return err
	}
	for _, w := range expired {
		instr := fmt.Sprintf("Event wait deadline reached for %s (no matching event arrived before deadline). Instruction: %s", w.EventPattern, w.Instruction)
		if err := a.wakeWaitTarget(ctx, w, "wait.expired", instr); err != nil {
			slog.Warn("expire event wait wake", "wait", w.ID, "err", err)
		}
	}
	return nil
}

const staleWaitCheckback = 72 * time.Hour

// tickStaleWaits wakes the owner of any open task that has been in external
// waiting state for 3+ days with no linked wakeup or event trigger.
func (a *API) tickStaleWaits(ctx context.Context, now time.Time) error {
	cutoff := now.UTC().Add(-staleWaitCheckback).Format("2006-01-02T15:04:05.000000000Z")
	stale, err := a.store.StaleWaitingTasks(ctx, cutoff)
	if err != nil {
		return err
	}
	checkedAt := now.UTC().Format("2006-01-02T15:04:05.000000000Z")
	var first error
	for _, item := range stale {
		if err := a.store.MarkWaitingChecked(ctx, item.ID, checkedAt); err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		payload := map[string]any{
			"wakeupId":    "stale-wait-checkback",
			"instruction": fmt.Sprintf("3-day checkback: task has been waiting (%s) with no active wakeup. Verify current state, update the task, or link a wakeup.", item.WaitingNote),
			"by":          "system",
			"plannedAt":   now.UTC().Format(time.RFC3339),
			"last":        true,
		}
		if err := a.engine.Emit(ctx, item.ID, engine.Event{Type: engine.EventWakeup, Payload: payload}); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// tickWakeups fires the wakeups of tasks that are due at now. A wakeup of a
// task that ended is canceled. A missed time fires once, when it is not older
// than schedule.CatchUpWindow.
func (a *API) tickWakeups(ctx context.Context, now time.Time) error {
	if err := a.store.CancelEndedWakeups(ctx); err != nil {
		return err
	}
	due, err := a.store.DueWakeups(ctx, now)
	if err != nil {
		return err
	}
	var first error
	for _, d := range due {
		if err := a.tickWakeup(ctx, d, now); err != nil {
			slog.Warn("wakeup", "wakeup", d.ID, "task", d.TaskID, "err", err)
			if first == nil {
				first = err
			}
		}
	}
	return first
}

func (a *API) tickWakeup(ctx context.Context, d store.DueWakeup, now time.Time) error {
	var run *time.Time
	var next *time.Time
	if d.Cron == "" {
		if due := *d.NextRunAt; now.Sub(due) <= schedule.CatchUpWindow {
			run = &due
		}
	} else {
		spec, err := schedule.Parse(d.Cron, d.Timezone)
		if err != nil {
			return a.store.AdvanceWakeup(ctx, d.ID, nil, nil)
		}
		r, n := spec.Plan(*d.NextRunAt, now)
		if r != nil && (d.Until == nil || !r.After(*d.Until)) {
			run = r
		}
		if !n.IsZero() && (d.Until == nil || !n.After(*d.Until)) {
			next = &n
		}
	}
	// The wakeup moves on first: a wakeup that fails does not repeat at each
	// tick.
	if err := a.store.AdvanceWakeup(ctx, d.ID, next, run); err != nil {
		return err
	}
	if run == nil {
		return nil
	}
	payload := map[string]any{
		"wakeupId": d.ID, "instruction": d.Instruction, "by": d.CreatedRole,
		"plannedAt": run.UTC().Format(time.RFC3339), "last": next == nil,
	}
	if d.CreatedRole == "user" && d.CreatedBy != nil {
		payload["userId"] = *d.CreatedBy
	}
	return a.engine.Emit(ctx, d.TaskID, engine.Event{Type: engine.EventWakeup, Payload: payload})
}

func (a *API) tickTrigger(ctx context.Context, d store.DueTrigger, now time.Time) error {
	spec, err := schedule.Parse(d.Cron, d.Timezone)
	if err != nil {
		// A trigger that no longer parses (a zone that went away) stops.
		return a.store.AdvanceTrigger(ctx, d.ID, nil, nil)
	}
	run, next := spec.Plan(d.Due, now)
	var nextPtr *time.Time
	if !next.IsZero() {
		nextPtr = &next
	}
	// The trigger moves on first: a run that fails does not repeat at each
	// tick.
	if err := a.store.AdvanceTrigger(ctx, d.ID, nextPtr, run); err != nil {
		return err
	}
	if run == nil {
		return nil
	}
	sc, err := a.store.GetSchedule(ctx, d.TeamID, d.ScheduleID)
	if err != nil {
		return err
	}
	tr := d.ScheduleTrigger
	_, err = a.fireSchedule(ctx, sc, &tr, run, nil, now)
	return err
}

// fireSchedule starts one run of the schedule: from a trigger at its run time
// planned, or by hand (tr and planned nil, startedBy set). The run records
// why it did not start, so an error is only an error of the database.
func (a *API) fireSchedule(ctx context.Context, sc *models.Schedule, tr *models.ScheduleTrigger, planned *time.Time, startedBy *string, now time.Time) (*models.ScheduleRun, error) {
	source := "manual"
	var triggerID *string
	if tr != nil {
		source, triggerID = "schedule", &tr.ID
	}
	run, created, err := a.store.BeginRun(ctx, sc.ID, triggerID, source, planned, startedBy)
	if err != nil || !created {
		return run, err
	}
	if err := a.store.SettleRuns(ctx, now); err != nil {
		return nil, err
	}
	return a.runScheduleAttempt(ctx, sc, run, tr, planned, startedBy, now)
}

func (a *API) completeScheduleRun(ctx context.Context, sc *models.Schedule, runID, status string, taskID *string, reason string) (*models.ScheduleRun, error) {
	streak, err := a.store.FinishRun(ctx, runID, status, taskID, reason)
	if err != nil {
		return nil, err
	}
	if err := a.maybePauseAfterFailureStreak(ctx, sc, status, streak, reason); err != nil {
		return nil, err
	}
	if taskID != nil {
		if err := a.engine.Reconcile(ctx, *taskID); err != nil {
			slog.Warn("reconcile", "task", *taskID, "err", err)
		}
	}
	return a.store.GetScheduleRun(ctx, runID)
}

func (a *API) maybePauseAfterFailureStreak(ctx context.Context, sc *models.Schedule, status string, streak int, reason string) error {
	if status != models.RunFailed || streak < maxFailures || sc.Status != models.ScheduleActive {
		return nil
	}
	paused := models.SchedulePaused
	why := fmt.Sprintf("paused after %d failed runs in a row: %s", streak, reason)
	next := map[string]*time.Time{}
	for _, t := range sc.Triggers {
		next[t.ID] = nil
	}
	_, err := a.store.UpdateSchedule(ctx, sc.TeamID, sc.ID, store.SchedulePatch{Status: &paused, PausedReason: &why, Next: next})
	return err
}

// reconcilePrecheckRuns settles pending schedule runs whose async shell
// precheck job has finished or timed out, without blocking TickSchedules.
func (a *API) reconcilePrecheckRuns(ctx context.Context, now time.Time) error {
	runs, err := a.store.PendingPrecheckRuns(ctx)
	if err != nil {
		return err
	}
	var first error
	for i := range runs {
		r := runs[i]
		if r.PrecheckJobID == nil || *r.PrecheckJobID == "" {
			continue
		}
		sc, err := a.store.GetScheduleByID(ctx, r.ScheduleID)
		if err != nil {
			if first == nil {
				first = err
			}
			continue
		}
		jobStatus, _, errText, completedAt, err := a.store.GetAgentTaskOutcome(ctx, *r.PrecheckJobID)
		if err != nil {
			_, _ = a.completeScheduleRun(ctx, sc, r.ID, models.RunSkipped, nil, "precheck: "+err.Error())
			continue
		}
		switch jobStatus {
		case "completed":
			if r.PrecheckDeadline != nil && completedAt != nil && completedAt.After(*r.PrecheckDeadline) {
				if _, cerr := a.completeScheduleRun(ctx, sc, r.ID, models.RunSkipped, nil, "precheck: timed out (completed after deadline)"); cerr != nil && first == nil {
					first = cerr
				}
				continue
			}
			if reason := a.validatePrecheckPostCompletion(ctx, sc, &r); reason != "" {
				if _, cerr := a.completeScheduleRun(ctx, sc, r.ID, models.RunSkipped, nil, reason); cerr != nil && first == nil {
					first = cerr
				}
				continue
			}
			var tr *models.ScheduleTrigger
			if r.TriggerID != nil {
				for j := range sc.Triggers {
					if sc.Triggers[j].ID == *r.TriggerID {
						tCopy := sc.Triggers[j]
						tr = &tCopy
						break
					}
				}
			}
			actor := sc.CreatedBy
			if r.StartedBy != nil {
				actor = r.StartedBy
			}
			if actor == nil {
				_, _ = a.completeScheduleRun(ctx, sc, r.ID, models.RunSkipped, nil, "the creator of the schedule no longer exists")
				continue
			}
			if _, cerr := a.executeAndCompleteRunBody(ctx, sc, &r, tr, r.PlannedAt, r.StartedBy, *actor, now); cerr != nil && first == nil {
				first = cerr
			}
		case "failed", "cancelled":
			msg := strings.TrimSpace(errText)
			if msg == "" {
				msg = "command exited non-zero"
			}
			if _, cerr := a.completeScheduleRun(ctx, sc, r.ID, models.RunSkipped, nil, "precheck: "+msg); cerr != nil && first == nil {
				first = cerr
			}
		default:
			if r.PrecheckDeadline != nil && !now.Before(*r.PrecheckDeadline) {
				_ = a.store.CancelAgentTask(ctx, *r.PrecheckJobID, "precheck timed out")
				secs := sc.PrecheckTimeoutSec
				if secs <= 0 {
					secs = 30
				}
				if _, cerr := a.completeScheduleRun(ctx, sc, r.ID, models.RunSkipped, nil, fmt.Sprintf("precheck: timed out after %ds", secs)); cerr != nil && first == nil {
					first = cerr
				}
			}
		}
	}
	return first
}

// validatePrecheckPostCompletion revalidates schedule status, project state,
// actor membership, and the approved runtime/snapshot before executing a
// schedule body after an async shell precheck finishes.
func (a *API) validatePrecheckPostCompletion(ctx context.Context, sc *models.Schedule, r *models.ScheduleRun) string {
	if sc.Status != models.ScheduleActive {
		return "schedule is no longer active"
	}
	if archived, err := a.store.ProjectArchived(ctx, sc.ProjectID); err != nil {
		return "cannot verify project status: " + err.Error()
	} else if archived {
		return "the project is archived"
	}
	actor := sc.CreatedBy
	if r.StartedBy != nil {
		actor = r.StartedBy
	}
	if actor == nil {
		return "the creator of the schedule no longer exists"
	}
	if _, err := a.store.MemberRole(ctx, sc.TeamID, *actor); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return "the creator of the schedule is no longer a member of the team"
		}
		return "cannot verify actor membership: " + err.Error()
	}
	if strings.TrimSpace(r.PrecheckSnapshot) != "" {
		var snap precheckSnapshot
		if err := json.Unmarshal([]byte(r.PrecheckSnapshot), &snap); err != nil {
			return "precheck: invalid approval snapshot"
		}
		curAgent := ""
		if sc.AgentID != nil {
			curAgent = strings.TrimSpace(*sc.AgentID)
		}
		if strings.TrimSpace(sc.PrecheckCmd) != snap.PrecheckCmd ||
			sc.Mode != snap.Mode ||
			sc.Instructions != snap.Instructions ||
			sc.RunsIn != snap.RunsIn ||
			sc.ResultsTo != snap.ResultsTo ||
			*actor != snap.Actor ||
			curAgent != snap.AgentID ||
			strings.TrimSpace(sc.PrecheckAgentID) != snap.AgentID ||
			strings.TrimSpace(sc.PrecheckRuntimeID) != snap.RuntimeID ||
			strings.TrimSpace(sc.PrecheckDaemonID) != snap.DaemonID ||
			strings.TrimSpace(sc.PrecheckOwnerID) != snap.OwnerID ||
			strings.TrimSpace(sc.PrecheckRepo) != snap.Repo ||
			strings.TrimSpace(sc.PrecheckWorkdirPolicy) != snap.WorkdirPolicy {
			return "precheck: schedule or runtime approval changed while precheck was running"
		}
		rtID, daemonID, ownerID, repoRoot, policy, err := a.store.AgentRuntimeBinding(ctx, sc.TeamID, sc.ProjectID, snap.AgentID)
		if err != nil {
			return "precheck: approved runtime is no longer available"
		}
		if rtID != snap.RuntimeID || daemonID != snap.DaemonID || ownerID != snap.OwnerID || repoRoot != snap.Repo || policy != snap.WorkdirPolicy {
			return "precheck: runtime binding changed while precheck was running"
		}
	}
	return ""
}

// runScheduleAttempt validates gates, enqueues async shell prechecks when
// configured, or atomically executes the schedule body and finishes the run.
func (a *API) runScheduleAttempt(ctx context.Context, sc *models.Schedule, run *models.ScheduleRun, tr *models.ScheduleTrigger, planned *time.Time, startedBy *string, now time.Time) (*models.ScheduleRun, error) {
	if sc.Mode != models.ScheduleCreateTask && sc.Mode != models.ScheduleRunOnly {
		return a.completeScheduleRun(ctx, sc, run.ID, models.RunFailed, nil, "the mode "+sc.Mode+" is not available")
	}
	if archived, err := a.store.ProjectArchived(ctx, sc.ProjectID); err != nil {
		return a.completeScheduleRun(ctx, sc, run.ID, models.RunFailed, nil, err.Error())
	} else if archived {
		return a.completeScheduleRun(ctx, sc, run.ID, models.RunSkipped, nil, "the project is archived")
	}
	actor := sc.CreatedBy
	if startedBy != nil {
		actor = startedBy
	}
	if actor == nil {
		return a.completeScheduleRun(ctx, sc, run.ID, models.RunSkipped, nil, "the creator of the schedule no longer exists")
	}
	if _, err := a.store.MemberRole(ctx, sc.TeamID, *actor); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return a.completeScheduleRun(ctx, sc, run.ID, models.RunSkipped, nil, "the creator of the schedule is no longer a member of the team")
		}
		return a.completeScheduleRun(ctx, sc, run.ID, models.RunFailed, nil, err.Error())
	}
	// Precheck gate runs on scheduled ticks and is bypassed on manual runs.
	if startedBy == nil && strings.TrimSpace(sc.PrecheckCmd) != "" {
		cmd := strings.TrimSpace(sc.PrecheckCmd)
		if strings.HasPrefix(cmd, "builtin:") {
			ok, why, err := a.store.EvalBuiltinPrecheck(ctx, sc.TeamID, sc.ProjectID, cmd, now)
			if err != nil {
				return a.completeScheduleRun(ctx, sc, run.ID, models.RunSkipped, nil, "precheck: "+err.Error())
			}
			if !ok {
				return a.completeScheduleRun(ctx, sc, run.ID, models.RunSkipped, nil, "precheck: "+why)
			}
		} else {
			timeoutSec := sc.PrecheckTimeoutSec
			if timeoutSec <= 0 {
				timeoutSec = 30
			}
			agentID := ""
			if sc.AgentID != nil {
				agentID = strings.TrimSpace(*sc.AgentID)
			}
			snapBytes, err := json.Marshal(precheckSnapshot{
				PrecheckCmd:   cmd,
				Mode:          sc.Mode,
				Instructions:  sc.Instructions,
				RunsIn:        sc.RunsIn,
				ResultsTo:     sc.ResultsTo,
				Actor:         *actor,
				AgentID:       agentID,
				RuntimeID:     strings.TrimSpace(sc.PrecheckRuntimeID),
				DaemonID:      strings.TrimSpace(sc.PrecheckDaemonID),
				OwnerID:       strings.TrimSpace(sc.PrecheckOwnerID),
				Repo:          strings.TrimSpace(sc.PrecheckRepo),
				WorkdirPolicy: strings.TrimSpace(sc.PrecheckWorkdirPolicy),
			})
			if err != nil {
				return a.completeScheduleRun(ctx, sc, run.ID, models.RunFailed, nil, "cannot encode precheck snapshot: "+err.Error())
			}
			if _, err := a.store.EnqueuePrecheckForRun(ctx, sc, run.ID, cmd, timeoutSec, now.Add(time.Duration(timeoutSec)*time.Second), string(snapBytes)); err != nil {
				switch {
				case errors.Is(err, store.ErrForbidden):
					return a.completeScheduleRun(ctx, sc, run.ID, models.RunSkipped, nil, "precheck: "+err.Error())
				case errors.Is(err, store.ErrPrecheckBusy):
					return a.completeScheduleRun(ctx, sc, run.ID, models.RunSkipped, nil, "precheck: runtime concurrency limit reached")
				default:
					return a.completeScheduleRun(ctx, sc, run.ID, models.RunSkipped, nil, "precheck: no online runtime for shell precheck")
				}
			}
			return a.store.GetScheduleRun(ctx, run.ID)
		}
	}
	return a.executeAndCompleteRunBody(ctx, sc, run, tr, planned, startedBy, *actor, now)
}

// executeAndCompleteRunBody commits the schedule body side effect and the
// schedule_runs completion in a single atomic SQLite transaction so interrupted
// commits never produce duplicate tasks or schedule events.
func (a *API) executeAndCompleteRunBody(ctx context.Context, sc *models.Schedule, run *models.ScheduleRun, tr *models.ScheduleTrigger, planned *time.Time, startedBy *string, actor string, now time.Time) (*models.ScheduleRun, error) {
	if sc.Mode == models.ScheduleRunOnly {
		return a.wakeBotAtomic(ctx, sc, run, actor, now)
	}
	open, err := a.store.OpenRun(ctx, sc.ID, run.ID)
	if err != nil {
		return a.completeScheduleRun(ctx, sc, run.ID, models.RunFailed, nil, err.Error())
	}
	if open != nil {
		what := "the previous run is still open"
		if open.TaskIdentifier != "" {
			what = fmt.Sprintf("the task %s of the previous run is not done yet", open.TaskIdentifier)
		}
		return a.completeScheduleRun(ctx, sc, run.ID, models.RunSkipped, nil, what)
	}

	at := now
	if planned != nil {
		at = *planned
	}
	zone := "UTC"
	if tr != nil {
		zone = tr.Timezone
	} else if len(sc.Triggers) > 0 {
		zone = sc.Triggers[0].Timezone
	}
	loc, err := schedule.Location(zone)
	if err != nil {
		loc = time.UTC
	}
	local := at.In(loc)
	in := store.TaskInput{
		Title:       taskTitle(sc, local),
		Description: taskDescription(sc, local, startedBy != nil),
		Status:      models.StatusTodo,
		StateID:     sc.InitialStateID,
		ProjectID:   &sc.ProjectID,
		CreatedBy:   actor,
	}
	taskID, _, err := a.store.CompleteScheduleRunWithTask(ctx, sc, run.ID, in)
	if err != nil {
		if errors.Is(err, store.ErrInvalidState) || errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrInvalid) {
			return a.completeScheduleRun(ctx, sc, run.ID, models.RunFailed, nil, "cannot create the task: "+err.Error())
		}
		return nil, err
	}
	if err := a.engine.Reconcile(ctx, taskID); err != nil {
		slog.Warn("reconcile", "task", taskID, "err", err)
	}
	return a.store.GetScheduleRun(ctx, run.ID)
}

// wakeBotAtomic commits the run_only schedule event (and topic chat when
// runs_in is new_chat) together with schedule_runs completion in one atomic
// transaction, then wakes the project bot after commit.
func (a *API) wakeBotAtomic(ctx context.Context, sc *models.Schedule, run *models.ScheduleRun, actor string, now time.Time) (*models.ScheduleRun, error) {
	p, err := a.store.GetProject(ctx, sc.TeamID, sc.ProjectID)
	if err != nil {
		return a.completeScheduleRun(ctx, sc, run.ID, models.RunFailed, nil, err.Error())
	}
	if p.BotAgentID == nil {
		return a.completeScheduleRun(ctx, sc, run.ID, models.RunFailed, nil, "the project has no bot")
	}
	text := strings.TrimSpace(sc.Instructions)
	if text == "" {
		text = "Run the schedule " + sc.Name + "."
	}
	ev := engine.Event{Type: engine.ChannelSchedule, Payload: map[string]any{
		"text": text, "scheduleId": sc.ID, "scheduleName": sc.Name, "runId": run.ID, "userId": actor,
		"runsIn": sc.RunsIn, "resultsTo": sc.ResultsTo,
	}}
	createTopicChat := sc.RunsIn == "new_chat" || sc.RunsIn == "new"
	chatResultsTo := "none"
	if sc.ResultsTo == "channel" {
		chatResultsTo = "channel"
	}
	topicTitle := fmt.Sprintf("%s · %s", sc.Name, now.UTC().Format("2006-01-02 15:04"))
	chatID, err := a.store.CompleteScheduleRunWithBotWake(ctx, sc, run.ID, actor, topicTitle, ev, createTopicChat, chatResultsTo)
	if err != nil {
		return nil, err
	}
	if err := a.engine.ReconcileBotChat(ctx, sc.ProjectID, chatID); err != nil {
		slog.Warn("reconcile bot schedule", "project", sc.ProjectID, "chat", chatID, "err", err)
	}
	a.hub.Publish(channelTopic(sc.ProjectID), "changed", map[string]string{"projectId": sc.ProjectID})
	return a.store.GetScheduleRun(ctx, run.ID)
}

// taskTitle fills the title template of the schedule.
func taskTitle(sc *models.Schedule, at time.Time) string {
	tmpl := sc.TitleTemplate
	if tmpl == "" {
		tmpl = defaultTitleTemplate
	}
	title := strings.NewReplacer(
		"{{name}}", sc.Name,
		"{{date}}", at.Format("2006-01-02"),
		"{{time}}", at.Format("15:04"),
	).Replace(tmpl)
	title = strings.TrimSpace(title)
	if title == "" {
		title = sc.Name
	}
	return title
}

// taskDescription is the instructions of the schedule and where the task
// comes from.
func taskDescription(sc *models.Schedule, at time.Time, manual bool) string {
	how := fmt.Sprintf("for %s (%s)", at.Format("2006-01-02 15:04"), at.Location())
	if manual {
		how = fmt.Sprintf("by hand at %s (%s)", at.Format("2006-01-02 15:04"), at.Location())
	}
	note := fmt.Sprintf("Created by the schedule %q %s.", sc.Name, how)
	if strings.TrimSpace(sc.Instructions) == "" {
		return note
	}
	return strings.TrimSpace(sc.Instructions) + "\n\n---\n" + note
}
