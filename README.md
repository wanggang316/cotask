# cotask

A Linear-style task manager — **Web + iOS + CLI** on one Go + SQLite backend.
Tasks with rich status/priority/labels, projects, list & board (kanban) views
with filtering, teams with roles and join links, and JWT auth.

Each task of a project has a **room**: the one place where a person and
coding agents (claude, codex, ...) work on it. A project says, with one line
for each state, which agent works on a task in that state and which skill it
follows. An **owner** agent stands between the person and those agents: it
makes a request clear, answers questions, accepts the work, and takes over
when something fails. The room shows what happened, the files and the pull
requests of the task. A **bot** manages each project: in the channel of the
project, the team asks it for work, and it creates, starts and follows the
tasks without doing them. See [`docs/process.md`](docs/process.md).

> Inspired by [multica](https://github.com/multica-ai/multica)'s monorepo
> architecture. Theme: "Clear Sky" — Linear-style dense layout on cool neutrals,
> with the blue, green and amber of the logo's cards as the only colours.

## Architecture

```
cotask/  (pnpm + turbo monorepo)
├── server/                 Go module — backend API + CLI (one module, two binaries)
│   ├── cmd/cotask-server/  HTTP API server
│   ├── cmd/cotask/         CLI client
│   ├── internal/
│   │   ├── models/         domain types (the API contract source of truth)
│   │   ├── db/             SQLite connection + embedded migrations (modernc, no CGO)
│   │   ├── workflow/       workflow definitions: YAML import, validation, expressions, templates
│   │   ├── engine/         runs workflows on tasks; no SQL, one port to the store
│   │   ├── schedule/       cron triggers of schedules: parse, next times, missed runs
│   │   ├── store/          repository layer (users, projects, tasks, labels, states, workflows, rooms)
│   │   ├── daemon/         local agent daemon: runs agent turns, shell steps and git worktrees
│   │   ├── auth/           bcrypt + JWT (HS256)
│   │   ├── httpapi/        chi router, middleware, JSON handlers
│   │   ├── config/         env-based config
│   │   └── cli/            cobra commands + HTTP client
│   └── migrations/         *.sql (embedded into the binary)
├── packages/core/          @cotask/core — zod schemas + typed ApiClient (shared by web)
├── apps/web/               @cotask/web — React 19 + Vite + Tailwind v4 + TanStack Query
└── apps/ios/               Cotask — native SwiftUI app (XcodeGen project)
```

All four clients speak the **same REST API**. The Go `internal/models` package is
the contract source of truth; `@cotask/core` (TS/zod) and the SwiftUI `Models`
mirror it.

## Tech stack

| Layer    | Stack |
|----------|-------|
| Backend  | Go 1.26, chi, `modernc.org/sqlite` (pure Go), JWT, bcrypt, ULID |
| Web      | React 19, Vite 6, TypeScript, Tailwind v4, TanStack Query, Zustand, react-router 7, dnd-kit |
| iOS      | SwiftUI (iOS 17+), async/await, `@Observable`, URLSession, Keychain |
| CLI      | Go, cobra, ANSI tables |
| Tooling  | pnpm workspaces, turbo |

## Data model

- **Task**: `identifier` (e.g. `ENG-12`), title, description, `status`
  (backlog · todo · in_progress · done · canceled — the category of its
  state), `stateId` (the state in its project), `roomStatus`
  (idle · working · needs_input · error · done), `priority` (0–4:
  none/low/medium/high/urgent), project, assignee, labels, estimate, due date,
  `position` (fractional ordering for the board), timestamps, `completedAt`.
- **Project**: `key` (e.g. `ENG`), name, color, status (active/archived),
  per-project task counter that drives task identifiers.
- **State**: each project owns an ordered list of states; each state has one
  of the five status values as its category, and one line of the state
  table: handler (nobody, an agent, the owner), skill, next state, back state.
- **Skill**: instructions in Markdown that a handler or the owner follows.
- **Owner**: the agent of a project that is responsible for its tasks.
- **Bot**: the agent that manages a project; the people talk with it in the channel of the project.
- **Attachment**: a file of a task, on the local disk or in S3.
- **Pull request**: a pull request of a task, kept current by the GitHub App of the server.
- **Workflow**: a versioned step tree that triggers on states, for a project
  that needs more than the state table.
- **Schedule**: work of a project that starts at the times of its cron
  triggers; each run creates a task. See ADR 0016.
- **Room**: the timeline of one task — messages, deliveries, state changes —
  and the run that works on it.
- **Label**: name + color, many-to-many with tasks.
- **User**: the first registration owns the first team; later people sign up
  under the sign-up policy or with a join link of a team.

## Running it

For local development, one script starts the server, the web app and the
agent daemon in the background, and one script stops them:

```bash
scripts/start.sh    # server on :8080, web on :5173; logs in .cotask/run/
scripts/stop.sh
```

`API_PORT`, `WEB_PORT` and `COTASK_DB` change the ports and the database;
`NO_DAEMON=1` skips the daemon. The steps below start each part by hand.

### 1. Backend

```bash
cd server
go build -o bin/cotask-server ./cmd/cotask-server
COTASK_ADDR=:8080 COTASK_JWT_SECRET=change-me ./bin/cotask-server
```

Env: `COTASK_ADDR` (`:8080`), `COTASK_DB` (default `~/Library/Application Support/cotask/cotask.db`),
`COTASK_JWT_SECRET` (set in prod — a random ephemeral secret is used otherwise),
`COTASK_CORS_ORIGIN` (default `http://localhost:5173`),
`COTASK_SECRETS_KEY` (base64 32-byte key that encrypts agent environments; `openssl rand -base64 32`),
`COTASK_ENV` (`production` refuses to start without `COTASK_SECRETS_KEY`),
`COTASK_SIGNUP` (`open`, `allowlist` (default) or `closed`) with
`COTASK_ALLOWED_EMAILS` and `COTASK_ALLOWED_EMAIL_DOMAINS` (comma-separated).
The first user and a person with a valid join link can always sign up.
`COTASK_GOOGLE_CLIENT_IDS` (comma-separated, the web client first, then the
iOS client) turns on sign-in with Google. See
[`deploy/README.md`](deploy/README.md).

### 2. Web

```bash
pnpm install
pnpm dev            # vite on :5173, talks to http://localhost:8080/api
```

Set `VITE_API_URL` to point at a non-default backend (see `apps/web/.env.example`).
First load shows a one-time "Set up cotask" registration screen.
The pages of a team are under `/t/<slug>/...`; a URL without a team opens
the same page in the last used team. The team switcher at the top of the
navigation changes the team and creates a team.

### 3. CLI

Install a released build with Homebrew (macOS or Linux):

```bash
brew install wanggang316/tap/cotask
cotask upgrade            # later: brew upgrade, then restarts a running daemon
```

Each push to `main` that changes the CLI (a Go package that `cmd/cotask` builds
from, or `go.mod`/`go.sum`) releases it: the `CLI release` workflow tags
`cli-v<version>` (the next patch, or a higher `releaseBase` set in
`server/cmd/cotask/main.go`), attaches macOS/Linux builds to a GitHub release
and writes `Formula/cotask.rb` in `wanggang316/homebrew-tap`. The workflow
needs the `HOMEBREW_TAP_TOKEN` secret, a token that can push to the tap. At a
terminal, the CLI checks the releases at most once a day and prints a line when
a newer one exists; `COTASK_NO_UPDATE_CHECK=1` turns that off.

At the start of each agent turn, the daemon checks `cotask --version` on
the turn's PATH. It only runs a binary in its own directory or on its own
absolute PATH. If the CLI is older than the daemon or the latest known CLI
release, the daemon logs a warning and adds it to the agent prompt. The turn
continues. After active turns finish, run `cotask upgrade` for Homebrew or
replace the binary on PATH with the latest release.

The check has a two-second timeout and uses the same daily release cache.
`CI` and `COTASK_NO_UPDATE_CHECK` in the daemon environment disable the
release lookup. The local comparison still runs. If the installed version
is unknown, the daemon skips the warning. Local builds report `dev` unless
the build sets `main.version` with linker flags. The daemon skips the warning
for an installed `dev` build.

To build from source:

```bash
cd server
go build -o bin/cotask ./cmd/cotask
export COTASK_API=http://localhost:8080/api
./bin/cotask login --email you@example.com      # or: copy the connect command from the Agents page
./bin/cotask connect http://localhost:8080 --token ctc_...   # no password; also starts the agent daemon
./bin/cotask team list                        # the teams of the user; * marks the selected team
./bin/cotask team use acme                    # saved in the config; --team and COTASK_TEAM override it
./bin/cotask task list --project ENG --status in_progress
./bin/cotask task create "Fix the build" --project ENG --priority high
./bin/cotask task done ENG-12
./bin/cotask task move ENG-12 "In Review"     # a state of the task's project
./bin/cotask room ENG-12                      # status and timeline of the room
./bin/cotask room say ENG-12 "Use the same date format as the list."
./bin/cotask room resolve ENG-12 retry        # retry | accept | skip | restart | cancel
```

Config is stored at `~/.config/cotask/config.json`. A command that reads or
changes team data needs a team: `login` keeps the saved team or selects the
only team of the user, else run `cotask team use <slug>`. Task identifiers
such as `ENG-12` resolve inside the team. In an agent turn, the daemon sets
`COTASK_TEAM` to the team of the task.

A user who signed up with Google has no password, so `cotask login` does not
work for that user. Use a connect command: sign in on the web, open the
Agents page, copy the connect command and run it
(`cotask connect <server> --token <code>`). The code works one time, and the
CLI then has a machine token of its own.

### 4. iOS

```bash
cd apps/ios
xcodegen generate
open Cotask.xcodeproj    # pick an iPhone simulator and Run
```

The bundle id is `com.gumpw.cotask`. `Config/Cotask.xcconfig` sets the iOS
OAuth client of the Google Cloud project `cotask-gumpw` (see
[docs/external-setup.md](docs/external-setup.md)). To use a different client,
copy `Config/Google.local.xcconfig.example` to `Config/Google.local.xcconfig`
(git ignores it) and set `GOOGLE_IOS_CLIENT_ID` and `GOOGLE_IOS_URL_SCHEME`.
When the server has no `COTASK_GOOGLE_CLIENT_IDS`, the app hides the Google
button.

A Debug build talks to `http://localhost:8080/api`: the simulator reaches the
host's `localhost:8080` directly (`NSAllowsLocalNetworking` is enabled for
dev). A Release build, such as a TestFlight build, talks to
`https://cotask.gumpw.com/api`. `COTASK_API_BASE_URL` in
`Config/Cotask.xcconfig` sets both; to use another server, for example the LAN
address of the host from a phone, set it in `Config/Google.local.xcconfig`.
The Me tab shows the address in use.

## API surface

Base path `/api`. Bearer-token auth: the JWT of a login, or the token of a machine. Error envelope `{ "error": string }`.

```
GET    /health
GET    /auth/status            -> { initialized, signup }
POST   /auth/register          { email, password, name, joinCode? } -> { token, user }
                               (403 when the policy refuses the email and there is no join code)
POST   /auth/login             -> { token, user }   (401 for a user without a password)
POST   /auth/google            { idToken, joinCode? } -> { token, user, passwordRemoved? }
                               (passwordRemoved: the first link removed the password of the user and ended its sessions)
                               (401 for a token that is not valid; 403 as for register; 404 when Google sign-in is off)
GET    /auth/google/config     -> { clientId }   (the web client ID; 404 when Google sign-in is off)
GET    /auth/me                -> User
GET    /users                  -> User[]
GET    /join/{code}            -> { teamName, role }   (public; 404 when not valid)
POST   /join/{code}            -> Team   (join with the role of the link; no change for a member)
GET    /teams/{id}/join-links  POST /teams/{id}/join-links { role, expiresAt?, maxUses? }
POST   /teams/{id}/join-links/{linkId}/disable   (owners and admins)
GET    /projects               POST /projects
GET    /projects/{id}          PATCH /projects/{id}   DELETE /projects/{id}
GET    /projects/stream (SSE)  (bot_status events of the projects of the team)
GET    /projects/{id}/bot/output -> { jobId, lines: [{ seq, kind: text|step, text }] }   (the running turn of the bot so far)
GET    /tasks?status=&priority=&projectId=&noProject=&assigneeId=&label=&search=&sortBy=&sortDir=&limit=&offset=
POST   /tasks                  GET /tasks/{id}   PATCH /tasks/{id}   DELETE /tasks/{id}
GET    /labels                 POST /labels      DELETE /labels/{id}

GET    /agents?includeArchived=   POST /agents   GET /agents/{id}   PATCH /agents/{id}
POST   /agents/{id}/archive    POST /agents/{id}/restore   POST /agents/{id}/cancel-jobs
GET    /agents/{id}/env        PUT /agents/{id}/env   (the only place that returns env values)
GET    /agents/{id}/jobs       GET /agents/{id}/usage?days=   GET /runtimes
GET    /projects/{id}/states   POST /projects/{id}/states
GET    /states                 PATCH /states/{id}   DELETE /states/{id}
GET    /workflows              POST /workflows      POST /workflows/validate
GET    /workflows/{id}         POST /workflows/{id} (new version)   DELETE /workflows/{id}
GET    /projects/{id}/workflows
POST   /projects/{id}/workflows/{wid}                (enable, bind roles, set inputs)
DELETE /projects/{id}/workflows/{wid}
POST   /projects/{id}/workflows/install-templates
POST   /projects/{id}/table/install                  (the standard state table)
GET    /skills                 POST /skills   GET /skills/{id}   PATCH /skills/{id}   DELETE /skills/{id}
GET    /projects/{id}/repos    POST /projects/{id}/repos
GET    /tasks/{id}/room        GET /tasks/{id}/room/events?after=
POST   /tasks/{id}/room/messages   POST /tasks/{id}/room/resolve
GET    /tasks/{id}/room/stream (SSE)
GET    /tasks/{id}/attachments POST /tasks/{id}/attachments (multipart, field "file")
GET    /attachments/{id}/content?token=   DELETE /attachments/{id}
GET    /tasks/{id}/pull-requests   POST /tasks/{id}/pull-requests   DELETE /pull-requests/{id}
POST   /github/webhook         (events of the GitHub App, signed with COTASK_GITHUB_WEBHOOK_SECRET)
GET    /github                 -> { appSlug, installUrl, webhook, verify, installations }
GET    /github/setup           (the callback URL of the GitHub App; verifies the installation, redirects to Settings)
POST   /daemon/connect-codes   -> { code, expiresAt }  (the code of a connect command)
POST   /daemon/connect         { code, daemonId, deviceName } -> { token, user }  (no bearer; the code authorizes)
PATCH  /machines/{daemonId}    { name } -> runtimes  (rename a machine; "" goes back to its device name)
DELETE /machines/{daemonId}    (revoke the token of a machine)
POST   /deliver                (bearer = the turn token of an agent turn)
```

## Design docs

- [`docs/process.md`](docs/process.md) — how a project works: the state table, the owner, skills, files and pull requests.
- [`docs/workflows.md`](docs/workflows.md) — the step tree format of the workflow library, for a project that needs more than the state table.
- [`docs/testing.md`](docs/testing.md) — the test levels, the scripted agent, and the runs with real agents.
- [`docs/glossary.md`](docs/glossary.md) — the terms of the domain: task, state, room, workflow, run, job.
- [`docs/adrs/`](docs/adrs/) — the decisions behind the room and the workflow engine.

## Tests

```bash
cd server && go test ./...     # workflow, engine, and httpapi integration tests
cd server && go test -tags e2e ./e2e/ -timeout 15m   # real binaries, git worktrees, a scripted agent
pnpm --filter @cotask/web e2e  # the web app in Chromium against the same installation
pnpm --filter @cotask/web typecheck && pnpm --filter @cotask/web build
cd apps/ios && xcodebuild -scheme Cotask -destination 'generic/platform=iOS Simulator' build CODE_SIGNING_ALLOWED=NO
```

## Deployment

Production runs on a single [nanops](https://github.com/wanggang316/nanops)-managed
VM behind Caddy at **https://cotask.gumpw.com**. A push to `main` builds a
release (one static Go binary + the Vite bundle), SCPs it to the VM, and an
`activate.sh` script atomically swaps a `current` symlink. The full pipeline,
VM layout, one-time setup, and rollback are documented in
[`deploy/README.md`](deploy/README.md).
