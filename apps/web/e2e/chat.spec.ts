import { expect, test } from "@playwright/test";
import { readWorld } from "./world";

test.describe("chat", () => {
  test("opens on a new chat and keeps the earlier chats in the history", async ({ page }) => {
    const world = readWorld();
    const message = `Summarise the open issues (${Date.now()})`;

    // Chat in the sidebar opens a new chat, with the agent of the user.
    await page.goto("/chat");
    await expect(page.getByText("Chat with your agent")).toBeVisible();
    await expect(page.getByRole("button", { name: new RegExp(world.agentName) })).toBeVisible();

    // The first message makes the chat, titled by that message.
    await page.getByPlaceholder(`Message ${world.agentName}…`).fill(message);
    await page.getByRole("button", { name: "Send" }).click();
    await expect(page).toHaveURL(/\/chat\/[^/?]+$/);
    await expect(page.getByRole("heading", { name: message })).toBeVisible();
    await expect(page.getByText(message, { exact: true }).last()).toBeVisible();

    // The history lists it under Today; New chat goes back to a new chat.
    const history = page.getByText("History", { exact: true }).locator("xpath=../..");
    await expect(history.getByText("Today", { exact: true })).toBeVisible();
    await expect(history.getByRole("button", { name: new RegExp(message.replace(/[()]/g, "\\$&")) })).toBeVisible();
    await page.getByRole("link", { name: "New chat" }).click();
    await expect(page.getByText("Chat with your agent")).toBeVisible();

    // Picking it in the history opens it again.
    await history.getByRole("button", { name: new RegExp(message.replace(/[()]/g, "\\$&")) }).click();
    await expect(page.getByRole("heading", { name: message })).toBeVisible();
  });

  test("on a phone the history opens from the new chat", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto("/chat");
    await expect(page.getByText("Chat with your agent")).toBeVisible();
    await page.getByRole("link", { name: "History" }).click();
    await expect(page).toHaveURL(/\/chat\?history=1$/);
    await expect(page.getByText("History", { exact: true })).toBeVisible();
    await expect(page.getByText("Chat with your agent")).toBeHidden();
    await page.getByRole("link", { name: "Back to chat" }).click();
    await expect(page.getByText("Chat with your agent")).toBeVisible();
  });
});
