import { expect, test } from "@playwright/test";
import { createProject, modal, openWorkflow } from "./helpers";
import { call, claimInstallation, githubEvent, readWorld } from "./world";

test("a new project gets its state table, owner and repository in one step", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByRole("button", { name: /Engineering/ }).first()).toBeVisible();
  await page.getByRole("button", { name: "New project" }).click();
  await page.getByPlaceholder("Engineering").fill("Operations");
  await expect(page.getByLabel(/Let agents work on this project/)).toBeChecked();
  await page.getByRole("radio", { name: "Local folder" }).click();
  await page.getByPlaceholder(/path\/to\/the\/repository/).fill(readWorld().repo);
  await page.getByRole("button", { name: "Create project" }).click();
  // The modal closes when the state table and the repository are set.
  await expect(page.getByRole("dialog")).toHaveCount(0);

  await openWorkflow(page, "Operations");
  // Every necessary step is done, so the checklist and the start card are not shown.
  await expect(page.getByText("Before agents can work on this project")).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Use the standard process" })).toHaveCount(0);

  await expect(page.getByLabel("Owner", { exact: true })).toHaveValue(readWorld().agentId);
  await expect(page.getByLabel("Handler of Backlog")).toHaveValue("owner");
  await expect(page.getByLabel("Skill of Backlog").locator("option:checked")).toHaveText("Clarify");
  await expect(page.getByLabel("Handler of Todo")).toHaveValue(`agent:${readWorld().agentId}`);
  await expect(page.getByLabel("Skill of Todo").locator("option:checked")).toHaveText("Implement");
  await expect(page.getByLabel("Next state of In Review").locator("option:checked")).toHaveText("Reviewed");
  await expect(page.getByLabel("Back state of In Review").locator("option:checked")).toHaveText("In Progress");
  await expect(page.getByLabel(`Repository path on`)).toHaveValue(readWorld().repo);
  // The library of workflows is not a part of the page of a state table project.
  await expect(page.getByText("Advanced: workflow library")).toHaveCount(0);
});

test("a new project takes a GitHub repository, and the Workflow page changes it", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByRole("button", { name: /Engineering/ }).first()).toBeVisible();
  await page.getByRole("button", { name: "New project" }).click();
  await page.getByPlaceholder("Engineering").fill("Shop");
  // GitHub is the first choice of where the code is.
  await expect(page.getByRole("radio", { name: "GitHub repository" })).toHaveAttribute("aria-checked", "true");
  await page.getByLabel("GitHub repository", { exact: true }).fill("acme/shop");
  await page.getByRole("button", { name: "Create project" }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);

  await openWorkflow(page, "Shop");
  // The repository is enough for the checklist.
  await expect(page.getByText("Before agents can work on this project")).toHaveCount(0);
  const repo = page.getByLabel("GitHub repository", { exact: true });
  await expect(repo).toHaveValue("https://github.com/acme/shop");

  await repo.fill("git@github.com:acme/shop-api.git");
  await page.getByLabel("Base branch of the GitHub repository").fill("develop");
  await repo.press("Enter");
  await page.reload();
  await expect(page.getByLabel("GitHub repository", { exact: true })).toHaveValue("git@github.com:acme/shop-api.git");
  await expect(page.getByLabel("Base branch of the GitHub repository")).toHaveValue("develop");

  // A value that git cannot clone is refused.
  await page.getByLabel("GitHub repository", { exact: true }).fill("not a repository");
  await page.getByLabel("GitHub repository", { exact: true }).press("Enter");
  await expect(page.getByText(/the repository must be owner\/name/)).toBeVisible();
});

test("the repository field offers the repositories of the GitHub App and keeps what is typed", async ({ page }) => {
  await githubEvent("installation", {
    action: "created",
    installation: { id: 9002, repository_selection: "all", account: { login: "acct-9002", type: "User", avatar_url: "" } },
    repositories: [{ full_name: "acct-9002/web" }, { full_name: "acct-9002/api" }],
  });
  await claimInstallation(9002);

  await page.goto("/");
  await expect(page.getByRole("button", { name: /Engineering/ }).first()).toBeVisible();
  await page.getByRole("button", { name: "New project" }).click();
  await page.getByPlaceholder("Engineering").fill("Picker");
  const repo = page.getByLabel("GitHub repository", { exact: true });
  await repo.click();
  const list = page.getByRole("listbox", { name: "Repositories of your GitHub" });
  await expect(list.getByRole("option", { name: "acct-9002/api" })).toBeVisible();
  await list.scrollIntoViewIfNeeded();
  for (const theme of ["light", "dark"] as const) {
    await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
    await page.screenshot({ path: test.info().outputPath(`repo-picker-new-${theme}.png`) });
  }
  // Typing filters the list; a click picks a repository.
  await repo.fill("we");
  await expect(list.getByRole("option", { name: "acct-9002/api" })).toHaveCount(0);
  await list.getByRole("option", { name: "acct-9002/web" }).click();
  await expect(repo).toHaveValue("acct-9002/web");
  await expect(list).toHaveCount(0);
  await page.getByRole("button", { name: "Create project" }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);

  await openWorkflow(page, "Picker");
  const field = page.getByLabel("GitHub repository", { exact: true });
  await expect(field).toHaveValue("https://github.com/acct-9002/web");
  // The keys pick a repository too, and Enter then saves the form.
  await field.focus();
  await expect(list.getByRole("option", { name: "acct-9002/api" })).toBeVisible();
  await expect(list.getByRole("option", { name: "acct-9002/web" })).toHaveAttribute("aria-selected", "true");
  // Other installations can precede this account in the shared test team.
  const target = list.getByRole("option", { name: "acct-9002/api" });
  const options = await list.getByRole("option").allTextContents();
  for (const option of options) {
    await field.press("ArrowDown");
    if (option === "acct-9002/api") break;
  }
  await expect(field).toHaveAttribute("aria-activedescendant", (await target.getAttribute("id"))!);
  await list.scrollIntoViewIfNeeded();
  for (const theme of ["light", "dark"] as const) {
    await page.evaluate((t) => (document.documentElement.dataset.theme = t), theme);
    await page.screenshot({ path: test.info().outputPath(`repo-picker-settings-${theme}.png`) });
  }
  await field.press("Enter");
  await expect(field).toHaveValue("acct-9002/api");
  await field.press("Enter");
  await expect.poll(async () => {
    const projects = await call<{ name: string; repoUrl?: string }[]>("GET", "/projects");
    return projects.find((p) => p.name === "Picker")?.repoUrl;
  }).toBe("https://github.com/acct-9002/api");

  await expect(field).toHaveValue("https://github.com/acct-9002/api");

  // Selecting the current row must keep the saved transport.
  const ssh = "ssh://git@github.com:22/acct-9002/api.git";
  await field.fill(ssh);
  await field.press("Enter");
  await expect.poll(async () => {
    const projects = await call<{ name: string; repoUrl?: string }[]>("GET", "/projects");
    return projects.find((p) => p.name === "Picker")?.repoUrl;
  }).toBe(ssh);
  await expect(field).not.toBeFocused();
  await field.focus();
  await list.getByRole("option", { name: "acct-9002/api" }).click();
  await expect(field).toHaveValue(ssh);
  await page.screenshot({ path: test.info().outputPath("repo-picker-ssh.png") });

  // A repository that the App does not see is typed as it is.
  await field.fill("someone/else");
  await expect(page.getByRole("listbox", { name: "Repositories of your GitHub" })).toHaveCount(0);
  await field.press("Enter");
  await expect.poll(async () => {
    const projects = await call<{ name: string; repoUrl?: string }[]>("GET", "/projects");
    return projects.find((p) => p.name === "Picker")?.repoUrl;
  }).toBe("https://github.com/someone/else");
});

test("repository searches keep the saved SSH URL and replace invalid drafts", async ({ page }) => {
  await githubEvent("installation", {
    action: "created",
    installation: { id: 9003, repository_selection: "all", account: { login: "acct-9003", type: "User", avatar_url: "" } },
    repositories: Array.from({ length: 31 }, (_, i) => ({ full_name: `acct-9003/service-${i}` })),
  });
  await claimInstallation(9003);
  const project = await createProject("Transport", "TRN");
  const ssh = "git@github.com:acct-9003/service-0.git";
  await call("PATCH", `/projects/${project.id}`, { repoUrl: ssh });
  await openWorkflow(page, project.name);
  const field = page.getByLabel("GitHub repository", { exact: true });
  const list = page.getByRole("listbox", { name: "Repositories of your GitHub" });
  await expect(field).toHaveValue(ssh);
  await field.focus();
  await expect(list.getByRole("option", { name: "acct-9003/service-0" })).toBeVisible();
  await field.press("ArrowUp");
  const last = list.getByRole("option").last();
  await expect(field).toHaveAttribute("aria-activedescendant", (await last.getAttribute("id"))!);
  await expect(last).toBeInViewport({ ratio: 0.9 });
  await page.screenshot({ path: test.info().outputPath("picker-keyboard.png") });

  async function saveAndReload(expected: string) {
    const saved = page.waitForResponse((r) => r.request().method() === "PATCH" && r.url().endsWith(`/projects/${project.id}`));
    await field.press("Enter");
    expect((await saved).ok()).toBe(true);
    await page.reload();
    await expect(field).toHaveValue(expected);
    await field.scrollIntoViewIfNeeded();
  }

  await field.fill("service-0");
  await field.press("ArrowDown");
  await field.press("Enter");
  await expect(field).toHaveValue(ssh);
  await saveAndReload(ssh);
  await page.screenshot({ path: test.info().outputPath("picker-restored.png") });

  await field.fill("acct-9003/service-1/");
  await field.blur();
  await field.focus();
  await list.getByRole("option", { name: "acct-9003/service-1", exact: true }).click();
  await expect(field).toHaveValue("acct-9003/service-1");
  await saveAndReload("https://github.com/acct-9003/service-1");
  await page.screenshot({ path: test.info().outputPath("picker-replaced.png") });
});

test("a line of the state table, the owner and the states are changed on the Workflow page", async ({ page }) => {
  const project = await createProject("Table Lab", "TAB");
  const agent = `agent:${readWorld().agentId}`;
  await openWorkflow(page, "Table Lab");

  // Nobody: the line loses its skill, and the state waits for a person.
  await page.getByLabel("Handler of In Review").selectOption("");
  await expect(page.getByLabel("Skill of In Review")).toBeDisabled();
  await expect
    .poll(async () => (await states(project.id)).find((s) => s.name === "In Review")?.handler)
    .toBe("");

  // A handler without a skill is not sent; the skill completes the line.
  await page.getByLabel("Handler of In Review").selectOption(agent);
  await expect(page.getByLabel("Skill of In Review").locator("option:checked")).toHaveText("Choose a skill");
  await page.getByLabel("Skill of In Review").selectOption({ label: "Review" });
  await expect
    .poll(async () => (await states(project.id)).find((s) => s.name === "In Review")?.handler)
    .toBe("agent");

  // The owner takes a state, and keeps the skill.
  await page.getByLabel("Handler of In Review").selectOption("owner");
  await expect
    .poll(async () => (await states(project.id)).find((s) => s.name === "In Review")?.handler)
    .toBe("owner");

  // Next and back.
  await page.getByLabel("Next state of In Review").selectOption({ label: "Merging" });
  await page.getByLabel("Back state of In Review").selectOption("");
  await expect
    .poll(async () => {
      const list = await states(project.id);
      const line = list.find((s) => s.name === "In Review");
      return [list.find((s) => s.id === line?.nextStateId)?.name, line?.backStateId];
    })
    .toEqual(["Merging", null]);
  await page.reload();
  await expect(page.getByLabel("Handler of In Review")).toHaveValue("owner");
  await expect(page.getByLabel("Next state of In Review").locator("option:checked")).toHaveText("Merging");
  await expect(page.getByLabel("Back state of In Review")).toHaveValue("");

  // Owner settings.
  const mayMerge = page.getByLabel(/The owner can approve and move a task by itself/);
  await expect(mayMerge).toBeChecked();
  // The change is applied a moment after the click, so `uncheck` is too strict here.
  await mayMerge.click();
  await expect(mayMerge).not.toBeChecked();
  await expect.poll(async () => (await projectOf(project.id)).ownerMayMerge).toBe(false);
  await page.getByLabel("Owner", { exact: true }).selectOption("");
  await expect(page.getByText("Choose an owner")).toBeVisible();
  await expect.poll(async () => (await projectOf(project.id)).ownerAgentId).toBeNull();
  await page.getByLabel("Owner", { exact: true }).selectOption(readWorld().agentId);
  await expect(page.getByText("Choose an owner")).toHaveCount(0);

  // States: add, rename, remove.
  await page.getByRole("button", { name: "Add state" }).click();
  await page.getByLabel("Name of the new state").fill("QA");
  await page.getByRole("button", { name: "Add", exact: true }).click();
  await expect(page.getByLabel("Handler of QA")).toHaveValue("");
  await page.getByRole("button", { name: "Edit the state QA" }).click();
  await page.getByRole("button", { name: "Rename" }).click();
  await page.getByLabel("New name of QA").fill("QA check");
  await page.getByLabel("New name of QA").press("Enter");
  await expect(page.getByLabel("Handler of QA check")).toBeVisible();
  await page.getByRole("button", { name: "Edit the state QA check" }).click();
  await page.getByRole("button", { name: "Remove" }).click();
  await expect(page.getByLabel("Handler of QA check")).toHaveCount(0);
});

test("a skill is created, edited and deleted; a built-in skill is not deleted", async ({ page }) => {
  // Skills are a section of Settings; the old page opens it.
  await page.goto("/skills");
  await expect(page).toHaveURL(/\/settings\?tab=skills$/);
  await expect(page.getByRole("button", { name: /Implement.*built-in/ })).toBeVisible();

  await page.getByRole("button", { name: "New skill" }).click();
  await page.getByPlaceholder("Implement").fill("Security review");
  await page.getByPlaceholder("What an agent does with this skill").fill("Looks for unsafe input handling");
  await page.getByLabel("Instructions").fill("# Security review\n\nRead the diff. Report each unsafe input.");
  await page.getByRole("button", { name: "Create skill" }).click();
  await expect(modal(page)).toHaveCount(0);
  const row = page.getByRole("button", { name: /Security review/ });
  await expect(row).toBeVisible();
  await expect(row).not.toContainText("built-in");

  // The same name again is refused, and the page says why.
  await page.getByRole("button", { name: "New skill" }).click();
  await page.getByPlaceholder("Implement").fill("Security review");
  await page.getByRole("button", { name: "Create skill" }).click();
  await expect(modal(page).getByText(/exist/i)).toBeVisible();
  await page.getByRole("button", { name: "Cancel", exact: true }).click();

  await row.click();
  await expect(page.getByLabel("Instructions")).toHaveValue(/Report each unsafe input/);
  await page.getByPlaceholder("What an agent does with this skill").fill("Finds unsafe input handling");
  await page.getByRole("button", { name: "Save changes" }).click();
  await expect(modal(page)).toHaveCount(0);
  await expect(page.getByText("Finds unsafe input handling")).toBeVisible();

  // A state can use the new skill.
  await openWorkflow(page, "Engineering");
  await expect(page.getByLabel("Skill of Todo").getByRole("option", { name: "Security review" })).toHaveCount(1);
  // The skill of the owner is not a skill for a state.
  await expect(page.getByLabel("Skill of Todo").getByRole("option", { name: "Owner" })).toHaveCount(0);
  await page.getByRole("link", { name: "Edit skills" }).click();

  await page.getByRole("button", { name: /Security review/ }).click();
  await page.getByRole("button", { name: "Delete" }).click();
  await expect(page.getByRole("button", { name: /Security review/ })).toHaveCount(0);

  await page.getByRole("button", { name: /Implement.*built-in/ }).click();
  await expect(modal(page).getByRole("button", { name: "Save changes" })).toBeVisible();
  await expect(modal(page).getByRole("button", { name: "Delete" })).toHaveCount(0);
});

test("agents are created, limited, given variables and archived", async ({ page }) => {
  await page.goto("/agents");
  await page.getByRole("button", { name: "New agent" }).click();
  await page.getByPlaceholder("Reviewer").fill("Reviewer");
  await page.getByPlaceholder("What this agent is for").fill("Reviews diffs against the spec");
  await page.getByRole("button", { name: "Create agent" }).click();
  await expect(page.getByRole("button", { name: /Reviewer/ })).toBeVisible();

  await page.getByRole("button", { name: /Reviewer/ }).click();
  await page.getByRole("spinbutton").fill("3");
  await page.getByRole("button", { name: "Save changes" }).click();
  await expect(page.getByText("3 at a time")).toBeVisible();

  await page.getByRole("button", { name: /Reviewer/ }).click();
  await page.getByRole("tab", { name: "environment" }).click();
  await page.getByRole("button", { name: "Add variable" }).click();
  await page.getByLabel("Variable name").fill("GH_TOKEN");
  await page.getByLabel("Value of GH_TOKEN").fill("secret-value");
  await page.getByRole("button", { name: "Save variables" }).click();
  await expect(page.getByText("Saved.")).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(page.getByText("1 variable")).toBeVisible();
  // The value never reaches the page outside its editor.
  await expect(page.getByText("secret-value")).toHaveCount(0);

  await page.getByRole("button", { name: /Reviewer/ }).click();
  await page.getByRole("button", { name: "Archive" }).click();
  await expect(page.getByRole("button", { name: /Show archived agents \(1\)/ })).toBeVisible();
});

interface StateLine {
  id: string;
  name: string;
  handler: string;
  nextStateId: string | null;
  backStateId: string | null;
}

function states(projectId: string): Promise<StateLine[]> {
  return call<StateLine[]>("GET", `/projects/${projectId}/states`);
}

function projectOf(projectId: string): Promise<{ ownerAgentId: string | null; ownerMayMerge: boolean }> {
  return call("GET", `/projects/${projectId}`);
}
