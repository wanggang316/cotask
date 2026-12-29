# cotask VM deployment

Production runs on a single nanops-managed VM behind Caddy at
**https://cotask.gumpw.com**. CI builds a release tarball (one static Go
binary + the Vite bundle), SCPs it to the VM, and `activate.sh` atomically
swaps a `current` symlink to the new release. The VM runs no build toolchain
and holds no source — just the compiled binary and static files.

The VM baseline (Caddy, ufw, the base `/etc/caddy/Caddyfile` that imports
`conf.d/*.caddy`) is owned by [nanops](https://github.com/wanggang316/nanops).
cotask only contributes:

- `/opt/cotask/...` — release tree, shared env + database
- `/etc/systemd/system/cotask-api.service`
- `/etc/caddy/conf.d/cotask.caddy` — one site block, imported by the base Caddyfile

## Architecture

```
GitHub main branch
  └─push─▶ Actions (.github/workflows/deploy.yml)
              ├─ pnpm build web   (VITE_API_URL=/api → same-origin SPA)
              ├─ go build         (CGO off → static linux/amd64 binary)
              ├─ tar release.tgz: bin/cotask-server + web/ + deploy/ templates
              ├─ SCP release.tgz to VM:/tmp/
              └─ SSH: bash /opt/cotask/bin/activate.sh /tmp/release.tgz <name>
                       ├─ tar -xzf into /opt/cotask/releases/<name>/
                       ├─ install systemd unit + Caddy snippet (if changed)
                       ├─ ln -sfn releases/<name> /opt/cotask/current  (atomic)
                       ├─ systemctl restart cotask-api
                       ├─ systemctl reload caddy   (only if the snippet changed)
                       ├─ curl /api/health
                       └─ prune old releases (keep 5)
```

## VM layout

```
/opt/cotask/
├── current            → releases/20260625-abc1234/   (atomic symlink)
├── releases/
│   ├── 20260625-abc1234/                            (current)
│   │   ├── bin/cotask-server   static Go binary
│   │   ├── web/                Vite static bundle
│   │   ├── deploy/             systemd unit + Caddy snippet + activate.sh
│   │   ├── SHA                 git sha of this build
│   │   └── BUILT_AT            UTC timestamp
│   └── 20260624-def5678/                            (previous; rollback target)
├── bin/
│   └── activate.sh    (installed by install.sh; runs on every deploy)
└── shared/
    ├── data/cotask.db (persistent SQLite + WAL)
    └── .env           (secrets, persistent)
```

`shared/` is never touched by a deploy — the database and secrets survive every
release. The symlink swap is atomic, so a deploy never leaves the VM half-installed.

## One-time setup

### 1. Generate a deploy SSH key (on your laptop)

```bash
ssh-keygen -t ed25519 -f ~/.ssh/cotask-deploy -N "" -C "github-actions cotask deploy"
ssh-copy-id -i ~/.ssh/cotask-deploy.pub root@<VM_IP>
```

### 2. GitHub repo secrets

Settings → Secrets and variables → Actions:

| Secret           | Value                                              |
|------------------|----------------------------------------------------|
| `DEPLOY_HOST`    | the VM's public IP                                 |
| `DEPLOY_USER`    | `root`                                             |
| `DEPLOY_SSH_KEY` | full contents of `~/.ssh/cotask-deploy` (private)  |
| `DEPLOY_PORT`    | `22` (optional)                                    |

### 3. Bootstrap the VM (project dirs + unit, no app yet)

Run *after* the nanops baseline is in place on the VM.

```bash
ssh root@<VM_IP>
git clone <repo-url> /tmp/cotask-bootstrap
bash /tmp/cotask-bootstrap/deploy/install.sh
rm -rf /tmp/cotask-bootstrap
```

The installer creates `/opt/cotask/{releases,bin,shared/data}`, installs
`activate.sh`, seeds `/opt/cotask/shared/.env` from the template, and enables
(but does not start) `cotask-api` — there is no release yet.

### 4. Fill in secrets

```bash
nano /opt/cotask/shared/.env       # set COTASK_JWT_SECRET and COTASK_SECRETS_KEY
openssl rand -hex 32               # a JWT secret
openssl rand -base64 32            # a secrets key
```

With `COTASK_ENV=production` the server does not start without
`COTASK_SECRETS_KEY`. The key encrypts the environment variables of agents
(AES-256-GCM). Keep it with the backups of the database: a backup without its
key has secrets that cannot be read. At its start the server encrypts the
values that are still plain text.

Files of tasks and the GitHub App need more variables in the same
file. Without them the server keeps files on the disk of the VM
(`COTASK_UPLOAD_DIR`, default: `uploads` beside the database) and refuses the
events of GitHub.

```bash
# Files of tasks in S3 (production has its own bucket)
S3_BUCKET=<bucket>
S3_PREFIX=cotask/
AWS_ACCESS_KEY_ID=<key id>
AWS_SECRET_ACCESS_KEY=<secret>
AWS_DEFAULT_REGION=<region>

# The GitHub App of this server (see "Connect GitHub" in docs/process.md).
# Webhook URL https://cotask.gumpw.com/api/github/webhook,
# callback URL https://cotask.gumpw.com/api/github/setup, with
# "Request user authorization (OAuth) during installation".
COTASK_GITHUB_APP_SLUG=<the name in https://github.com/apps/<name>>
COTASK_GITHUB_WEBHOOK_SECRET=<openssl rand -hex 32, the webhook secret of the App>
COTASK_GITHUB_CLIENT_ID=<the client ID of the App>
COTASK_GITHUB_CLIENT_SECRET=<a client secret of the App>
COTASK_APP_URL=https://cotask.gumpw.com
```

Who can make an account. The first account of an empty instance can always
sign up, and a person with a valid join link of a team can always sign up
(an owner or an admin makes the link in Settings → Members). For everyone
else:

| Variable | Value |
|---|---|
| `COTASK_SIGNUP` | `open` (each email), `allowlist` (default: only the emails and domains below), or `closed` (nobody). The server does not start with another value. |
| `COTASK_ALLOWED_EMAILS` | Comma-separated emails that can sign up under `allowlist`. Case does not matter. |
| `COTASK_ALLOWED_EMAIL_DOMAINS` | Comma-separated domains (`example.com`, no `@`) whose emails can sign up under `allowlist`. A subdomain does not match. |

Production keeps `allowlist`. With both lists empty, only join links let new
people in:

```bash
COTASK_SIGNUP=allowlist
COTASK_ALLOWED_EMAILS=
COTASK_ALLOWED_EMAIL_DOMAINS=
```

A user who signs up without a join link is a member of no team, and creates
one on the first visit.

Sign-in with Google. The server accepts the Google ID tokens of the listed
OAuth clients (Google Cloud → Google Auth Platform → Clients):

| Variable | Value |
|---|---|
| `COTASK_GOOGLE_CLIENT_IDS` | Comma-separated OAuth client IDs: the **web** client first, then the iOS client. The web app uses the first one. Empty (default) turns Google sign-in off: `/api/auth/google` and `/api/auth/google/config` return 404 and the clients hide the Google button. |

```bash
COTASK_GOOGLE_CLIENT_IDS=<web client id>.apps.googleusercontent.com,<ios client id>.apps.googleusercontent.com
```

The web client needs `https://cotask.gumpw.com` as an authorized JavaScript
origin. The server gets the keys of Google from
`https://www.googleapis.com/oauth2/v3/certs` and keeps them in a cache, so the
VM needs outbound HTTPS. A Google account signs in to the user with the same
email (the account is then linked to that user). Password sign-up does not
verify the email, so the first link to a user who has a password and no
linked identity removes the password and ends the sessions and machine tokens
of the user: the person signs in with Google from now on. A new email signs up under
the policy above, or with a join link. A user who signs up with Google has no
password; see the README for how such a user connects the CLI.

### 5. Point DNS at the VM

Add an A record for `cotask.gumpw.com` → the VM's IP. Caddy requests a
Let's Encrypt certificate automatically the first time the domain is hit.

### 6. First deploy

Push to `main` (or Actions → "Build and Deploy" → "Run workflow"). On success,
`https://cotask.gumpw.com` is live and shows the one-time "Set up cotask"
registration screen. The first account owns the first team; later people
join with a join link (see the sign-up policy in step 4).

## Routine deploys

Every push to `main` that touches the server, the web app or the deploy files
starts the workflow. Documentation, `scripts/cutover/` and iOS-only changes do
not. The workflow runs the full test suite and builds the release in parallel.
The `deploy` job then waits for approval in the `production` environment.
Approving it is the manual promote. Create the environment once in
Settings → Environments → `production`, add the required reviewers and limit
deployment branches to `main`. Until a reviewer is set, the job runs without
waiting.

The CLI release (`cli-release.yml`) waits for the same approval. Approve it
after the server that the new CLI talks to is live.

On the VM, `activate.sh` stops the service, copies the database to
`backups/pre-<release>.db` (outside `shared/`) with `VACUUM INTO`, and checks
the copy with `integrity_check` and `foreign_key_check`. If any step fails it
starts the old release again and leaves `current` unchanged. It keeps the 10
newest backups. The new release then starts and runs any pending migrations.

For a release with migrations, approve it only inside a maintenance window.
Pause incoming work and drain owner jobs first; see the release notes of the
pull request.

## Rollback

A code-only release can be rolled back by pointing `current` at the previous
release:

```bash
ssh root@<VM_IP>
cd /opt/cotask/releases
PREV=$(ls -1dt */ | sed -n '2p' | tr -d /)
ln -sfn "/opt/cotask/releases/$PREV" /opt/cotask/current
systemctl restart cotask-api
```

**Never do this after a release that ran migrations.** An older binary must not
run against a migrated database. Instead:

- Before traffic reopens: stop the service, copy the file named in
  `releases/<release>/PRE_DEPLOY_BACKUP` over the database, delete the
  `-wal` and `-shm` files, point `current` at the previous release and start
  it. Check `SHA` and the last row of `schema_migrations`.
- After the new release accepted writes: keep the database and WAL as they are
  and fix forward with a compatible release. Restoring the snapshot would lose
  those writes.

## Operations cheatsheet

```bash
# Tail logs
journalctl -u cotask-api -f
tail -f /var/log/caddy/cotask.gumpw.com.log

# Restart (re-reads .env)
systemctl restart cotask-api

# Current release
readlink /opt/cotask/current
cat "$(readlink /opt/cotask/current)/SHA"
cat "$(readlink /opt/cotask/current)/BUILT_AT"

# Validate + reload Caddy after manual edits
caddy validate --config /etc/caddy/Caddyfile
systemctl reload caddy

# Back up the DB (point-in-time snapshot)
sqlite3 /opt/cotask/shared/data/cotask.db \
  ".backup /opt/cotask/shared/data/backup-$(date +%Y%m%d-%H%M).db"
```

## VM sizing

The VM only runs a single static Go binary plus Caddy serving static files —
SQLite keeps everything in-process. A 512 MB VM is comfortable; 1 GB leaves
ample headroom.
