# The process of a project: state table, owner, skills, files, pull requests

Terms: [`glossary.md`](glossary.md). Decisions: ADR 0008 to 0011 and 0015 in [`adrs/`](adrs/).

A task is the one place where a person and agents work together. Each task has a room. A project says, with one line for each state, who works on a task in that state. An owner agent stands between the person and the agents that do the work.

## Set up a project

1. Connect the machine that has the repository: open the Agents page, copy the connect command, and run it on that machine (`cotask connect <server> --token <code>`). The command gives the machine a credential of its own and starts the daemon. No password is necessary. The daemon registers the agent CLIs that run on the machine. Each minute it looks again for a CLI that it does not run yet, so a CLI that you install or repair later, or that did not answer in time at the start, becomes available without a restart. This does not stop the turns that run.
2. Create the project in the web app. Keep "Let agents work on this project" on, choose an agent and say where the code is: a **GitHub repository** (`owner/name`, an https or an ssh URL) or a **local folder** on the machine of the agent. This gives the project the standard state table and makes the agent the owner.

### Where the code is

- A **GitHub repository** belongs to the project, so every machine can work on it. A machine that has no local folder of it clones it once into `~/cotask_workspaces/.repos/<host>/<owner>/<name>`, with the git credentials of the machine (ssh keys, or `gh auth login` for https), and makes the worktree of each task from the clone. A private repository needs credentials on the machine; git never asks for a password there. The base branch is the default branch of the remote unless the project names one.
- A **local folder** is the path of a repository on one machine. On that machine it wins over the GitHub repository.

Change both on the Workflow page of the project, or with `cotask project set <key> --repo owner/name --branch main`.

For an existing project, open its Workflow page and use "Use the standard process".

## The state table

Each state has one line.

| Field | Meaning |
|---|---|
| Handler | Who works on a task in this state: nobody (a person decides), an agent, or the owner |
| Skill | The instructions that the handler follows |
| Next | Where the task goes when the handler delivers `done` |
| Back | Where the task goes when the handler delivers `changes` |

The standard table:

| State | Handler | Skill | Next | Back |
|---|---|---|---|---|
| Backlog | Owner | Clarify | Todo | |
| Todo | Agent | Implement | In Review | |
| In Progress | Agent | Implement | In Review | |
| In Review | Agent | Review | Reviewed | In Progress |
| Reviewed | Owner | Accept | Merging | In Progress |
| Merging | Agent | Land | Done | In Progress |
| Done, Canceled | (end) | | | |

Rules:

- A handler ends its turn with a verdict. `done` moves the task to the next state. `changes` moves it to the back state, with the result of the handler as the feedback. `blocked` stops the run and wakes the owner.
- A loop is a back state. A task can go back from one state three times. Then the run stops and the owner decides.
- A todo state and the working state after it are one unit when they have the same handler and the same skill: the task moves to the working state when the handler starts.
- An agent keeps one session for each task. When the task comes back to it, it continues that session.
- All handlers deliver under one name, `result`. The prompt of a handler contains the last result, which is the handoff from the handler before it.
- A state without a handler is a gate: the task waits there for a person.
- A done or canceled state removes the workspace of the task. A worktree with changes that are not committed stays.

## The owner

The owner is an agent of the project. It is responsible for each task from the first idea to the merged work. It is not a step of the process: events wake it for one turn, and it has one session for the life of the task.

| Event | What the owner does |
|---|---|
| A person writes in the room | Answers, updates the description of the task, creates a sub-task, or tells the handler |
| The task enters a state that the owner handles | Follows the skill of that state (Clarify in Backlog, Accept in Reviewed) |
| A run needs help: a blocked handler, a turn limit, a task that goes back too many times, a failed run | Takes over: answers, retries, changes the spec, moves the task, or splits it |
| The checks of a pull request fail, or a pull request is closed without a merge | Decides what to do |
| A sub-task reaches an end state | Checks if the parent can continue |

The owner acts with the same commands as a person: `cotask task update`, `cotask task move`, `cotask task create --parent`, `cotask room say`, `cotask room resolve`. It ends each turn with a reply and a status:

| Status | Meaning | Room status |
|---|---|---|
| `handled` | The owner did what the event needed | as the run says |
| `waiting` | The owner asked the person a question | needs input, with the question |
| `escalate` | The person must decide or act | needs input, with the request |

The person is asked only after the owner. A problem goes directly to the person when the owner handled the same problem once and it came back, when the owner cannot run, or when the owner used its 40 turns on the task.

Entry into a backlog state does not wake the owner. The first message of the person does. A task that nobody discusses costs no turn.

By default the owner can approve a merge: it moves the task out of Reviewed when the evidence covers each acceptance criterion, the review is clean, the checks pass and the change can be undone. Turn off "The owner can approve and move a task by itself" on the Workflow page to keep that move for the person. The server then refuses the move of the owner.

The owner works in its own directory. It can read the workspace of the task and it does not change it.

## The bot of a project

The bot is an agent that manages the project for the people of the team (ADR 0015). It turns what people ask into tasks, starts them, follows them, reports, and proposes changes of the settings. It does not do the work of a task: the handlers do, and the owner of each task accepts it.

The install of the standard table makes its agent the bot. Change or remove the bot in the settings of the project: the Bot section of the Workflow page, `PATCH /projects/{id}` with `botAgentId`, or `cotask project set <key> --bot <agent>`.

People talk to the bot in the channel of the project: the Bot link of a project in the web app. One channel for the team shows the messages, what the bot did, the events that woke it, and its proposals. An owner or an admin applies or dismisses a proposal there; the answers that the bot offers with a question are buttons.

| Event | What the bot does |
|---|---|
| A person writes in the channel without a quote | Answers, creates or changes tasks, starts them, or proposes a change of the settings |
| The owner cannot work or escalates a task without a channel binding in this project | Decides what the person must know, and tells them |
| A task that the bot created reaches done or canceled | Checks if the goal needs more work, and tells the person who asked |
| A person applies or dismisses a proposal of the bot | Continues |

The bot acts with the same commands as a person: `cotask task create`, `cotask task update`, `cotask task move`, `cotask room say`, `cotask project view`, `cotask task wakeup`, `cotask schedule run`. The server keeps it to its project. A change of the settings (`cotask project state`, `cotask project set`, `cotask schedule create|update|pause|resume`) becomes a proposal in the channel; an owner or an admin applies it, with the role of that person. The bot cannot delete, cannot change members, integrations or agents, and cannot move a task out of a state that the owner handles, except out of Backlog.

### From a requirement to merged work

### Draft intake in a test project

Use a test project with a bot, an owner and the standard table. Add a state named **Draft** in the backlog category with no agent handler. This opts the project into immediate intake. The standard table stays unchanged.

The channel receipt confirms storage only. For a clear new problem the bot runs `cotask task create "<title>" --project <key> --source-seq <message number>`. It answers status questions directly. The server uses the original message, including file references, as the first room message. The issue, first owner job and channel handoff action commit together. The action names the issue and source message. If the owner cannot take a new request, the channel keeps the excerpt and shows **Owner unavailable** without an issue or handoff. A failed attempt to select **New issue** leaves the original choices open. Restore or replace the owner and ask the bot to retry with the original message number. Reposting the receipt alone does not wake the bot again. The project, message sequence and part (default 1) identify the handoff across retries. A retry returns the existing issue without sending assignment notifications again. The source survives edits to the issue description.

Split only clear requests that can be verified independently. Keep steps and symptoms of one problem together. For each independent request add `--part <number> --source-text "<exact excerpt>"` in source order, starting at 1. The room receives that excerpt with the source file references. The channel keeps the full input. Retry a failed part with the same number and excerpt. Each part commits separately. If you clear the owner between parts, existing bindings still replay. A new Draft request for the same message shows **Owner unavailable** until you restore an owner and retry it. New messages cannot start Draft intake without an owner. The server matches excerpts in part order, even when commands arrive out of order or an earlier part quotes a later request. Use a separate message for `/start` authorization. An excerpt cannot turn quoted text into that command.

For a direct reference or a unique answer to a room question, run `cotask task route --project <key> --source-seq <number> --candidate <issue key>`. Use the same part flags for a split. Similar wording alone does not establish a match. For an ambiguous reply or approval, repeat `--candidate` for each plausible issue. Use `--ask` if even a single match is uncertain. The server stores the excerpt and candidate IDs. Only the sender can choose a listed issue or a new Draft. The server checks the project again at selection. The binding, room message and channel action commit together. A retry cannot change a binding or resolve a pending choice.

In the iOS channel, each original message shows its parts in source order. Each routed part shows its issue key and handling state. A committed Draft move refreshes the channel even when the bot is idle. For a pending part, the sender can tap an issue or **New issue**. After a timeout, the client reloads the channel to check whether the selection succeeded. The default channel view includes the latest 500 events plus older sources with pending choices, failed handoffs or recent actions. Explicit page limits and cursors still return only the requested page.

Each project runs up to three owner turns at once, independently of the handler limit. The oldest eligible job starts first. A reply releases the slot immediately. Moving a task to done or canceled cancels its queued or active owner turn and invalidates the token, even without a close workflow. After 90 seconds without a machine heartbeat, reconciliation fails its claimed turns and releases their slots. An unanswered owner turn can retry once. Revoking or replacing the owner cancels queued and active turns in the same transaction. Granting access again does not restore the old tokens. On reconciliation the new owner receives unfinished input in a fresh session without consuming a retry. The next turn in the same room waits for the previous process to end and reads new input in room order. The project bot response includes an optional `ownerWork` map keyed by the source message number for the first part. Later parts use the message number and part number separated by a colon, for example `42:2`. Forwarded replies do not create another work entry. Values are `queued`, `active`, `waiting` (a person must answer or act), or `failed` (the owner could not work). Finished handoffs leave the map. A work failure does not change a send receipt. On iOS the status appears under the handoff. The open channel checks the bot response every four seconds when it contains a handoff.

When a daemon registers again, the server retries interrupted turns from the saved cursor. A receipt with a committed handoff stays in the channel history and no longer wakes the bot. Pending messages still wake it. After two failed attempts the bot does not retry that input. On reconnection it starts a fresh turn for unread Draft messages that the interrupted turn did not accept. An owner reply survives a restart even if the daemon did not report completion. An owner turn can access its task by ID or identifier, create direct children and open a separate follow-up in the default backlog of the same project. An owner cannot transfer its task to another project or remove it from the project. A transfer by a person cancels the old turn and invalidates its token. The transfer marks an active job for the next sweep, even after a reply. The sweep retries unanswered input. After a reply it processes only unread follow-ups and starts no turn if none remain. Even after a restart, the destination owner starts a fresh session without a new message or daemon registration. The server checks the job, task and project again in the write transaction. A request still reading its body when the turn ends cannot change the task or its room. The owner can look up direct children in that project and move them from backlog to todo when their blockers are done. It cannot list unrelated tasks, read agent job histories, edit another room or act after its reply. It can download files from its own room and its original channel receipt.

The owner asks questions in Draft. When the scope is clear, the owner saves the description with a nonempty `## Acceptance criteria` section and no `## Open questions` section. The owner moves the issue to Backlog unless the latest human message (the source or a room reply) has `/start` alone on the first line. Only a ready issue with this authorization goes to Todo. A person can also explicitly move ready work to Todo. The bot cannot start it. Both Backlog and Todo require the clarified description. Canceling before the first start keeps these checks in force. A person can reopen the issue in Draft to continue clarification. The issue stays in its project until it starts.

A quoted reply goes to the issue linked to the original channel message. It waits if the handoff is pending. The owner’s questions, blockers and results appear with the original quote and issue key. They do not start a bot turn. If the issue moves to another project after it starts, the new owner’s escalations use the new project’s bot. Earlier replies stay in the original project.

### Projects without Draft intake

The rules of the bot follow `grill-tickets` and `grill-spec-tickets` of harness-stack. When a person brings a requirement, the bot:

1. Interviews in rounds: numbered questions, each with a recommended answer. A question that needs the code stays open for the owner of the task.
2. Summarizes the goal, the decisions and the scope, and asks the person to confirm.
3. Writes the spec and sizes it: one task, a parent with sub-tasks (each with `## Blocked by`), or separate tasks.
4. Shows what it will create and waits for approval, unless the person said to create the tasks directly.
5. Creates the tasks, blockers first. Only tasks that nothing blocks start; the owner of the parent starts each sub-task when its blockers are done.
6. Reports, then follows the work through events: a task that it created ends, or an owner needs a person.

It ends each turn with a reply and a status: `handled`, `waiting`, `escalate`, or `quiet` when the event needs nothing. A question can offer 2 to 4 answers to pick.

The bot takes at most 12 turns in an hour and 50 in a day. After 5 turns in a row that no person asked for, it pauses until a person writes in the channel. The skill `bot` holds the notes of the team for the bot; cotask ships its rules.

### Bot charter, durable memory, modes, chats, waits, and cross-bot mail

- **Charter and durable memory**: Each project bot keeps a structured charter (`Purpose`, `How I work`, `Never`, and `trustedGithubLogins`) plus durable dated facts and markdown topic notes (`cotask bot charter`, `cotask bot memory`). Secrets and live task state are rejected from durable memory. Bot edits to `Never` guardrails, `trustedGithubLogins`, or autonomous mode changes become channel proposals (`202`) for an admin to apply. Untrusted external text is fenced with randomized markers across bot and owner prompts.
- **Anti-noise protocol**: Both project bots and task owners can finish background turns silently via `--verdict quiet` (or `NO_REPLY`), generating zero notifications, zero pushes, and zero channel relays. Channel timelines hide `quiet` and `turn_started` events behind an Activity log toggle.
- **Structured `Needs you` asks, task hygiene, and close guard**: Bots and owners can attach multi-question, single- or multi-select asks (`--ask`, `--option`, `--recommended`, `--multi`) answered via `/channel/answer` or `/room/answer`. Tasks support `doneMeans`, `waitingNote` (promoting room status to `waiting` with 3-day stale-wait checkbacks), optimistic concurrency (`expectedVersion`), hygiene warnings, and a close guard blocking terminal moves while open PRs, active runs, or active waits remain unless overridden with `force` and a reason.
- **Event waits, bounded `watch-pr`, and schedule prechecks**: Use `cotask bot wait` for one-shot reactive waits with optional deadlines and `cotask task watch-pr` for bounded PR CI, conflict, and review auto-remediation (unauthorized external reviewers escalate without waking code workers). Schedules support trigger presets (`hourly`, `daily`, `weekdays`, `weekly`), SQL/shell prechecks (`--precheck`), and isolated topic-chat execution (`--runs-in new_chat`, `--results-to channel|none`).
- **Operating modes, live steering, topic chats, and thread muting**: Configure `codeWorkMode` (`delegate | direct`), `askMode` (`structured | chat`), and model/thinking defaults via `cotask bot set`. Live running handlers can be steered or interrupted via `cotask room steer`, and handler `question` verdicts wake the task owner first (`cotask room reply-worker`). Projects support Home Channel plus independent topic chats (`cotask bot chats`, `cotask bot new-chat`, `cotask bot work list|forget`) and external thread muting (`cotask bot leave-thread`, auto-unmuting on explicit `@`-mention).
- **Proactive Look-Around and cross-bot typed mail**: Periodic `bot_scan` look-around runs (`cotask bot look-around`) operate under a strictly read-only guard that can only read project state and record deduplicated suggestions (`cotask bot suggestions`, with 14-day dismissal suppression and atomic acceptance into issues). Active team bots are discoverable via `GET /bots` (`cotask bot list`) and coordinate with task owners through typed mail (`cotask mail send --kind handoff|question|status`, `cotask mail reply`), where `handoff` and `question` wake targets and passive `status` mail requires an open task, refuses while a reply is owed, and never wakes the recipient.

The list of the projects shows the status of each bot as a dot on the tile of the project, on the web and on the phone:

| Status | When |
|---|---|
| `working` (the dot pulses) | A turn of the bot is queued or runs |
| `error` | The last turn failed after its retry, the machine heartbeat expired during the turn, or the bot agent does not exist; the next turn clears it |
| `needs_input` (waiting for a person) | The bot asked a question, or it pauses after 5 turns that no person asked for |
| `idle` | Nothing of the above; also while the bot waits for the end of its hour or day limit |

`GET /projects` and `GET /projects/{id}` carry it as `botStatus` (absent when the project has no bot). The stream `GET /projects/stream` sends a `bot_status` event `{ projectId, botStatus }` to the clients of the team at each change. On iOS, a 4xx stream response triggers one list read and ends the subscription. A 401 also expires the session. After a transient failure, iOS retries with a delay that doubles from one second to a maximum of 30 seconds. A successful connection resets the delay. When a daemon starts again, the server fails the turns that the old process ran, at once: the bot retries once, then shows `error`.

If a machine stops sending heartbeats for more than 90 seconds, the next reconciliation ends its claimed turn. Cancelling all jobs of an agent ends its turn immediately without an error. Pending channel messages normally wait for a new event to wake the bot. For Draft intake, an expired first attempt resumes on the next sweep after the runtime returns online. If the bot already replied, only unread input wakes it then. A manual cancellation does not trigger recovery. Removing a team member cancels their bot turns in that team and clears the affected project dots.

While a turn of the bot runs, the channel shows a loading bubble at the end of its messages, on the web and on the phone. The bubble streams what the agent writes and a short line for each tool that it uses, as in `Bash: List the open tasks`; it leaves out thinking and the results of tools. The daemon sends the output of the turn to the server as for any job; the server sends the new lines as a `bot_output` event `{ jobId, lines: [{ seq, kind, text }] }` on the stream of the channel, and `GET /projects/{id}/bot/output` returns the lines so far for a client that opens the channel during the turn or reconnects. When the turn writes its reply, or ends with nothing to do, that record replaces the bubble. The channel history keeps only the final reply: a reload after a normal turn shows no intermediate output.

A message sent during a turn appears in the project channel immediately. The daemon forwards it to a running Claude process through its stream-json input. Codex, Cursor, and OpenCode receive their prompts as command arguments, so their next turn reads the message. A follow-up that the running process does not confirm also stays in the channel for the next turn.

During a turn, the composer shows **Send** when it has text or files. An empty composer shows **Stop turn**. This button sends the displayed job ID to `POST /projects/{id}/bot/stop`. Stopping a turn cancels its agent job and keeps the partial text and tool steps in a channel message marked **Stopped**. Tasks already created or moved keep their state. The next turn receives a note about the stop. A repeated or late stop leaves the final reply and any newer turn intact.

## Skills

A skill is a text of instructions in Markdown. cotask ships seven: Implement, Review, Land, Clarify, Accept, Owner and Project bot. Edit them or add your own on the Skills page. A change of a skill applies to the next turn.

A built-in skill that nobody changed follows each release of cotask. When a person changes a built-in skill, the team keeps its text and later releases do not replace it.

The built-in skills carry the methods of the harness-stack skills:

| Skill | Method |
|---|---|
| Implement | `implement`: plan small steps, test first, run every check, attach visual evidence, open a pull request with Summary, Evidence and Merge Danger, deliver `## PR`, `## Verification`, `## Adjacent issues`; fix feedback item by item |
| Review | `code-review`: pin the head SHA, review Standards and Spec separately, check the earlier findings first in a re-review |
| Land | `pr-land`: wait for the checks, update a branch that is behind, merge with rebase, then merge commit, then squash, and trust only `MERGED` |
| Clarify | `grill-with-docs` and `write-spec`: interview in rounds with a recommended answer for each question, write the spec, split it into sub-tasks with `## Blocked by` |
| Accept, Owner | `shepherd-tickets`: the evidence gate before a merge, answers with sources, the same problem twice goes to the person, follow-up work as separate tasks |

The engine writes the prompt around the skill: the task, the files of the task, the skill, the last result, the workspace, the new messages of the room, and how to deliver with the meaning of each verdict. A skill says only how to do the work.

## Files

A task and its room accept files: images, video and other types, 100 MB each. A person adds them in the room (button, paste, or drag and drop). The New issue form also takes files in the same three ways; it uploads them when it creates the issue, and when an upload fails, "Upload files" sends only the remaining files to the same issue. An agent adds them with `cotask attach <file>` and reads them with `cotask files` and `cotask files get <id>`.

The server stores the content on the local disk, or in S3 when a bucket is set:

| Variable | Meaning |
|---|---|
| `S3_BUCKET` | The bucket. Empty: the local disk is used |
| `S3_PREFIX` | Key prefix in the bucket (default `cotask/`) |
| `AWS_ACCESS_KEY_ID`, `AWS_SECRET_ACCESS_KEY`, `AWS_SESSION_TOKEN` | Credentials |
| `AWS_REGION` or `AWS_DEFAULT_REGION` | Region (default `us-east-1`) |
| `AWS_ENDPOINT_URL` | Only for an S3-compatible service |
| `S3_USE_PATH_STYLE` | `true` for a service that needs path-style addresses |
| `COTASK_UPLOAD_DIR` | Directory of the local storage (default: `uploads` beside the database) |

With S3, a download is a redirect to a presigned link that is valid for 30 minutes. `scripts/start.sh` reads `~/.config/aws/s3.env` when it exists and uses the prefix `cotask-dev/`.

## Pull requests

A task shows its pull requests on its card and in its room.

- A pull request belongs to a task when its head branch is the branch of the workspace (`cotask/<identifier>`), or when its branch, title or body names the identifier of the task. A handler also names the URL of its pull request in its result, which links it. A person can link one by its URL in the room.
- The GitHub App of the server keeps the state current: open, merged or closed, the checks, and the size of the change. A pull request of a repository where the App is not installed has the link only.
- A merged pull request moves its task to the first done state, unless an agent still works on the task or the task has another open pull request.
- Failed checks and a pull request that is closed without a merge wake the owner.

### Connect GitHub

Open Settings, Integrations, and select "Install the GitHub App". GitHub asks for the account and the repositories, and asks you to authorize the App. Do this one time for each account; a repository that you add to the installation later needs no more configuration. The page lists the accounts and the repositories that are connected. The installation goes to the team of the page only when GitHub confirms that you can access it; otherwise the page says why it did not connect the installation.

The operator of the server registers the App one time (GitHub, Settings, Developer settings, GitHub Apps):

| Field | Value |
|---|---|
| Callback URL | `https://<your server>/api/github/setup` |
| Request user authorization (OAuth) during installation | on. GitHub then sends the browser to the callback URL after an installation, with the code that the server uses to verify the installation. The Setup URL is not used. |
| Webhook URL | `https://<your server>/api/github/webhook` |
| Webhook secret | a random text; the server gets the same text in `COTASK_GITHUB_WEBHOOK_SECRET` |
| Repository permissions | Pull requests: read. Checks: read. Commit statuses: read. Metadata: read. |
| Events | Pull request, Check run, Status |

The server gets the name of the App (the last part of `https://github.com/apps/<name>`) in `COTASK_GITHUB_APP_SLUG`, and the client ID and a client secret of the App in `COTASK_GITHUB_CLIENT_ID` and `COTASK_GITHUB_CLIENT_SECRET`. A server without the webhook secret refuses the events. A server without the client ID or the client secret cannot verify an installation, so it shows no install link.

An event of a repository webhook names no installation, so it changes nothing. Install the App instead.

## Sub-tasks

A task can have a parent. The owner or the bot creates sub-tasks when work is too large for one implementer. Each sub-task names the sub-tasks that must be done first in its `## Blocked by` section. The room of a task lists its sub-tasks. When a sub-task reaches an end state, the owner of the parent wakes and starts each sub-task whose blockers are all done. Important work that a task did not plan for becomes a separate task, not a sub-task.

## Schedules

A schedule starts work at set times: a weekly report, a dependency check, a cleanup of the backlog. It belongs to a project and has a name, instructions, and one or more cron triggers in a time zone. ADR 0016 has the rules.

At each time of a trigger the server creates a task in the project: the title comes from the template of the schedule (`{{name}} · {{date}}` by default), the description is the instructions, and the state is the initial state of the schedule or the first todo state. From there the state table works on it as on any task.

- One open run at a time: while the task of the last run is not done or canceled, a new run is skipped.
- A server that was down starts one run for the latest missed time, when it is at most 24 hours old.
- After 5 failed runs in a row the server pauses the schedule.
- A run acts for the creator of the schedule, or for the person who runs it by hand.

```
cotask schedule create --project ENG --name "Weekly report" \
  --cron "0 9 * * 1" --tz Asia/Shanghai --instructions-file weekly.md
cotask schedule preview --cron "0 9 * * 1-5" --tz Asia/Shanghai
cotask schedule list
cotask schedule run "Weekly report"      # now, also when paused
cotask schedule runs "Weekly report"
cotask schedule pause|resume|archive "Weekly report"
```

A schedule with `--mode run_only` creates no task: each run wakes the bot of the project in its channel with the instructions, for work such as a daily triage.

A **wakeup** brings the owner of a task back to it later, with an instruction: once, or on a cron until an end date. It writes a `wakeup` event in the room, and ends with the task. The room of a task lists its wakeups; the owner sets its own from a turn.

```
cotask task wakeup create --after 2h --instruction "Check whether the deploy went out."
cotask task wakeup create --task ENG-12 --cron "0 9 * * 1-5" --until 2026-12-31 --instruction "Report the progress."
cotask task wakeup list --task ENG-12
cotask task wakeup cancel <wakeup-id> --task ENG-12
```

## The workflow library

The engine runs each line of the state table as a small step tree. The step tree format, with loops, conditions, shell steps and expressions, is still there for a project that needs more than the table: see [`workflows.md`](workflows.md). A project uses the library only while no state of it has a handler.
