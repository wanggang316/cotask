import { execFileSync } from "node:child_process";
import { mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { expect, test, type Locator, type Page } from "@playwright/test";
import {
  PIXEL_PNG,
  createProject,
  createTask,
  engineering,
  openBoard,
  openProjectIssues,
  openProjectWorkflow,
  openRoom,
  room,
  say,
  waitForTask,
  type Task,
} from "./helpers";
import { API_URL, call, claimInstallation, githubEvent, installState, readWorld } from "./world";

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
    await room(page).getByRole("button", { name: "Close issue" }).click();
  }
});

test("an issue in Todo reaches Done with no decision of the person", async ({ page }) => {
  const title = "Export the board as CSV";
  const task = await createTask(title, "Todo");
  await waitForTask(task.id, "Done", "done");

  await openBoard(page);
  await openRoom(page, title);
  const panel = room(page);
  const agent = readWorld().agentName;

  // The owner and the handler, each with what it does.
  await expect(panel.getByTitle(`Owner: ${agent}`)).toBeVisible();
  await expect(panel.getByTitle(`Implement, Review, Land: ${agent}`)).toBeVisible();

  // The deliveries of the handler have the name of its work, not a role key.
  await expect(panel.getByText(/agent_/)).toHaveCount(0);
  await expect(panel.getByRole("article").filter({ hasText: "Pushed" })).toContainText("Implement, Review, Land");

  // The owner accepted the work by itself, and the timeline says who moved the issue.
  await expect(panel.getByText(/Approved: the review is clean/)).toBeVisible();
  await expect(panel.getByText(/The owner moved the issue from Reviewed/)).toBeVisible();
  await expect(panel.getByText("Done", { exact: true }).first()).toBeVisible();
  // Nothing waits for the person.
  await expect(panel.getByRole("region", { name: "Decision" })).toHaveCount(0);

  // The same click that opened the room closes it.
  await page.getByText(title, { exact: true }).first().click();
  await expect(room(page)).toHaveCount(0);
});

test("a review sends the issue back once, and the timeline says so", async ({ page }) => {
  const title = "Export with a fix [review-once]";
  const task = await createTask(title, "Todo");
  await waitForTask(task.id, "Done", "done");

  await openBoard(page);
  await openRoom(page, title);
  await expect(room(page).getByText("Sent back", { exact: true })).toBeVisible();
  await expect(room(page).getByText(/from In Review/).first()).toBeVisible();
});

test("the person makes the request clear with the owner, and the owner starts the work", async ({ page }) => {
  await openBoard(page);

  // A new issue starts in Backlog, and the form says what happens there.
  await page.getByRole("button", { name: "New issue" }).click();
  await page.getByPlaceholder("Issue title").fill("Export the list as CSV");
  await expect(page.getByText("The owner answers when you comment on the issue.")).toBeVisible();
  await page.getByRole("button", { name: "Create issue" }).click();

  await openRoom(page, "Export the list as CSV");
  const panel = room(page);
  await expect(panel.getByText("The owner reads your comment.")).toBeVisible();
  // Nothing runs and nothing waits before the person writes.
  await expect(panel.getByRole("region", { name: "Decision" })).toHaveCount(0);

  await say(page, "I need the filtered list as a CSV file.");
  const decision = panel.getByRole("region", { name: "Decision" });
  await expect(decision.getByText("The owner asks you")).toBeVisible();
  await expect(decision.getByText("All matching issues, or only the loaded page?")).toBeVisible();
  await expect(decision.getByRole("button", { name: "Move to Todo" })).toBeVisible();
  // The question is a message of the owner in the timeline too.
  await expect(panel.getByText("asks you", { exact: true })).toBeVisible();
  await expect(panel.getByText("Needs input").first()).toBeVisible();

  await say(page, "All matching issues. Start the work.");
  await expect(panel.getByText("The spec is saved and the work started.")).toBeVisible();
  await expect(decision).toHaveCount(0);
  await expect(panel.getByText(/The owner moved the issue from Backlog/)).toBeVisible();
  await expect(panel.getByText(/Approved: the review is clean/)).toBeVisible({ timeout: 45_000 });
  await expect(panel.getByText("Pushed", { exact: false }).first()).toBeVisible({ timeout: 45_000 });
});

test("the owner escalates a blocked agent; the person answers and starts the run again", async ({ page }) => {
  const title = "Choose the format [blocked]";
  const task = await createTask(title, "Todo");
  await waitForTask(task.id, "In Progress", "needs_input");

  await openBoard(page);
  await openRoom(page, title);
  const panel = room(page);
  await expect(panel.getByText("The owner needs your decision")).toBeVisible();
  await expect(panel.getByText(/I cannot decide this for you/).first()).toBeVisible();
  await expect(panel.getByText("needs you", { exact: true })).toBeVisible();
  await expect(panel.getByText("CSV or JSON?").first()).toBeVisible();

  await say(page, "Use CSV.");
  await expect(panel.getByText("Use CSV.", { exact: true })).toBeVisible();
  await panel.getByRole("button", { name: "Run again" }).click();
  await waitForTask(task.id, "Done", "done");
  await expect(panel.getByRole("region", { name: "Decision" })).toHaveCount(0);
});

test("the owner answers a blocked agent by itself", async ({ page }) => {
  const title = "Choose the format alone [blocked] [owner-answers]";
  const task = await createTask(title, "Todo");
  await waitForTask(task.id, "Done", "done");

  await openBoard(page);
  await openRoom(page, title);
  await expect(room(page).getByText(/I answered CSV and started the work again/)).toBeVisible();
});

test("a project keeps the merge for the person: the owner asks, the person moves the issue", async ({ page }) => {
  const project = await createProject("Gatekeeping", "GATE");
  await call("PATCH", `/projects/${project.id}`, { ownerMayMerge: false });
  const title = "Export behind a gate";
  const task = await createTask(title, "Todo", project);
  await waitForTask(task.id, "Reviewed", "needs_input");

  await openBoard(page, "Gatekeeping");
  await openRoom(page, title);
  const panel = room(page);
  const decision = panel.getByRole("region", { name: "Decision" });
  await expect(decision.getByText("The owner needs your decision")).toBeVisible();
  await expect(decision.getByText("The work is ready. Please approve the merge.")).toBeVisible();
  await expect(decision.getByRole("button", { name: "Send back to In Progress" })).toBeVisible();

  await decision.getByRole("button", { name: "Move to Merging" }).click();
  await expect(panel.getByText(/You moved the issue from Reviewed/)).toBeVisible();
  await waitForTask(task.id, "Done", "done");
  await expect(decision).toHaveCount(0);
});

test("the owner splits an issue; the room lists the sub-task and links back to the parent", async ({ page }) => {
  const title = "Export in parts [split]";
  const parent = await createTask(title, "Backlog");
  await openBoard(page);
  await openRoom(page, title);
  const panel = room(page);

  await say(page, "Split this work.");
  await expect(panel.getByText("I made one sub-task for the work and started it.")).toBeVisible();
  // The list of sub-tasks is folded: it does not take the room from the timeline.
  const toggle = panel.getByRole("button", { name: /Sub-tasks/ });
  await expect(toggle).toHaveAttribute("aria-expanded", "false");
  const sub = panel.getByRole("button", { name: new RegExp(`Part of ${parent.identifier}`) });
  await expect(sub).toBeHidden();
  await toggle.click();
  await expect(toggle).toHaveAttribute("aria-expanded", "true");
  await expect(sub).toBeVisible();
  await expect(panel.getByText(/Sub-task [A-Z]+-\d+ created/)).toBeVisible();

  await waitForTask(parent.id, "Done", "done");
  await expect(panel.getByText(/Sub-task [A-Z]+-\d+ is Done/)).toBeVisible();
  await expect(sub).toContainText("Done");
  await expect(toggle).toContainText("1/1 done");

  // The sub-task has its own room, with a link to the parent.
  await sub.click();
  await expect(page.getByRole("complementary", { name: /^Issue / }).getByRole("heading", { level: 2 })).toHaveText(
    `Part of ${parent.identifier}`,
  );
  await room(page).getByRole("button", { name: `Sub-task of ${parent.identifier}` }).click();
  await expect(room(page).getByRole("heading", { level: 2 })).toHaveText(title);
});

test("the person stops a running turn from its detail and tries it again", async ({ page }) => {
  const title = "Takes long [slow]";
  const task = await createTask(title, "Todo");
  await waitForTask(task.id, "In Progress", "working");
  await openBoard(page);
  await openRoom(page, title);
  const panel = room(page);

  // A turn is one row; its detail has the output and the stop control.
  await panel.getByRole("button", { name: /Implement, Review, Land/ }).first().click();
  await panel.getByRole("button", { name: "Stop turn" }).click();
  await panel.getByRole("button", { name: "Activity", exact: true }).click();

  // The owner cannot decide, so the person gets the decision.
  await expect(panel.getByText("Needs your decision", { exact: true })).toBeVisible();
  await panel.getByRole("button", { name: "Try again" }).click();
  await waitForTask(task.id, "Done", "done");
});

test("a file is added in the composer, shown in the timeline and in Files, and deleted", async ({ page }) => {
  const title = "Issue with a screenshot";
  const task = await createTask(title, "Backlog");
  await openBoard(page);
  await openRoom(page, title);
  const panel = room(page);

  await panel.getByLabel("Files to attach").setInputFiles({
    name: "pixel.png",
    mimeType: "image/png",
    buffer: PIXEL_PNG,
  });
  await expect(panel.getByText("You added a file")).toBeVisible();
  const image = panel.getByRole("img", { name: "pixel.png" });
  await expect(image).toBeVisible();
  // The image is loaded from the server, not only named.
  await expect.poll(() => image.evaluate((el: HTMLImageElement) => el.naturalWidth)).toBe(1);

  // A click on the image enlarges it in the page; it does not open a new page.
  const pages = page.context().pages().length;
  await panel.getByRole("button", { name: "Enlarge pixel.png" }).click();
  const viewer = page.getByRole("dialog", { name: "pixel.png" });
  await expect(viewer.getByRole("img", { name: "pixel.png" })).toBeVisible();
  expect(page.context().pages()).toHaveLength(pages);
  await page.keyboard.press("Escape");
  await expect(viewer).toHaveCount(0);
  await panel.getByRole("button", { name: "Enlarge pixel.png" }).click();
  await viewer.getByRole("button", { name: "Close" }).click();
  await expect(viewer).toHaveCount(0);
  const files = panel.getByRole("region", { name: "Files" });
  await expect(files.getByRole("link", { name: /pixel\.png/ })).toHaveAttribute("target", "_blank");
  await expect(files).toContainText("B");

  // A second file that is not an image is a row with a download link.
  await panel.getByLabel("Files to attach").setInputFiles({
    name: "notes.txt",
    mimeType: "text/plain",
    buffer: Buffer.from("AC1: export.csv exists.\n"),
  });
  await expect(panel.getByRole("list").getByRole("link", { name: /notes\.txt/ }).last()).toHaveAttribute(
    "download",
    "notes.txt",
  );

  // Delete needs a second click, in the page.
  await files.getByRole("button", { name: "Delete pixel.png" }).click();
  await expect(files.getByText("Delete pixel.png?")).toBeVisible();
  await files.getByRole("button", { name: "Delete", exact: true }).click();
  await expect(files.getByRole("link", { name: /pixel\.png/ })).toHaveCount(0);
  await expect(image).toHaveCount(0);
  await expect(panel.getByText("pixel.png (deleted)")).toBeVisible();
  const left = await call<{ name: string }[]>("GET", `/tasks/${task.id}/attachments`);
  expect(left.map((f) => f.name)).toEqual(["notes.txt"]);
});

test("files added to a new issue are uploaded when the issue is created", async ({ page }, testInfo) => {
  const title = "New issue with a screenshot";
  await openBoard(page);
  await page.getByRole("button", { name: "New issue" }).click();
  const form = page.getByRole("dialog");
  await form.getByPlaceholder("Issue title").fill(title);

  await form.getByLabel("Files to attach").setInputFiles([
    { name: "pixel.png", mimeType: "image/png", buffer: PIXEL_PNG },
    { name: "notes.txt", mimeType: "text/plain", buffer: Buffer.from("AC1: export.csv exists.\n") },
  ]);
  const staged = form.getByRole("list", { name: "Files to upload" });
  await expect(staged.getByText("pixel.png")).toBeVisible();
  await expect(staged.getByText("notes.txt")).toBeVisible();
  await form.screenshot({ path: testInfo.outputPath("new-issue-files.png"), animations: "disabled" });
  // A file can be removed before the issue exists.
  await staged.getByRole("button", { name: "Remove notes.txt" }).click();
  await expect(staged.getByText("notes.txt")).toHaveCount(0);

  await form.getByRole("button", { name: "Create issue" }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);

  await openRoom(page, title);
  const panel = room(page);
  await expect(panel.getByText("You added a file")).toBeVisible();
  await expect(panel.getByRole("img", { name: "pixel.png" })).toBeVisible();
  const tasks = await call<{ id: string; title: string }[]>("GET", "/tasks");
  const task = tasks.find((t) => t.title === title);
  expect(task).toBeDefined();
  const files = await call<{ name: string }[]>("GET", `/tasks/${task!.id}/attachments`);
  expect(files.map((f) => f.name)).toEqual(["pixel.png"]);
});

test("a file dropped on the header or the footer of the New issue form is attached", async ({ page }, testInfo) => {
  await openBoard(page);
  await page.getByRole("button", { name: "New issue", exact: true }).click();
  const form = page.getByRole("dialog");

  async function drop(target: Locator, name: string) {
    const dataTransfer = await page.evaluateHandle((n) => {
      const dt = new DataTransfer();
      dt.items.add(new File(["x"], n, { type: "text/plain" }));
      return dt;
    }, name);
    await target.dispatchEvent("dragover", { dataTransfer });
    await target.dispatchEvent("drop", { dataTransfer });
  }
  await drop(form.getByText("New issue", { exact: true }), "header.txt");
  await drop(form.getByRole("button", { name: "Cancel" }), "footer.txt");

  const staged = form.getByRole("list", { name: "Files to upload" });
  await expect(staged.getByText("header.txt")).toBeVisible();
  await expect(staged.getByText("footer.txt")).toBeVisible();
  await form.screenshot({ path: testInfo.outputPath("new-issue-dropped-files.png"), animations: "disabled" });
});

test("a file that fails to upload is retried alone, and the issue is not created twice", async ({ page }, testInfo) => {
  const title = "Issue with a failed upload";
  await openBoard(page);
  await page.getByRole("button", { name: "New issue", exact: true }).click();
  const form = page.getByRole("dialog");
  await form.getByPlaceholder("Issue title").fill(title);
  await form.getByLabel("Files to attach").setInputFiles([
    { name: "pixel.png", mimeType: "image/png", buffer: PIXEL_PNG },
    { name: "fails.txt", mimeType: "text/plain", buffer: Buffer.from("first try fails\n") },
    { name: "notes.txt", mimeType: "text/plain", buffer: Buffer.from("AC1: export.csv exists.\n") },
  ]);

  // The upload of fails.txt fails one time.
  let failed = false;
  await page.route("**/tasks/*/attachments", async (route) => {
    const request = route.request();
    if (!failed && request.method() === "POST" && (request.postData() ?? "").includes('filename="fails.txt"')) {
      failed = true;
      await route.fulfill({ status: 500, contentType: "application/json", body: JSON.stringify({ error: "disk full" }) });
      return;
    }
    await route.fallback();
  });

  await form.getByRole("button", { name: "Create issue" }).click();
  await expect(form).toContainText("is created, but a file failed to upload");
  await expect(form.getByRole("button", { name: "Upload files" })).toBeVisible();
  const staged = form.getByRole("list", { name: "Files to upload" });
  await expect(staged.getByText("pixel.png")).toHaveCount(0);
  await expect(staged.getByText("fails.txt")).toBeVisible();
  await expect(staged.getByText("notes.txt")).toBeVisible();
  await form.screenshot({ path: testInfo.outputPath("new-issue-upload-failed.png"), animations: "disabled" });

  const uploads: string[] = [];
  page.on("request", (request) => {
    if (request.method() === "POST" && /\/tasks\/[^/]+\/attachments$/.test(request.url())) {
      uploads.push(/filename="([^"]+)"/.exec(request.postData() ?? "")?.[1] ?? "");
    }
  });
  await form.getByRole("button", { name: "Upload files" }).click();
  await expect(page.getByRole("dialog")).toHaveCount(0);
  expect(uploads).toEqual(["fails.txt", "notes.txt"]);

  const tasks = await call<{ id: string; title: string }[]>("GET", "/tasks");
  const matches = tasks.filter((t) => t.title === title);
  expect(matches).toHaveLength(1);
  const files = await call<{ name: string }[]>("GET", `/tasks/${matches[0].id}/attachments`);
  expect(files.map((f) => f.name).sort()).toEqual(["fails.txt", "notes.txt", "pixel.png"]);
});

test("a pull request is linked by its URL and shown on the card; a webhook makes it live", async ({ page }) => {
  const title = "Issue with a pull request";
  const task = await createTask(title, "Backlog");
  await openBoard(page);
  await openRoom(page, title);
  const panel = room(page);
  const prs = panel.getByRole("region", { name: "Pull requests" });

  // A text that is not the URL of a pull request is refused, and the room says why.
  await prs.getByRole("button", { name: "Link a pull request" }).click();
  await prs.getByLabel("URL of the pull request").fill("https://example.com/nothing");
  await prs.getByRole("button", { name: "Link", exact: true }).click();
  await expect(prs.getByText(/give the URL of a pull request/)).toBeVisible();

  const url = "https://github.com/acme/app/pull/12";
  await prs.getByLabel("URL of the pull request").fill(url);
  await prs.getByRole("button", { name: "Link", exact: true }).click();
  await expect(prs.getByText("acme/app#12")).toBeVisible();
  await expect(prs.getByRole("link", { name: "Pull request #12" })).toHaveAttribute("href", url);
  await expect(panel.getByText(/#12 linked/)).toBeVisible();

  // The chip on the card: only the link is known, so it has no state.
  const card = page.locator("div.cursor-grab").filter({ hasText: title });
  const chip = card.getByRole("link", { name: "#12" });
  await expect(chip).toHaveAttribute("href", url);
  await expect(chip).toHaveAttribute("target", "_blank");
  await expect(chip).toHaveAttribute("title", "Pull request #12");
  // A click on the chip follows the link and does not close the room.
  await chip.evaluate((el: HTMLAnchorElement) => {
    el.addEventListener("click", (e) => e.preventDefault(), { once: true });
    el.click();
  });
  await expect(panel).toBeVisible();

  // GitHub reports the pull request and a failed check, through the
  // installation of the App of the team.
  await claimInstallation(9000);
  const installation = { id: 9000 };
  const pullRequest = {
    number: 12,
    html_url: url,
    title: "Export the list as CSV",
    state: "open",
    additions: 48,
    deletions: 6,
    head: { ref: "feat/export", sha: "abc123" },
    base: { ref: "main" },
  };
  await githubEvent("pull_request", {
    action: "synchronize",
    installation,
    repository: { full_name: "acme/app" },
    pull_request: pullRequest,
  });
  await githubEvent("check_run", {
    installation,
    repository: { full_name: "acme/app" },
    check_run: { name: "test", head_sha: "abc123", status: "completed", conclusion: "failure" },
  });
  await expect(prs.getByRole("link", { name: "Export the list as CSV" })).toBeVisible();
  await expect(prs.getByText("+48")).toBeVisible();
  await expect(prs.getByLabel("Checks failed: test")).toBeVisible();
  await expect(panel.getByText(/Checks failed on #12: test/)).toBeVisible();
  await expect(chip).toHaveAttribute("title", "Pull request #12, open, checks failed: test");

  // The list row has the chip too.
  await page.getByTitle("List view").click();
  await expect(
    page.getByRole("button", { name: new RegExp(title) }).getByRole("link", { name: "#12" }),
  ).toHaveAttribute("href", url);

  await prs.getByRole("button", { name: "Unlink pull request #12" }).click();
  await expect(prs.getByText("acme/app#12")).toHaveCount(0);
  await expect.poll(async () => (await call<Task & { pullRequests: unknown[] }>("GET", `/tasks/${task.id}`)).pullRequests.length).toBe(0);
});

test("the board shows the status of each room and a column for each state", async ({ page }) => {
  const waiting = await createTask("Waits for an answer [blocked]", "Todo");
  await waitForTask(waiting.id, "In Progress", "needs_input");
  await openBoard(page);
  for (const column of ["Backlog", "Todo", "In Progress", "In Review", "Reviewed", "Merging", "Done", "Canceled"]) {
    await expect(page.getByRole("heading", { name: column, exact: true }).or(page.getByText(column, { exact: true }).first())).toBeVisible();
  }
  await expect(page.getByText("Needs input").first()).toBeVisible();
  await expect(page.getByText("Done", { exact: true }).first()).toBeVisible();

  // The list groups by the states of the project too.
  await page.getByTitle("List view").click();
  await expect(page.getByText("In Progress", { exact: true }).first()).toBeVisible();
  await expect(page.getByText("Waits for an answer [blocked]", { exact: true })).toBeVisible();
});

test("the Settings page shows the accounts where the GitHub App is installed", async ({ page }) => {
  await page.goto("/settings?tab=integrations");
  const install = page.getByRole("link", { name: /Install the GitHub App|Add an account/ });
  // The install URL carries the team in a signed state.
  const state = await installState();
  await expect(install).toHaveAttribute(
    "href",
    "https://github.com/apps/cotask-e2e/installations/new?state=" + encodeURIComponent(state),
  );

  // The event of the installation alone gives it to no team.
  const installation = {
    id: 9001,
    repository_selection: "selected",
    account: { login: "acme-labs", type: "Organization", avatar_url: "" },
  };
  await githubEvent("installation", {
    action: "created",
    installation,
    repositories: [{ full_name: "acme-labs/app" }, { full_name: "acme-labs/site" }],
  });
  await page.reload();
  await expect(install).toBeVisible();
  await expect(page.getByText("acme-labs", { exact: true })).toHaveCount(0);

  // GitHub sends the browser back with the code of a person who cannot
  // access the installation: the server refuses it, and the page says why.
  const setup = (code: string) =>
    API_URL + "/github/setup?" + new URLSearchParams({ installation_id: "9001", setup_action: "install", state, code });
  await page.goto(setup("4711"));
  await expect(page.getByRole("alert")).toHaveText(/GitHub did not confirm that you can access the installation/);
  await expect(page.getByText("acme-labs", { exact: true })).toHaveCount(0);
  await page.screenshot({ path: test.info().outputPath("setup-refused.png") });

  // The person can access it: the installation goes to the team.
  await page.goto(setup("9001"));
  await expect(page).toHaveURL(/\/settings\?tab=integrations$/);
  await expect(page.getByText("acme-labs", { exact: true })).toBeVisible();
  await expect(page.getByText("app, site")).toBeVisible();
  await expect(
    page.getByRole("link", { name: "Manage" }).and(page.locator('[href="https://github.com/organizations/acme-labs/settings/installations/9001"]')),
  ).toBeVisible();
  await page.screenshot({ path: test.info().outputPath("setup-verified.png") });

  // The person removes the App on GitHub: the account goes away.
  await githubEvent("installation", { action: "deleted", installation });
  await page.reload();
  await expect(install).toBeVisible();
  await expect(page.getByText("acme-labs", { exact: true })).toHaveCount(0);
});

test("the Agents page gives a connect command; the CLI connects a machine with it, one time", async ({ page }, testInfo) => {
  await page.goto("/agents");
  await expect(page.getByTestId("install-command")).toHaveText(/brew install wanggang316\/tap\/cotask$/);
  await expect(page.getByText("cotask upgrade")).toBeVisible();
  await page.getByRole("button", { name: "Copy the connect command" }).click();
  const text = (await page.getByTestId("connect-command").innerText()).replace(/^\$\s*/, "").trim();
  expect(text).toMatch(/^cotask connect http:\/\/[\w.]+:\d+ --token ctc_[0-9a-f]+$/);
  await expect(page.getByText("The command works one time")).toBeVisible();
  await page.screenshot({ path: testInfo.outputPath("connect-command.png"), animations: "disabled" });

  // A second machine: its own home, and no credential in the environment.
  const home = mkdtempSync(join(tmpdir(), "cotask-machine-"));
  const env = {
    PATH: process.env.PATH ?? "",
    HOME: home,
    XDG_CONFIG_HOME: join(home, "config"),
    COTASK_HOME: join(home, "cotask"),
    COTASK_DEVICE_NAME: "second machine",
  };
  const cotask = (...args: string[]) =>
    execFileSync(join(readWorld().dir, "bin", "cotask"), args, { env, encoding: "utf8", stdio: "pipe" });
  const args = text.split(" ").slice(1);

  expect(cotask(...args, "--no-start")).toContain("Connected to");
  expect(cotask("whoami")).toContain("@");
  // The command in the history of the shell does not work again.
  expect(() => cotask(...args, "--no-start")).toThrow(/not valid/);
});

test.describe("on a phone", () => {
  test.use({ viewport: { width: 390, height: 844 } });

  test("the navigation is a drawer, the room takes the screen, and no page is wider than the screen", async ({ page }) => {
    const title = "Issue on a phone";
    await createTask(title, "Backlog");
    await page.goto("/");

    // The navigation is behind a button, and closes when a project is chosen.
    const nav = page.getByRole("complementary", { name: "Navigation" });
    await expect(nav).toBeHidden();
    await page.getByRole("button", { name: "Open the navigation" }).click();
    await expect(nav).toBeVisible();
    await nav.getByRole("button", { name: /Engineering/ }).click();
    await expect(nav).toBeHidden();
    await page.getByRole("tab", { name: "Issues of the project" }).click();

    const fits = async () =>
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);
    await fits();

    // The room covers the board; its close button returns to the board.
    await page.getByTitle("List view").click();
    await page.getByText(title, { exact: true }).click();
    const panel = room(page);
    await expect(panel).toBeVisible();
    const box = await panel.boundingBox();
    expect(box?.width).toBe(390);
    await panel.getByPlaceholder("Leave a comment…").fill("From the phone.");
    await panel.getByRole("button", { name: "Send" }).click();
    await expect(panel.getByText("From the phone.")).toBeVisible();
    await panel.getByRole("button", { name: "Close issue" }).click();
    await expect(panel).toBeHidden();
    await expect(page.getByText(title, { exact: true })).toBeVisible();

    // The state table shows each state as a small form.
    await openProjectWorkflow(page);
    await expect(page.getByLabel("Handler of Backlog")).toBeVisible();
    await fits();

    for (const path of ["/skills", "/agents", "/settings?tab=integrations", "/chat"]) {
      await page.goto(path);
      await expect(page.getByRole("button", { name: "Open the navigation" })).toBeVisible();
      await fits();
    }
  });
});

/**
 * A room with everything that takes room in the header and the footer: a long
 * title, sub-tasks, files, pull requests, a long decision of the owner and a
 * long timeline. The room and its events come from the server, with the
 * decision and the events added in the response.
 */
async function openCrowdedRoom(page: Page, name: string): Promise<{ last: string }> {
  const title = `Sign in with Google, and link an account by its mail address, for the web, the app and the command line (${name})`;
  const task = await createTask(title, "Backlog");
  const project = engineering();
  for (let i = 1; i <= 6; i++) {
    await call("POST", "/tasks", {
      title: `Part ${i} of the sign-in work`,
      projectId: project.id,
      stateId: project.states["Backlog"],
      parentId: task.id,
    });
  }
  for (let i = 1; i <= 3; i++) {
    await call("POST", `/tasks/${task.id}/pull-requests`, { url: `https://github.com/acme/crowded/pull/${task.identifier.split("-")[1]}${i}` });
  }
  const decision = Array.from(
    { length: 12 },
    (_, i) => `Point ${i + 1}: the review found a risk in the merge of the accounts, and the fix needs your approval.`,
  ).join(" ");
  const last = "The last entry of the timeline.";
  await page.route(`**/tasks/${task.id}/room`, async (route) => {
    const res = await route.fetch();
    const body = await res.json();
    body.owner = body.owner && { ...body.owner, ask: { status: "escalate", text: decision } };
    await route.fulfill({ response: res, json: body });
  });
  await page.route(`**/tasks/${task.id}/room/events*`, async (route) => {
    const res = await route.fetch();
    const events = Array.from({ length: 30 }, (_, i) => ({
      taskId: task.id,
      seq: 1000 + i,
      type: "message",
      payload: { text: i === 29 ? last : `Message ${i + 1} of a long talk in the room.` },
      createdAt: new Date(Date.UTC(2026, 10, 29, 10, i)).toISOString(),
      author: null,
    }));
    await route.fulfill({ response: res, json: events });
  });

  await page.goto("/");
  await openProjectIssues(page, "Engineering");
  await page.getByTitle("List view").click();
  await page.getByText(title, { exact: true }).click();
  const panel = room(page);
  await panel.getByLabel("Files to attach").setInputFiles(
    Array.from({ length: 6 }, (_, i) => ({
      name: `design-draft-of-the-sign-in-part-${i + 1}.png`,
      mimeType: "image/png",
      buffer: PIXEL_PNG,
    })),
  );
  await expect(panel.getByRole("region", { name: "Files" }).getByRole("listitem")).toHaveCount(6);
  await expect(panel.getByRole("region", { name: "Decision" })).toBeVisible();
  await expect(panel.getByRole("button", { name: /Sub-tasks/ })).toContainText("0/6 done");
  return { last };
}

/**
 * The timeline keeps at least 40% of the height of the room, and the last
 * entry can be seen above the composer.
 */
async function expectTimelineUsable(page: Page, last: string): Promise<void> {
  const panel = room(page);
  const timeline = panel.getByRole("log", { name: "Activity" });
  const composer = panel.getByRole("textbox", { name: "Comment" });
  const viewport = page.viewportSize()!;
  await expect(composer).toBeInViewport();
  const scrollArea = panel.getByTestId("timeline-scroll");
  const height = await scrollArea.evaluate((el) => el.clientHeight);
  expect(height).toBeGreaterThanOrEqual(Math.round(viewport.height * 0.4));

  const entry = timeline.getByText(last);
  await entry.scrollIntoViewIfNeeded();
  await expect(entry).toBeInViewport();
  const box = (await entry.boundingBox())!;
  const footer = (await panel.locator("footer").boundingBox())!;
  expect(box.y + box.height).toBeLessThanOrEqual(footer.y + 1);
}

/**
 * The footer is capped, so a long decision cannot show all of its text. Its
 * text scrolls, and its action buttons stay in view without a scroll.
 */
async function expectDecisionActionsInView(page: Page): Promise<void> {
  const decision = room(page).getByRole("region", { name: "Decision" });
  await expect(decision.getByRole("heading", { name: "The owner needs your decision" })).toBeInViewport({ ratio: 1 });
  const actions = decision.getByRole("button");
  await expect(actions.first()).toBeVisible();
  for (const action of await actions.all()) {
    await expect(action).toBeInViewport({ ratio: 1 });
  }
  const text = decision.getByTestId("decision-body");
  const body = (await text.boundingBox())!;
  const action = (await actions.first().boundingBox())!;
  expect(body.y + body.height).toBeLessThanOrEqual(action.y);
  expect(await text.evaluate((el) => el.scrollHeight > el.clientHeight)).toBe(true);
}

for (const size of [
  { width: 375, height: 667 },
  { width: 390, height: 844 },
]) {
  test.describe(`a crowded room on a phone of ${size.width}x${size.height}`, () => {
    test.use({ viewport: size });

    test("a multi-line draft keeps the decision title and actions in view", async ({ page }, testInfo) => {
      const { last } = await openCrowdedRoom(page, `draft-${size.width}x${size.height}`);
      const panel = room(page);
      const composer = panel.getByRole("textbox", { name: "Comment" });
      await composer.fill(Array.from({ length: 8 }, (_, i) => `Review point ${i + 1}`).join("\n"));
      await expect(composer).toBeInViewport({ ratio: 1 });
      await expectDecisionActionsInView(page);
      await page.screenshot({ path: testInfo.outputPath(`draft-${size.width}x${size.height}.png`), animations: "disabled" });
      await expectTimelineUsable(page, last);

      const height = Math.round(size.height * 0.55);
      await page.setViewportSize({ width: size.width, height });
      await expectDecisionActionsInView(page);
      await expectTimelineUsable(page, last);
      await page.screenshot({ path: testInfo.outputPath(`draft-${size.width}x${height}.png`), animations: "disabled" });
    });

    test("the header and the footer leave the timeline a usable height", async ({ page }, testInfo) => {
      const { last } = await openCrowdedRoom(page, `${size.width}x${size.height}`);
      await page.screenshot({ path: testInfo.outputPath("room.png"), animations: "disabled" });
      await expectTimelineUsable(page, last);
      await expectDecisionActionsInView(page);

      // The header keeps its content: it scrolls inside its own area.
      const panel = room(page);
      await panel.getByRole("button", { name: /Sub-tasks/ }).click();
      await expectTimelineUsable(page, last);
      await panel.getByText("Part 6 of the sign-in work").scrollIntoViewIfNeeded();
      await expect(panel.getByText("Part 6 of the sign-in work")).toBeInViewport();
      await page.screenshot({ path: testInfo.outputPath("room-sub-tasks-open.png"), animations: "disabled" });

      // The on-screen keyboard makes the visible height small; the composer
      // and the last entry stay in view.
      await page.setViewportSize({ width: size.width, height: Math.round(size.height * 0.55) });
      await panel.getByRole("textbox", { name: "Comment" }).focus();
      await expectTimelineUsable(page, last);
      await expectDecisionActionsInView(page);
      await page.screenshot({ path: testInfo.outputPath("room-keyboard.png"), animations: "disabled" });
    });
  });
}

test.describe("two decisions at once on a phone of 375x667", () => {
  test.use({ viewport: { width: 375, height: 667 } });

  test("the cards do not overlap, and each action is in view or behind a fade", async ({ page }, testInfo) => {
    const title = "An owner question and a run that needs attention";
    const task = await createTask(title, "Backlog");
    const reason = Array.from({ length: 8 }, (_, i) => `Reason ${i + 1}: the delivery has no required section.`).join(" ");
    await page.route(`**/tasks/${task.id}/room`, async (route) => {
      const res = await route.fetch();
      const body = await res.json();
      body.owner = body.owner && { ...body.owner, ask: { status: "escalate", text: reason } };
      body.run = {
        id: "run-with-attention",
        workflow: "build",
        status: "attention",
        startedAt: new Date().toISOString(),
        stepId: "implement",
        attention: {
          kind: "incomplete",
          reason,
          stepId: "implement",
          verdicts: ["clean", "changes"],
          actions: ["accept", "retry", "skip", "cancel"],
        },
      };
      await route.fulfill({ response: res, json: body });
    });
    await page.goto("/");
    await openProjectIssues(page, "Engineering");
    await page.getByTitle("List view").click();
    await page.getByText(title, { exact: true }).click();

    const panel = room(page);
    const cards = panel.getByRole("region", { name: "Decision" });
    await expect(cards).toHaveCount(2);
    await expect(cards.getByRole("button", { name: "Cancel run" })).toBeAttached();
    await page.screenshot({ path: testInfo.outputPath("two-decisions.png"), animations: "disabled" });

    // Each card holds its content, so the two cards do not draw over each
    // other.
    for (const card of await cards.all()) {
      expect(await card.evaluate((el) => el.scrollHeight - el.clientHeight)).toBeLessThanOrEqual(1);
    }
    const first = (await cards.nth(0).boundingBox())!;
    const second = (await cards.nth(1).boundingBox())!;
    expect(second.y).toBeGreaterThanOrEqual(first.y + first.height);

    // The decisions do not fit in the capped footer: the area that holds
    // them fades at its end, and each action scrolls fully into view.
    const area = panel.getByTestId("decisions");
    expect(await area.evaluate((el) => getComputedStyle(el).maskImage)).toContain("gradient");
    for (const action of await cards.getByRole("button").all()) {
      await action.scrollIntoViewIfNeeded();
      await expect(action).toBeInViewport({ ratio: 1 });
    }
    await page.screenshot({ path: testInfo.outputPath("two-decisions-scrolled.png"), animations: "disabled" });
  });
});

test("a crowded room on a desktop leaves the timeline a usable height", async ({ page }, testInfo) => {
  const { last } = await openCrowdedRoom(page, "desktop");
  await page.screenshot({ path: testInfo.outputPath("room.png"), animations: "disabled" });
  await expectTimelineUsable(page, last);
});

test("an uncertain comment is checked and sent once on retry", async ({ page }) => {
  const title = "Comment through the outbox";
  await createTask(title, "Backlog");
  await openBoard(page);
  await openRoom(page, title);
  const panel = room(page);
  const unsent = panel.getByRole("list", { name: "Unsent comments" });

  // The connection drops while the comment is on its way: the server may have it.
  const drop = (route: import("@playwright/test").Route) =>
    route.request().method() === "POST" ? route.abort("connectionreset") : route.continue();
  await page.route("**/room/messages/*", drop);
  const composer = panel.getByRole("textbox", { name: "Comment" });
  await composer.fill("Check the header row");
  await composer.press("Enter");
  await expect(composer).toHaveValue("");
  await expect(unsent.getByText("May not have been sent")).toBeVisible();

  // A reload keeps it: the channel test covers that, with the same storage.
  await expect(unsent.getByText("Check the header row")).toBeVisible();

  await page.unroute("**/room/messages/*", drop);
  await room(page).getByRole("list", { name: "Unsent comments" }).getByRole("button", { name: "Retry" }).click();
  await expect(room(page).getByRole("list", { name: "Unsent comments" })).toHaveCount(0);
  await expect(room(page).getByText("Check the header row")).toHaveCount(1);
});

test("pending worker questions render reply cards and submit questionId", async ({ page }) => {
  const title = "Pending worker questions in decision area";
  const task = await createTask(title, "Backlog");

  let pending = [
    {
      id: "wq-work-a1",
      role: "implementer",
      stepId: "work_a",
      question: "Should empty CSV fields be quoted?",
      askedAt: new Date().toISOString(),
    },
    {
      id: "wq-review-b2",
      role: "reviewer",
      stepId: "work_b",
      question: "Require strict UTF-8 BOM?",
      askedAt: new Date().toISOString(),
    },
  ];
  const submitted: Array<{ answer: string; questionId?: string }> = [];

  await page.route(`**/tasks/${task.id}/room`, async (route) => {
    const res = await route.fetch();
    const body = await res.json();
    body.status = pending.length > 0 ? "needs_input" : "working";
    body.detail = pending.length > 0 ? "implementer waits for your answer" : "implementer is working";
    body.pendingWorkerQuestions = pending;
    await route.fulfill({ response: res, json: body });
  });

  await page.route(`**/tasks/${task.id}/room/reply-worker`, async (route) => {
    const payload = route.request().postDataJSON() as { answer: string; questionId?: string };
    submitted.push(payload);
    pending = pending.filter((q) => q.id !== payload.questionId);
    await route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ status: "replied" }),
    });
  });

  await openBoard(page);
  await openRoom(page, title);
  const panel = room(page);

  await expect(panel.getByText("Should empty CSV fields be quoted?")).toBeVisible();
  await expect(panel.getByText("Require strict UTF-8 BOM?")).toBeVisible();

  const cards = panel.getByRole("region", { name: "Decision" });
  await expect(cards).toHaveCount(2);

  await cards.nth(0).getByPlaceholder("Answer this worker…").fill("Leave empty fields unquoted.");
  await cards.nth(0).getByRole("button", { name: "Reply" }).click();

  await expect.poll(() => submitted.length).toBe(1);
  expect(submitted[0]).toEqual({
    questionId: "wq-work-a1",
    answer: "Leave empty fields unquoted.",
  });
  await expect(panel.getByText("Should empty CSV fields be quoted?")).toHaveCount(0);
  await expect(panel.getByText("Require strict UTF-8 BOM?")).toBeVisible();
});
