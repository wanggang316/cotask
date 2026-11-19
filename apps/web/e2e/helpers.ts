import { expect, type Page } from "@playwright/test";
import { call, readWorld } from "./world";

interface Task {
  id: string;
  identifier: string;
  state: string;
  roomStatus: string;
}

/** Creates an issue through the API, for a test that is about a later step. */
export async function createTask(title: string, state: string): Promise<Task> {
  const world = readWorld();
  return call<Task>("POST", "/tasks", {
    title,
    description: "AC1: export.csv exists.",
    projectId: world.projectId,
    stateId: world.states[state],
  });
}

/** Waits until the server reports the issue in a state and room status. */
export async function waitForTask(id: string, state: string, roomStatus: string): Promise<void> {
  await expect
    .poll(async () => {
      const t = await call<Task>("GET", `/tasks/${id}`);
      return `${t.state} / ${t.roomStatus}`;
    }, { timeout: 40_000 })
    .toBe(`${state} / ${roomStatus}`);
}

/** Opens the board of the Engineering project. */
export async function openBoard(page: Page): Promise<void> {
  await page.goto("/");
  await page.getByRole("button", { name: /Engineering/ }).first().click();
  await page.getByTitle("Board view").click();
  await expect(page.getByText("Reviewed", { exact: true }).first()).toBeVisible();
}

/** Opens the room of an issue from the board, by its title. */
export async function openRoom(page: Page, title: string): Promise<void> {
  await page.getByText(title, { exact: true }).first().click();
  await expect(page.getByRole("complementary", { name: /Room of/ })).toBeVisible();
}

/** The room panel. */
export function room(page: Page) {
  return page.getByRole("complementary", { name: /Room of/ });
}
