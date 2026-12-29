# Each project has a bot that manages it

Status: Accepted

The owner of a task (ADR 0009) is responsible for one task. Nobody is responsible for the project: a person turns a goal into tasks, starts them, follows them across rooms, and changes the state table. We want one party that does this work of a manager for the people of the team, without doing the work of the tasks.

Each project can have a **bot**. The bot is an agent of the team, set on the project like the owner. The people of the team talk to it in the **channel** of the project. It creates tasks, starts them, changes them, writes in their rooms, reports, and proposes changes of the settings. It does not write code and it does not open a repository.

## How it works

- The bot is a setting of the project, `bot_agent_id`. The install of the standard state table makes its agent the bot when the project has none. Only an owner or an admin of the team sets the bot, with the rules of ADR 0014 for the binding of an agent.
- The channel is `project_events`: messages of people and of the bot, what the bot did, notices, proposals and the status of the bot. All the members of the team see one channel.
- The engine keeps one session of the bot for each project, in `project_bots`, like the owner keeps one for each task. An event wakes the bot for one turn. The turn runs in its own directory, as a job with the role `bot` and the project, without a task. A turn of the bot does not wait for the turn limit of its agent and does not count against it.
- These events wake the bot: a message of a person in the channel; the owner of a task of the project escalates, or cannot work; a task that the bot created reaches done or canceled; a proposal of the bot is applied or dismissed; a run of a schedule in the mode `run_only` (ADR 0016). The events of the tasks become notices of the channel, so that the people see what woke the bot.
- The bot ends each turn with `cotask deliver` and a verdict: `handled`, `waiting`, `escalate`, or `quiet` when the event needs nothing. A question can carry 2 to 4 options and a recommended one, which the clients show as buttons.

## The limits

The bot acts with the cotask CLI and the turn token, like the owner. `botGuard` keeps a token of a bot to its project, on the server:

| Request | For the bot |
|---|---|
| Reads of the team (projects, states, labels, skills, agents, members) | allowed |
| The tasks of its project: list, read, create, change, move, write in the room, set and cancel a wakeup | allowed; a list of tasks shows its project only; a task of another project is 404 |
| The schedules of its project: list, read, runs, run now | allowed; a list shows its project only; a schedule of another project is 404 |
| A change of the settings of its project: a line of the state table, a new state, the owner settings, the repository, the standard table, a new schedule, a change, a pause or a resume of a schedule | a proposal in the channel (202); an owner or an admin applies it, and the change runs again with the login and the role of that person |
| A move out of a state that the owner handles, other than Backlog | 403: the owner or a person accepts the work |
| Everything else: deletes (an archive of a schedule too), members, integrations, agents, the bot of the project, the channel, other projects | 403 |
| A request after the end of the turn | 401 |

The limits of the bot of a project: 12 turns in an hour and 50 in a day; after 5 turns in a row that no person asked for, the bot pauses until a person writes in the channel. A turn that ends without a reply runs a second time, then the channel tells that the bot could not work. Cancelling agent jobs ends the turn without an error. When the heartbeat of a claimed turn expires, the server fails the turn without queuing a retry on the lost machine. Removing a member cancels their bot jobs in the team and removes their bots from its projects.

The rules of the bot ship with cotask in its prompt and change with each release. The skill `bot` of the team holds the notes of the team, which the prompt puts after the rules. Texts of people and of other agents go into the prompt inside a fence that they cannot close, as data.

## Rejected

- The bot acts with the role of the person who woke it. A config change is the only action that needs more than the role of a member, and a proposal gives it to the person who applies it, so a check of the role of the requester adds nothing now. The job keeps the requester (`requester_id`) for the record of what the bot did.
- The bot applies a change of the settings by itself. A wrong state table stops every task of the project, and the change can be large. Orca and the Chief of Staff agent of Multica both ask before a structural change.
- One channel for each person. A project is the work of the team; the people see the same decisions and the same proposals.
- A scheduler in the bot (sleep, poll). Waits end the turn; the events above wake the bot again.
- The bot as a new kind of agent. It is an agent of the team; the setting of the project gives it the role.

We took the trigger model and the limits from the squad leader, the wakeups and the Chief of Staff agent of Multica, and the verdict `quiet`, the decision with options and the fence from the bots of Orca.

## Delivery of messages from iOS

The iOS channel saves each outgoing message and its files on the device, by user and project. It shows the message immediately. A failed message stays there until the person resends, edits and sends, or deletes it. Opening the channel never sends it. An error in a bot turn does not change delivery of the message.

For a recoverable send, POST to `/projects/{id}/channel/messages/{clientId}` with the usual text and file IDs. The first message for that project, user and client ID wins. The bot transaction checks the ID before it writes an event or wakes the bot. GET at the same path checks delivery across all events. Both return `accepted` and the original `event` (null when absent). After an uncertain result, iOS checks this receipt before a manual retry and reuses the ID only if the server reports no message. Other clients can still POST without an ID for a 204 response.

Each send or retry belongs to the login and team active when the person taps the button. A login or team change stops further requests for that attempt. The original user can recover the saved message manually, even if the app switched back to the same team.

On launch, the channel reads each saved message independently. If it cannot read a record, it leaves the file in place, warns the user and shows the other messages.

## Quoted replies

A channel POST can include `replyTo` with the channel `projectId` and event `seq`. For a split message, include the selected positive `part`. A reply to an owner question inherits its part. The server rejects ambiguous references and attempts to change a pinned part. Before a source has any binding, iOS pins part 1 for send and retry. It waits for that binding even if another part arrives first. A request without a part cannot select a lone later part. The server checks the project and resolves the selected user or owner message to the original receipt. It stores the quoted text and sequence with the reply. Only the issue bound to that receipt gets the input. Until the binding exists, the channel event holds the input. The owner's prompt includes a bounded quote separately from the new input, so a short answer identifies its question. The first handoff copies pending replies from current members in sequence before it queues the owner. A receipt that never becomes an issue has no room destination. The bot does not read quoted replies as input.

An active owner turn can retry the same verdict and body after a lost acknowledgement. The server trims surrounding whitespace and compares both values with the committed room message. A match succeeds without a second write, relay or pull request link. A mismatch, a revoked grant or a transfer to another project invalidates the request. The next grant starts a fresh session.

For bound issues, the owner's explicit `waiting`, `escalate` and `handled` deliveries go directly to the channel. A delivery queues its room event in the same transaction. The request and the periodic sweep can publish it. Each attempt checks the project, owner binding, agent and team membership. Removing or replacing the owner discards pending posts in the same transaction. Each turn records the owner grant generation. Revocation increments the generation. Both enqueue and publication check it, so restoring the same agent cannot publish queued posts or late deliveries from an earlier grant. The channel post and queue removal commit together. These posts replace the escalation notice for bound issues and do not wake or steer the bot.

The server records the project and task transfer generation that started each owner turn. Each change of project increments that generation and discards the task’s unpublished posts in the same transaction. Returning to the original project cannot restore an earlier token, session or post. An update that keeps the same project preserves them. If a started issue moves to another project, neither a pending post nor a late reply from the original project goes to the new channel. The new project's owner escalations use its normal bot notices because the original receipt belongs to the old project.

Before the bot publishes an ordinary escalation or a notice about a failed owner turn, it checks the starting project, owner grant and task transfer generation. A stale notice cannot wake the bot or enter its prompt, even after a restart.

The owner update quotes the most recent channel source in the input that the owner read. A later message cannot redirect a delayed update. If a turn read no channel source, its escalation still uses the normal bot notice even if the first binding arrives during the turn.

On iOS, Reply selects a user message or an owner update. For a split message, the person chooses the issue or excerpt. The outbox retains the selected part. The composer previews the quote until the user cancels or sends. If the project removes its bot, a person can still reply to a bound message. Canceling or sending returns to the no-bot notice. The outbox keeps the target sequence with the outgoing message in its project directory, including across a restart or edit. Web shows the owner, issue key, original quote and update.
