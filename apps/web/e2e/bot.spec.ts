import { expect, test, type Page } from "@playwright/test";
import { createProject, openWorkflow, showNav } from "./helpers";
import { call, readWorld } from "./world";

/** Opens the channel of a project: a project of the navigation opens it. */
async function openChannel(page: Page, project: string): Promise<void> {
  await page.goto("/");
  await showNav(page);
  await page
    .getByRole("complementary", { name: "Navigation" })
    .getByRole("button", { name: new RegExp(project) })
    .first()
    .click();
  await expect(page.getByRole("heading", { name: project, exact: true })).toBeVisible();
}

async function write(page: Page, text: string): Promise<void> {
  const box = page.getByRole("textbox", { name: "Message the bot" });
  await box.fill(text);
  await box.press("Enter");
  await expect(box).toHaveValue("");
}

test("the bot of a project creates an issue, proposes a change and asks with options", async ({ page }, testInfo) => {
  const project = await createProject("Bot Channel", "BOTC");
  const channel = page.getByRole("log", { name: "Channel" });
  await openChannel(page, "Bot Channel");
  // The table made its agent the bot.
  await expect(page.getByText(readWorld().agentName).first()).toBeVisible();

  // An issue.
  await write(page, "Create an issue: Write the release notes");
  await expect(channel.getByText("Write the release notes", { exact: false }).first()).toBeVisible();
  await expect(channel.getByText('I created the issue "Write the release notes" in Backlog.')).toBeVisible();
  const tasks = await call<{ title: string; state: string }[]>("GET", `/tasks?projectId=${project.id}`);
  expect(tasks.map((t) => `${t.title} / ${t.state}`)).toContain("Write the release notes / Backlog");

  // A change of the settings is a proposal that the person applies.
  await write(page, "Ask before a merge");
  const proposal = channel.getByRole("listitem").filter({ hasText: /proposes a change/ });
  await expect(proposal.getByRole("button", { name: "Apply" })).toBeVisible();
  await expect(
    (await call<{ id: string; ownerMayMerge: boolean }[]>("GET", "/projects")).find((p) => p.id === project.id)
      ?.ownerMayMerge,
  ).toBe(true);
  await proposal.getByRole("button", { name: "Apply" }).click();
  await expect(channel.getByText(/Applied by/)).toBeVisible();
  await expect
    .poll(async () =>
      (await call<{ id: string; ownerMayMerge: boolean }[]>("GET", "/projects")).find((p) => p.id === project.id)
        ?.ownerMayMerge,
    )
    .toBe(false);

  // A question with options: the recommended one is the primary button.
  await write(page, "Plan the week");
  await expect(page.getByText("The bot asks you")).toBeVisible();
  await expect(channel.getByText("What comes first this week?")).toBeVisible();
  await page.screenshot({ path: testInfo.outputPath("channel.png"), animations: "disabled" });
  await page.getByRole("button", { name: "Features first" }).click();
  await expect(channel.getByText("Features first, then.")).toBeVisible();
  await expect(page.getByText("The bot asks you")).toHaveCount(0);
});

test("a person sends a file to the bot, which reads it", async ({ page }, testInfo) => {
  await createProject("Bot Files", "BOTF");
  const channel = page.getByRole("log", { name: "Channel" });
  await openChannel(page, "Bot Files");

  await page.getByLabel("Files to attach").setInputFiles({
    name: "notes.txt",
    mimeType: "text/plain",
    buffer: Buffer.from("Ship on Friday\nsecond line\n"),
  });
  const pending = page.getByRole("list", { name: "Files to send" });
  await expect(pending.getByText("notes.txt")).toBeVisible();
  const box = page.getByRole("textbox", { name: "Message the bot" });
  await box.fill("Read the file");
  await page.screenshot({ path: testInfo.outputPath("composer-files.png"), animations: "disabled" });
  await box.press("Enter");
  await expect(pending).toHaveCount(0);

  // The message shows its file, and the bot answers from its content.
  await expect(channel.getByRole("link", { name: /notes\.txt/ })).toBeVisible();
  await expect(channel.getByText("I read notes.txt: Ship on Friday")).toBeVisible();
  await page.screenshot({ path: testInfo.outputPath("channel-files.png"), animations: "disabled" });
});

test("the workflow page sets and removes the bot of a project", async ({ page }) => {
  const project = await createProject("Bot Setting", "BOTS");
  await openWorkflow(page, "Bot Setting");
  const select = page.getByRole("combobox", { name: "Bot" });
  await expect(select).toHaveValue(readWorld().agentId);

  await select.selectOption("");
  await expect
    .poll(async () => (await call<{ botAgentId: string | null }>("GET", `/projects/${project.id}`)).botAgentId)
    .toBeNull();

  await page.getByRole("link", { name: "Open channel" }).click();
  await expect(page.getByText("This project has no bot.")).toBeVisible();
});

test("the navigation shows the status of the bot of a project without a reload", async ({ page }, testInfo) => {
  await createProject("Bot Status", "BOTST");
  await openChannel(page, "Bot Status");
  const row = page
    .getByRole("complementary", { name: "Navigation" })
    .getByRole("button", { name: /Bot Status/ })
    .first();
  const dot = row.locator("[data-bot-status]");
  const shot = (name: string) => row.screenshot({ path: testInfo.outputPath(`bot-status-${name}.png`) });

  await expect(dot).toHaveAttribute("data-bot-status", "idle");
  await expect(row).toHaveAccessibleName(/Bot: Idle/);
  await shot("idle");

  // The page is not loaded again between the steps: the stream moves the dot.
  await write(page, "Think slowly");
  await expect(dot).toHaveAttribute("data-bot-status", "working");
  await expect(row).toHaveAccessibleName(/Bot: Working/);
  await shot("working");
  await expect(page.getByRole("log", { name: "Channel" }).getByText("Done thinking.")).toBeVisible();
  await expect(dot).toHaveAttribute("data-bot-status", "idle");

  await write(page, "Plan the week");
  await expect(dot).toHaveAttribute("data-bot-status", "needs_input");
  await expect(row).toHaveAccessibleName(/Bot: Waiting for a person/);
  await shot("needs-input");

  await write(page, "Fail now");
  await expect(dot).toHaveAttribute("data-bot-status", "error", { timeout: 40_000 });
  await expect(row).toHaveAccessibleName(/Bot: Error/);
  await shot("error");
});
