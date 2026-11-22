# Write the workflow engine in Go inside cotask

Status: Accepted

cotask needs a workflow engine to drive each room. The concepts come from [agent-workflow](https://github.com/wanggang316/agent-workflow), a TypeScript CLI that a cron job calls. We write the engine again in Go, in the cotask server module. We do not call the agent-workflow CLI and we do not embed Node.

The reason is the planned scope: a graphical workflow editor, the management of many agents, and workflows per project. These need the engine and the task data in one process and one database. A wrapped CLI keeps a second copy of state in `ledger.json`, needs Node on each machine, and gives the UI no direct read of run state.

The cost is a second implementation. agent-workflow stays the reference for behavior: its `docs/contract.md` examples and tests are the acceptance cases for the Go engine. Shapes that come from "local CLI, cron, external tracker" are not copied. See ADR 0002 to 0005.
