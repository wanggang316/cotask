# Plan: state table, owner, attachments, pull requests

Terms: [`docs/glossary.md`](../glossary.md). Decisions: ADR 0008 to 0011.

## Goal

A person configures one line for each state. An owner agent stands between the person and the handler agents. The task holds all information and files, and shows its pull requests.

## Phases

| Phase | Content | Status |
|---|---|---|
| 1 | State table: columns on `project_states`, skills, compile to step trees, verdict routing, back limit, standard table | done |
| 2 | Owner: wakes, owner turns, takeover of attention, owner states, sub-tasks, actor of a change | done |
| 3 | Web: state table page, skills page, owner settings, room | done |
| 4 | Attachments: storage interface, local disk and S3, upload and download, `cotask attach` | done |
| 5 | Pull requests: link, webhook, display, task done on merge | done |
| 6 | Production: its own bucket, the webhook of the repository, a run with real agents | open |

## Design notes

- Compile at read time. `engine.Tx.Bindings` returns one generated binding for each unit of the state table, with the workflow id and version id `state:<state id>`. Nothing is stored, so the table and the engine cannot disagree. Bindings of the workflow library still load for states without a handler.
- The role of a generated step is `agent_<agent id>`. The task context keeps one session for each role, so an agent continues its session when the task comes back.
- All handlers deliver under one name, `result`. The prompt of a handler contains the last result, which is the handoff from the handler before it.
- The prompt of a handler is built by the engine: task, skill, last result, workspace, unread room messages, and the completion section with the meaning of each verdict.
- The owner state is a part of the task context: session, job, pending wakes, the room sequence it has read, and how many times it handled each problem.
- An owner turn is a job with the role `owner` and no cursor. Its reply arrives through the turn token.
- A terminal state has a built-in cleanup: the workspace is removed and the task context is deleted.
