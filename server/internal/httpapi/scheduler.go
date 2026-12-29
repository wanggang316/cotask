package httpapi

import (
	"context"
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
		a.wakeWaitTarget(ctx, w, "wait.expired", instr)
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
	status, taskID, reason := a.startRun(ctx, sc, run, tr, planned, startedBy, now)
	if status == models.RunPending {
		// Async shell precheck job was enqueued; TickSchedules will settle the
		// run once the daemon reports job completion or the timeout expires.
		return a.store.GetScheduleRun(ctx, run.ID)
	}
	return a.completeScheduleRun(ctx, sc, run.ID, status, taskID, reason)
}

func (a *API) completeScheduleRun(ctx context.Context, sc *models.Schedule, runID, status string, taskID *string, reason string) (*models.ScheduleRun, error) {
	streak, err := a.store.FinishRun(ctx, runID, status, taskID, reason)
	if err != nil {
		return nil, err
	}
	if status == models.RunFailed && streak >= maxFailures && sc.Status == models.ScheduleActive {
		paused := models.SchedulePaused
		why := fmt.Sprintf("paused after %d failed runs in a row: %s", streak, reason)
		next := map[string]*time.Time{}
		for _, t := range sc.Triggers {
			next[t.ID] = nil
		}
		if _, err := a.store.UpdateSchedule(ctx, sc.TeamID, sc.ID, store.SchedulePatch{Status: &paused, PausedReason: &why, Next: next}); err != nil {
			return nil, err
		}
	}
	if taskID != nil {
		if err := a.engine.Reconcile(ctx, *taskID); err != nil {
			slog.Warn("reconcile", "task", *taskID, "err", err)
		}
	}
	return a.store.GetScheduleRun(ctx, runID)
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
		jobStatus, _, errText, err := a.store.GetAgentTaskOutcome(ctx, *r.PrecheckJobID)
		if err != nil {
			_, _ = a.completeScheduleRun(ctx, sc, r.ID, models.RunSkipped, nil, "precheck: "+err.Error())
			continue
		}
		switch jobStatus {
		case "completed":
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
			status, taskID, reason := a.executeRunBody(ctx, sc, &r, tr, r.PlannedAt, r.StartedBy, *actor, now)
			if _, cerr := a.completeScheduleRun(ctx, sc, r.ID, status, taskID, reason); cerr != nil && first == nil {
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

// startRun does the work of a run and returns its outcome. For async daemon
// shell prechecks it enqueues the precheck job and returns models.RunPending
// without blocking TickSchedules.
func (a *API) startRun(ctx context.Context, sc *models.Schedule, run *models.ScheduleRun, tr *models.ScheduleTrigger, planned *time.Time, startedBy *string, now time.Time) (status string, taskID *string, reason string) {
	if sc.Mode != models.ScheduleCreateTask && sc.Mode != models.ScheduleRunOnly {
		return models.RunFailed, nil, "the mode " + sc.Mode + " is not available"
	}
	if archived, err := a.store.ProjectArchived(ctx, sc.ProjectID); err != nil {
		return models.RunFailed, nil, err.Error()
	} else if archived {
		return models.RunSkipped, nil, "the project is archived"
	}
	// The run acts for the person who started it, or for the creator of the
	// schedule: that person must still be a member of the team.
	actor := sc.CreatedBy
	if startedBy != nil {
		actor = startedBy
	}
	if actor == nil {
		return models.RunSkipped, nil, "the creator of the schedule no longer exists"
	}
	if _, err := a.store.MemberRole(ctx, sc.TeamID, *actor); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return models.RunSkipped, nil, "the creator of the schedule is no longer a member of the team"
		}
		return models.RunFailed, nil, err.Error()
	}
	// Precheck gate runs on scheduled ticks and is bypassed on manual "Run now".
	if startedBy == nil && strings.TrimSpace(sc.PrecheckCmd) != "" {
		cmd := strings.TrimSpace(sc.PrecheckCmd)
		if strings.HasPrefix(cmd, "builtin:") {
			ok, why, err := a.store.EvalBuiltinPrecheck(ctx, sc.TeamID, sc.ProjectID, cmd, now)
			if err != nil {
				return models.RunSkipped, nil, "precheck: " + err.Error()
			}
			if !ok {
				return models.RunSkipped, nil, "precheck: " + why
			}
		} else {
			jobID, err := a.store.EnqueuePrecheckJob(ctx, sc, cmd)
			if err != nil {
				if errors.Is(err, store.ErrForbidden) {
					return models.RunSkipped, nil, "precheck: " + err.Error()
				}
				return models.RunSkipped, nil, "precheck: no online runtime for shell precheck"
			}
			timeout := time.Duration(sc.PrecheckTimeoutSec) * time.Second
			if timeout <= 0 {
				timeout = 30 * time.Second
			}
			if err := a.store.SetRunPrecheckJob(ctx, run.ID, jobID, now.Add(timeout)); err != nil {
				_ = a.store.CancelAgentTask(ctx, jobID, "failed to track precheck")
				return models.RunFailed, nil, "cannot track precheck job: " + err.Error()
			}
			return models.RunPending, nil, ""
		}
	}
	return a.executeRunBody(ctx, sc, run, tr, planned, startedBy, *actor, now)
}

func (a *API) executeRunBody(ctx context.Context, sc *models.Schedule, run *models.ScheduleRun, tr *models.ScheduleTrigger, planned *time.Time, startedBy *string, actor string, now time.Time) (status string, taskID *string, reason string) {
	if sc.Mode == models.ScheduleRunOnly {
		return a.wakeBot(ctx, sc, run, actor, now)
	}
	// One open run at a time: work does not pile up when it is slower than
	// the schedule.
	open, err := a.store.OpenRun(ctx, sc.ID, run.ID)
	if err != nil {
		return models.RunFailed, nil, err.Error()
	}
	if open != nil {
		what := "the previous run is still open"
		if open.TaskIdentifier != "" {
			what = fmt.Sprintf("the task %s of the previous run is not done yet", open.TaskIdentifier)
		}
		return models.RunSkipped, nil, what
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
	t, _, err := a.store.CreateTask(ctx, sc.TeamID, in)
	if err != nil {
		return models.RunFailed, nil, "cannot create the task: " + err.Error()
	}
	return models.RunRunning, &t.ID, ""
}

// wakeBot runs a run_only schedule: it writes the instructions in the
// channel of the project, which gives the bot of the project a turn. The run
// is complete once the bot has the event; the turn of the bot is in the
// channel.
func (a *API) wakeBot(ctx context.Context, sc *models.Schedule, run *models.ScheduleRun, actor string, now time.Time) (status string, taskID *string, reason string) {
	p, err := a.store.GetProject(ctx, sc.TeamID, sc.ProjectID)
	if err != nil {
		return models.RunFailed, nil, err.Error()
	}
	if p.BotAgentID == nil {
		return models.RunFailed, nil, "the project has no bot"
	}
	text := strings.TrimSpace(sc.Instructions)
	if text == "" {
		text = "Run the schedule " + sc.Name + "."
	}
	ev := engine.Event{Type: engine.ChannelSchedule, Payload: map[string]any{
		"text": text, "scheduleId": sc.ID, "scheduleName": sc.Name, "runId": run.ID, "userId": actor,
		"runsIn": sc.RunsIn, "resultsTo": sc.ResultsTo,
	}}
	// When runs_in is new_chat (or new), create an isolated topic chat and run
	// the scheduled turn there; results_to == "channel" mirrors handled output
	// back to Home Channel on completion.
	if sc.RunsIn == "new_chat" || sc.RunsIn == "new" {
		resultsTo := "none"
		if sc.ResultsTo == "channel" {
			resultsTo = "channel"
		}
		title := fmt.Sprintf("%s · %s", sc.Name, now.UTC().Format("2006-01-02 15:04"))
		chat, err := a.store.CreateBotChat(ctx, sc.ProjectID, title, resultsTo, actor)
		if err != nil {
			return models.RunFailed, nil, "cannot create topic chat: " + err.Error()
		}
		ev.Payload["chatId"] = chat.ID
		if err := a.engine.AppendChannelEventChat(ctx, sc.ProjectID, chat.ID, ev); err != nil {
			return models.RunFailed, nil, "cannot wake the bot: " + err.Error()
		}
		return models.RunCompleted, nil, ""
	}
	if err := a.engine.AppendChannelEvent(ctx, sc.ProjectID, ev); err != nil {
		return models.RunFailed, nil, "cannot wake the bot: " + err.Error()
	}
	return models.RunCompleted, nil, ""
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
