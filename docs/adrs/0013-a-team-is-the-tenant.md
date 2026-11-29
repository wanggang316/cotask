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

- An installation of the GitHub App belongs to the team that asked for it. The install URL always carries the team in a signed `state`. GitHub gives the state back to the setup URL, with the OAuth code of the person who installed the App. The server changes the code for a user token and gives the installation to the team only when `GET /user/installations` lists it: the person can access the installation. A state that the server did not sign, a missing or refused code, an installation that the person cannot access (such as the next id), and an installation of another team are refused and make no row. Without the OAuth client of the App (`COTASK_GITHUB_CLIENT_ID`, `COTASK_GITHUB_CLIENT_SECRET`) the server gives no install URL.
- An event of the App finds the team from its installation. An installation that no team claimed, and an event without an installation, change no task. The server never gives an installation to a team without the setup URL, also when the instance has one team.
- A Lark binding belongs to a team. The inbound route finds the binding, and with it the team.

## Migration

The migration makes one team for the data of an existing instance, makes the first user its owner, and gives every row to it. On an empty database it makes no team; the first user who registers gets a new team, in the same transaction as the user and the owner membership. Each new team gets the skills that ship with cotask.

## Rejected

- A `team_id` on every table. The rows under a project have one team through the project; a second copy can disagree with it. Tasks are the exception, see above.
- A team from the URL path only (`/api/teams/{id}/projects`). Every client and every route would change, and a turn token still needs to select the team. The header keeps the routes and lets the turn token win.
- A claim of the installation id of the setup URL without a check with GitHub. A member with a valid state could claim the next id before another team installs the App, and get the events of that team. Until COT-16 the server did this, and an instance with one team also adopted each installation that no team claimed.
- A check with the JWT of the App only (`GET /app/installations/{id}`). It proves that the installation exists, not that the person can access it: a member could claim an installation of another account in the short time before its own setup URL comes.
- A default team when the header is missing. It hides a missing header in a client until the user joins a second team. It existed until COT-10, while the clients did not send the team.
