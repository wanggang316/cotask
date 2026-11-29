import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { expect, test, type Browser, type Page } from "@playwright/test";
import { googleToken, stubGoogle } from "./google";
import { call, readWorld } from "./world";

/** COTASK_SHOTS=<directory> saves the screenshots of this test too. */
async function shot(page: Page, name: string): Promise<void> {
  const dir = process.env.COTASK_SHOTS;
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  await page.screenshot({ path: join(dir, name), fullPage: true, animations: "disabled" });
}

/** A browser that nobody is signed in to, with a Google account that gives the token. */
async function signedOutWithGoogle(browser: Browser, token: string): Promise<Page> {
  const context = await browser.newContext({ storageState: { cookies: [], origins: [] } });
  const page = await context.newPage();
  await stubGoogle(page, token);
  return page;
}

test("a person signs in with Google; the account links to the user with the same email", async ({ browser }) => {
  const world = readWorld();
  const page = await signedOutWithGoogle(browser, googleToken("g-owner", "E2E@example.com", "Google E2E"));
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Welcome back" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Continue with Google" })).toBeVisible();
  await shot(page, "signin-google.png");
  await page.getByRole("button", { name: "Continue with Google" }).click();
  await expect(page).toHaveURL(new RegExp(`/t/${world.teamSlug}`));
});

test("Google sign-up follows the sign-up policy", async ({ browser }) => {
  // The policy of the server (allowlist, empty) refuses a new email.
  const page = await signedOutWithGoogle(browser, googleToken("g-eve", "eve@example.com", "Eve"));
  await page.goto("/");
  await page.getByRole("button", { name: "Continue with Google" }).click();
  await expect(page.getByText("sign-up is not open for this email")).toBeVisible();
  await expect(page.getByRole("heading", { name: "Welcome back" })).toBeVisible();
});

test("a visitor signs up with Google on the page of a join link and joins", async ({ browser }) => {
  const team = await call<{ id: string }>("POST", "/teams", { name: "Google Crew", slug: "google-crew" });
  const link = await call<{ code: string }>("POST", `/teams/${team.id}/join-links`, { role: "member" });
  const page = await signedOutWithGoogle(browser, googleToken("g-gina", "gina@example.com", "Gina"));
  await page.goto(`/join/${link.code}`);
  await expect(page.getByRole("heading", { name: "Join Google Crew" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Continue with Google" })).toBeVisible();
  await shot(page, "join-google.png");
  await page.getByRole("button", { name: "Continue with Google" }).click();
  await expect(page).toHaveURL(/\/t\/google-crew$/);
  const members = await call<{ email: string; name: string; role: string }[]>("GET", `/teams/${team.id}/members`);
  expect(members.find((m) => m.email === "gina@example.com")).toMatchObject({ name: "Gina", role: "member" });

  // The later tests expect the teams of the setup only.
  await call("DELETE", `/teams/${team.id}`);
});
