# The engine runs in the server and the daemon executes jobs

Status: Accepted

The engine runs in the cotask server. It owns the run state, the cursors, the expressions and the delivery checks. The daemon on a machine makes no workflow decision. It claims jobs of three kinds and executes them: turn (one agent invocation), exec (one shell step) and workspace (prepare or clean a worktree). Chat turns use the same job queue.

The task data is in the server database, so a state change starts or moves a run in the same transaction path. No poll of a tracker is necessary. A periodic sweep stays as a safety net and the step that moves a run must stay idempotent.

One constraint follows. The workspace and the agent sessions of a task context are on the machine of one daemon. The engine must send all jobs of a task context to that daemon. If the daemon is offline, the run waits; it does not move to a different machine.

The alternative was the engine in the daemon, as in agent-workflow. We rejected it because run state would be on each machine, the UI could not read it directly, and two daemons could not share a queue.
