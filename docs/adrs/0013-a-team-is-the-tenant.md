# A team is the tenant

Status: Accepted

cotask was an instance for one user: every project, label, skill, workflow and integration belonged to the instance. To let more than one person use one server, the data must belong to a unit that a person is a member of. We call this unit a **team**. "Workspace" already names the worktree of a task, so it is not the name.

## The model

- `teams(id, name, slug)`: the slug is unique and readable, for URLs.
- `members(team_id, user_id, role)`: a user can be a member of more than one team. The role is owner, admin or member. ADR 0014 says what each role can do.
- `projects`, `labels`, `skills`, `workflows`, `github_installations` and `lark_bindings` have a `team_id`. A name that was unique in the instance is unique in the team: the key of a project, the name of a label, the slug of a skill or a workflow.
- Rows under a project (states, rooms, runs, files, pull requests, repositories) belong to the team of their project.
- `tasks` also has a `team_id`. A task without a project (the inbox, or a task of a removed project) must stay in its team, and the identifier of a task (`ENG-12`) is unique in its team.
- Agents, runtimes, machines, settings and chat stay with the user. A later change decides who can use an agent in a team. (S6: an agent now belongs to its user in one team; see ADR 0014.)

## The team of a request

- A request selects its team with the header `X-Cotask-Team`, by id or by slug. A browser request without headers (an image, an event stream) sends `?team=`.
- The token of a turn names a task, and so a team. It wins over the header: an agent works in the team of its task.
- A team-scoped route without a team is 400. A team that the user is not a member of is 404.
- Every client sends the team. The web app has it in the URL (`/t/<slug>/...`) and keeps a query cache for each team; iOS remembers the chosen team; the CLI saves it in its config (`cotask team use`), and `--team` and `COTASK_TEAM` override it. The daemon sets `COTASK_TEAM` for a job to the team of its task.
- A resource of another team is 404, also through a route with only an id (`/tasks/{id}`, `/states/{id}`, `/attachments/{id}/content`, the room stream). A 404 does not tell that the resource exists.
- The routes of the user (runtimes, machines, settings, chat, the daemon protocol) need no team. The agent routes need one since S6.

## Integrations

- An installation of the GitHub App belongs to the team that asked for it. The install URL carries the team in a signed `state`; GitHub gives it back to the setup URL, which gives the new installation to that team. An event of the App finds the team from its installation. An installation that no team claimed changes no task.
- Temporary, until COT-10 and COT-16 (which verifies an installation with GitHub): while the instance has exactly one team, GitHub works as before teams. The install URL has no state, and an installation that no team claimed, or an event without an installation, belongs to that team.
- A Lark binding belongs to a team. The inbound route finds the binding, and with it the team.

## Migration

The migration makes one team for the data of an existing instance, makes the first user its owner, and gives every row to it. On an empty database it makes no team; the first user who registers gets a new team, in the same transaction as the user and the owner membership. Each new team gets the skills that ship with cotask.

## Rejected

- A `team_id` on every table. The rows under a project have one team through the project; a second copy can disagree with it. Tasks are the exception, see above.
- A team from the URL path only (`/api/teams/{id}/projects`). Every client and every route would change, and a turn token still needs to select the team. The header keeps the routes and lets the turn token win.
- A default team when the header is missing. It hides a missing header in a client until the user joins a second team. It existed until COT-10, while the clients did not send the team.
