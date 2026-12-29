# Testing

cotask has four levels of tests. The first three need no agent and no network, and run in CI (`.github/workflows/test.yml`).

| Level | Command | What it uses | Time |
|---|---|---|---|
| Unit and integration | `cd server && go test ./...` | The engine with an in-memory port; the HTTP API with SQLite, a test acts as the daemon | seconds |
| End to end, server | `cd server && go test -tags e2e ./e2e/ -timeout 15m` | The real server and daemon binaries, git worktrees with a bare remote, `cotask deliver`, a scripted agent CLI | about 50 s |
| End to end, web | `pnpm --filter @cotask/web e2e` | The same installation, the Vite dev server, Chromium through Playwright | about 50 s |
| Real agents | `scripts/e2e-real.sh <sandbox repository>` | The agent CLIs on your machine and pull requests in a sandbox repository on GitHub | minutes, costs tokens |

Before the first web run, install the browser once: `pnpm --filter @cotask/web exec playwright install chromium`.

## The scripted agent

`server/e2e/testdata/opencode` is a shell script with the name of an agent CLI. The daemon finds it on its `PATH` and runs it as `opencode run <prompt>`. It acts on its role (`COTASK_ROLE`) and on markers in the title of the task, and it keeps its memory in files of the workspace:

| Marker in the title | Behavior |
|---|---|
| none | The implementer commits and delivers `done`; the reviewer delivers `clean`; the merger pushes to the base branch and delivers `merged` |
| `[review-once]` | The reviewer asks for one fix, then accepts |
| `[blocked]` | The implementer delivers `blocked` until a person writes "Use CSV" |
| `[silent]` | The implementer never delivers |
| `[incomplete]` | The implementer delivers without a required section |
| `[slow]` | The first turn of the implementer does not end by itself |

Both end-to-end suites use this script, so a flow behaves the same in the server suite and in the browser.

## What the end-to-end suites cover

Server, workflow library (`server/e2e/flows_test.go`), one subtest for each flow:

- Todo to Done with the two decisions of the person; the commit is on the task's branch, reaches the remote only after the approval, and the worktree is removed at the end.
- A new task branch starts from the remote base branch after an earlier merge.
- Review findings go back to the implementer, and the review runs again.
- A backlog task is discussed with the dispatcher, which saves the spec into the task; the move to Todo starts the build.
- A blocked agent gets the answer of the person and continues after "Run again".
- An agent that never delivers gets three turns, then the run asks for a person.
- An incomplete delivery waits for "Accept".
- The person stops a running turn and tries it again.
- A turn that the daemon lost in a restart runs again.
- An agent runs as many turns at a time as its limit allows; "Stop all" frees it.
- An archived agent takes no work until it is restored.
- A task that is canceled during a turn stops the agent; a worktree with changes stays.
- A turn token cannot be replaced by a user token, and opens nothing else.

Server, state table and owner (`server/e2e/table_flows_test.go`):

- Todo to Done with no decision of a person: the owner approves the merge, and the timeline names who moved the task.
- A review with findings sends the task back; the second review passes.
- The owner makes a backlog request clear: it asks, gets the answer, writes the spec into the task and starts the work.
- The owner answers a blocked implementer and starts the work again.
- The owner hands a problem that it cannot solve to the person, who answers and starts the state again.
- An implementer that never delivers goes to the owner after three turns, then to the person.
- A project keeps the approval of a merge for the person: the owner asks, the person moves the task.
- The owner splits a task; the end of the sub-task ends the parent.
- The person stops a running turn and tries it again.

Server, project channel (`server/e2e/bot_input_test.go`):

- `TestDraftFromChannel` adds Draft only to its test project. A scripted bot answers a status question and handles a repeated receipt through the CLI. The owner receives the source text and moves the clarified issue to Backlog. The bot then routes a follow-up to the same room through the CLI. The HTTP tests cover repeated excerpts, partial retries, ambiguous approvals, stale candidates, sender-only selection, choices beyond the latest 500 events and channel notifications for an idle bot. The HTTP tests in `draft_test.go` cover owner restoration after a failed handoff, notification dismissal across retries, same-project edits, clarification before Backlog, cancellation and authorized entry into Todo.

iOS project channel (use the fixture in `apps/ios/ui-tests.yml`):

- `testPartialHandoffRecovery` captures a failed part and its restored destination. `testFailedPartSurvivesUntilRetry` checks that the successful binding stays intact.

- `testChannelDestinations` shows the split and an ambiguous approval, selects an issue and checks the final status. `testChannelNewDestination` selects a new Draft. The fixture checks the message number, part and target of the request.
- `testChoiceReloadsBoundPartsAfterLostResponse` checks the channel after a timeout with 500 newer events.

Server, channel owners (`server/internal/httpapi/owner_queue_test.go` and `owner_recovery_test.go`):

- `TestOwnerTransferRestartBeforeReconcile` reopens SQLite immediately after a transfer to a project with only an owner. Repeated sweeps restore one fresh turn for unanswered input or an unread follow-up. A reply without a follow-up starts no turn.
- `TestOwnerRegrantDoesNotRestoreEdits` checks that revocation and regrant reject old edits and delivery while a fresh turn receives unfinished input.
- `TestOwnerWorkPerSourcePart` and `testOwnerWorkSeparatesPartsOfOneReceipt` check independent work labels for two issues from the same receipt.
- `TestProjectOwnerQueue` and `TestOwnerFailureAndProjectIsolation` check the three slots per project, the fourth queued turn, immediate release on a reply and a failed retry.
- `TestParallelOwnerOrder` checks that B waits, C and A finish in order, and new B input reaches only B in room order.
- `TestDraftRestart` reopens the SQLite database after receipt, atomic creation and handoff, interruption and delivery. `TestDraftRestartAfterHeartbeatExpiry` covers a longer outage. `TestOwnerTurnIsolation` checks room and job permissions, identifier search and expired turns.
- `TestOwnerWriteRechecksTurn` delays the request body until after transfer, reply or replacement. `TestDraftExpiryAtRetryLimit` checks that only fresh input wakes the bot after two failed attempts, with and without a committed handoff.
- `TestOwnerReplacementAfterHeartbeatExpiry` and `TestOwnerExpiryWithoutWorkflow` check claim expiry and replacement. `TestDraftExpiryAfterReplyPreservesUnreadInput` checks that only unread input wakes the bot after a reply and a disconnect.
- `TestOwnerTerminalTasksReleaseCapacityWithoutWorkflow` checks cancellation of claimed and queued turns before a replacement takes the fourth task. `TestOwnerSweepRetiresPreviouslyClosedTask` checks cleanup of a claim left by an earlier version. `TestOwnerRetiredOnTerminalCategoryChange` checks bulk state changes. `TestOwnerCannotAcquireDestinationProject` checks that neither an owner edit nor a human transfer grants the old token access to a new project.
- `TestOwnerReadsOnlyRoomAndReceiptFiles` checks attachment access and job history. `TestOwnerStartsDirectChildAndCreatesFollowUp` covers dependent children and independent follow-ups.

On iOS, `ChannelSendTests.testOwnerWorkAfterRelaunchDoesNotRetryReceivedMessage` restores a lost receipt and checks all four work states without another send. `ProjectMenuTests.testOwnerWork` captures the four labels in the simulator.

Web (`apps/web/e2e/*.spec.ts`), through Chromium:

- A new project gets its state table, owner and repository in one step.
- The Edit issue dialog saves a new title after the owner moves a channel Draft to Backlog.
- The Workflow page changes a line of the state table, the owner settings and the states.
- A skill is created, edited and deleted; a built-in skill is not deleted.
- Agents are created, limited, given variables and archived; the value of a variable never shows outside its editor.
- A Todo issue reaches Done with no decision; the room shows the owner, the handlers with their skills, the approval of the owner and who moved the issue.
- A review sends the issue back once.
- The owner asks in Backlog, the person answers in the composer and starts the work.
- A blocked implementer: the owner escalates, the person answers and starts the state again; with the other marker the owner answers by itself.
- A project that keeps the approval for the person shows "Move to Merging".
- The room lists the sub-tasks that the owner created.
- A running turn is stopped and tried again.
- A message and a move of a second member of the team show the name and the avatar of that member; "You" is only the current user.
- A file is added in the composer, shows in the timeline and in Files, and is deleted.
- A pull request is linked by its URL; a signed webhook of an installation of the team makes it live with a failed check, and the card shows it.
- The Settings page shows the accounts where the GitHub App is installed. The setup URL gives an installation to the team only when a fake GitHub (`e2e/fake-github.mjs`) confirms that the person can access it; otherwise the page says why.
- On a screen of the size of a phone: the navigation is a drawer, the room takes the screen, and no page is wider than the screen.
- At 375x667 and 390x844, the decision title and each action stay fully in view with an eight-line draft. When the keyboard opens, the timeline keeps at least 40% of the visible room height.
- The board has a column for each state and shows the status of each room.
- A member reads the Workflow page and the Members page without controls; the owner makes the member an admin, cannot leave as the last owner, and removes the member.
- A user in two teams switches team with the switcher and sees only the projects of the selected team; a URL without a team opens the same page in the last used team.
- The navigation shows the status of the bot of a project (idle, working, waiting for a person, error) and changes it without a reload. The channel header also shows the error state.
- A turn of the bot shows a loading bubble with the streamed text and step lines; the reply replaces it, and a reload shows only the reply.
- A user with no team sees "Create your team"; the URL of the team follows the name and can be edited; the user enters the new team.
- A visitor without sign-in reads the privacy policy at `/privacy`; the sign-in page links to it.
- The pickers of the Workflow page offer the agents that the person may bind: a private agent of an admin is missing until the admin shares it on the Agents page; the owner of the team sees its visibility but cannot change it.
- A job of a task of another team opens its room in that team from the activity of the agent.
- An owner makes a join link on the Members page and disables another; a visitor sees the team and the role, signs up on the page of the link, which passes the sign-up policy, and enters the team; the visitor signs in on the link of another team and joins; a signed-in user joins with one click.
- "Continue with Google" with a fake Google (a local JWKS and a stub of Google Identity Services): it signs in to the user with the same email, removes the password of that user and ends its sessions, and tells the person; the button loads the script again after a failure and takes no clicks while the request runs; the sign-up policy refuses a new email; on the page of a join link a new person signs up and enters the team.
- Bot alignment flows (`apps/web/e2e/bot.spec.ts`): editing charter and adding/forgetting durable memory facts, toggling the Activity log to hide/reveal quiet turns, answering multi-question multi-select structured asks, creating/closing/reopening topic chats and inserting fresh-session dividers, and accepting proactive look-around suggestions into tracked issues. Server HTTP suites (`bot_charter_memory_test.go`, `task_hygiene_asks_test.go`, `event_waits_prechecks_test.go`, `bot_chats_modes_test.go`, `suggestions_mail_test.go`) verify migrations `0038..0042`, fencing, quiet protocol, close guards, bounded `watch-pr`, schedule prechecks, live steering, topic chat isolation, read-only `bot_scan`, and typed cross-bot mail under `-race`.

`COTASK_SHOTS=<directory> pnpm --filter @cotask/web e2e` also saves screenshots of the main pages. With `COTASK_SHOTS_VIEWPORT=390x844` the screenshots have the size of a phone.

## Real agents

`scripts/e2e-real.sh` runs one task from a request in Backlog to Done with real agents and a real pull request: the owner makes the request clear, an agent builds, a second agent reviews, the owner accepts, an agent merges. It keeps its files in a temporary directory and uses its own ports (`COTASK_HOME`, `COTASK_WORKSPACES`, `COTASK_DAEMON_ADDR`), so it does not touch your cotask configuration or a daemon that already runs.

`scripts/e2e-real.sh` was run on 2026-11-21 with Claude Code 2.1.329 as owner, implementer and merger, and Codex CLI 0.171.0 as reviewer, against the private repository `wanggang316/cotask-e2e-sandbox`. From one sentence of the person in Backlog to Done it took 202 seconds and no decision of a person:

| Time | What happened |
|---|---|
| 0 s | The person wrote the request in the room |
| 16 s | The owner wrote a spec with three acceptance criteria into the task and moved it to Todo |
| 21 s | The implementer worked in the worktree and opened pull request 6 |
| 57 s | The reviewer reviewed the change; the pull request was linked to the task from the result |
| 145 s | The owner accepted the work and moved the task to Merging |
| 165 s | The merger merged the pull request |
| 202 s | Done |

The flows below were run by hand on 2026-11-20 with the workflow library (Claude Code 2.1.327 as implementer, dispatcher and merger, Codex CLI 0.170.0 as reviewer). Each one ended as expected:

| Flow | Result |
|---|---|
| Todo to Done | Pull request 1 opened by the implementer, reviewed clean, merged after the approval |
| Draft in Backlog | The dispatcher asked one question, then saved a spec with five acceptance criteria into the task |
| Merge of a branch that conflicts | The merger returned the task; the implementer resolved the conflict in its session; the review ran again; pull request 2 merged |
| Review with a finding | The reviewer asked for one fix; the implementer fixed it in its session; the second review was clean after one round |
| Stop a running turn | The agent process and its children ended; "Try again" continued the work |
| Daemon restart during a turn | The lost turn failed and ran again as a second attempt; the task reached the gate |
| Two merges at the same time | One merged; the other was returned, fixed, reviewed again and merged |

## Environment variables for tests

| Variable | Meaning |
|---|---|
| `COTASK_HOME` | Directory of the daemon's id, pid and log (default `~/.cotask`) |
| `COTASK_WORKSPACES` | Directory of the working directories of tasks (default `~/cotask_workspaces`) |
| `COTASK_DAEMON_ADDR` | Address of the daemon's health and control server (default `127.0.0.1:19514`) |
| `COTASK_DAEMON_POLL` | How often the daemon asks for jobs, as a Go duration (default `3s`) |

The HTTP tests in `channel_reply_test.go` cover pending quotes, interleaved issues, duplicate requests, a busy bot, failed publication, reconnect, revoked ownership and project changes. The Web Draft test checks the owner result and key.

### Channel migration 0035

From `server`, run `go test -count=1 ./internal/db -run TestChannel`. The suite checks a fresh database, restart, bounded copying with legacy inserts, updates and deletes, interruption, and rejection of inconsistent schemas and bindings. A failed marker must leave the 0030 table and synchronized stage intact. Subsequent legacy writes must survive a retry on that same database.

The server checks the migration ledger, channel DDL and live task bindings against the original room input on startup. Each completed handoff or forwarding action must still have its receipt. Match the task key within the original team so a project move remains valid. For a Draft, verify the first room input. Later owner replies cannot replace it. A receipt may outlive a deleted task. Pending choices require a nonempty JSON array of distinct, nonblank string IDs. Moved or deleted candidates can remain in the snapshot.

New room inputs record the source project. For a forward, match the original user message in the target room by source project, channel sequence, part and excerpt. A quote cannot replace the original. An older forward without a project stamp needs a matching route action in the original channel. Match stamped inputs first. Each remaining receipt needs a distinct unstamped input. Two projects can share the same client ID or omit it. `TestChannelDistinctForwardInputs` checks both cases after a transfer. Room and channel sequences are independent. `TestChannelForwardedOriginal` checks the coordinator and startup against the COT-54 round 4 cases.

The server copies up to 500 bindings per transaction. The original table remains authoritative until the swap and version record commit together. A compatibility trigger fills the source text on a five-field legacy insert. On a mismatch, preserve the database and WAL for reconciliation. Do not stamp the version, drop staging objects or restore an older snapshot over accepted writes. After a new-format write, recover with a compatible instance on the same database.

For an isolated overlap test, run `cotask-server migrate-0035 DATABASE` against a copy of an existing database with every earlier migration applied, including `0034_push.sql`. The command refuses a database that lacks one, because recording 0035 before it would leave a gap in the ledger. This command never starts the HTTP server or scheduler. It prints a line before each transaction. `check` validates state and can copy the first batch. `copy` continues the scan. `swap` verifies the copy and commits the schema and ledger. On each prompt, drain outstanding writers, hold admission to **all** writers, send `step` followed by a newline on stdin, and release admission at the next prompt or successful `done`. Allow queued writes between steps. EOF pauses before the next transaction and returns a failure. Restart the command only after checking the cause. A completed database is checked without another swap.

Ordinary startup runs these transactions without pauses and requires exclusive migration access. Never start it alongside the coordinator. During overlap, keep the old service available, fence background writers independently and track requests on old connections. Drain old turns before enabling new routing semantics. The command cannot fence another process or establish delivery authorization. A successful receipt does not prove owner publication.
