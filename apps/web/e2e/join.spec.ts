import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { expect, test, type Browser, type Page } from "@playwright/test";
import { call, readWorld } from "./world";

const VISITOR = "nora@example.com";

/** COTASK_SHOTS=<directory> saves the screenshots of this test too. */
async function shot(page: Page, name: string): Promise<void> {
  const dir = process.env.COTASK_SHOTS;
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  await page.screenshot({ path: join(dir, name), fullPage: true, animations: "disabled" });
}

interface JoinLink {
  id: string;
  code: string;
  role: string;
  useCount: number;
  disabledAt: string | null;
}

/** A browser that nobody is signed in to. */
async function signedOut(browser: Browser): Promise<Page> {
  const context = await browser.newContext({ storageState: { cookies: [], origins: [] } });
  return context.newPage();
}

test("an owner makes a join link; a visitor signs up with it, signs in with another, and joins", async ({
  page,
  browser,
}) => {
  const world = readWorld();
  const links = `/teams/${world.teamId}/join-links`;

  // The owner makes a link on the Members page and copies it.
  await page.goto(`/t/${world.teamSlug}/settings?tab=members`);
  await expect(page.getByText("Join links")).toBeVisible();
  await page.getByLabel("Most uses of the link").fill("1");
  await page.getByRole("button", { name: "Create link" }).click();
  const row = page.getByTestId("join-link").first();
  await expect(row).toContainText("Member · 0 of 1 uses · expires");
  await expect(row.getByRole("button", { name: "Copy" })).toBeVisible();
  const [link] = await call<JoinLink[]>("GET", links);
  await expect(row).toContainText(`/join/${link.code}`);
  await shot(page, "join-links.png");

  // A link that is disabled stops at once.
  await page.getByLabel("Role of the link").selectOption("admin");
  await page.getByRole("button", { name: "Create link" }).click();
  await expect(page.getByTestId("join-link")).toHaveCount(2);
  await page.getByTestId("join-link").first().getByRole("button", { name: "Disable the link" }).click();
  await expect(page.getByTestId("join-link").first()).toContainText("Admin · 0 uses · Disabled");
  const disabled = (await call<JoinLink[]>("GET", links)).find((l) => l.disabledAt);
  const visitor = await signedOut(browser);
  await visitor.goto(`/join/${disabled!.code}`);
  await expect(visitor.getByRole("heading", { name: "This link is not valid" })).toBeVisible();

  // A visitor sees the team and the role, signs up there and enters the team.
  // The policy of the server (allowlist, empty) refuses the email; the link
  // lets it pass.
  await visitor.goto(`/join/${link.code}`);
  await expect(visitor.getByRole("heading", { name: "Join Default" })).toBeVisible();
  await expect(visitor.getByText("as a member")).toBeVisible();
  await shot(visitor, "join-signed-out.png");
  await visitor.getByRole("button", { name: "Create an account" }).click();
  await visitor.getByPlaceholder("Ada Lovelace").fill("Nora");
  await visitor.getByPlaceholder("you@example.com").fill(VISITOR);
  await visitor.getByPlaceholder("At least 6 characters").fill("secret123");
  await visitor.getByRole("button", { name: "Create account" }).click();
  await expect(visitor).toHaveURL(new RegExp(`/t/${world.teamSlug}$`));
  const members = await call<{ email: string; role: string }[]>("GET", `/teams/${world.teamId}/members`);
  expect(members.find((m) => m.email === VISITOR)?.role).toBe("member");
  // The link had one use.
  await page.reload();
  await expect(page.getByTestId("join-link").last()).toContainText("1 of 1 uses · Used up");

  // A link of another team: the visitor signs in on its page and joins.
  const research = await call<{ id: string }>("POST", "/teams", { name: "Research", slug: "research-join" });
  const second = await call<JoinLink>("POST", `/teams/${research.id}/join-links`, { role: "admin" });
  const again = await signedOut(browser);
  await again.goto(`/join/${second.code}`);
  await expect(again.getByText("as an admin")).toBeVisible();
  await again.getByPlaceholder("you@example.com").fill(VISITOR);
  await again.getByPlaceholder("••••••••").fill("secret123");
  await again.getByRole("button", { name: "Sign in" }).click();
  await expect(again).toHaveURL(/\/t\/research-join$/);

  // A signed-in user joins with one click.
  const third = await call<{ id: string }>("POST", "/teams", { name: "Atlas Crew", slug: "atlas-crew" });
  const link3 = await call<JoinLink>("POST", `/teams/${third.id}/join-links`, { role: "member" });
  await again.goto(`/join/${link3.code}`);
  await expect(again.getByText(`Signed in as ${VISITOR}`)).toBeVisible();
  await shot(again, "join-signed-in.png");
  await again.getByRole("button", { name: "Join Atlas Crew" }).click();
  await expect(again).toHaveURL(/\/t\/atlas-crew$/);

  // The later tests expect the teams of the setup only.
  for (const team of [research.id, third.id]) await call("DELETE", `/teams/${team}`);
});
