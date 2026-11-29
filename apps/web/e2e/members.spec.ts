import { execFileSync } from "node:child_process";
import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { openWorkflow } from "./helpers";
import { API_URL, WEB_URL, call, readWorld } from "./world";

const MEMBER = "mia@example.com";

/** COTASK_SHOTS=<directory> saves the screenshots of this test too. */
async function shot(page: Page, name: string): Promise<void> {
  const dir = process.env.COTASK_SHOTS;
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  await page.screenshot({ path: join(dir, name), fullPage: true, animations: "disabled" });
}

/**
 * Adds a user with the password of the person to the team as a member. The
 * API cannot add a member until join links exist (S4), so the test writes
 * the rows into the database of the server.
 */
async function addMember(): Promise<string> {
  const world = readWorld();
  const sql = `
    INSERT INTO users (id, email, name, password_hash, created_at, updated_at)
      SELECT 'mia', '${MEMBER}', 'Mia', password_hash, created_at, updated_at FROM users WHERE email = 'e2e@example.com';
    INSERT INTO members (team_id, user_id, role, created_at)
      VALUES ('${world.teamId}', 'mia', 'member', strftime('%Y-%m-%dT%H:%M:%fZ', 'now'));`;
  execFileSync("sqlite3", [join(world.dir, "cotask.db"), sql]);
  const res = await fetch(API_URL + "/auth/login", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ email: MEMBER, password: "secret123" }),
  });
  return ((await res.json()) as { token: string }).token;
}

test("a member reads the settings; an owner changes the role and removes the member", async ({ page, browser }) => {
  const token = await addMember();

  // As the member: the workflow is read-only, and the roles cannot be changed.
  const context = await browser.newContext({
    storageState: { cookies: [], origins: [{ origin: WEB_URL, localStorage: [{ name: "cotask_token", value: token }] }] },
  });
  const mia = await context.newPage();
  await openWorkflow(mia, "Engineering");
  await expect(mia.getByRole("note")).toContainText("An owner or an admin of the team changes it");
  await expect(mia.getByLabel("Owner", { exact: true })).toBeDisabled();
  await expect(mia.getByLabel("Handler of In Review")).toBeDisabled();
  await shot(mia, "member-workflow.png");

  const members = `/t/${readWorld().teamSlug}/settings?tab=members`;
  await mia.goto(members);
  const owner = mia.getByTestId("member-e2e@example.com");
  await expect(owner).toContainText("Owner");
  await expect(mia.getByLabel(/Role of/)).toHaveCount(0);
  await expect(mia.getByRole("button", { name: /Remove/ })).toHaveCount(0);
  await expect(mia.getByRole("button", { name: "Leave" })).toBeVisible();
  await expect(mia.getByRole("textbox").first()).toBeDisabled();
  await shot(mia, "member-members.png");
  await context.close();

  // As the owner: make the member an admin, then remove the member.
  await page.goto(members);
  const row = page.getByTestId(`member-${MEMBER}`);
  await expect(row).toContainText("Mia");
  await expect(page.getByLabel("Role of e2e@example.com")).toHaveValue("owner");
  await page.getByLabel(`Role of ${MEMBER}`).selectOption("admin");
  await expect
    .poll(async () => {
      const list = await call<{ email: string; role: string }[]>("GET", `/teams/${readWorld().teamId}/members`);
      return list.find((m) => m.email === MEMBER)?.role;
    })
    .toBe("admin");
  await shot(page, "owner-members.png");

  // The last owner cannot leave.
  await page.getByRole("button", { name: "Leave" }).click();
  await page.getByRole("button", { name: "Leave", exact: true }).last().click();
  await expect(page.getByText("a team needs at least one owner")).toBeVisible();
  await page.getByRole("button", { name: "Cancel" }).click();

  await page.getByRole("button", { name: `Remove ${MEMBER}` }).click();
  await row.getByRole("button", { name: "Remove", exact: true }).click();
  await expect(row).toHaveCount(0);
});

test("a new slug keeps the user in the renamed team, also with a second team", async ({ page }) => {
  // The first team of the user is another team: a lost slug would land there.
  const ops = await call<{ id: string; slug: string }>("POST", "/teams", { name: "Ops", slug: "ops" });
  try {
    await page.goto(`/t/${ops.slug}/settings?tab=members`);
    const slug = page.getByRole("textbox").nth(1);
    await expect(slug).toHaveValue("ops");
    await slug.fill("ops-renamed");
    // A slow list of teams, as on a real network: the refetch after the save
    // must not take the page to another team.
    await page.route("**/api/teams", async (route) => {
      await new Promise((r) => setTimeout(r, 500));
      await route.continue();
    });
    await page.getByRole("button", { name: "Save", exact: true }).click();
    await expect(page).toHaveURL(/\/t\/ops-renamed\/settings\?tab=members$/);
    // Wait past the refetch of the teams: the page stays in the renamed team.
    await page.waitForTimeout(1000);
    await expect(page).toHaveURL(/\/t\/ops-renamed\/settings\?tab=members$/);
    await expect(page.getByRole("button", { name: "Switch team" })).toContainText("Ops");
  } finally {
    await call("DELETE", `/teams/${ops.id}`);
  }
});
