import { execFileSync } from "node:child_process";
import { join } from "node:path";
import { expect, test, type Page } from "@playwright/test";
import { createProject, openBoard, openRoom, openWorkflow, room, showNav, type Task } from "./helpers";
import { addMember, call, callAs, readWorld } from "./world";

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
  // The composer clears at once; the message is on the server once it leaves the outbox.
  await expect(page.getByRole("list", { name: "Unsent messages" })).toHaveCount(0);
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
  await expect(page.getByRole("region", { name: "Decision" }).getByText(/asks you$/)).toBeVisible();
  await expect(channel.getByText("What comes first this week?")).toBeVisible();
  await page.screenshot({ path: testInfo.outputPath("channel.png"), animations: "disabled" });
  await page.getByRole("region", { name: "Decision" }).getByRole("button", { name: /^Features first/ }).click();
  await expect(channel.getByText("Features first, then.")).toBeVisible();
  await expect(page.getByRole("region", { name: "Decision" }).getByText("Selected", { exact: true })).toBeVisible();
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
  const header = page.getByRole("region", { name: "Bot", exact: true }).locator("header");
  await expect(header.getByText("error", { exact: true })).toBeVisible();
  await header.screenshot({ path: testInfo.outputPath("channel-error.png") });
  await shot("error");
});

test("a turn of the bot streams into a loading bubble that the reply replaces", async ({ page }, testInfo) => {
  const project = await createProject("Bot Stream", "BOTSR");
  const channel = page.getByRole("log", { name: "Channel" });
  await openChannel(page, "Bot Stream");

  await write(page, "Work in steps");
  const bubble = channel.getByRole("status", { name: /is working/ });
  await expect(bubble).toBeVisible();

  // The scripted agent prints only at its end, so the test sends the output
  // of the turn as the daemon does. The seqs stay clear of those of the
  // daemon.
  let jobId = "";
  await expect
    .poll(async () => (jobId = (await call<{ jobId?: string }>("GET", `/projects/${project.id}/bot`)).jobId ?? ""))
    .not.toBe("");
  await call("POST", `/daemon/tasks/${jobId}/messages`, {
    messages: [
      { seq: 1001, type: "text", content: "Let me read the task list." },
      {
        seq: 1002,
        type: "tool_use",
        tool: "Bash",
        input: { command: "cotask task list", description: "Reading the task list" },
      },
    ],
  });
  await expect(bubble.getByText("Let me read the task list.")).toBeVisible();
  await expect(bubble.getByText("Bash: Reading the task list")).toBeVisible();
  await bubble.screenshot({ path: testInfo.outputPath("bot-bubble.png"), animations: "disabled" });

  // The reply replaces the bubble.
  await expect(channel.getByText("Two tasks are open.")).toBeVisible();
  await expect(bubble).toHaveCount(0);
  await expect(channel.getByText("Let me read the task list.")).toHaveCount(0);
  await channel.screenshot({ path: testInfo.outputPath("bot-reply.png"), animations: "disabled" });

  // A reload shows only the reply.
  await page.reload();
  await expect(channel.getByText("Two tasks are open.")).toBeVisible();
  await expect(channel.getByText("Let me read the task list.")).toHaveCount(0);
  await expect(channel.getByText("Bash: Reading the task list")).toHaveCount(0);
});

test("a person stops a running bot and keeps its partial output", async ({ page }, testInfo) => {
  const project = await createProject("Bot Stop", "BOTSTP");
  await openChannel(page, "Bot Stop");
  await write(page, "Work in steps");
  const channel = page.getByRole("log", { name: "Channel" });
  const stop = page.getByRole("button", { name: "Stop turn", exact: true });
  const bubble = channel.getByRole("status", { name: /is working/ });
  await expect(bubble).toBeVisible();
  const { jobId } = await call<{ jobId: string }>("GET", `/projects/${project.id}/bot`);
  await call("POST", `/daemon/tasks/${jobId}/messages`, {
    messages: [{ seq: 1001, type: "text", content: "I checked the task list." }],
  });
  await expect(bubble.getByText("I checked the task list.")).toBeVisible();
  await expect(stop).toBeVisible();
  await page.screenshot({ path: testInfo.outputPath("bot-stop-control.png") });
  await stop.click();
  await expect(bubble).toHaveCount(0);
  await expect(channel.getByText("Stopped", { exact: true })).toBeVisible();
  await expect(channel.getByText("I checked the task list.")).toBeVisible();
  await page.reload();
  await expect(channel.getByText("Stopped", { exact: true })).toBeVisible();
  await expect(channel.getByText("I checked the task list.")).toBeVisible();
  await page.screenshot({ path: testInfo.outputPath("bot-stopped.png") });
});

test("a person sends a follow-up while the bot works", async ({ page }, testInfo) => {
  await createProject("Bot Follow Up", "BOTFUP");
  await openChannel(page, "Bot Follow Up");
  await write(page, "Work in steps");
  const stop = page.getByRole("button", { name: "Stop turn", exact: true });
  const send = page.getByRole("button", { name: "Send", exact: true });
  const box = page.getByRole("textbox", { name: "Message the bot" });
  await expect(stop).toBeVisible();
  await page.screenshot({ path: testInfo.outputPath("running-empty.png") });
  await box.fill("Features first");
  await expect(send).toBeVisible({ timeout: 1000 });
  await page.screenshot({ path: testInfo.outputPath("running-draft.png") });
  await send.click();
  await expect(page.getByRole("log").getByText("Features first", { exact: true })).toBeVisible();
  await expect(stop).toBeVisible();
  await page.screenshot({ path: testInfo.outputPath("running-follow-up.png") });
  await expect(page.getByRole("log").getByText("Two tasks are open.", { exact: true })).toBeVisible();
  await expect(page.getByRole("log").getByText("Features first, then.", { exact: true })).toBeVisible();
});

test("the open channel tracks cancellation, heartbeat expiry and member removal", async ({ page }, testInfo) => {
  test.setTimeout(90_000);
  const team = await call<{ id: string; slug: string }>("POST", "/teams", { name: "Recovery team", slug: "bot-recovery" });
  const project = await call<{ id: string }>("POST", "/projects", { name: "Bot Recovery", key: "BOTREC" }, team.id);
  const member = await addMember("Lee", "lee-bot@example.com", team.id);
  const registration = await callAs<{ runtimes: { id: string }[] }>(member, "POST", "/daemon/register", {
    daemonId: "recovery-machine", deviceName: "Recovery", cliVersion: "1.0",
    runtimes: [{ provider: "claude", version: "1.0", name: "Recovery" }],
  });
  const runtimeId = registration.runtimes[0].id;
  const agent = await callAs<{ id: string }>(member, "POST", "/agents", { name: "Recovery bot", runtimeId });
  await callAs(member, "PATCH", `/agents/${agent.id}`, { visibility: "team" });
  await call("PATCH", `/projects/${project.id}`, { botAgentId: agent.id }, team.id);
  await page.goto(`/t/${team.slug}/projects/${project.id}`);
  const projectButton = page.getByRole("complementary", { name: "Navigation" }).getByRole("button", { name: /Bot Recovery/ }).first();
  const dot = projectButton.locator("[data-bot-status]");
  const header = page.getByRole("region", { name: "Bot", exact: true }).locator("header");
  const claim = async (message: string) => {
    await write(page, message);
    // The box clears when the outbox takes the message, before the POST that
    // queues the bot job has committed, so claim until the job is there.
    await expect.poll(async () => {
      const { task } = await callAs<{ task: { id: string } | null }>(member, "POST", `/daemon/runtimes/${runtimeId}/tasks/claim`);
      return task?.id;
    }).toBeTruthy();
    await expect(dot).toHaveAttribute("data-bot-status", "working");
  };
  await claim("Start the first turn");
  await call("POST", `/agents/${agent.id}/cancel-jobs`, undefined, team.id);
  await expect(dot).toHaveAttribute("data-bot-status", "idle");
  await expect(header.getByText("idle", { exact: true })).toBeVisible();
  await header.screenshot({ path: testInfo.outputPath("channel-cancelled.png") });

  await claim("Start the second turn");
  execFileSync("sqlite3", [join(readWorld().dir, "cotask.db"),
    "UPDATE runtimes SET last_seen_at = '2000-01-01T00:00:00Z' WHERE daemon_id = 'recovery-machine'"]);
  await expect(dot).toHaveAttribute("data-bot-status", "error", { timeout: 40_000 });
  await expect(header.getByText("error", { exact: true })).toBeVisible();
  await header.screenshot({ path: testInfo.outputPath("channel-heartbeat-expired.png") });

  await callAs(member, "POST", "/daemon/heartbeat", { runtimeIds: [runtimeId] });
  await claim("Start the third turn");
  await call("DELETE", `/teams/${team.id}/members/${member.id}`, undefined, team.id);
  await expect(dot).toHaveCount(0);
  await expect(header.getByText("No bot")).toBeVisible();
  await header.screenshot({ path: testInfo.outputPath("channel-member-removed.png") });
  await call("DELETE", `/teams/${team.id}`, undefined, team.id);
});

test("Edit issue saves a clarified channel draft in its original project", async ({ page }, testInfo) => {
  const project = await createProject("Draft intake", "DRFT");
  await call("POST", `/projects/${project.id}/states`, { name: "Draft", category: "backlog" });
  await openChannel(page, project.name);
  await write(page, "Export fails on empty boards.");
  const channel = page.getByRole("log", { name: "Channel" });
  await expect(channel.getByText(/Handed off the export problem/)).toBeVisible();
  const owner = channel.getByRole("article", { name: "Owner · DRFT-1" });
  await expect(owner).toContainText("Ready for approval.");
  await expect(owner).toContainText("DRFT-1");
  await channel.screenshot({ path: testInfo.outputPath("Owner-Result.png"), animations: "disabled" });
  const tasks = () => call<Task[]>("GET", `/tasks?projectId=${project.id}`);
  await expect.poll(async () => (await tasks()).map((t) => t.state)).toEqual(["Backlog"]);
  await openBoard(page, project.name);
  await openRoom(page, "Fix export");
  const panel = room(page);
  await panel.getByRole("button", { name: "Edit issue", exact: true }).click();
  const title = "Export headers for empty boards";
  await page.getByPlaceholder("Issue title").fill(title);
  await page.getByRole("button", { name: "Save changes" }).click();
  await expect(panel.getByRole("heading", { level: 2 })).toHaveText(title);
  await expect.poll(async () => (await tasks()).map((t) => [t.title, t.state])).toEqual([[title, "Backlog"]]);
  await page.screenshot({ path: testInfo.outputPath("Draft-Edited.png"), animations: "disabled" });
});

test("an unsent channel message stays across a reload and a retry sends it once", async ({ page }) => {
  await createProject("Bot Outbox", "BOTO");
  await openChannel(page, "Bot Outbox");
  const channel = page.getByRole("log", { name: "Channel" });
  const unsent = channel.getByRole("list", { name: "Unsent messages" });

  // The connection drops while the message is on its way: the server may have it.
  const drop = (route: import("@playwright/test").Route) =>
    route.request().method() === "POST" ? route.abort("connectionreset") : route.continue();
  await page.route("**/channel/messages/*", drop);
  const box = page.getByRole("textbox", { name: "Message the bot" });
  await box.fill("Plan the outbox");
  await box.press("Enter");
  await expect(box).toHaveValue("");
  await expect(unsent.getByText("Plan the outbox")).toBeVisible();
  await expect(unsent.getByText("May not have been sent")).toBeVisible();

  // The message is kept on the device.
  await page.reload();
  await expect(unsent.getByText("Plan the outbox")).toBeVisible();

  // Retry reads the receipt, finds no message, and sends it with the same id.
  await page.unroute("**/channel/messages/*", drop);
  await unsent.getByRole("button", { name: "Retry" }).click();
  await expect(unsent).toHaveCount(0);
  await expect(channel.getByText("Plan the outbox")).toHaveCount(1);
});

test("bot charter, durable memory, activity log, structured multi-select asks, topic chats, and suggestions", async ({
  page,
}) => {
  const project = await createProject("Bot Alignment", "BOTA");
  const channel = page.getByRole("log", { name: "Channel" });
  await openChannel(page, "Bot Alignment");

  // (a) Charter & Durable Memory: edit charter, add & forget a fact, verify Activity log hides quiet turns.
  await write(page, "Just an unrecognized ping");
  await expect
    .poll(async () => (await call<{ type: string }[]>("GET", `/projects/${project.id}/channel`)).some((e) => e.type === "quiet"))
    .toBe(true);
  await expect(channel.getByText(/had nothing to do/)).toHaveCount(0);
  await page.getByRole("button", { name: "Toggle activity log" }).click();
  await expect(channel.getByText(/had nothing to do/).first()).toBeVisible();
  await page.getByRole("button", { name: "Toggle activity log" }).click();
  await expect(channel.getByText(/had nothing to do/)).toHaveCount(0);

  await page.getByRole("button", { name: "Bot charter and memory" }).click();
  const dialog = page.getByRole("dialog");
  await expect(dialog).toBeVisible();
  await dialog.getByRole("tab", { name: "Memory" }).click();
  await dialog.getByLabel("New memory fact").fill("Deploy window is Tuesday 10:00 UTC");
  await dialog.getByRole("button", { name: "Remember" }).click();
  await expect(dialog.getByText("Deploy window is Tuesday 10:00 UTC")).toBeVisible();
  await dialog.getByRole("button", { name: /Forget fact/ }).first().click();
  await expect(dialog.getByText("Deploy window is Tuesday 10:00 UTC")).toHaveCount(0);
  await page.keyboard.press("Escape");
  await expect(dialog).toHaveCount(0);

  // (b) Multi-question + multi-select structured Needs you ask & answer.
  await write(page, "Plan multi");
  const decision = page.getByRole("region", { name: "Structured decision" });
  await expect(decision).toBeVisible();
  await expect(decision.getByText("Release target?")).toBeVisible();
  await expect(decision.getByText("Checks to run?")).toBeVisible();
  await decision.getByRole("button", { name: /^Web/ }).click();
  await decision.getByRole("button", { name: /^Unit/ }).click();
  await decision.getByRole("button", { name: /^E2E/ }).click();
  await decision.getByRole("button", { name: "Submit answers" }).click();
  await expect(channel.getByText("Confirmed release plan.")).toBeVisible();

  // (c) Topic chat creation, close/reopen, and Fresh session divider.
  await page.getByRole("button", { name: "New topic" }).click();
  await page.getByLabel("New topic title").fill("Release QA");
  await page.getByRole("button", { name: "Create", exact: true }).click();
  await expect(page.getByRole("button", { name: "Release QA", exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Fresh session" }).click();
  await expect(channel.getByText("Fresh session")).toBeVisible();
  await page.getByRole("button", { name: "Close topic Release QA" }).click();
  await expect(page.getByRole("button", { name: /Archived \(1\)/ })).toBeVisible();
  await page.getByRole("button", { name: /Archived \(1\)/ }).click();
  await page.getByRole("button", { name: /Release QA · Reopen/ }).click();
  await expect(page.getByRole("button", { name: "Release QA", exact: true })).toBeVisible();

  // (d) Proactive Suggestion tray: accept a suggestion into a tracked issue.
  await call("POST", `/projects/${project.id}/bot/suggestions`, {
    dedupeKey: "e2e-suggestion-1",
    title: "Add smoke test for billing webhook",
    rationale: "Billing webhook lacks automated retry coverage.",
    proposedTask: {
      title: "Add smoke test for billing webhook",
      doneMeans: "Webhook retry unit test passes",
    },
  });
  const tray = page.getByRole("region", { name: "Suggestions" });
  await expect(tray).toBeVisible();
  await expect(tray.getByText("Add smoke test for billing webhook")).toBeVisible();
  await tray.getByRole("button", { name: "Create issue" }).click();
  await expect(tray).toHaveCount(0);
  await expect
    .poll(async () =>
      (await call<{ title: string }[]>("GET", `/tasks?projectId=${project.id}`)).map((t) => t.title),
    )
    .toContain("Add smoke test for billing webhook");
});

test("channel composer isolates draft text and staged attachments across Home and topic chats", async ({ page }) => {
  await createProject("Bot Draft Scope", "BOTDS");
  await openChannel(page, "Bot Draft Scope");
  const channel = page.getByRole("log", { name: "Channel" });
  const box = page.getByRole("textbox", { name: "Message the bot" });
  const fileInput = page.locator('input[type="file"][aria-label="Files to attach"]');

  // Stage unsent draft text + file attachment in Home Channel.
  await box.fill("Home draft text that stays in Home");
  await fileInput.setInputFiles({
    name: "home-notes.txt",
    mimeType: "text/plain",
    buffer: Buffer.from("home attachment contents"),
  });
  await expect(page.getByRole("list", { name: "Files to send" }).getByText("home-notes.txt")).toBeVisible();

  // Create and switch to a topic chat -> composer MUST be clean (empty text, zero staged files).
  await page.getByRole("button", { name: "New topic" }).click();
  await page.getByLabel("New topic title").fill("Side Thread");
  await page.getByRole("button", { name: "Create", exact: true }).click();
  await expect(page.getByRole("button", { name: "Side Thread", exact: true })).toBeVisible();
  await expect(box).toHaveValue("");
  await expect(page.getByRole("list", { name: "Files to send" })).toHaveCount(0);

  // Send a message inside the topic chat without leaking the Home draft or file.
  await write(page, "Topic only ping");
  await expect(channel.getByText("Topic only ping", { exact: true })).toBeVisible();
  await expect(channel.getByText("home-notes.txt")).toHaveCount(0);

  // Switch back to Home Channel -> staged Home draft text & file attachment are preserved!
  await page.getByRole("button", { name: "Home", exact: true }).click();
  await expect(box).toHaveValue("Home draft text that stays in Home");
  await expect(page.getByRole("list", { name: "Files to send" }).getByText("home-notes.txt")).toBeVisible();
});
