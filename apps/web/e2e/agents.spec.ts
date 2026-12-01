import { execFileSync } from "node:child_process";
import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { expect, test, type Browser, type Page } from "@playwright/test";
import { openWorkflow, room } from "./helpers";
import { API_URL, WEB_URL, call, readWorld } from "./world";

/** COTASK_SHOTS=<directory> saves the screenshots of this test too. */
async function shot(page: Page, name: string): Promise<void> {
  const dir = process.env.COTASK_SHOTS;
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  await page.screenshot({ path: join(dir, name), fullPage: true, animations: "disabled" });
}

/** Runs SQL on the database of the server, for data that the API cannot make. */
function sql(query: string): void {
  execFileSync("sqlite3", [join(readWorld().dir, "cotask.db"), query]);
}

const NOW = "strftime('%Y-%m-%dT%H:%M:%fZ', 'now')";

/**
 * An admin of the team with a machine and a private agent. The API cannot
 * add a member until join links exist (S4), and a test cannot run a second
 * daemon, so the test writes the rows.
 */
function addAdminWithAgent(): void {
  const world = readWorld();
  sql(`
    INSERT INTO users (id, email, name, password_hash, created_at, updated_at)
      SELECT 'ada', 'ada@example.com', 'Ada', password_hash, created_at, updated_at FROM users WHERE email = 'e2e@example.com';
    INSERT INTO members (team_id, user_id, role, created_at) VALUES ('${world.teamId}', 'ada', 'admin', ${NOW});
    INSERT INTO runtimes (id, user_id, daemon_id, name, provider, created_at, updated_at)
      VALUES ('rt-ada', 'ada', 'dmn-ada', 'Ada laptop', 'claude', ${NOW}, ${NOW});
    INSERT INTO agents (id, user_id, team_id, visibility, runtime_id, name, created_at, updated_at)
      VALUES ('ag-ada', 'ada', '${world.teamId}', 'private', 'rt-ada', 'Ada agent', ${NOW}, ${NOW});`);
}

function removeAdmin(): void {
  sql(`
    UPDATE projects SET owner_agent_id = NULL WHERE owner_agent_id = 'ag-ada';
    DELETE FROM agents WHERE id = 'ag-ada';
    DELETE FROM runtimes WHERE id = 'rt-ada';
    DELETE FROM members WHERE user_id = 'ada';
    DELETE FROM users WHERE id = 'ada';`);
}

/** Logs Ada in and opens a page of the app as Ada. */
async function pageOfAda(browser: Browser): Promise<{ page: Page; close: () => Promise<void> }> {
  const res = await fetch(API_URL + "/auth/login", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ email: "ada@example.com", password: "secret123" }),
  });
  const { token } = (await res.json()) as { token: string };
  const context = await browser.newContext({
    storageState: { cookies: [], origins: [{ origin: WEB_URL, localStorage: [{ name: "cotask_token", value: token }] }] },
  });
  return { page: await context.newPage(), close: () => context.close() };
}

test("only its owner shares an agent; a shared agent is offered in the pickers, a private one is not", async ({ page, browser }) => {
  addAdminWithAgent();
  const ada = await pageOfAda(browser);
  try {
    const owner = () => page.getByLabel("Owner", { exact: true });
    await openWorkflow(page, "Engineering");
    await expect(owner().locator("option", { hasText: readWorld().agentName })).toHaveCount(1);
    await expect(owner().locator("option", { hasText: "Ada agent" })).toHaveCount(0);

    // The owner of the team edits the agent of the admin, but cannot share it.
    await page.goto(`/t/${readWorld().teamSlug}/agents`);
    await page.getByRole("button", { name: /Ada agent/ }).click();
    const dialog = page.getByRole("dialog");
    await expect(dialog).toContainText("the machine of its owner");
    await expect(dialog.getByLabel("Visibility")).toHaveText("Only its owner");
    await expect(dialog.locator("select[aria-label=Visibility]")).toHaveCount(0);
    await shot(page, "agent-visibility-of-another-user.png");
    await page.keyboard.press("Escape");

    // Ada shares her agent.
    await ada.page.goto(`/t/${readWorld().teamSlug}/agents`);
    await ada.page.getByRole("button", { name: /Ada agent/ }).click();
    await ada.page.getByLabel("Visibility").selectOption("team");
    await shot(ada.page, "agent-visibility.png");
    await ada.page.getByRole("button", { name: "Save changes" }).click();
    await expect(ada.page.getByRole("button", { name: /Ada agent/ })).toContainText("shared with the team");
    await shot(ada.page, "agents-shared.png");
    await expect
      .poll(async () => (await call<{ visibility: string }>("GET", "/agents/ag-ada")).visibility)
      .toBe("team");

    await openWorkflow(page, "Engineering");
    await expect(owner().locator("option", { hasText: "Ada agent" })).toHaveCount(1);
  } finally {
    await ada.close();
    removeAdmin();
  }
});

test("a job of a task of another team opens its room in that team", async ({ page }) => {
  const world = readWorld();
  const other = await call<{ id: string; slug: string }>("POST", "/teams", { name: "Elsewhere", slug: "elsewhere" });
  try {
    const project = await call<{ id: string }>("POST", "/projects", { name: "Remote", key: "REM" }, other.id);
    const task = await call<{ id: string }>("POST", "/tasks", { title: "A task of another team", projectId: project.id }, other.id);
    // A job from before agents had a team: the agent of the first team
    // worked on a task of the other team.
    sql(`
      INSERT INTO agent_tasks (id, user_id, agent_id, runtime_id, status, prompt, kind, room_task_id, created_at)
        SELECT 'job-elsewhere', user_id, id, runtime_id, 'completed', 'p', 'turn', '${task.id}', ${NOW}
          FROM agents WHERE id = '${world.agentId}';`);

    await page.goto(`/t/${world.teamSlug}/agents`);
    await page.getByRole("button", { name: new RegExp(world.agentName) }).first().click();
    await page.getByRole("tab", { name: "activity" }).click();
    await page.getByRole("button", { name: /A task of another team/ }).click();

    await expect(page).toHaveURL(new RegExp(`/t/${other.slug}$`));
    await expect(room(page)).toBeVisible();
    await expect(room(page)).toContainText("A task of another team");
    await shot(page, "job-room-of-another-team.png");
  } finally {
    sql(`DELETE FROM agent_tasks WHERE id = 'job-elsewhere';`);
    await call("DELETE", `/teams/${other.id}`, undefined, other.id);
  }
});

test("the agents page groups agents by machine, and a person renames a machine", async ({ page }) => {
  const world = readWorld();
  // A second agent CLI on the same machine: the machine shows one time.
  sql(`
    INSERT INTO runtimes (id, user_id, daemon_id, name, provider, version, last_seen_at, created_at, updated_at)
      SELECT 'rt-second', user_id, daemon_id, name, 'codex', '0.171.0', NULL, ${NOW}, ${NOW}
        FROM runtimes WHERE daemon_id = '${world.daemonId}' LIMIT 1;`);
  try {
    await page.goto(`/t/${world.teamSlug}/agents`);
    // One machine of the user, with both agent CLIs on it.
    await expect(page.getByRole("button", { name: "Rename this machine" })).toHaveCount(1);
    const machine = page.locator("section").filter({ hasText: "codex" });
    await expect(machine).toHaveCount(1);
    await expect(machine.getByRole("button", { name: new RegExp(world.agentName) })).toBeVisible();

    await machine.getByRole("button", { name: "Rename this machine" }).click();
    await machine.getByRole("textbox").fill("Build Mac");
    await machine.getByRole("button", { name: "Save the name" }).click();
    await expect(machine).toContainText("Build Mac");
    await shot(page, "agents-by-machine.png");
    const runtimes = await call<{ daemonId: string; name: string }[]>("GET", "/runtimes");
    expect(runtimes.filter((r) => r.daemonId === world.daemonId).map((r) => r.name)).toEqual(["Build Mac", "Build Mac"]);
  } finally {
    await call("PATCH", `/machines/${encodeURIComponent(world.daemonId)}`, { name: "" });
    sql(`DELETE FROM runtimes WHERE id = 'rt-second';`);
  }
});
