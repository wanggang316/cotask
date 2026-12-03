import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { showNav } from "./helpers";
import { call, readWorld } from "./world";

/** With COTASK_SHOTS, saves a screenshot for a review of the design. */
async function shot(page: Page, name: string): Promise<void> {
  const dir = process.env.COTASK_SHOTS;
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  await page.screenshot({ path: join(dir, name), animations: "disabled" });
}

function nav(page: Page) {
  return page.getByRole("complementary", { name: "Navigation" });
}

function switcher(page: Page) {
  return page.getByRole("button", { name: "Switch team" });
}

/** The projects of the navigation, by name. */
function project(page: Page, name: string) {
  return nav(page).getByRole("button", { name: new RegExp(`^${name}`) });
}

test("a user in two teams switches team and sees only the projects of the selected team", async ({ page }) => {
  const world = readWorld();
  const research = await call<{ id: string; slug: string }>("POST", "/teams", { name: "Research", slug: "research" });
  await call("POST", "/projects", { name: "Atlas", key: "ATL" }, research.id);

  // A URL without a team opens the same page in the first team.
  await page.goto("/");
  await expect(page).toHaveURL(new RegExp(`/t/${world.teamSlug}$`));
  await showNav(page);
  await expect(project(page, "Engineering")).toBeVisible();
  await expect(project(page, "Atlas")).toHaveCount(0);

  // The switcher lists the teams of the user and has "Create team".
  await switcher(page).click();
  const menu = page.getByRole("menu");
  await expect(menu.getByRole("menuitem")).toHaveText([/Default/, /Research/, "Create team"]);
  await shot(page, "team-switcher.png");
  await menu.getByRole("menuitem", { name: /Research/ }).click();

  await expect(page).toHaveURL(/\/t\/research$/);
  await showNav(page);
  await expect(switcher(page)).toContainText("Research");
  await expect(project(page, "Atlas")).toBeVisible();
  await expect(project(page, "Engineering")).toHaveCount(0);
  await expect(page.getByText("ENG-", { exact: false })).toHaveCount(0);
  await shot(page, "team-research.png");

  // An old URL without a team goes to the same page in the last used team.
  await page.goto("/schedules");
  await expect(page).toHaveURL(/\/t\/research\/schedules$/);

  // Back to the first team: only its projects again.
  await showNav(page);
  await switcher(page).click();
  await page.getByRole("menu").getByRole("menuitem", { name: /Default/ }).click();
  await expect(page).toHaveURL(new RegExp(`/t/${world.teamSlug}$`));
  await showNav(page);
  await expect(project(page, "Engineering")).toBeVisible();
  await expect(project(page, "Atlas")).toHaveCount(0);

  // A team that the user is not a member of opens the default team.
  await page.goto("/t/nobody/schedules");
  await expect(page).toHaveURL(new RegExp(`/t/${world.teamSlug}/schedules$`));
});

test("a user with no team creates a team and enters it", async ({ page }) => {
  // The user has teams; the list is empty for this page, as for a new user.
  const empty = async (route: import("@playwright/test").Route) => {
    if (route.request().method() === "GET") await route.fulfill({ json: [] });
    else await route.fallback();
  };
  await page.route("**/api/teams", empty);

  await page.goto("/");
  await expect(page).toHaveURL(/\/new-team$/);
  await expect(page.getByRole("heading", { name: "Create your team" })).toBeVisible();

  await page.getByLabel("Team name").fill("Night Shift");
  const slug = page.getByLabel("Team URL");
  await expect(slug).toHaveValue("night-shift");
  await shot(page, "create-team.png");
  await slug.fill("Night Ops!");
  await page.getByRole("button", { name: "Create team" }).click();
  await expect(page.getByText(/lower-case letters, digits and hyphens/)).toBeVisible();
  await slug.fill("night-ops");

  await page.unroute("**/api/teams", empty);
  await page.getByRole("button", { name: "Create team" }).click();
  await expect(page).toHaveURL(/\/t\/night-ops$/);
  await showNav(page);
  await expect(switcher(page)).toContainText("Night Shift");
  // The new team has no projects of the other teams.
  await expect(project(page, "Engineering")).toHaveCount(0);
});
