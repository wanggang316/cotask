import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { expect, test, type Browser, type Page } from "@playwright/test";
import { GIS_URL, googleToken, stubGoogle } from "./google";
import { API_URL, call, callAs, addMember, readWorld } from "./world";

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
  // A user who signed up with a password and never signed in with Google.
  const pat = await addMember("Pat", "pat@example.com");
  const page = await signedOutWithGoogle(browser, googleToken("g-pat", "Pat@example.com", "Google Pat"));
  await page.goto("/");
  await expect(page.getByRole("heading", { name: "Welcome back" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Continue with Google" })).toBeVisible();
  await shot(page, "signin-google.png");
  await page.getByRole("button", { name: "Continue with Google" }).click();
  await expect(page).toHaveURL(new RegExp(`/t/${readWorld().teamSlug}`));

  // The first link removed the password, which nobody verified, and ended its sessions.
  const notice = page.getByRole("status").filter({ hasText: "Your account now signs in with Google" });
  await expect(notice).toBeVisible();
  await expect(notice).toContainText("Your other sessions ended.");
  await expect(notice).toContainText("connect the CLI and the daemons again with cotask connect");
  await shot(page, "google-password-removed.png");
  await notice.getByRole("button", { name: "Dismiss" }).click();
  await expect(notice).toBeHidden();
  await expect(callAs(pat, "GET", "/auth/me")).rejects.toThrow(/401/);
  const login = await fetch(`${API_URL}/auth/login`, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ email: "pat@example.com", password: "secret123" }),
  });
  expect(login.status).toBe(401);
});

test("the Google button loads again after a failure and waits for the sign-in", async ({ browser }) => {
  const context = await browser.newContext({ storageState: { cookies: [], origins: [] } });
  const page = await context.newPage();
  // The first load of the script fails; the next ones get the stub.
  // The route of the later call runs first.
  await stubGoogle(page, googleToken("g-eve", "eve@example.com", "Eve"));
  let loads = 0;
  await page.route(GIS_URL, (route) => (++loads === 1 ? route.abort() : route.fallback()));
  await page.goto("/");
  await expect(page.getByText("Google sign-in did not load.")).toBeVisible();
  await page.getByRole("button", { name: "Try again" }).click();
  const google = page.getByRole("button", { name: "Continue with Google" });
  await expect(google).toBeVisible();
  expect(loads).toBe(2);

  // The button takes no clicks while the request runs.
  let release!: () => void;
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route("**/api/auth/google", async (route) => {
    await held;
    await route.continue();
  });
  await google.click();
  await expect(page.getByTestId("google-button")).toHaveAttribute("aria-disabled", "true");
  release();
  await expect(page.getByText("sign-up is not open for this email")).toBeVisible();
  await expect(page.getByTestId("google-button")).not.toHaveAttribute("aria-disabled", "true");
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
