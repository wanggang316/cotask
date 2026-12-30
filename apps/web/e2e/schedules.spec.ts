import { expect, test } from "@playwright/test";
import { showNav } from "./helpers";
import { call, readWorld } from "./world";

interface Schedule {
  id: string;
  name: string;
  status: string;
  triggers: { cron: string; timezone: string; enabled: boolean }[];
}

test("a schedule is created, runs now, pauses and is archived on the Schedules page", async ({ page }) => {
  // A project without handlers: the task of a run waits in Todo.
  await call("POST", "/projects", { name: "Routines", key: "RTN" });

  await page.goto("/");
  await showNav(page);
  await page.getByRole("link", { name: "Schedules" }).click();
  await expect(page.getByRole("heading", { name: "Schedules" })).toBeVisible();

  await page.getByRole("button", { name: "New schedule" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByPlaceholder("Weekly report").fill("Daily digest");
  await dialog.getByLabel("Project").selectOption({ label: "Routines (RTN)" });

  // A custom expression that runs too often shows why it is refused.
  await dialog.getByLabel("Repeat of trigger 1").selectOption("custom");
  await dialog.getByLabel("Cron of trigger 1").fill("* * * * *");
  await expect(dialog.getByLabel("Next runs of trigger 1")).toContainText("more often than every 5 minutes");

  // A preset shows the next run times in its zone.
  await dialog.getByLabel("Repeat of trigger 1").selectOption("daily");
  await dialog.getByLabel("Time of trigger 1").fill("09:30");
  await dialog.getByLabel("Time zone of trigger 1").fill("Asia/Shanghai");
  await expect(dialog.getByLabel("Next runs of trigger 1")).toContainText("09:30");

  await dialog.getByLabel("Instructions").fill("Summarize what changed yesterday.");
  await dialog.getByRole("button", { name: "Create schedule" }).click();
  await expect(dialog).toHaveCount(0);

  const row = page.getByRole("button", { name: /Daily digest/ });
  await expect(row).toContainText("Every day at 09:30 · Asia/Shanghai");
  const schedules = await call<Schedule[]>("GET", "/schedules");
  const created = schedules.find((s) => s.name === "Daily digest")!;
  expect(created.triggers).toEqual([
    expect.objectContaining({ cron: "30 9 * * *", timezone: "Asia/Shanghai", enabled: true }),
  ]);

  // Run now creates a task; a second run waits for it.
  await row.click();
  await dialog.getByRole("button", { name: "Run now" }).click();
  await expect(dialog.getByText(/Created RTN-\d+\./)).toBeVisible();
  await expect(dialog.getByRole("list", { name: "Runs" })).toContainText("Running");
  await dialog.getByRole("button", { name: "Run now" }).click();
  await expect(dialog.getByText(/The run was skipped: the task RTN-\d+ of the previous run is not done yet/)).toBeVisible();

  // Pause, then resume.
  await dialog.getByRole("button", { name: "Pause" }).click();
  await expect(dialog).toHaveCount(0);
  await expect(row).toContainText("paused");
  await expect(row).toContainText("Not scheduled");
  await row.click();
  await dialog.getByRole("button", { name: "Resume" }).click();
  await expect(row).not.toContainText("paused");
  await expect(row).toContainText("Next");

  // The task of the run opens in its room.
  await row.click();
  await dialog.getByRole("list", { name: "Runs" }).getByRole("button", { name: /RTN-\d+/ }).first().click();
  await expect(page.getByRole("complementary", { name: /^Issue / })).toBeVisible();
  await expect(page.getByRole("complementary", { name: /^Issue / })).toContainText(/Daily digest · \d{4}-\d{2}-\d{2}/);

  // Archive: the schedule leaves the list.
  await page.getByRole("complementary", { name: /^Issue / }).getByRole("button", { name: "Close issue" }).click();
  await showNav(page);
  await page.getByRole("link", { name: "Schedules" }).click();
  await page.getByRole("button", { name: /Daily digest/ }).click();
  await dialog.getByRole("button", { name: "Archive" }).click();
  await expect(page.getByRole("button", { name: /Daily digest/ })).toHaveCount(0);
  const after = await call<Schedule[]>("GET", "/schedules?archived=true");
  expect(after.find((s) => s.id === created.id)?.status).toBe("archived");
});

test("a schedule that wakes the bot has no task fields", async ({ page }) => {
  await call("POST", "/projects", { name: "Triage", key: "TRI" });
  await page.goto("/");
  await showNav(page);
  await page.getByRole("link", { name: "Schedules" }).click();
  await page.getByRole("button", { name: "New schedule" }).click();
  const dialog = page.getByRole("dialog");
  await dialog.getByPlaceholder("Weekly report").fill("Morning triage");
  await dialog.getByLabel("Project").selectOption({ label: "Triage (TRI)" });
  await expect(dialog.getByLabel("State of the task")).toBeVisible();
  await dialog.getByLabel("Each run").selectOption("run_only");
  await expect(dialog.getByLabel("State of the task")).toHaveCount(0);
  await expect(dialog.getByLabel("Title of the task")).toHaveCount(0);
  await dialog.getByLabel("Instructions").fill("Triage the new tasks.");
  await dialog.getByRole("button", { name: "Create schedule" }).click();
  await expect(dialog).toHaveCount(0);

  const row = page.getByRole("button", { name: /Morning triage/ });
  await expect(row).toContainText("bot");
  const created = (await call<(Schedule & { mode: string })[]>("GET", "/schedules")).find(
    (s) => s.name === "Morning triage",
  )!;
  expect(created.mode).toBe("run_only");

  // The project has no bot: the run fails and says why.
  await row.click();
  await dialog.getByRole("button", { name: "Run now" }).click();
  await expect(dialog.getByText("The run was failed: the project has no bot")).toBeVisible();
});

test("shell precheck selects an owned runtime agent and clears in one edit", async ({ page }) => {
  await call("POST", "/projects", { name: "Precheck Proj", key: "PRC" });
  const { agentId } = readWorld();

  await page.goto("/");
  await showNav(page);
  await page.getByRole("link", { name: "Schedules" }).click();
  await page.getByRole("button", { name: "New schedule" }).click();

  const dialog = page.getByRole("dialog");
  await dialog.getByPlaceholder("Weekly report").fill("Shell gated triage");
  await dialog.getByLabel("Project").selectOption({ label: "Precheck Proj (PRC)" });
  await dialog.getByLabel("Each run").selectOption("run_only");
  await dialog.getByLabel("Instructions").fill("Check open issues.");
  await dialog.getByLabel("Precheck gate").fill("echo ok");

  // Entering a non-builtin shell command reveals the owned runtime agent selector.
  const agentSelect = dialog.getByLabel("Precheck runtime agent");
  await expect(agentSelect).toBeVisible();
  await expect(dialog.getByRole("button", { name: "Create schedule" })).toBeDisabled();
  await agentSelect.selectOption(agentId);
  await expect(dialog.getByRole("button", { name: "Create schedule" })).toBeEnabled();
  await dialog.getByRole("button", { name: "Create schedule" }).click();
  await expect(dialog).toHaveCount(0);

  const schedules = await call<(Schedule & { agentId: string | null; precheckCmd: string })[]>("GET", "/schedules");
  const created = schedules.find((s) => s.name === "Shell gated triage")!;
  expect(created.precheckCmd).toBe("echo ok");
  expect(created.agentId).toBe(agentId);

  // Clearing the shell precheck clears agentId in a single save.
  await page.getByRole("button", { name: /Shell gated triage/ }).click();
  await dialog.getByLabel("Precheck gate").fill("");
  await expect(dialog.getByLabel("Precheck runtime agent")).toHaveCount(0);
  await dialog.getByRole("button", { name: "Save changes" }).click();
  await expect(dialog).toHaveCount(0);

  const after = await call<(Schedule & { agentId: string | null; precheckCmd: string })[]>("GET", "/schedules");
  const updated = after.find((s) => s.id === created.id)!;
  expect(updated.precheckCmd).toBe("");
  expect(updated.agentId).toBeNull();
});
