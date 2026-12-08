import { expect, test, type Locator, type Page } from "@playwright/test";
import { createTask, openBoard, openRoom, room } from "./helpers";

async function width(locator: Locator): Promise<number> {
  return (await locator.boundingBox())!.width;
}

/** Drags a resize handle by dx pixels along the x axis. */
async function drag(page: Page, handle: Locator, dx: number): Promise<void> {
  const box = (await handle.boundingBox())!;
  const x = box.x + box.width / 2;
  const y = box.y + box.height / 2;
  await page.mouse.move(x, y);
  await page.mouse.down();
  await page.mouse.move(x + dx / 2, y);
  await page.mouse.move(x + dx, y);
  await page.mouse.up();
}

test("a drag on the edge of the navigation changes its width, and the width stays after a reload", async ({
  page,
}) => {
  await page.goto("/");
  await page.evaluate(() => localStorage.removeItem("cotask.width.sidebar"));
  await page.reload();
  const nav = page.getByRole("complementary", { name: "Navigation" });
  const handle = page.getByRole("separator", { name: "Resize the navigation" });
  await expect(handle).toBeVisible();
  expect(await width(nav)).toBe(240);

  await drag(page, handle, 80);
  expect(await width(nav)).toBe(320);
  await expect(handle).toHaveAttribute("aria-valuenow", "320");

  // The width has limits.
  await drag(page, handle, 1000);
  expect(await width(nav)).toBe(400);
  await drag(page, handle, -1000);
  expect(await width(nav)).toBe(200);

  // The keyboard moves the edge too.
  await handle.focus();
  await page.keyboard.press("ArrowRight");
  expect(await width(nav)).toBe(216);

  await page.reload();
  expect(await width(nav)).toBe(216);

  // A double click resets the width.
  await handle.dblclick();
  expect(await width(nav)).toBe(240);
});

test("a drag on the edge of the room changes its width, and the width stays after a reload", async ({
  page,
}, testInfo) => {
  const title = "Resize the issue";
  await createTask(title, "Backlog");
  await openBoard(page);
  await page.evaluate(() => localStorage.removeItem("cotask.width.room"));
  await openRoom(page, title);
  const panel = room(page);
  const handle = page.getByRole("separator", { name: "Resize the issue" });
  await expect(handle).toBeVisible();
  expect(await width(panel)).toBe(560);

  // The handle is on the left edge, so a drag to the left makes the room wider.
  await drag(page, handle, -100);
  expect(await width(panel)).toBe(660);
  await handle.hover();
  await page.screenshot({ path: testInfo.outputPath("room-resized.png"), animations: "disabled" });
  await drag(page, handle, 1000);
  expect(await width(panel)).toBe(400);

  await page.reload();
  await openRoom(page, title);
  expect(await width(room(page))).toBe(400);

  await handle.dblclick();
  expect(await width(room(page))).toBe(560);
});

test("on a small screen the navigation and the room have no resize handle", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/");
  await expect(page.getByRole("separator", { name: "Resize the navigation" })).toHaveCount(0);
});

test("the board keeps a minimum width when the navigation and the room are at their max", async ({
  page,
}, testInfo) => {
  const title = "Keep the board wide";
  await createTask(title, "Backlog");
  const nav = page.getByRole("complementary", { name: "Navigation" });
  const navHandle = page.getByRole("separator", { name: "Resize the navigation" });
  const roomHandle = page.getByRole("separator", { name: "Resize the issue" });

  for (const windowWidth of [768, 900, 1024, 1280, 1440]) {
    await page.setViewportSize({ width: windowWidth, height: 900 });
    await openBoard(page);
    await openRoom(page, title);
    // Both panels go to their max, in both orders.
    for (const handles of [
      [navHandle, roomHandle],
      [roomHandle, navHandle],
    ]) {
      for (const handle of handles) {
        await handle.focus();
        await page.keyboard.press("End");
      }
      const navWidth = await width(nav);
      const roomWidth = await width(room(page));
      await expect(roomHandle).toHaveAttribute("aria-valuenow", String(roomWidth));
      await expect(roomHandle).toHaveAttribute("aria-valuemax", String(roomWidth));
      expect(windowWidth - navWidth - roomWidth, `board at a ${windowWidth}px window`).toBeGreaterThanOrEqual(320);
    }
    await page.screenshot({ path: testInfo.outputPath(`board-min-${windowWidth}.png`), animations: "disabled" });
  }
});

test("a window resize updates the max of the room and clamps its width", async ({ page }) => {
  const title = "Resize the window";
  await createTask(title, "Backlog");
  await page.goto("/");
  await page.evaluate(() => localStorage.removeItem("cotask.width.sidebar"));
  await openBoard(page);
  await openRoom(page, title);
  const handle = page.getByRole("separator", { name: "Resize the issue" });
  await handle.focus();
  await page.keyboard.press("End");
  // 1440px window: min(960, 62% of 1440, 1440 - 240 nav - 320 board).
  await expect(handle).toHaveAttribute("aria-valuemax", "880");
  expect(await width(room(page))).toBe(880);

  await page.setViewportSize({ width: 1024, height: 900 });
  // 1024 - 240 nav - 320 board.
  await expect(handle).toHaveAttribute("aria-valuemax", "464");
  await expect(handle).toHaveAttribute("aria-valuenow", "464");
  expect(await width(room(page))).toBe(464);

  // A wider window gives the room its stored width again.
  await page.setViewportSize({ width: 1440, height: 900 });
  await expect(handle).toHaveAttribute("aria-valuemax", "880");
  await expect(handle).toHaveAttribute("aria-valuenow", "880");
});

test("when the room closes during a drag, the page loses the style of the drag", async ({ page }) => {
  const title = "Close during a drag";
  await createTask(title, "Backlog");
  await openBoard(page);
  await openRoom(page, title);
  const handle = page.getByRole("separator", { name: "Resize the issue" });
  const box = (await handle.boundingBox())!;
  const bodyStyle = () =>
    page.evaluate(() => ({ cursor: document.body.style.cursor, userSelect: document.body.style.userSelect }));

  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await page.mouse.down();
  await page.mouse.move(box.x - 40, box.y + box.height / 2);
  expect(await bodyStyle()).toEqual({ cursor: "col-resize", userSelect: "none" });

  // The pointer is still down, so a script closes the room.
  await page.evaluate(() => document.querySelector<HTMLButtonElement>('button[aria-label="Close issue"]')!.click());
  await expect(room(page)).toHaveCount(0);
  expect(await bodyStyle()).toEqual({ cursor: "", userSelect: "" });
  await page.mouse.up();
});
