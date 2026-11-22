# Plan: task rooms and the workflow engine

Terms: [`docs/glossary.md`](../glossary.md). Decisions: [`docs/adrs/`](../adrs/).

## Goal

Each task has a room. A workflow engine in the server drives the room from the state of the task. A person sees the history in a panel on the right of the board and acts at gates.

## Package layout (server)

| Package | Responsibility | Depends on |
|---|---|---|
| `internal/workflow` | Definition types, YAML import, validation, expressions, templates | expr, yaml |
| `internal/engine` | Reconcile, run state machine, step handlers, deliveries, room status | `workflow`, the `Tx` port |
| `internal/store` | SQLite implementation of the engine port; states, workflows, rooms | `engine`, `models` |
| `internal/httpapi` | REST and SSE for rooms, states, workflows; daemon job protocol | `engine`, `store` |
| `internal/daemon` | Executes jobs: turn, exec, workspace | agent backends |
| `internal/cli` | `cotask deliver`, workflow import | HTTP client |

The engine has no SQL and no HTTP. It reads and writes through one port, `engine.Tx`, inside one transaction for each reconcile.

## Status

Phases 1 to 5 are done. Phase 6 is open.

## Phases

1. **Definition.** Types, YAML import with stable step ids, validation, expressions with `expr-lang/expr`, embedded templates (`draft`, `implement`, `review-loop`, `merge`, `teardown`).
2. **Engine.** Reconcile for one task; step kinds `launch`, `message`, `run`, `wait`, `input`, `set`, `while`, `transition`, `attention`, `note`, `close`; deliveries; attention and resolve; interrupt.
3. **Persistence and jobs.** Migration for states, workflows, runs, contexts, room events, job columns. Daemon executes the three job kinds. `cotask deliver`.
4. **API.** Project states, workflows, project bindings, room (events, message, resolve, stream). Task state changes call the engine. A sweep runs at an interval.
5. **Web.** Board columns from project states, room status on cards, room panel, workflow page.
6. **Later.**
   - Graphical editor for the step tree. The page shows the tree today; prompts are edited in place, a definition is edited as JSON, and a new workflow is written as YAML.
   - `parallel` step kind. The run state already holds a set of cursors.
   - Rename of the table `agent_tasks` to `jobs`.
   - More of the agent management of multica: skills, MCP servers, model discovery, runtime deletion. See ADR 0007 for what is done.
   - A live stream for the detail of a turn. The app reads it again every two seconds today.
   - Rooms in the iOS app. It shows the state name and the room status of a task, and sets the category. The CLI has `task move` and `room`.
   - External trackers (Linear, GitHub) as sync adapters.

## Differences from agent-workflow

| agent-workflow | cotask |
|---|---|
| `tracker:` step | `transition:` step (`tracker:` is accepted on import) |
| `prompt_file` in the rule set | Prompts are stored in the workflow version |
| Cursor is a path of positions | Cursor is a step id |
| Hyphen in names (`max-rounds`) | snake_case (`max_rounds`) |
| `contains(a, b)`, `length(x)` | expr syntax: `b in a`, `len(x)` |
| Run restarts if the ticket stays in a trigger state | The room goes to "needs input" |
| No step for a message from a person | `input` step |
| `ticket.blocked_by`, assignee rules | Not available |

## Verification

- Unit tests for `workflow` and `engine` with the cases of `agent-workflow/docs/contract.md`.
- HTTP integration tests that act as a daemon: claim, complete, deliver.
- One end-to-end run with a real server, a real daemon and a scripted agent CLI in a temporary git repository.
- `pnpm --filter @cotask/web typecheck` and `build` for the web.
