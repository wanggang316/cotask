import { expect, type Locator, type Page } from "@playwright/test";
import { call, readWorld } from "./world";

export interface Task {
  id: string;
  identifier: string;
  title: string;
  state: string;
  roomStatus: string;
}

export interface Project {
  id: string;
  name: string;
  states: Record<string, string>;
}

/** The project that the setup made, with the standard state table. */
export function engineering(): Project {
  const world = readWorld();
  return { id: world.projectId, name: "Engineering", states: world.states };
}

/**
 * Creates a project with the standard state table and the repository, for a
 * test that changes the settings of its project.
 */
export async function createProject(name: string, key: string): Promise<Project> {
  const world = readWorld();
  const project = await call<{ id: string }>("POST", "/projects", { name, key });
  await call("POST", `/projects/${project.id}/repos`, {
    daemonId: world.daemonId,
    root: world.repo,
    baseBranch: "main",
  });
  const states = await call<{ id: string; name: string }[]>("POST", `/projects/${project.id}/table/install`, {
    agentId: world.agentId,
  });
  return { id: project.id, name, states: Object.fromEntries(states.map((s) => [s.name, s.id])) };
}

/** Creates an issue through the API, for a test that is about a later step. */
export async function createTask(title: string, state: string, project = engineering()): Promise<Task> {
  return call<Task>("POST", "/tasks", {
    title,
    description: "AC1: export.csv exists.",
    projectId: project.id,
    stateId: project.states[state],
  });
}

/** Waits until the server reports the issue in a state and room status. */
export async function waitForTask(id: string, state: string, roomStatus: string): Promise<void> {
  await expect
    .poll(
      async () => {
        const t = await call<Task>("GET", `/tasks/${id}`);
        return `${t.state} / ${t.roomStatus}`;
      },
      { timeout: 45_000 },
    )
    .toBe(`${state} / ${roomStatus}`);
}

/** Opens the board of a project. */
/** Shows the navigation. On a small screen it is a drawer behind a button. */
export async function showNav(page: Page): Promise<void> {
  const menu = page.getByRole("button", { name: "Open the navigation" });
  if (await menu.isVisible()) await menu.click();
}

/**
 * Shows the issues of a project: a project of the navigation opens its page,
 * with the channel of its bot and a tab of its issues.
 */
export async function openProjectIssues(page: Page, project: string): Promise<void> {
  // On a small screen the navigation is a drawer; wait for its button, which
  // shows once the page has loaded.
  if ((page.viewportSize()?.width ?? 1440) < 768) {
    await page.getByRole("button", { name: "Open the navigation" }).click();
  }
  await page
    .getByRole("complementary", { name: "Navigation" })
    .getByRole("button", { name: new RegExp(project) })
    .first()
    .click();
  await page.getByRole("tab", { name: "Issues of the project" }).click();
}

export async function openBoard(page: Page, project = "Engineering"): Promise<void> {
  // The issues page of the project, where the room opens beside the board.
  await page.goto("/");
  await page.getByRole("button", { name: "Project", exact: true }).click();
  await page.getByRole("button", { name: project, exact: true }).click();
  await page.getByTitle("Board view").click();
  await expect(page.getByText("Reviewed", { exact: true }).first()).toBeVisible();
}

/** Opens the Workflow page of a project. */
export async function openWorkflow(page: Page, project: string): Promise<void> {
  await page.goto("/");
  await openProjectIssues(page, project);
  await openProjectWorkflow(page);
  await expect(page.getByRole("heading", { name: "States" })).toBeVisible();
}

/** Opens the Workflow page from the settings of the project page. */
export async function openProjectWorkflow(page: Page): Promise<void> {
  await page.getByRole("button", { name: "Project settings" }).click();
  await page.getByRole("dialog").getByRole("link", { name: "Open workflow" }).click();
}

/** Opens the room of an issue from the board, by its title. */
export async function openRoom(page: Page, title: string): Promise<void> {
  // On a small screen an open room covers the board.
  const close = page.getByRole("button", { name: "Close room" });
  if ((page.viewportSize()?.width ?? 1440) < 768 && (await close.isVisible())) await close.click();
  await page.getByText(title, { exact: true }).first().click();
  await expect(page.getByRole("complementary", { name: /Room of/ })).toBeVisible();
}

/** The room panel. */
export function room(page: Page) {
  return page.getByRole("complementary", { name: /Room of/ });
}

/** Writes a message in the composer of the room and sends it. */
export async function say(page: Page, text: string): Promise<void> {
  await room(page).getByLabel("Message the room").fill(text);
  await room(page).getByRole("button", { name: "Send" }).click();
}

/** A PNG image of one pixel. */
export const PIXEL_PNG = Buffer.from(
  "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==",
  "base64",
);

/** A dialog over the page that is not Settings itself, such as an agent opened in Settings. */
export function modal(page: Page): Locator {
  return page.locator('[role="dialog"]:not([aria-label="Settings"])');
}
