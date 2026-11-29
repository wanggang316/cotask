import { execFileSync, spawn, type ChildProcess } from "node:child_process";
import { createHmac, randomBytes } from "node:crypto";
import { copyFileSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));

// Fixed ports: the web server must know the API address before the setup runs.
export const API_PORT = 18095;
export const WEB_PORT = 5195;
export const API_URL = `http://127.0.0.1:${API_PORT}/api`;
export const WEB_URL = `http://localhost:${WEB_PORT}`;
export const STATE_FILE = join(here, ".world.json");
export const STORAGE_FILE = join(here, ".storage.json");
const WEBHOOK_SECRET = "web-e2e-webhook";
const JWT_SECRET = "web-e2e";

/** What the setup tells the tests about the installation it started. */
export interface World {
  dir: string;
  token: string;
  /** The team that the registration made, and the team of the setup calls. */
  teamId: string;
  teamSlug: string;
  projectId: string;
  agentId: string;
  agentName: string;
  daemonId: string;
  repo: string;
  states: Record<string, string>;
  pids: number[];
}

export function readWorld(): World {
  return JSON.parse(readFileSync(STATE_FILE, "utf8")) as World;
}

async function api<T>(token: string, method: string, path: string, body?: unknown, team = ""): Promise<T> {
  const res = await fetch(API_URL + path, {
    method,
    headers: {
      "Content-Type": "application/json",
      ...(token ? { Authorization: `Bearer ${token}` } : {}),
      ...(team ? { "X-Cotask-Team": team } : {}),
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await res.text();
  if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${text}`);
  return (text ? JSON.parse(text) : undefined) as T;
}

/** An API call as the person in a team (the first team by default), for the setup of a test. */
export function call<T>(method: string, path: string, body?: unknown, team?: string): Promise<T> {
  const world = readWorld();
  return api<T>(world.token, method, path, body, team ?? world.teamId);
}

/** A second member of the team of the person. */
export interface Member {
  id: string;
  name: string;
  token: string;
}

/**
 * Adds a user to the team of the person and returns a token of that user.
 * The server has no way yet to invite a member, so the user and the
 * membership go into the database, and the token is signed with the secret
 * of the server.
 */
export async function addMember(name: string, email: string): Promise<Member> {
  // A dynamic import: node:sqlite is new in Node 22, and only this helper needs it.
  const { DatabaseSync } = await import("node:sqlite");
  const db = new DatabaseSync(join(readWorld().dir, "cotask.db"));
  const id = randomBytes(16).toString("hex");
  const now = new Date().toISOString();
  try {
    db.exec("PRAGMA busy_timeout = 5000");
    db.prepare(
      "INSERT INTO users (id, email, name, password_hash, created_at, updated_at) VALUES (?, ?, ?, 'x', ?, ?)",
    ).run(id, email, name, now, now);
    db.prepare(
      "INSERT INTO members (team_id, user_id, role, created_at) SELECT id, ?, 'member', ? FROM teams",
    ).run(id, now);
  } finally {
    db.close();
  }
  const part = (v: unknown) => Buffer.from(JSON.stringify(v)).toString("base64url");
  const iat = Math.floor(Date.now() / 1000);
  const unsigned = `${part({ alg: "HS256", typ: "JWT" })}.${part({ sub: id, iat, exp: iat + 3600 })}`;
  const signature = createHmac("sha256", JWT_SECRET).update(unsigned).digest("base64url");
  return { id, name, token: `${unsigned}.${signature}` };
}

/** An API call as a member, for the setup of a test. */
export function callAs<T>(member: Member, method: string, path: string, body?: unknown): Promise<T> {
  return api<T>(member.token, method, path, body);
}

async function until(what: string, ok: () => Promise<boolean>, ms = 20_000): Promise<void> {
  const end = Date.now() + ms;
  while (Date.now() < end) {
    try {
      if (await ok()) return;
    } catch {
      // not ready yet
    }
    await new Promise((r) => setTimeout(r, 150));
  }
  throw new Error(`timed out: ${what}`);
}

/**
 * Builds the binaries and starts the server and the daemon. The daemon finds
 * only the scripted agent of the Go end-to-end tests, and works in a
 * temporary git repository with a bare remote.
 */
export async function startWorld(): Promise<World> {
  const server = resolve(here, "../../../server");
  const dir = mkdtempSync(join(tmpdir(), "cotask-web-e2e-"));
  const bin = join(dir, "bin");
  const fake = join(dir, "fakebin");
  mkdirSync(fake, { recursive: true });
  mkdirSync(join(dir, "home"), { recursive: true });

  execFileSync("go", ["build", "-o", join(bin, "cotask-server"), "./cmd/cotask-server"], { cwd: server });
  execFileSync("go", ["build", "-o", join(bin, "cotask"), "./cmd/cotask"], { cwd: server });
  copyFileSync(join(server, "e2e/testdata/opencode"), join(fake, "opencode"));

  const identity = {
    GIT_AUTHOR_NAME: "e2e",
    GIT_AUTHOR_EMAIL: "e2e@example.com",
    GIT_COMMITTER_NAME: "e2e",
    GIT_COMMITTER_EMAIL: "e2e@example.com",
  };
  const git = (cwd: string, ...args: string[]) =>
    execFileSync("git", args, { cwd, env: { ...process.env, ...identity } });
  const origin = join(dir, "origin.git");
  const repo = join(dir, "repo");
  git(dir, "init", "-q", "--bare", "-b", "main", origin);
  git(dir, "clone", "-q", origin, repo);
  git(repo, "commit", "-q", "--allow-empty", "-m", "init");
  git(repo, "push", "-q", "origin", "HEAD:main");

  const spawned: ChildProcess[] = [];
  const run = (cmd: string, args: string[], env: Record<string, string>) => {
    const child = spawn(cmd, args, { env: { ...process.env, ...env }, stdio: "ignore", detached: true });
    child.unref();
    spawned.push(child);
  };

  run(join(bin, "cotask-server"), [], {
    COTASK_ADDR: `127.0.0.1:${API_PORT}`,
    COTASK_DB: join(dir, "cotask.db"),
    COTASK_JWT_SECRET: JWT_SECRET,
    COTASK_CORS_ORIGIN: WEB_URL,
    COTASK_UPLOAD_DIR: join(dir, "uploads"),
    COTASK_GITHUB_WEBHOOK_SECRET: WEBHOOK_SECRET,
    COTASK_GITHUB_APP_SLUG: "cotask-e2e",
  });
  await until("the server answers", async () => (await fetch(API_URL + "/health")).ok);

  const auth = await api<{ token: string }>("", "POST", "/auth/register", {
    email: "e2e@example.com",
    password: "secret123",
    name: "E2E",
  });

  run(join(bin, "cotask"), ["daemon", "start", "--foreground"], {
    PATH: `${fake}:${bin}:/usr/bin:/bin:/usr/local/bin:/opt/homebrew/bin`,
    HOME: join(dir, "home"),
    COTASK_HOME: join(dir, "cotask-home"),
    COTASK_WORKSPACES: join(dir, "ws"),
    COTASK_DAEMON_ADDR: "127.0.0.1:19595",
    COTASK_DAEMON_POLL: "150ms",
    COTASK_API: API_URL,
    COTASK_TOKEN: auth.token,
    ...identity,
  });

  const teams = await api<{ id: string; slug: string }[]>(auth.token, "GET", "/teams");
  const team = teams[0];

  let agents: { id: string; name: string; daemonId: string }[] = [];
  await until("the daemon registers its agent", async () => {
    agents = await api(auth.token, "GET", "/agents");
    return agents.length === 1;
  });

  const project = await api<{ id: string }>(auth.token, "POST", "/projects", { name: "Engineering", key: "ENG" }, team.id);
  await api(
    auth.token,
    "POST",
    `/projects/${project.id}/repos`,
    { daemonId: agents[0].daemonId, root: repo, baseBranch: "main" },
    team.id,
  );
  // The standard state table: the agent handles every agent line and is the owner.
  const states = await api<{ id: string; name: string }[]>(
    auth.token,
    "POST",
    `/projects/${project.id}/table/install`,
    { agentId: agents[0].id },
    team.id,
  );

  const world: World = {
    dir,
    token: auth.token,
    teamId: team.id,
    teamSlug: team.slug,
    projectId: project.id,
    agentId: agents[0].id,
    agentName: agents[0].name,
    daemonId: agents[0].daemonId,
    repo,
    states: Object.fromEntries(states.map((s) => [s.name, s.id])),
    pids: spawned.map((c) => c.pid ?? 0).filter(Boolean),
  };
  writeFileSync(STATE_FILE, JSON.stringify(world, null, 2));
  // The app reads its token from localStorage.
  writeFileSync(
    STORAGE_FILE,
    JSON.stringify({
      cookies: [],
      origins: [{ origin: WEB_URL, localStorage: [{ name: "cotask_token", value: auth.token }] }],
    }),
  );
  return world;
}

/** Stops the server and the daemon. Each one is the leader of its own group. */
export function stopWorld(): void {
  let world: World;
  try {
    world = readWorld();
  } catch {
    return;
  }
  for (const pid of world.pids) {
    try {
      process.kill(-pid, "SIGTERM");
    } catch {
      // already gone
    }
  }
}

/** Sends an event to the webhook of the server as GitHub signs it. */
export async function githubEvent(event: string, payload: unknown): Promise<void> {
  const body = JSON.stringify(payload);
  const signature = "sha256=" + createHmac("sha256", WEBHOOK_SECRET).update(body).digest("hex");
  const res = await fetch(API_URL + "/github/webhook", {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-GitHub-Event": event, "X-Hub-Signature-256": signature },
    body,
  });
  if (!res.ok) throw new Error(`webhook ${event}: ${res.status} ${await res.text()}`);
}
