import { expect, test } from "@playwright/test";

test.describe.configure({ mode: "serial" });

test("a new project gets its workflow, agents and repository in one step", async ({ page }) => {
  await page.goto("/");
  await expect(page.getByRole("button", { name: /Engineering/ }).first()).toBeVisible();
  await page.getByRole("button", { name: "New project" }).click();
  await page.getByPlaceholder("Engineering").fill("Operations");
  await expect(page.getByLabel(/Let agents work on this project/)).toBeChecked();
  await page.getByRole("button", { name: "Create project" }).click();

  await page.getByRole("button", { name: /Operations/ }).first().click();
  await page.getByRole("link", { name: "Workflow" }).click();
  // Every necessary step is done, so the checklist is not shown.
  await expect(page.getByText("Before agents can work on this project")).toHaveCount(0);
  for (const slug of ["draft", "implement", "review-loop", "merge", "teardown"]) {
    await expect(page.getByRole("button", { name: new RegExp(`^${slug}\\b`) }).first()).toBeVisible();
  }
  await expect(page.getByText("Waits for you", { exact: true })).toBeVisible();
});

test("states are added and protected, and a prompt change makes a new version", async ({ page }) => {
  await page.goto("/");
  await page.getByRole("button", { name: /Operations/ }).first().click();
  await page.getByRole("link", { name: "Workflow" }).click();

  // Add a state.
  await page.getByRole("button", { name: "Add state" }).click();
  await page.getByLabel("Name of the new state").fill("QA");
  await page.getByRole("button", { name: "Add", exact: true }).click();
  await expect(page.getByText("QA", { exact: true })).toBeVisible();

  // A state that a workflow names cannot lose its name.
  await page.getByRole("button", { name: "Edit the state In Review" }).click();
  await page.getByRole("button", { name: "Remove" }).click();
  await expect(page.getByText(/uses the state/)).toBeVisible();

  // Edit a prompt of the implement workflow.
  await page.getByRole("button", { name: /^implement\b/ }).first().click();
  await expect(page.getByText("v1", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: /resume\.md/ }).click();
  const prompt = page.getByLabel("Prompt prompts/resume.md");
  await prompt.fill((await prompt.inputValue()) + "\nKeep the handoff short.");
  await page.getByRole("button", { name: "Save as version 2" }).click();
  await expect(page.getByText("v2", { exact: true })).toBeVisible();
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
