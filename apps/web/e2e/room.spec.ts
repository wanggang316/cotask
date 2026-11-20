import { expect, test } from "@playwright/test";
import { createTask, openBoard, openRoom, room, waitForTask } from "./helpers";

test.describe.configure({ mode: "serial" });

test("the side room has no shadow in board and list views", async ({ page }, testInfo) => {
  const title = "Room without a shadow";
  await createTask(title, "Backlog");
  await openBoard(page);

  for (const view of ["Board", "List"]) {
    await page.getByTitle(`${view} view`).click();
    await openRoom(page, title);
    await expect(room(page)).toHaveCSS("box-shadow", "none");
    await expect(room(page)).toHaveCSS("border-left-width", "1px");
    await page.screenshot({
      path: testInfo.outputPath(`${view.toLowerCase()}-room.png`),
      animations: "disabled",
    });
    await room(page).getByRole("button", { name: "Close room" }).click();
  }
});

test("an issue is discussed, built, reviewed and merged from its room", async ({ page }) => {
  await openBoard(page);

  // A new issue of a project with a workflow starts in Backlog, and the form
  // says that no agent starts by itself.
  await page.getByRole("button", { name: "New issue" }).click();
  await page.getByPlaceholder("Issue title").fill("Export the list as CSV");
  await expect(page.getByText(/In Backlog no agent starts by itself/)).toBeVisible();
  await page.getByRole("button", { name: "Create issue" }).click();

  const card = page.getByText("Export the list as CSV", { exact: true }).first();
  await expect(card).toBeVisible();
  await openRoom(page, "Export the list as CSV");
  const panel = room(page);

  // The discussion with the dispatcher.
  await panel.getByLabel("Message the room").fill("I need the filtered list as a CSV file.");
  await panel.getByRole("button", { name: "Send" }).click();
  await expect(panel.getByText("All matching issues, or only the loaded page?")).toBeVisible();
  await expect(panel.getByText("An agent waits for your reply.")).toBeVisible();

  await panel.getByLabel("Message the room").fill("All matching issues.");
  await panel.getByRole("button", { name: "Send" }).click();
  await expect(panel.getByText(/The spec is saved/)).toBeVisible();

  // One button ends the discussion and starts the build.
  await panel.getByRole("button", { name: "Move to Todo" }).click();
  await expect(panel.getByText("Waits for you in Reviewed")).toBeVisible({ timeout: 40_000 });
  await expect(panel.getByText("clean", { exact: true })).toBeVisible();

  // The second decision of the person: approve the merge.
  await panel.getByRole("button", { name: "Move to Merging" }).click();
  await expect(panel.getByText("merged", { exact: true })).toBeVisible({ timeout: 40_000 });
  await expect(panel.getByText("Done", { exact: true }).first()).toBeVisible();

  // The same click that opened the room closes it.
  await page.getByText("Export the list as CSV", { exact: true }).first().click();
  await expect(room(page)).toHaveCount(0);
});

test("a blocked agent continues after the person answers and runs the workflow again", async ({ page }) => {
  const task = await createTask("Choose the format [blocked]", "Todo");
  await waitForTask(task.id, "In Progress", "needs_input");

  await openBoard(page);
  await openRoom(page, "Choose the format [blocked]");
  const panel = room(page);
  await expect(panel.getByText("Needs your decision")).toBeVisible();
  await expect(panel.getByText("CSV or JSON?")).toBeVisible();

  await panel.getByLabel("Message the room").fill("Use CSV.");
  await panel.getByRole("button", { name: "Send" }).click();
  await expect(panel.getByText("Use CSV.", { exact: true })).toBeVisible();
  await panel.getByRole("button", { name: "Run again" }).click();
  await expect(panel.getByText("Waits for you in Reviewed")).toBeVisible({ timeout: 40_000 });
});

test("the person stops a running turn from its detail and tries it again", async ({ page }) => {
  const task = await createTask("Takes long [slow]", "Todo");
  await openBoard(page);
  await openRoom(page, "Takes long [slow]");
  const panel = room(page);

  // A turn is one row; its detail has the output and the stop control.
  await panel.getByRole("button", { name: /implementer/ }).first().click();
  await panel.getByRole("button", { name: "Stop turn" }).click();
  await panel.getByRole("button", { name: "Room", exact: true }).click();

  await expect(panel.getByText("Needs your decision")).toBeVisible();
  await expect(panel.getByText("the turn of implementer was stopped").first()).toBeVisible();
  await panel.getByRole("button", { name: "Try again" }).click();
  await waitForTask(task.id, "Reviewed", "needs_input");
  await expect(panel.getByText("Waits for you in Reviewed")).toBeVisible();
});

test("the board shows the status of each room and a column for each state", async ({ page }) => {
  await openBoard(page);
  for (const column of ["Backlog", "Todo", "In Progress", "In Review", "Reviewed", "Merging", "Done", "Canceled"]) {
    await expect(page.getByRole("heading", { name: column, exact: true }).or(page.getByText(column, { exact: true }).first())).toBeVisible();
  }
  await expect(page.getByText("Needs input").first()).toBeVisible();
  await expect(page.getByText("Done", { exact: true }).first()).toBeVisible();

  // The list groups by the states of the project too.
  await page.getByTitle("List view").click();
  await expect(page.getByText("Reviewed", { exact: true }).first()).toBeVisible();
});
