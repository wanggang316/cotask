import { mkdirSync } from "node:fs";
import { join } from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { createTask, openBoard, openRoom, openWorkflow, room, say, showNav, waitForTask } from "./helpers";
import { claimInstallation, githubEvent } from "./world";

/**
 * Screenshots of the main pages, for a review of the design. They are made
 * only on request:
 *
 *   COTASK_SHOTS=/path/to/a/directory pnpm --filter @cotask/web e2e screenshots
 */
const dir = process.env.COTASK_SHOTS ?? "";

test.skip(!dir, "set COTASK_SHOTS to a directory to make the screenshots");
// COTASK_SHOTS_VIEWPORT=390x844 makes them at the size of a phone.
const [width, height] = (process.env.COTASK_SHOTS_VIEWPORT ?? "1440x900").split("x").map(Number);
test.use({ viewport: { width, height } });

async function shot(page: Page, name: string): Promise<void> {
  mkdirSync(dir, { recursive: true });
  await page.screenshot({ path: join(dir, name), fullPage: true, animations: "disabled" });
}

/** A PNG image of 240 by 120 pixels in one color, made in the page. */
async function picture(page: Page): Promise<Buffer> {
  const data = await page.evaluate(() => {
    const canvas = document.createElement("canvas");
    canvas.width = 240;
    canvas.height = 120;
    const ctx = canvas.getContext("2d")!;
    ctx.fillStyle = "#3a332e";
    ctx.fillRect(0, 0, 240, 120);
    ctx.fillStyle = "#d97757";
    ctx.fillRect(16, 16, 96, 12);
    ctx.fillStyle = "#7c78e6";
    ctx.fillRect(16, 40, 208, 8);
    ctx.fillRect(16, 56, 160, 8);
    return canvas.toDataURL("image/png").split(",")[1];
  });
  return Buffer.from(data, "base64");
}

test("screenshots of the pages", async ({ page }) => {
  test.setTimeout(120_000);

  // Workflow page, skills.
  await openWorkflow(page, "Engineering");
  await expect(page.getByLabel("Handler of Backlog")).toHaveValue("owner");
  await shot(page, "workflow-page.png");

  await showNav(page);
  await shot(page, "navigation.png");
  await page.getByRole("link", { name: "Skills", exact: true }).click();
  await expect(page.getByRole("button", { name: /Implement.*built-in/ })).toBeVisible();
  await shot(page, "skills-page.png");
  await page.getByRole("button", { name: /Implement.*built-in/ }).click();
  await expect(page.getByLabel("Instructions")).toHaveValue(/\S/);
  await shot(page, "skill-modal.png");
  await page.keyboard.press("Escape");

  // A Done issue with the messages of the owner and the handler.
  // The board does not show an issue that another client creates until it
  // reads the list again, so every issue exists before the board opens.
  const done = await createTask("Export the report as CSV [review-once]", "Todo");
  await createTask("Export the filtered list", "Backlog");
  await createTask("Fix the header on small screens", "Backlog");
  await waitForTask(done.id, "Done", "done");
  await openBoard(page);
  await shot(page, "board.png");
  await page.getByTitle("List view").click();
  await expect(page.getByText("Export the filtered list", { exact: true })).toBeVisible();
  await shot(page, "list.png");
  await page.getByRole("button", { name: /^New( issue)?$/ }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await shot(page, "task-modal.png");
  await page.keyboard.press("Escape");
  await page.getByTitle("Board view").click();
  await openRoom(page, "Export the report as CSV [review-once]");
  await expect(room(page).getByText(/Approved: the review is clean/)).toBeVisible();
  await shot(page, "board-with-room.png");

  // The owner asks.
  await openRoom(page, "Export the filtered list");
  await say(page, "I need the filtered list as a CSV file.");
  await expect(room(page).getByText("The owner asks you")).toBeVisible();
  await shot(page, "room-owner-asks.png");

  // Files and a pull request.
  await openRoom(page, "Fix the header on small screens");
  const panel = room(page);
  await panel.getByLabel("Files to attach").setInputFiles([
    { name: "header-before.png", mimeType: "image/png", buffer: await picture(page) },
    { name: "notes.txt", mimeType: "text/plain", buffer: Buffer.from("The header wraps at 360 px.\n") },
  ]);
  await expect(panel.getByRole("region", { name: "Files" }).getByRole("link")).toHaveCount(2);
  const prs = panel.getByRole("region", { name: "Pull requests" });
  for (const url of ["https://github.com/acme/app/pull/41", "https://github.com/acme/app/pull/42"]) {
    await prs.getByRole("button", { name: "Link a pull request" }).click();
    await prs.getByLabel("URL of the pull request").fill(url);
    await prs.getByRole("button", { name: "Link", exact: true }).click();
    await expect(prs.getByLabel("URL of the pull request")).toHaveCount(0);
  }
  await claimInstallation(9100);
  await githubEvent("pull_request", {
    action: "synchronize",
    installation: { id: 9100 },
    repository: { full_name: "acme/app" },
    pull_request: {
      number: 42,
      html_url: "https://github.com/acme/app/pull/42",
      title: "Fix the header on small screens",
      state: "open",
      additions: 48,
      deletions: 6,
      head: { ref: "fix/header", sha: "shot42" },
      base: { ref: "main" },
    },
  });
  await githubEvent("check_run", {
    installation: { id: 9100 },
    repository: { full_name: "acme/app" },
    check_run: { name: "test", head_sha: "shot42", status: "completed", conclusion: "failure" },
  });
  await expect(panel.getByText(/Checks failed on #42: test/)).toBeVisible();
  await expect(panel.getByRole("img", { name: "header-before.png" })).toBeVisible();
  await shot(page, "room-files-pr.png");
  await panel.getByRole("button", { name: "Enlarge header-before.png" }).click();
  await expect(page.getByRole("dialog", { name: "header-before.png" })).toBeVisible();
  await page.waitForTimeout(300); // the fade-in of the overlay
  await shot(page, "room-image-enlarged.png");
  await page.keyboard.press("Escape");
  await panel.getByRole("button", { name: "Close room" }).click();

  // The project modal.
  await showNav(page);
  await page.getByRole("button", { name: "New project" }).click();
  await page.getByPlaceholder("Engineering").fill("Mobile app");
  await expect(page.getByLabel(/Let agents work on this project/)).toBeChecked();
  await shot(page, "project-modal.png");
  await page.keyboard.press("Escape");

  // The GitHub App on the Settings page.
  await claimInstallation(9101);
  await githubEvent("installation", {
    action: "created",
    installation: {
      id: 9100,
      repository_selection: "selected",
      account: { login: "acme", type: "Organization", avatar_url: "" },
    },
    repositories: ["app", "site", "docs", "infra", "mobile", "design"].map((r) => ({ full_name: "acme/" + r })),
  });
  await githubEvent("installation", {
    action: "created",
    installation: { id: 9101, repository_selection: "all", account: { login: "gump", type: "User", avatar_url: "" } },
  });
  await page.goto("/settings?tab=integrations");
  await expect(page.getByText("All repositories")).toBeVisible();
  await shot(page, "settings-github.png");
  await page.goto("/agents");
  await expect(page.getByRole("heading", { name: "Agents" })).toBeVisible();
  await shot(page, "agents-page.png");
});

test("the settings dialog, light and dark", async ({ page }) => {
  const dialog = page.getByRole("dialog", { name: "Settings" });
  for (const theme of ["light", "dark"] as const) {
    await page.goto("/settings");
    await dialog.getByRole("button", { name: "Appearance" }).click();
    await dialog.getByRole("button", { name: new RegExp(`^${theme[0].toUpperCase()}${theme.slice(1)}`) }).click();
    await expect.poll(() => page.evaluate(() => document.documentElement.dataset.theme)).toBe(theme);
    await shot(page, `settings-appearance-${theme}.png`);
    await dialog.getByRole("button", { name: "Settings", exact: true }).click();
    await expect(dialog.getByRole("button", { name: "Members" })).toBeVisible();
    await shot(page, `settings-${theme}.png`);
    await dialog.getByRole("button", { name: "Notifications" }).click();
    await expect(dialog.getByRole("heading", { name: "Notifications" })).toBeVisible();
    await shot(page, `settings-notifications-${theme}.png`);
    await dialog.getByRole("button", { name: "Settings", exact: true }).click();
    await dialog.getByRole("button", { name: "Members" }).click();
    await expect(dialog.getByRole("heading", { name: "Members" })).toBeVisible();
    await expect(page.getByTestId("member-e2e@example.com")).toBeVisible();
    await shot(page, `settings-members-${theme}.png`);
    await dialog.getByRole("button", { name: "Close" }).click();
    await expect(dialog).toHaveCount(0);
  }
});
