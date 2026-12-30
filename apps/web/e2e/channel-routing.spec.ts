import { expect, test, type Page } from "@playwright/test";
import { API_URL, addMember, call, callAs, readWorld, type Member } from "./world";

interface ClaimedTask {
  id: string;
  env?: Record<string, string>;
}

interface ChannelEventDTO {
  seq: number;
  type: string;
  payload: Record<string, unknown>;
}

async function sendText(page: Page, text: string): Promise<void> {
  const box = page.getByRole("textbox", { name: "Message the bot" });
  await box.fill(text);
  await box.press("Enter");
  await expect(box).toHaveValue("");
  await expect(page.getByRole("list", { name: "Unsent messages" })).toHaveCount(0);
}

async function apiAsTurn<T>(
  member: Member,
  turnToken: string,
  method: string,
  path: string,
  body?: unknown,
): Promise<T> {
  const isDeliver = path === "/deliver";
  const res = await fetch(API_URL + path, {
    method,
    headers: {
      "Content-Type": "application/json",
      Authorization: `Bearer ${isDeliver ? turnToken : member.token}`,
      ...(isDeliver ? {} : { "X-Cotask-Team": member.teamId, "X-Cotask-Turn-Token": turnToken }),
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await res.text();
  if (!res.ok) throw new Error(`${method} ${path}: ${res.status} ${text}`);
  return (text ? JSON.parse(text) : undefined) as T;
}

async function claimNextJob(
  member: Member,
  runtimeId: string,
  match?: (task: ClaimedTask) => boolean,
): Promise<ClaimedTask> {
  let claimed: ClaimedTask | null = null;
  await expect
    .poll(async () => {
      const res = await callAs<{ task: ClaimedTask | null }>(
        member,
        "POST",
        `/daemon/runtimes/${runtimeId}/tasks/claim`,
        {},
      );
      if (!res.task) return null;
      if (match && !match(res.task)) {
        await callAs(member, "POST", `/daemon/tasks/${res.task.id}/complete`, { output: "" });
        return null;
      }
      claimed = res.task;
      return claimed.id;
    })
    .toBeTruthy();
  return claimed!;
}

test("channel route disambiguation, live ownerWork badges, and quoted replies", async ({ page }) => {
  test.setTimeout(90_000);

  // Isolate the fake runtime in a dedicated team and member so shared tests stay unaffected.
  const team = await call<{ id: string; slug: string }>("POST", "/teams", {
    name: "Channel Routing Team",
    slug: "channel-routing",
  });
  try {
    const member = await addMember("Route Runner", "route-runner@example.com", team.id);
    const reg = await callAs<{ runtimes: { id: string }[] }>(member, "POST", "/daemon/register", {
      daemonId: "channel-routing-e2e-machine",
      deviceName: "Channel Routing E2E",
      cliVersion: "1.0",
      runtimes: [{ provider: "opencode", version: "1.0", name: "RouteBot" }],
    });
    const runtimeId = reg.runtimes[0].id;
    const agent = await callAs<{ id: string }>(member, "POST", "/agents", { name: "RouteBot", runtimeId });
    await callAs(member, "PATCH", `/agents/${agent.id}`, { visibility: "team" });

    const project = await call<{ id: string }>(
      "POST",
      "/projects",
      { name: "Channel Routing", key: "ROUT" },
      team.id,
    );
    const states = await call<{ id: string; name: string }[]>(
      "POST",
      `/projects/${project.id}/table/install`,
      { agentId: agent.id },
      team.id,
    );
    const backlogId = states.find((s) => s.name === "Backlog")!.id;
    await call("POST", `/projects/${project.id}/states`, { name: "Draft", category: "backlog" }, team.id);

    // Seed two existing issues as candidate destinations.
    await call("POST", "/tasks", { title: "Export CSV", projectId: project.id, stateId: backlogId }, team.id);
    await call("POST", "/tasks", { title: "Export PDF", projectId: project.id, stateId: backlogId }, team.id);

    await page.goto(`/t/${team.slug}/projects/${project.id}`);
    await expect(page.getByRole("heading", { name: "Channel Routing", exact: true })).toBeVisible();
    const channel = page.getByRole("log", { name: "Channel" });

    // Send a multi-part message from the signed-in user.
    await sendText(page, "Fix export headers. Add CSV summary.");
    await expect(channel.getByText("Fix export headers. Add CSV summary.")).toBeVisible();

    // Claim the bot turn and create two pending route parts via the real server endpoint.
    const botJob = await claimNextJob(member, runtimeId);
    const botToken = botJob.env?.COTASK_TURN_TOKEN ?? "";
    expect(botToken).not.toBe("");

    const events = await call<ChannelEventDTO[]>("GET", `/projects/${project.id}/channel`, undefined, team.id);
    const sourceSeq = events.find((e) => e.type === "message" && e.payload.by === "user")!.seq;

    await apiAsTurn(member, botToken, "POST", `/projects/${project.id}/channel/routes`, {
      sourceSeq,
      part: 1,
      sourceText: "Fix export headers.",
      candidates: ["ROUT-1", "ROUT-2"],
      ask: true,
    });
    await apiAsTurn(member, botToken, "POST", `/projects/${project.id}/channel/routes`, {
      sourceSeq,
      part: 2,
      sourceText: "Add CSV summary.",
      candidates: ["ROUT-1"],
      ask: true,
    });
    await apiAsTurn(member, botToken, "POST", "/deliver", {
      verdict: "handled",
      body: "Please pick destinations for both parts.",
    });
    await callAs(member, "POST", `/daemon/tasks/${botJob.id}/complete`, { output: "" });

    // Both split parts and candidate buttons appear live in the channel timeline.
    await expect(channel.getByText("1. Fix export headers.")).toBeVisible();
    await expect(channel.getByText("2. Add CSV summary.")).toBeVisible();
    const part1Group = channel.getByRole("group", { name: "Choose destination for part 1" });
    const part2Group = channel.getByRole("group", { name: "Choose destination for part 2" });
    await expect(part1Group.getByRole("button", { name: /ROUT-1.*Export CSV/ })).toBeVisible();
    await expect(part1Group.getByRole("button", { name: /ROUT-2.*Export PDF/ })).toBeVisible();
    await expect(part1Group.getByRole("button", { name: "New issue" })).toBeVisible();

    // Choose an existing issue destination for part 1.
    await part1Group.getByRole("button", { name: /ROUT-1.*Export CSV/ }).click();
    await expect(part1Group).toHaveCount(0);
    await expect(channel.getByText("Sent to issue")).toBeVisible();

    // Choose "New issue" for part 2 -> creates a Draft issue with live ownerWork queued.
    await part2Group.getByRole("button", { name: "New issue" }).click();
    await expect(part2Group).toHaveCount(0);
    await expect(channel.getByText("Draft with owner")).toBeVisible();
    await expect(channel.getByText("Owner queued").first()).toBeVisible();

    // Claim and start the ROUT-3 owner turn -> ownerWork transitions to active and links to the room.
    const ownerJob = await claimNextJob(
      member,
      runtimeId,
      (job) => job.env?.COTASK_TASK_IDENTIFIER === "ROUT-3",
    );
    const ownerToken = ownerJob.env?.COTASK_TURN_TOKEN ?? "";
    expect(ownerToken).not.toBe("");
    await callAs(member, "POST", `/daemon/tasks/${ownerJob.id}/start`, {});
    await expect(channel.getByRole("button", { name: "Owner active" }).first()).toBeVisible();

    // Clicking the ownerWork badge opens the target issue room drawer.
    await channel.getByRole("button", { name: "Owner active" }).first().click();
    const roomPanel = page.getByRole("complementary", { name: /^Issue ROUT-3/ });
    await expect(roomPanel).toBeVisible();
    await roomPanel.getByRole("button", { name: "Close issue" }).click();
    await expect(roomPanel).toHaveCount(0);

    // Owner asks a question -> ownerWork shows Waiting for input and relays question into channel.
    await apiAsTurn(member, ownerToken, "POST", "/deliver", {
      verdict: "waiting",
      body: "Which delimiter should the summary use?",
    });
    await callAs(member, "POST", `/daemon/tasks/${ownerJob.id}/complete`, { output: "" });
    const ownerQuestion = channel.getByRole("article", { name: "Owner · ROUT-3" });
    await expect(ownerQuestion).toBeVisible();
    await expect(ownerQuestion).toContainText("Which delimiter should the summary use?");
    await expect(channel.getByText("Waiting for input").first()).toBeVisible();

    // Quoted reply flow: preview banner appears, clears on cancel, clears on chat switch, and clears on send.
    const preview = page.getByRole("region", { name: "Reply preview" });

    // 1) Open reply preview on the owner question, then cancel it.
    await ownerQuestion.getByRole("button", { name: "Reply" }).click();
    await expect(preview).toBeVisible();
    await expect(preview).toContainText("Which delimiter should the summary use?");
    await preview.getByRole("button", { name: "Cancel reply" }).click();
    await expect(preview).toHaveCount(0);

    // 2) Open reply preview on part 2 of the split message, then switch to a topic chat -> banner clears.
    await channel.getByRole("button", { name: "Reply to part 2" }).click();
    await expect(preview).toBeVisible();
    await expect(preview).toContainText("Add CSV summary.");
    await page.getByRole("button", { name: "New topic" }).click();
    await page.getByLabel("New topic title").fill("Side Note");
    await page.getByRole("button", { name: "Create", exact: true }).click();
    await expect(page.getByRole("button", { name: "Side Note", exact: true })).toBeVisible();
    await expect(preview).toHaveCount(0);

    // 3) Return to Home, reply to the owner question, send, verify banner clears and quote renders in timeline.
    await page.getByRole("button", { name: "Home", exact: true }).click();
    await expect(ownerQuestion).toBeVisible();
    await ownerQuestion.getByRole("button", { name: "Reply" }).click();
    await expect(preview).toBeVisible();
    await sendText(page, "Use commas with UTF-8 headers.");
    await expect(preview).toHaveCount(0);

    const sentReply = channel.getByRole("listitem").filter({ hasText: "Use commas with UTF-8 headers." });
    await expect(sentReply).toBeVisible();
    await expect(sentReply.locator("blockquote")).toContainText("Which delimiter should the summary use?");

    // Confirm the quoted reply was routed into ROUT-3's room on the server.
    const tasks = await call<{ id: string; identifier: string }[]>(
      "GET",
      `/tasks?projectId=${project.id}`,
      undefined,
      team.id,
    );
    const rout3 = tasks.find((t) => t.identifier === "ROUT-3")!;
    await expect
      .poll(async () => {
        const roomEvents = await call<{ type: string; payload: Record<string, unknown> }[]>(
          "GET",
          `/tasks/${rout3.id}/room/events`,
          undefined,
          team.id,
        );
        return roomEvents.some(
          (e) => e.type === "message" && e.payload.text === "Use commas with UTF-8 headers.",
        );
      })
      .toBe(true);
  } finally {
    await call("DELETE", `/teams/${team.id}`, undefined, readWorld().teamId);
  }
});
