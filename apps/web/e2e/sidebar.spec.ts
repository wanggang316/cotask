import { expect, test, type Page } from "@playwright/test";

/** The user info row at the bottom of the navigation. */
function account(page: Page) {
  return page.getByRole("button", { name: "Account menu" });
}

test("the user footer opens a menu with Settings, Theme and Sign out", async ({ page }) => {
  await page.goto("/");
  const trigger = account(page);
  await expect(trigger).toBeVisible();
  await expect(trigger).toHaveAttribute("aria-haspopup", "menu");
  await expect(trigger).toHaveAttribute("aria-expanded", "false");

  // The old icon buttons are not in the footer.
  const nav = page.getByRole("complementary", { name: "Navigation" });
  await expect(nav.getByRole("link", { name: "Settings" })).toHaveCount(0);
  await expect(nav.getByRole("button", { name: "Sign out" })).toHaveCount(0);

  // A click opens the menu, a second click closes it.
  await trigger.click();
  await expect(trigger).toHaveAttribute("aria-expanded", "true");
  const menu = page.getByRole("menu");
  await expect(menu.getByRole("menuitem")).toHaveText(["Settings", /^(Light|Dark) theme$/, "Sign out"]);

  // The menu opens above the trigger and stays inside the navigation.
  const menuBox = (await menu.boundingBox())!;
  const triggerBox = (await trigger.boundingBox())!;
  const navBox = (await nav.boundingBox())!;
  expect(menuBox.y + menuBox.height).toBeLessThanOrEqual(triggerBox.y + 1);
  expect(menuBox.x).toBeGreaterThanOrEqual(navBox.x);
  expect(menuBox.x + menuBox.width).toBeLessThanOrEqual(navBox.x + navBox.width);

  await trigger.click();
  await expect(menu).toHaveCount(0);

  // Escape and a click outside close the menu.
  await trigger.click();
  await expect(menu).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(menu).toHaveCount(0);
  await trigger.click();
  await expect(menu).toBeVisible();
  await page.mouse.click(1000, 400);
  await expect(menu).toHaveCount(0);

  // The keyboard opens the menu too.
  await trigger.focus();
  await page.keyboard.press("Enter");
  await expect(menu).toBeVisible();
  await page.keyboard.press("Escape");
  await page.keyboard.press(" ");
  await expect(menu).toBeVisible();
  await page.keyboard.press("Escape");
});

test("the items of the account menu change the theme, open Settings and sign out", async ({ page }) => {
  await page.goto("/");
  const trigger = account(page);
  const dark = await page.evaluate(() => document.documentElement.dataset.theme === "dark");

  // Theme toggles light <-> dark, and the label names the target theme.
  await trigger.click();
  await page.getByRole("menuitem", { name: dark ? "Light theme" : "Dark theme" }).click();
  await expect
    .poll(() => page.evaluate(() => document.documentElement.dataset.theme === "dark"))
    .toBe(!dark);
  await expect(page.getByRole("menu")).toHaveCount(0);
  await trigger.click();
  await expect(page.getByRole("menuitem", { name: dark ? "Dark theme" : "Light theme" })).toBeVisible();
  await page.getByRole("menuitem", { name: dark ? "Dark theme" : "Light theme" }).click();

  // Settings opens the Settings dialog over the page and closes the menu;
  // closing the dialog goes back to the page.
  const before = page.url();
  await trigger.click();
  await page.getByRole("menuitem", { name: "Settings" }).click();
  await expect(page).toHaveURL(/\/settings/);
  await expect(page.getByRole("menu")).toHaveCount(0);
  const dialog = page.getByRole("dialog", { name: "Settings" });
  await dialog.getByRole("button", { name: "Appearance" }).click();
  await expect(page).toHaveURL(/\/settings\?tab=appearance$/);
  await dialog.getByRole("button", { name: "Settings", exact: true }).click();
  await dialog.getByRole("button", { name: "Close" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page).toHaveURL(before);

  // Sign out leaves the app.
  await trigger.click();
  await page.getByRole("menuitem", { name: "Sign out" }).click();
  await expect(trigger).toHaveCount(0);
});

test("the logo shows the name with a capital first letter", async ({ page }) => {
  await page.goto("/");
  const nav = page.getByRole("complementary", { name: "Navigation" });
  await expect(nav.getByText("Cotask", { exact: true })).toBeVisible();
  await expect(nav.getByRole("img", { name: "Cotask" })).toBeVisible();
});
