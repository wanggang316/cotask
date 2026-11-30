# Schedules start work at set times

Status: Accepted

A team wants recurring work without a person who creates it each time: a weekly report, a dependency check, a cleanup of the backlog. Multica solves this with autopilots (cron or webhook triggers that create an issue or run an agent) and issue wakeups (a timer on one issue that brings an agent back to it). This decision takes the part of that design that cotask needs now.

## Decision

- A **schedule** belongs to a project. It has a name, instructions in Markdown, a mode, one to ten **triggers**, and keeps a **run** for each time it starts.
- A trigger is a five-field cron expression (or a descriptor such as `@daily`) in an IANA time zone. A trigger that runs more often than every 5 minutes is refused: each run makes a task.
- The mode `create_task` is the only mode now. A run creates a task in the project, with the title template of the schedule (`{{name}}`, `{{date}}`, `{{time}}`, in the zone of the trigger; default `{{name}} · {{date}}`) and the instructions as its description, in the initial state of the schedule or else the first todo state. The state table of the project then decides who works on it, as for any task. The mode `run_only` (one agent turn without a task) is reserved for later.
- The server runs the scheduler: one loop every 30 seconds beside the sweeper, no new process, and no daemon needed. A trigger stores its next run time in the fixed-width form, so the due query compares text.
- **Missed runs**: when the server was down, a trigger starts one run, for the latest missed time, and only when it is at most 24 hours old. Older times are dropped. A schedule that resumes from a pause does not catch up the runs of its pause.
- **Idempotency**: a run of a trigger is unique by `(trigger_id, planned_at)`. The trigger moves to its next time before the run starts, so a failing run does not repeat at each tick.
- **One open run**: when the task of the last run is not done or canceled yet, the run is `skipped` with the reason. Work does not pile up when it is slower than the schedule.
- A run is `running` while its task is open, then `completed` (task done) or `canceled` (task canceled or deleted). `skipped` and `failed` carry a reason. After 5 failed runs in a row the server pauses the schedule and says why.
- **Who a run acts for**: the creator of the schedule, or the person who pressed "run now". The task records that person as its creator. When that person is no longer a member of the team, the run is skipped.
- **Permissions** (ADR 0014): every member sees the schedules of the team and can create one. Its creator, and an owner or an admin of the team, change, pause, resume, run and archive it. Deleting archives: the schedule stops, its runs stay.
- "Run now" also runs a paused schedule, to try it. An archived schedule does not run.

## Consequences

- The API has `/schedules` (list, create, get, change, archive), `/schedules/{id}/run`, `/schedules/{id}/runs` and `/schedules/preview` (the next run times of a cron expression). A change of `triggers` replaces all the triggers of the schedule.
- The CLI has `cotask schedule` (list, show, create, update, pause, resume, archive, run, runs, preview), so an agent, such as the bot of a project, can manage schedules as a person does.
- Next steps: a page in the web app; a wakeup on a task (a room event that wakes the owner at a time); the `run_only` mode; the bot of the project as the agent of a schedule. Webhook triggers wait until a team asks for them.
