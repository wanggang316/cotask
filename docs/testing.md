# Testing

cotask has four levels of tests. The first three need no agent and no network, and run in CI (`.github/workflows/test.yml`).

| Level | Command | What it uses | Time |
|---|---|---|---|
| Unit and integration | `cd server && go test ./...` | The engine with an in-memory port; the HTTP API with SQLite, a test acts as the daemon | seconds |
| End to end, server | `cd server && go test -tags e2e ./e2e/ -timeout 15m` | The real server and daemon binaries, git worktrees with a bare remote, `cotask deliver`, a scripted agent CLI | about 50 s |
| End to end, web | `pnpm --filter @cotask/web e2e` | The same installation, the Vite dev server, Chromium through Playwright | about 20 s |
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

Web (`apps/web/e2e/*.spec.ts`):

- An issue is created, discussed, built, reviewed and merged from its room, with the buttons of the room.
- A blocked agent continues after a message and "Run again".
- A running turn is stopped from its detail and tried again.
- The board has a column for each state and shows the status of each room.
- A new project gets its workflow, agents and repository in one step.
- States are added; a state that a workflow names is protected; a prompt change makes a new version.
- Agents are created, limited, given variables and archived; a variable's value never shows outside its editor.

## Real agents

`scripts/e2e-real.sh` runs one task from Todo to Done with real agents and a real pull request. It keeps its files in a temporary directory and uses its own ports (`COTASK_HOME`, `COTASK_WORKSPACES`, `COTASK_DAEMON_ADDR`), so it does not touch your cotask configuration or a daemon that already runs.

The flows below were run by hand on 2026-11-20 with Claude Code 2.1.327 as implementer, dispatcher and merger, and Codex CLI 0.170.0 as reviewer, against the private repository `wanggang316/cotask-e2e-sandbox`. Each one ended as expected:

| Flow | Result |
|---|---|
| Todo to Done | Pull request 1 opened by the implementer, reviewed clean, merged after the approval |
| Draft in Backlog | The dispatcher asked one question, then saved a spec with five acceptance criteria into the task |
| Merge of a branch that conflicts | The merger returned the task; the implementer resolved the conflict in its session; the review ran again; pull request 2 merged |
| Review with a finding | The reviewer asked for one fix; the implementer fixed it in its session; the second review was clean after one round |
| Stop a running turn | The agent process and its children ended; "Try again" continued the work |
| Daemon restart during a turn | The lost turn failed and ran again as a second attempt; the task reached the gate |
| Two merges at the same time | One merged; the other was returned, fixed, reviewed again and merged |
| `scripts/e2e-real.sh` | One task from Todo to Done, with pull request 5 |

## Environment variables for tests

| Variable | Meaning |
|---|---|
| `COTASK_HOME` | Directory of the daemon's id, pid and log (default `~/.cotask`) |
| `COTASK_WORKSPACES` | Directory of the working directories of tasks (default `~/cotask_workspaces`) |
| `COTASK_DAEMON_ADDR` | Address of the daemon's health and control server (default `127.0.0.1:19514`) |
| `COTASK_DAEMON_POLL` | How often the daemon asks for jobs, as a Go duration (default `3s`) |
