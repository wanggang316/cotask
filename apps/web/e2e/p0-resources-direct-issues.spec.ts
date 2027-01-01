import { expect, test } from "@playwright/test";
import { createProject, openWorkflow, room } from "./helpers";
import { call, readWorld } from "./world";

interface TaskDetail {
  id: string;
  title: string;
  status: string;
  projectId: string | null;
  assigneeAgentId: string | null;
  closeOnMerge: boolean | null;
}

interface ProjectResource {
  id: string;
  kind: string;
  name: string;
  repoUrl: string;
  baseBranch: string;
  sparsePaths: string[];
  localPath: string;
  executionMode: string;
  isPrimary: boolean;
}

test("Workflow page manages PR merge policy and 1:N project resources", async ({ page }) => {
  const world = readWorld();
  const project = await createProject("Resources Lab", "RES");
  await openWorkflow(page, "Resources Lab");

  // PR merge policy defaults to done and persists changes.
  const policySelect = page.getByLabel("PR merge policy", { exact: true });
  await expect(policySelect).toHaveValue("done");
  await policySelect.selectOption("wake_owner");
  await expect
    .poll(async () => (await call<{ prMergePolicy: string }>("GET", `/projects/${project.id}`)).prMergePolicy)
    .toBe("wake_owner");
  await page.reload();
  await expect(page.getByLabel("PR merge policy", { exact: true })).toHaveValue("wake_owner");

  // Add a git_repo resource with sparse paths.
  await page.getByRole("button", { name: "Add resource" }).click();
  await page.getByLabel("Resource kind", { exact: true }).selectOption("git_repo");
  await page.getByPlaceholder("e.g. core-monorepo").fill("core-mono");
  await page.getByLabel("Resource repository URL", { exact: true }).fill("acme/core-mono");
  await page.getByPlaceholder("main").fill("main");
  await page.getByPlaceholder("services/api, libs/shared").fill("services/api, libs/shared");
  await page.getByLabel("Set as primary resource in this scope").check();
  await page.getByRole("button", { name: "Add resource" }).click();

  await expect(page.getByText("core-mono", { exact: true })).toBeVisible();
  await expect(page.getByText("sparse: services/api, libs/shared")).toBeVisible();

  await expect
    .poll(async () => {
      const list = await call<ProjectResource[]>("GET", `/projects/${project.id}/resources`);
      return list.find((r) => r.name === "core-mono")?.sparsePaths ?? [];
    })
    .toEqual(["services/api", "libs/shared"]);

  // Add a local_directory resource in in_place execution mode.
  await page.getByRole("button", { name: "Add resource" }).click();
  await page.getByLabel("Resource kind", { exact: true }).selectOption("local_directory");
  await page.getByPlaceholder("e.g. laptop-checkout").fill("direct-checkout");
  await page.getByLabel("Execution mode", { exact: true }).selectOption("in_place");
  await page.getByPlaceholder("/Users/you/dev/project").fill(world.repo);
  await page.getByRole("button", { name: "Add resource" }).click();

  await expect(page.getByText("direct-checkout", { exact: true })).toBeVisible();
  await expect
    .poll(async () => {
      const list = await call<ProjectResource[]>("GET", `/projects/${project.id}/resources`);
      return list.find((r) => r.name === "direct-checkout")?.executionMode ?? "";
    })
    .toBe("in_place");

  // Delete the secondary local_directory resource.
  await page.getByRole("button", { name: "Unlink resource direct-checkout" }).click();
  await expect(page.getByText("direct-checkout", { exact: true })).toHaveCount(0);
});

test("project-less task supports direct agent assignment, backlog-to-todo switch, and closeOnMerge editing", async ({
  page,
}) => {
  const world = readWorld();
  const title = "Direct agent standalone issue";

  await page.goto("/");
  await page.getByRole("button", { name: "No project", exact: true }).click();
  await page.getByTitle("Board view").click();
  await expect(page.getByText("Backlog", { exact: true }).first()).toBeVisible();

  // Open create dialog from the Backlog column so untouched default status is backlog.
  await page.getByRole("button", { name: "Add issue" }).first().click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toBeVisible();
  await expect(dialog.getByRole("button", { name: "Backlog" })).toBeVisible();

  // Selecting an agent automatically switches untouched default Backlog to Todo.
  await dialog.getByRole("button", { name: "No agent" }).click();
  await page.getByRole("button", { name: world.agentName }).first().click();
  await expect(dialog.getByRole("button", { name: "Todo" })).toBeVisible();

  // Set Close on PR merge to Keep open.
  await dialog.getByRole("button", { name: /PR merge: Inherit/ }).click();
  await page.getByText("Keep open", { exact: true }).click();
  await expect(dialog.getByRole("button", { name: /PR merge: Keep open/ })).toBeVisible();

  await dialog.getByPlaceholder("Issue title").fill(title);
  await dialog.getByRole("button", { name: "Create issue" }).click();
  await expect(dialog).toHaveCount(0);

  let created: TaskDetail | undefined;
  await expect
    .poll(async () => {
      const list = await call<TaskDetail[]>("GET", `/tasks?noProject=true&assigneeAgentId=${world.agentId}`);
      created = list.find((t) => t.title === title);
      return created ? `${created.projectId === null}:${created.assigneeAgentId}:${created.closeOnMerge}` : "";
    })
    .toBe(`true:${world.agentId}:false`);

  // The created task must have left Backlog (started in Todo or already picked up into In Progress).
  expect(["todo", "in_progress"]).toContain(created!.status);

  // Agent badge is visible on the card, and opening the room lets the user edit both fields.
  await expect(page.getByTitle(`Assigned agent: ${world.agentName}`).first()).toBeVisible();
  await page.getByText(title, { exact: true }).first().click();
  const panel = room(page);
  await expect(panel.getByRole("heading", { level: 2 })).toHaveText(title);

  // Change Close on PR merge to Auto-close and verify persistence.
  await panel.getByRole("button", { name: /PR merge: Keep open/ }).click();
  await page.getByText("Auto-close", { exact: true }).click();
  await expect
    .poll(async () => (await call<TaskDetail>("GET", `/tasks/${created!.id}`)).closeOnMerge)
    .toBe(true);

  // Unassign the agent in the issue detail and verify persistence.
  await panel.getByRole("button", { name: world.agentName }).click();
  await page.getByRole("button", { name: "No agent", exact: true }).click();
  await expect
    .poll(async () => (await call<TaskDetail>("GET", `/tasks/${created!.id}`)).assigneeAgentId)
    .toBeNull();
});
