# Rooms and workflows

> Most projects do not need this document. A project configures one line for each state and has an owner agent: see [`process.md`](process.md). This document describes the step tree format of the workflow library, which the engine also uses internally. A project uses the library only while no state of it has a handler.

Each task of a project has a room. A workflow engine in the server drives the room from the state of the task: when a task enters a state, the workflow that triggers on that state starts, and coding agents work on the task. The room shows what they did and where a person must decide.

Terms: [`glossary.md`](glossary.md). Decisions: [`adrs/`](adrs/).

## Set up a project

The short way: start the daemon, then create a project. With an agent connected, the **New project** form has "Let agents work on this project" checked; choose the agent and enter the GitHub repository (or the path of a local folder), and the project is ready. See [Where the code is](process.md#where-the-code-is).

For an existing project, or to change the setup:

1. Connect the machine that has the agent CLIs and the code: copy the connect command from the Agents page and run it there. It starts the daemon. It registers one runtime and one agent for each CLI it finds (`claude`, `codex`, `cursor-agent`, `opencode`).
2. In the web app, open the project and select **Workflow**. A checklist shows what is missing.
3. Select **Use the standard workflow**. This adds the states `In Review`, `Reviewed` and `Merging`, and enables five workflows with each role bound to the agent you chose.
4. In **Repository**, enter the path of the project's git repository on the daemon's machine, and the base branch. Without a repository, each task gets an empty directory instead of a git worktree.
5. Change the agent of a role in **Roles**. A reviewer on a different agent CLI than the implementer gives a more independent review.

## Agents

The daemon creates one agent for each agent CLI it finds. On the **Agents** page you can add more: one runtime can carry several agents, for example the same CLI as an implementer and as a reviewer with different instructions.

| Setting | Meaning |
|---|---|
| Runtime | The agent CLI and the machine that run the agent. |
| Instructions | Text that is added to the system prompt of every turn. |
| Model, thinking level, CLI arguments | Passed to the CLI. Empty means the default of the CLI. |
| Turns at a time | How many turns the agent runs at the same time, 1 to 16. More turns wait in the queue. |
| Environment | Variables for the processes of the agent, such as a token for `gh`. Their values are shown only in this editor. Names that start with `COTASK_` are reserved. |

Agents run with these defaults. Claude Code runs with its permission prompts off. Codex runs in its `workspace-write` sandbox with network access, and can also write to the repository that owns the task's worktree; put a `--sandbox` argument in the agent's CLI arguments to choose a different sandbox. Other CLIs run as `<cli> -p <prompt>`.

The **Activity** tab shows the turns and the tokens of the last 30 days and the latest turns. Select a turn to open its room or chat. **Stop all** cancels every turn the agent runs or has queued.

**Archive** retires an agent: it takes no new work and its turns are cancelled, but its history stays. A run that needs an archived agent asks for attention. You can restore an archived agent.

If the daemon restarts, the turns it was running fail, and their runs start them again.

## The standard workflow

| State | Workflow | What happens | What moves the task |
|---|---|---|---|
| Backlog | `draft` | After your first message in the room, a dispatcher asks questions and writes the spec into the task description. | You move the task to Todo. |
| Todo, In Progress | `implement` | An implementer builds the task in its own git worktree and delivers a handoff. | The engine moves it to In Review. |
| In Review | `review-loop` | A reviewer reviews the diff. The implementer fixes findings for up to `max_rounds` rounds. | The engine moves it to Reviewed. |
| Reviewed | none | A gate: the room waits for you. | You move the task to Merging. |
| Merging | `merge` | A merger lands the pull request. | The engine moves it to Done. |
| Done, Canceled | `teardown` | The engine stops the agents and removes the worktree. The branch stays. | |

You decide twice: when you move a task to Todo, and when you move it from Reviewed to Merging.

## The room

Select a task of a project to open its room on the right. Select it again to close the room. From a terminal, `cotask room <task>` prints the same room, `cotask room say` writes in it, `cotask room resolve` decides for a run, and `cotask task move <task> <state>` moves the task.

A new issue of a project that has a workflow starts in Backlog, where no agent starts by itself; the form says what the chosen state starts. The room offers the next step as a button: "Move to Todo" after the discussion, "Move to Merging" at the review gate.

When a job has not started, the room says why: the daemon on the machine is offline, or the agent already runs as many turns as its limit allows.

The timeline shows messages, deliveries, state changes and attention. A turn of an agent is one row; select it to see its tool calls and output.

### Room status

| Status | Meaning |
|---|---|
| Idle | Nothing runs and nothing waits for you. |
| Working | A job is queued or runs. |
| Needs input | A run needs your decision, an agent waits for your reply, or the task is at a gate. |
| Error | The last run failed. |
| Done | The task is in a state of the category done. |

### Decisions

When a run cannot continue, the room shows the reason and the actions that apply:

| Action | Effect |
|---|---|
| Try again | Runs the current step again. The turn count starts from zero. |
| Accept | Accepts a delivery that misses a section or a valid verdict. You can set the verdict. |
| Skip step | Records the step as skipped and continues with the next step. |
| Run again | Ends the run and starts the workflow from its first step. The agents continue their sessions. |
| Cancel run | Ends the run. No run starts until the task moves to a different state. |

### Messages

A message that you write in the room goes to the next agent turn, in a section "Messages from the person". An `input` step takes the next unread message as its result.

## Write a workflow

On the Workflow page you can add, rename, move and remove states (a state that an enabled workflow names keeps its name), edit a prompt of a workflow, and edit a whole definition as JSON with **Edit definition**. Each change of a workflow is a new version.

Select **New workflow** on the Workflow page and enter the definition as YAML. The server validates it and refuses an invalid definition with a list of issues. Each save that changes the definition makes a new version; a run keeps the version it started with.

```yaml
name: hotfix
description: A fixer builds the task and hands it to review
on:
  states: [Hotfix]        # the project must have this state
roles:
  fixer:
    max_attempts: 2       # turns for one step, the first one included
inputs:
  strictness: { type: choice, options: [light, strict], default: strict }
state:
  result: none            # run variables, changed only by set
steps:
  - id: fix
    launch: fixer
    prompt: |
      Fix ${{ task.identifier }}: ${{ task.title }}. Strictness: ${{ inputs.strictness }}.
      ${{ task.description }}
    resume_prompt: Continue the fix of ${{ task.identifier }}.
    expect:
      delivery: handoff
      sections: ["## Changes", "## Verification"]
      verdicts: [done, blocked]
  - set: { result: "${{ steps.fix.outcome }}" }
  - if: state.result == 'done'
    transition:
      state: In Review
      comment: Hotfix ready for review.
  - if: state.result == 'blocked'
    attention: The fixer is blocked. Read the handoff in the room.
```

### Top level

| Key | Meaning |
|---|---|
| `name`, `description` | Shown in the app. |
| `on.states` | The states that start the workflow. One state starts at most one enabled workflow of a project. |
| `on.tracked` | `true`: only for a task that already has a task context. Use it for workflows that end work, such as `merge` and `teardown`. |
| `on_interrupt` | What happens to a run when the task moves to a state of a different workflow: `cancel` (default) or `finish-step`. |
| `roles.<name>.max_attempts` | The turn limit of one `launch` or `message` step. Default 3. |
| `inputs.<name>` | A value that the project sets: `type` is `string`, `number`, `boolean` or `choice`. |
| `state.<name>` | A run variable with its initial value. |
| `steps` | The step tree. |

Names of roles, inputs and state keys use lower case letters, digits and `_`.

### Steps

Each step has exactly one verb. Every step accepts `id`, `name`, `if` and `timeout-minutes`.

| Verb | Meaning | The step ends when |
|---|---|---|
| `launch: <role>` | The first turn of a role. If the role already has a session in this task, the turn continues it with `resume_prompt`. One launch for each role, not inside `while`. | The delivery arrives, or without `expect` the turn ends. |
| `message: <role>` | The next turn of a launched role, in the same session. | Same as `launch`. |
| `run: <shell>` | A command on the daemon's machine, in the workspace. It writes one JSON object to `$STEP_OUT`; its `outcome` is the outcome of the step. `{"outcome": "pending"}` runs the step again later. | The command exits. A non-zero exit fails the run, unless `continue-on-error: true`. |
| `wait: { until: <expr> }` | Blocks until the expression is true. | The expression is true. |
| `input: <text>` | Blocks until a person writes in the room. The message is `steps.<id>.outputs.text`. | A message arrives. |
| `set: { key: value }` | Changes run variables. Every value sees the state before the step. | At once. |
| `while: <expr>` | Repeats its `steps`. `max-iterations` (default 10) stops a loop that does not end. | The expression is false. |
| `transition: { state, comment }` | Moves the task to a state of the project, or writes a comment in the room. | At once. |
| `attention: <text>` | Stops the run and asks for a person. | A person acts. |
| `note: <text>` | Text that the engine adds to the prompt of the next turn. | At once. |
| `close: cleanup \| keep` | Stops the agents of the task and deletes its task context. `cleanup` also removes the workspace. | At once; the run ends. |

`launch` and `message` take `prompt` (text) or `prompt_file` (the name of a prompt stored in the workflow), and optionally `expect`.

### Deliveries

A step with `expect` is complete only when the agent delivers. The engine adds a section "Completion" to the prompt with the exact command:

```bash
cotask deliver --verdict done - <<'COTASK_EOF'
## Changes
...
## Verification
...
COTASK_EOF
```

| `expect` key | Meaning |
|---|---|
| `delivery` | The name of the delivery. Other steps read `deliveries.<name>.verdict` and `deliveries.<name>.body`. |
| `sections` | Headings that the body must contain, each on its own line. |
| `verdicts` | 2 to 4 values. The delivery must carry one; it becomes `steps.<id>.outcome`. |
| `format` | `markdown` (default), `text` or `json`. |
| `strict` | `true`: an incomplete delivery is refused and the agent can repair it. Default: it is recorded and the run asks you to accept it. |
| `timeout-minutes`, `on-timeout` | The turn limit, and what happens after it: `attention` (default), `skip` or `cancel`. |

A turn that ends without its delivery runs again with a reminder, up to `max_attempts` turns, then the run asks for attention.

### Expressions

`if`, `while` and `until` take an expression. `${{ }}` inserts the value of an expression into text. The syntax is that of [expr](https://expr-lang.org/docs/language-definition).

| Name | Value |
|---|---|
| `inputs.<name>`, `state.<name>` | Inputs of the project and run variables. |
| `task.{id,identifier,title,description,state,labels,priority}` | The task. |
| `project.{id,key,name}` | The project. |
| `workspace.{path,branch,base}` | The workspace of the task. |
| `steps.<id>.outcome`, `steps.<id>.outputs` | The result of a step: `skipped` when its `if` was false. |
| `deliveries.<name>.{verdict,body}` | The last accepted delivery of that name. |
| `roles.<role>.{agent,session}` | The agent and the session of a role. |
| `loop.iteration` | The iteration of the enclosing `while`, from 1. |

Examples: `state.round >= inputs.max_rounds`, `(deliveries.handoff.verdict ?? '') == 'done'`, `'hold' in task.labels`, `exists(steps.fix.outputs.text)`.

A `run` command cannot insert text that a person or an agent wrote (`task.title`, `task.description`, `task.labels`, step outputs, deliveries). Pass such a value through `env` and read it as a shell variable.

### Environment of a job

| Variable | Value |
|---|---|
| `COTASK_TASK_ID`, `COTASK_TASK_IDENTIFIER`, `COTASK_TASK_TITLE`, `COTASK_TASK_STATE`, `COTASK_PROJECT` | The task and the key of its project. |
| `COTASK_RUN`, `COTASK_ROLE` | The run, and the role of a turn. |
| `WORKSPACE`, `WORKSPACE_BRANCH`, `WORKSPACE_BASE` | The workspace of the task. |
| `COTASK_API` | The address of the server. |
| `COTASK_TURN_TOKEN` | Turn only. It authorizes `cotask deliver` for this turn and nothing else. |
| `STEP_OUT` | `run` only. The file for the JSON result of the command. |

The `cotask` binary of the daemon is on the `PATH` of each job.

## Import from agent-workflow

A workflow file of [agent-workflow](https://github.com/wanggang316/agent-workflow) imports with these changes:

- `tracker:` is read as `transition:`. `tracker.reason` is ignored.
- A hyphen in the name of an input or a state key becomes `_`; the importer also rewrites the expressions that use the name.
- `prompt_file` needs the prompt text in the same request; in the app, write prompts inline.
- `contains(a, b)` and `length(x)` are not available: write `b in a` and `len(x)`.
- `ticket.*` is `task.*`. `ticket.blocked_by`, `ticket.url` and the assignee rules have no equivalent.
