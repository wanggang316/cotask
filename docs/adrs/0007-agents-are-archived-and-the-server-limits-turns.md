# Agents are archived, not deleted, and the server limits their turns

Status: Accepted

A person creates, edits and retires agents. An agent that is retired is archived: it takes no new job, its queued and running jobs are cancelled, and its row stays. A delete would remove its jobs with it, and the rooms and chats that show those jobs would lose their history. An archived agent can be restored.

The server decides how many turns an agent runs at a time (`max_concurrent_tasks`), when a daemon claims a job. The daemon claims every job the server gives it, up to a limit that protects the machine. Before this, the daemon ran one job for each runtime, the setting had no effect, and a workspace or exec job waited behind a long turn of the same runtime. Workspace and exec jobs do not count against an agent: they need the machine, not the agent.

A daemon that restarts has lost the processes of the jobs it had claimed. When a daemon registers, the server fails those jobs, so that the engine can run the turns again and the agents are not held at their limit by jobs that no longer exist.

The values of an agent's environment variables are stored as plain text in the database and are returned only by the dedicated env endpoint. This is acceptable for a single-user instance on the user's own server. Reconsider it, with encryption at rest, before cotask has more than one user.

> **Replaced (COT-14).** The values are now encrypted at rest with AES-256-GCM. The key is `COTASK_SECRETS_KEY` (base64, 32 bytes); a server with `COTASK_ENV=production` does not start without it. Each value is sealed with its agent and its name as additional data, so a value copied to another agent does not open. The names stay plain. At each start the server encrypts the values that are still plain text, and a server without the key refuses a database that has encrypted values. The env endpoint still returns the plain values, to the owner of the agent and the owners and admins of its team. Without a key, outside production, the values stay plain text. See ADR 0014 for who can use an agent.

The reference for the feature set is [multica](https://github.com/multica-ai/multica). Not taken over: skills, MCP servers, runtime deletion with unbound agents, model discovery, and access control for agents.
