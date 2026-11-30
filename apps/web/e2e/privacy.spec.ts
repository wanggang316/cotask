import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { expect, test, type Page } from "@playwright/test";

const CONTACT = "1989wg@gmail.com";

/** COTASK_SHOTS=<directory> saves the screenshots of this test too. */
async function shot(page: Page, name: string): Promise<void> {
  const dir = process.env.COTASK_SHOTS;
  if (!dir) return;
  mkdirSync(dir, { recursive: true });
  await page.screenshot({ path: join(dir, name), fullPage: true, animations: "disabled" });
}

test.describe("privacy policy", () => {
  test.use({ storageState: { cookies: [], origins: [] } });

  test("a visitor reads the privacy policy without sign-in", async ({ page }) => {
    await page.goto("/privacy");

    await expect(page.getByRole("heading", { name: "Privacy policy" })).toBeVisible();
    for (const item of ["Google account ID", "Email address", "Name", "Profile picture"]) {
      await expect(page.getByText(item, { exact: true })).toBeVisible();
    }
    // A team cannot add a person by email; the email only identifies the account.
    await expect(page.getByText("Identifies your account, decides if you can sign up", { exact: false })).toBeVisible();
    await expect(page.getByText("add you", { exact: false })).toHaveCount(0);
    await expect(page.getByRole("heading", { name: "Delete your account" })).toBeVisible();
    await expect(page.getByRole("link", { name: CONTACT }).first()).toHaveAttribute("href", `mailto:${CONTACT}`);
    // The page is not the sign-in form.
    await expect(page.getByPlaceholder("you@example.com")).toHaveCount(0);
    await shot(page, "privacy.png");
  });

  test("the sign-in page links to the privacy policy", async ({ page }) => {
    await page.goto("/");
    await page.getByRole("link", { name: "Privacy policy" }).click();
    await expect(page).toHaveURL(/\/privacy$/);
    await expect(page.getByRole("heading", { name: "Privacy policy" })).toBeVisible();
  });
});
