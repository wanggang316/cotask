import { describe, expect, it, vi } from "vitest";
import { ApiClient, larkBindingSchema } from "../src";

describe("lark binding projectId round trip", () => {
  it("parses projectId when present and normalizes missing values to null", () => {
    const pinned = larkBindingSchema.parse({
      id: "lb1",
      name: "Eng Bot",
      appId: "cli_123",
      region: "feishu",
      agentId: "ag1",
      projectId: "proj1",
      status: "active",
      createdAt: "2026-01-01T00:00:00Z",
      updatedAt: "2026-01-01T00:00:00Z",
    });
    expect(pinned.projectId).toBe("proj1");

    const unpinned = larkBindingSchema.parse({
      id: "lb2",
      appId: "cli_456",
      region: "lark",
      agentId: null,
      status: "active",
      createdAt: "2026-01-01T00:00:00Z",
      updatedAt: "2026-01-01T00:00:00Z",
    });
    expect(unpinned.projectId).toBeNull();
  });

  it("sends and receives projectId on create and update", async () => {
    const calls: { method: string; url: string; body: unknown }[] = [];
    const fetchImpl = vi.fn(async (url: string | URL | Request, init?: RequestInit) => {
      const parsed = init?.body ? JSON.parse(String(init.body)) : null;
      calls.push({ method: init?.method ?? "GET", url: String(url), body: parsed });
      return new Response(
        JSON.stringify({
          id: "lb1",
          name: "Eng Bot",
          appId: "cli_123",
          region: "feishu",
          agentId: "ag1",
          projectId: parsed?.projectId ?? null,
          status: "active",
          createdAt: "2026-01-01T00:00:00Z",
          updatedAt: "2026-01-01T00:00:00Z",
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      );
    });

    const client = new ApiClient({
      baseUrl: "https://cotask.test/api",
      getToken: () => "tok",
      getTeam: () => "team-1",
      fetch: fetchImpl as unknown as typeof fetch,
    });

    const created = await client.lark.create({
      appId: "cli_123",
      appSecret: "sec",
      verificationToken: "vt",
      agentId: "ag1",
      projectId: "proj1",
    });
    expect(created.projectId).toBe("proj1");
    expect(calls[0]).toMatchObject({
      method: "POST",
      url: "https://cotask.test/api/integrations/lark/bindings",
      body: expect.objectContaining({ agentId: "ag1", projectId: "proj1" }),
    });

    const updated = await client.lark.update("lb1", { projectId: "proj2" });
    expect(updated.projectId).toBe("proj2");
    expect(calls[1]).toMatchObject({
      method: "PATCH",
      url: "https://cotask.test/api/integrations/lark/bindings/lb1",
      body: { projectId: "proj2" },
    });
  });
});
