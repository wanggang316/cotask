# cotask

cotask manages tasks and moves each task to its result with coding agents. A task has one activity (in the code: its room). A workflow engine drives the work in the room from the state of the task.

## Language

### People and teams

**User**:
A person with a login. A user can be a member of more than one team.
_Avoid_: account, person (in the API)

**Team**:
The tenant of cotask. A team holds projects (and through them tasks, states, rooms and files), labels, skills, workflows, GitHub installations and Lark bindings. A user sees and changes only the data of the teams that the user is a member of. A request names its team with the header `X-Cotask-Team`.
_Avoid_: workspace (a workspace is the worktree of a task), organization, tenant

**Member**:
A user in a team, with a team role: owner, admin or member.
_Avoid_: seat, collaborator

**Join Link**:
A link that lets a person join a team with the role of the link, admin or member; never owner. Owners and admins make and disable it. It is valid until it expires, is used up or is disabled. A valid link also lets a person sign up when the sign-up policy refuses the email. Its code is the secret of the link.
_Avoid_: invite, invitation (an invitation goes to one email)

**Sign-up Policy**:
Who can make an account without a join link: `open`, `allowlist` (default; the listed emails and domains) or `closed`. The first user of an empty instance can always sign up. Set by `COTASK_SIGNUP`, `COTASK_ALLOWED_EMAILS` and `COTASK_ALLOWED_EMAIL_DOMAINS`.

**Identity**:
The account of a person at a sign-in provider (only Google now), linked to one user by the provider and the subject (the stable id of the account). A Google sign-in finds the user by the identity, else links the identity to the user with the same email, else signs up a new user without a password under the sign-up policy. The first link to a user who has a password removes the password, ends the sessions of the user and revokes its machine tokens (its machines show offline at once and must run `cotask connect` again), because password sign-up does not verify the email.

**Team Role**:
What a member can do in a team. An owner can do everything, and only an owner deletes the team or makes, changes or removes an owner. An admin also manages members, the team, its integrations and the settings of its projects. A member works on tasks, creates projects and skills, and deletes what the member created. A team always has an owner. The matrix is in ADR 0014. In the API the field is `role`.
_Avoid_: permission level, guest

### Tasks and states

**Task**:
One item of work in a project or outside any project, identified by a key such as `ENG-12` or `TSK-1`. The web UI shows it with the label "Issue".
_Avoid_: ticket, work item

**Direct Agent Assignment**:
Assigning an agent (`assigneeAgentId`) directly to a task. It is orthogonal to the human assignee (`assigneeId`). When a task has no project, or belongs to a project with no configured workflows and no state-table handlers, the engine synthesizes a direct work binding (`direct:work:<agentId>`) so the assigned agent executes the task in `todo` / `in_progress`, supports conversational follow-up in the room, and cleans up tracked workspaces on close (`direct:cleanup`). When a project defines workflows or state-table handlers, those bindings govern exclusively and direct bindings are not synthesized.
_Avoid_: ad-hoc workflow, unmanaged agent

**PR Merge Policy**:
The rule that controls what happens when a linked pull request merges. A project sets `prMergePolicy` (`done` by default, `wake_owner`, or `none`). A task may override it with `closeOnMerge` (`true` forces auto-close to `done`, `false` keeps the task open—resolving to `wake_owner` when the project policy is `wake_owner` and `none` otherwise—and `null` inherits the project policy, or `done` for tasks without a project).
_Avoid_: merge hook, auto-merge rule

**Project**:
A group of tasks that share a key prefix, a set of states, a set of enabled workflows and zero or more project resources.
_Avoid_: repo, workspace

**Project Resource**:
A code source attached to a project. A project can have many resources, each of one kind:
- `git_repo`: a shared Git repository URL and optional base branch. Every member of the team sees it, and daemons clone it on demand. It supports cone-mode `sparse_paths` (relative directory prefixes) and always runs in `worktree` mode.
- `local_directory`: a local filesystem path bound to one user and one daemon. Only that user and daemon see the path; shared prompts never expose any user's local path. It runs in `worktree` mode (creating an isolated git worktree per task) or `in_place` mode (running directly in the local directory, which task cleanup never modifies or deletes).
_Avoid_: mount, volume, checkout

**State**:
A named position of a task in its project, such as `In Review`. Each project defines its own states.
_Avoid_: status, stage, column

**State Category**:
One of five fixed groups that each state belongs to: backlog, todo, in_progress, done, canceled. The `status` field of a task carries it.
_Avoid_: state type, status

**Gate**:
A state that no enabled workflow triggers on. A task in a gate waits until a person moves it.
_Avoid_: approval step, manual stage

### Activity (room)

**Activity**:
The full history of one task, shown below its fields on the issue detail: comments of people and agents, deliveries, state changes and the turns of each role. A task has exactly one activity. The UI never says "room"; the code, the API (`/tasks/{id}/room`), the CLI (`cotask room`) and the agent prompts still call it the room of the task.
_Avoid_: chat, thread, session, room (in the UI)

**Comment**:
A message that a person, the owner or an agent writes in the activity of a task. The next agent turn, or the owner, reads it. In the API it is a room event of type `message`.

**Room Status**:
A value derived from the run and its jobs that tells a person if the room needs them: idle, working, needs input, error, done.
_Avoid_: task status, run status

**Attention**:
The condition of a run that cannot continue without a person. The room status is then "needs input".
_Avoid_: blocked, stalled

### Workflows

**Workflow**:
A declaration that says in which states it applies and which steps it runs. A project enables workflows; a workflow does not belong to one project.
_Avoid_: pipeline, playbook

**Workflow Version**:
An immutable snapshot of a workflow. A run uses the version that was current when the run started.
_Avoid_: revision, draft

**Trigger**:
The part of a workflow that binds it to states. At most one enabled workflow triggers on a state of a project.
_Avoid_: hook, event handler

**Step**:
One node in the step tree of a workflow version. Each step has a stable id and one kind, such as `launch`, `message`, `run`, `wait` or `while`.
_Avoid_: stage, phase, action

**Role**:
A named agent participant in a workflow, such as `implementer` or `reviewer`. A project binds each role to an agent. It is not the team role of a member.
_Avoid_: seat, worker

### Execution

**Engine**:
The part of the server that starts runs, moves cursors and checks deliveries. It contains no workflow and no state name.
_Avoid_: dispatcher, scheduler, orchestrator

**Run**:
One execution of a workflow version on one task. A task has at most one active run.
_Avoid_: execution, session, AgentTask

**Cursor**:
A pointer to the step where one branch of a run waits. A run holds a set of cursors.
_Avoid_: position, pointer path

**Turn**:
One invocation of an agent for a role. A turn starts or continues the agent session of that role.
_Avoid_: attempt, iteration, AgentTask

**Job**:
One unit of work that the engine queues and a daemon claims. Its kind is turn, exec or workspace.
_Avoid_: AgentTask, work item

**Delivery**:
A named result that a role submits during a turn. It is the only signal that completes a step that expects it.
_Avoid_: handoff, output, report

**Verdict**:
A value from a fixed list that a delivery carries, such as `done` or `blocked`. Workflows branch on it.
_Avoid_: outcome, result status

**Task Context**:
The long-lived state of one task on the engine side: its workspace, the agent session of each role and its accepted deliveries. It lives across runs.
_Avoid_: ledger entry, run record

**Workspace**:
The git worktree and branch that belong to one task context. It is on the machine of one daemon.
_Avoid_: sandbox, checkout

### State table and owner

**State Table**:
The configuration of a project: one line for each state, with a handler, a skill, a next state and a back state. The engine compiles it into workflows.
_Avoid_: pipeline, process

**Handler**:
The party that works on a task while it is in a state: nobody, an agent, or the owner.
_Avoid_: assignee, role

**Skill**:
Instructions in Markdown that a handler or the owner follows. Stored in cotask and edited there.
_Avoid_: prompt, template

**Next State / Back State**:
Where a task goes when its handler delivers the verdict `done` / `changes`.

**Owner**:
The agent that is responsible for a task. It connects the person and the handlers: it clarifies, answers, accepts, and takes over when a run asks for attention.
_Avoid_: dispatcher, manager, lead

**Wake**:
An event that starts a turn of the owner: a message of a person, entry into an owner state, an attention, a finished sub-task, a pull request event. The bot of a project has wakes too.

**Bot**:
The agent that manages a project for the people of the team: it creates, starts and follows tasks, reports, and proposes changes of the settings. It does not do the work of a task. A project has at most one; it is a setting of the project, like the owner.
_Avoid_: assistant, manager, lead

**Channel**:
The timeline of a project where the people of the team talk with the bot: messages, what the bot did, notices and proposals. A project has one.
_Avoid_: chat, room (a room belongs to a task)

**Proposal**:
A change of the settings of a project that the bot asked for. An owner or an admin applies it, with the role of that person, or dismisses it.

**Sub-task**:
A task with a parent task.

**GitHub App**:
The identity of one cotask server on GitHub. GitHub sends the events of the repositories where it is installed to the server.

**Installation**:
The GitHub App on one account of GitHub, with the repositories that the person selected. It belongs to the team that installed it, after the server verifies with GitHub that the person can access it.

**Attachment**:
A file that belongs to a task.

### Schedules

**Schedule**:
Work of a project that starts at set times. It has instructions and one or more triggers; each run creates a task in the project, and the state table decides who works on it. ADR 0016.
_Avoid_: cron job, autopilot, automation

**Trigger**:
A cron expression in an IANA time zone that says when a schedule runs.
_Avoid_: timer

**Schedule Run**:
One start of a schedule, from a trigger or by hand: running while its task is open, then completed or canceled; skipped or failed with a reason when it did not start.
_Avoid_: execution, job (a job is work of a daemon)

**Wakeup**:
A time on a task, once or on a cron until an end date, at which the owner of the task gets a turn with an instruction. It ends with the task. ADR 0016.
_Avoid_: alarm, reminder, timer

### Agents

**Agent**:
A configured persona bound to a runtime: instructions, model and limits. It belongs to one user, its owner, in one team, and it runs only on a machine of its owner. The bot of a project is an agent with that role.
_Avoid_: model

**Agent Visibility**:
Who can bind an agent to the work of its team: `private`, only its owner; `team`, its owner and the owners and admins of the team.

**Runtime**:
One agent CLI on one machine of one user, such as claude on a laptop. A daemon registers its runtimes; two users who send the same daemon id get runtimes of their own.
_Avoid_: backend, provider

**Daemon**:
The process on a machine that registers runtimes, claims jobs and executes them. It makes no workflow decision.
_Avoid_: runner, agent

**Machine**:
A computer of one user where a daemon runs. The machine, its runtimes and its machine token belong to that user, not to a team: one machine works for all the teams of its user. The server knows it by the id of its daemon.
_Avoid_: device, host, node

**Connect Command**:
The command that the Agents page gives for one machine: `cotask connect <server> --token <code>`. It connects the machine and starts its daemon.

**Connect Code**:
The token in a connect command. It works one time and for a short time. The server exchanges it for a machine token.
_Avoid_: invite, access token

**Machine Token**:
The credential of one machine, which its CLI and its daemon send. It does not expire; the user revokes it when they disconnect the machine.
_Avoid_: access token, API key
