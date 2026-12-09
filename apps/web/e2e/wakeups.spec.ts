import { expect, test } from "@playwright/test";
import { createTask, openBoard, openRoom, room } from "./helpers";
import { call } from "./world";

interface Wakeup {
  id: string;
  instruction: string;
  cron: string;
  status: string;
  nextRunAt: string | null;
  until: string | null;
}

test("a person sets and cancels the wakeups of a task in its room", async ({ page }) => {
  const title = "Watch the release";
  const task = await createTask(title, "Backlog");
  await openBoard(page);
  await openRoom(page, title);

  // Once, in an hour.
  await room(page).getByRole("button", { name: "Set a wakeup" }).click();
  const form = room(page).getByRole("form", { name: "New wakeup" });
  await form.getByLabel("When").selectOption("1h");
  await form.getByLabel("Instruction").fill("Check whether the release went out.");
  await form.getByRole("button", { name: "Set", exact: true }).click();
  await expect(form).toHaveCount(0);
  const list = room(page).getByRole("region", { name: "Wakeups" });
  await expect(list).toContainText("Check whether the release went out.");

  let wakeups = await call<Wakeup[]>("GET", `/tasks/${task.id}/wakeups`);
  expect(wakeups).toHaveLength(1);
  const inMinutes = (new Date(wakeups[0].nextRunAt!).getTime() - Date.now()) / 60_000;
  expect(inMinutes).toBeGreaterThan(55);
  expect(inMinutes).toBeLessThan(61);

  // On weekdays until a date.
  await room(page).getByRole("button", { name: "Set a wakeup" }).click();
  await form.getByLabel("When").selectOption("repeat");
  await form.getByLabel("Repeat").selectOption("weekdays");
  await form.getByLabel("Time of day").fill("08:30");
  await form.getByLabel("Instruction").fill("Report the progress.");
  await form.getByRole("button", { name: "Set", exact: true }).click();
  await expect(list).toContainText("Weekdays at 08:30 until");

  wakeups = await call<Wakeup[]>("GET", `/tasks/${task.id}/wakeups`);
  expect(wakeups.map((w) => w.cron).sort()).toEqual(["", "30 8 * * 1-5"]);

  // Cancel the first one. The list is in the order of the next run, which
  // depends on the time of day the test runs, so find it by its text.
  await list
    .getByRole("listitem")
    .filter({ hasText: "Check whether the release went out." })
    .getByRole("button", { name: /^Cancel wakeup/ })
    .click();
  await expect(list).not.toContainText("Check whether the release went out.");
  wakeups = await call<Wakeup[]>("GET", `/tasks/${task.id}/wakeups`);
  expect(wakeups).toHaveLength(1);
  expect(wakeups[0].instruction).toBe("Report the progress.");
});
