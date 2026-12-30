import { expect, test } from "@playwright/test";
import { createTask, engineering, openBoard, openRoom, room, say } from "./helpers";
import { addMember, callAs, readWorld } from "./world";

test("the room names a second member of the team; You is only the current user", async ({ page }, testInfo) => {
  const title = "Two people in the room";
  const task = await createTask(title, "Backlog");
  const ann = await addMember("Ann Lee", "ann@example.com");
  await callAs(ann, "POST", `/tasks/${task.id}/room/messages`, { text: "Ann asks for a CSV file." });

  await openBoard(page);
  await openRoom(page, title);
  const panel = room(page);
  await say(page, "I agree with Ann.");

  // The message of Ann has her name and avatar; the message of the current user has neither.
  const annMessage = panel.getByRole("listitem").filter({ hasText: "Ann asks for a CSV file." });
  await expect(annMessage.getByText("Ann Lee", { exact: true })).toBeVisible();
  await expect(annMessage.getByTitle("Ann Lee")).toBeVisible();
  await expect(panel.getByRole("listitem").filter({ hasText: "I agree with Ann." })).not.toContainText("Ann Lee");

  // A move by Ann names her, not You.
  await callAs(ann, "PATCH", `/tasks/${task.id}`, {
    stateId: engineering().states["Canceled"],
    force: true,
    closeReason: "cancel test issue",
  });
  await expect(panel.getByText(/Ann Lee moved the issue from Backlog/)).toBeVisible();
  await expect(panel.getByText(/You moved the issue/)).toHaveCount(0);

  await page.screenshot({ path: testInfo.outputPath("people-in-the-room.png"), animations: "disabled" });

  // The pickers of an assignee list the users of the team: its members.
  const users = await callAs<{ id: string; name: string }[]>(ann, "GET", "/users");
  const members = await callAs<{ userId: string }[]>(ann, "GET", `/teams/${readWorld().teamId}/members`);
  expect(users.map((u) => u.id).sort()).toEqual(members.map((m) => m.userId).sort());
  expect(users.map((u) => u.name)).toEqual(expect.arrayContaining(["Ann Lee", "E2E"]));
});
