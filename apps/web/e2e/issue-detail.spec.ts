import { expect, test } from "@playwright/test";
import { createTask, openBoard, openRoom, room, say, type Task } from "./helpers";
import { call } from "./world";

test("the issue detail edits the title, the description and the properties in place", async ({ page }, testInfo) => {
  const title = "Edit me in place";
  const task = await createTask(title, "Backlog");
  await openBoard(page);
  await openRoom(page, title);
  const panel = room(page);

  // The title: a click edits it, Enter saves it.
  await panel.getByRole("button", { name: title }).click();
  await panel.getByRole("textbox", { name: "Title" }).fill("Edited in place");
  await panel.getByRole("textbox", { name: "Title" }).press("Enter");
  await expect(panel.getByRole("heading", { level: 2 })).toHaveText("Edited in place");

  // The description: a click edits it, Save saves it; it shows as Markdown.
  await panel.getByRole("button", { name: "Edit the description" }).click();
  await panel.getByRole("textbox", { name: "Description" }).fill("Export **all** rows.");
  await panel.getByRole("button", { name: "Save", exact: true }).click();
  await expect(panel.getByText("all", { exact: true })).toBeVisible();

  // A property saves at once.
  await panel.getByRole("group", { name: "Properties" }).getByRole("button", { name: /No priority/ }).click();
  await page.getByText("Urgent", { exact: true }).click();

  await expect
    .poll(async () => {
      const t = await call<Task & { description: string; priority: number }>("GET", `/tasks/${task.id}`);
      return `${t.title} | ${t.description} | ${t.priority}`;
    })
    .toBe("Edited in place | Export **all** rows. | 4");

  // The activity lists the changes, with the icon of the field.
  const log = panel.getByRole("log", { name: "Activity" });
  await expect(log.getByText(/renamed the issue to Edited in place/)).toBeVisible();
  await expect(log.getByText(/set the priority to Urgent/)).toBeVisible();

  // The activity lists the comment of the person with the name.
  await say(page, "Looks right to me.");
  const activity = panel.getByRole("log", { name: "Activity" });
  await expect(activity.getByRole("listitem").filter({ hasText: "Looks right to me." })).toContainText("You");
  await page.screenshot({ path: testInfo.outputPath("issue-detail.png"), animations: "disabled" });
});

test("an issue without a project opens its detail and takes comments", async ({ page }) => {
  const title = "Buy a new keyboard";
  await call<Task>("POST", "/tasks", { title, description: "", status: "todo" });
  await page.goto("/");
  await page.getByRole("button", { name: "No project", exact: true }).click();
  await page.getByText(title, { exact: true }).first().click();
  const panel = room(page);
  await expect(panel.getByRole("heading", { level: 2 })).toHaveText(title);
  await expect(panel.getByText("Add a description…")).toBeVisible();
  await say(page, "The one with the quiet keys.");
  await expect(panel.getByRole("log", { name: "Activity" }).getByText("The one with the quiet keys.")).toBeVisible();
});

test("a long activity shows a button that scrolls to its end", async ({ page }) => {
  const title = "A long talk";
  const task = await createTask(title, "Backlog");
  for (let i = 1; i <= 25; i++) {
    await call("POST", `/tasks/${task.id}/room/messages`, { text: `Comment ${i} of a long talk.` });
  }
  await openBoard(page);
  await openRoom(page, title);
  const panel = room(page);
  // The issue opens at its top; the end is out of view.
  await expect(panel.getByRole("heading", { level: 2 })).toBeInViewport();
  const toEnd = panel.getByRole("button", { name: "Scroll to the end" });
  await toEnd.click();
  await expect(panel.getByText("Comment 25 of a long talk.")).toBeInViewport();
  await expect(toEnd).toHaveCount(0);
});
