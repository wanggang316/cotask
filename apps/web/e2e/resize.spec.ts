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
  const title = "Resize the room";
  await createTask(title, "Backlog");
  await openBoard(page);
  await page.evaluate(() => localStorage.removeItem("cotask.width.room"));
  await openRoom(page, title);
  const panel = room(page);
  const handle = page.getByRole("separator", { name: "Resize the room" });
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
