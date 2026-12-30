import { describe, expect, it, vi } from "vitest";
import {
  ApiClient,
  channelEventSchema,
  channelPartSchema,
  channelRouteResultSchema,
  projectBotSchema,
} from "../src";

describe("channel schemas", () => {
  it("parses channel parts, candidates, and defaults missing fields", () => {
    const event = channelEventSchema.parse({
      seq: 7,
      type: "message",
      payload: { by: "user", userId: "u1", text: "Fix export. Fix search." },
      author: "Ada",
      createdAt: "2026-04-01T10:00:00Z",
      parts: [
        {
          part: 1,
          sourceText: "Fix export.",
          handling: "pending",
          identifier: "",
          candidates: [
            { id: "t1", identifier: "ENG-1", title: "Export CSV" },
            { id: "t2", identifier: "ENG-2", title: "Export PDF" },
          ],
        },
        {
          part: 2,
          sourceText: "Fix search.",
          handling: "handed_off",
          taskId: "t3",
          identifier: "ENG-3",
          title: "Search index",
          candidates: null,
          ownerWork: "active",
        },
      ],
    });

    expect(event.parts).toHaveLength(2);
    expect(event.parts[0]).toEqual({
      part: 1,
      sourceText: "Fix export.",
      handling: "pending",
      taskId: null,
      identifier: "",
      title: "",
      candidates: [
        { id: "t1", identifier: "ENG-1", title: "Export CSV" },
        { id: "t2", identifier: "ENG-2", title: "Export PDF" },
      ],
      ownerWork: null,
    });
    expect(event.parts[1]).toEqual({
      part: 2,
      sourceText: "Fix search.",
      handling: "handed_off",
      taskId: "t3",
      identifier: "ENG-3",
      title: "Search index",
      candidates: [],
      ownerWork: "active",
    });

    const plain = channelEventSchema.parse({
      seq: 8,
      type: "message",
      payload: { by: "user", text: "Hello" },
      createdAt: "2026-04-01T10:01:00Z",
    });
    expect(plain.parts).toEqual([]);
    expect(plain.author).toBe("");
  });

  it("parses quoted reply metadata on channel events", () => {
    const replied = channelEventSchema.parse({
      seq: 9,
      type: "message",
      payload: {
        by: "user",
        userId: "u1",
        text: "CSV only",
        replyTo: 7,
        sourceSeq: 7,
        part: 1,
        quote: "Fix export.",
        identifier: "ENG-1",
      },
      replyTo: { projectId: "proj-1", seq: 7, part: 1 },
      author: "Ada",
      createdAt: "2026-04-01T10:02:00Z",
    });

    expect(replied.replyTo).toEqual({ projectId: "proj-1", seq: 7, part: 1 });
    expect(replied.payload.quote).toBe("Fix export.");
    expect(replied.payload.replyTo).toBe(7);

    const part = channelPartSchema.parse({
      part: 1,
      handling: "handed_off",
      ownerWork: "unknown_future_state",
    });
    expect(part.ownerWork).toBeNull();
    expect(part.candidates).toEqual([]);
  });

  it("parses projectBot ownerWork map and drops unknown states", () => {
    const bot = projectBotSchema.parse({
      agentId: "ag-1",
      agentName: "Atlas",
      agentProvider: "opencode",
      status: "idle",
      working: false,
      ownerWork: {
        "7": "queued",
        "7:2": "active",
        "12": "waiting",
        "15": "failed",
        "99": "future_state",
      },
    });

    expect(bot.ownerWork).toEqual({
      "7": "queued",
      "7:2": "active",
      "12": "waiting",
      "15": "failed",
    });

    const emptyBot = projectBotSchema.parse({
      agentId: null,
      status: "idle",
    });
    expect(emptyBot.ownerWork).toEqual({});
  });

  it("parses channel route results", () => {
    expect(channelRouteResultSchema.parse({ handling: "forwarded", identifier: "ENG-1" })).toEqual({
      handling: "forwarded",
      identifier: "ENG-1",
    });
    expect(channelRouteResultSchema.parse({ handling: "pending" })).toEqual({
      handling: "pending",
      identifier: "",
    });
  });
});

describe("channel client serialization", () => {
  it("serializes replyTo on Home Channel post/send and strips it on topic chats", async () => {
    const calls: { method: string; url: string; body: unknown }[] = [];
    const fetchImpl = vi.fn(async (url: string | URL | Request, init?: RequestInit) => {
      const body = init?.body ? JSON.parse(String(init.body)) : null;
      calls.push({ method: init?.method ?? "GET", url: String(url), body });
      if (String(url).includes("/channel/messages/")) {
        return new Response(
          JSON.stringify({
            accepted: true,
            event: {
              seq: 11,
              type: "message",
              payload: { by: "user", text: body.text },
              author: "Ada",
              createdAt: "2026-04-01T10:05:00Z",
            },
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (String(url).endsWith("/channel/routes")) {
        return new Response(
          JSON.stringify({ handling: "forwarded", identifier: "ENG-1" }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      return new Response(null, { status: 204 });
    });

    const client = new ApiClient({
      baseUrl: "https://cotask.test/api",
      getToken: () => "tok",
      getTeam: () => "team-1",
      fetch: fetchImpl as unknown as typeof fetch,
    });

    await client.channel.post("proj-1", "CSV only", [], undefined, { seq: 7, part: 2 });
    expect(calls[0]).toEqual({
      method: "POST",
      url: "https://cotask.test/api/projects/proj-1/channel/messages",
      body: {
        text: "CSV only",
        replyTo: { projectId: "proj-1", seq: 7, part: 2 },
      },
    });

    await client.channel.send("proj-1", "cid-1", "Use UTF-8", ["f1"], undefined, { seq: 7 });
    expect(calls[1]).toEqual({
      method: "POST",
      url: "https://cotask.test/api/projects/proj-1/channel/messages/cid-1",
      body: {
        text: "Use UTF-8",
        fileIds: ["f1"],
        replyTo: { projectId: "proj-1", seq: 7 },
      },
    });

    // Topic chats must omit replyTo.
    await client.channel.send("proj-1", "cid-2", "Topic note", [], "chat-42", { seq: 7, part: 1 });
    expect(calls[2]).toEqual({
      method: "POST",
      url: "https://cotask.test/api/projects/proj-1/channel/messages/cid-2",
      body: {
        text: "Topic note",
        chatId: "chat-42",
      },
    });

    await client.channel.post("proj-1", "Topic post", [], "chat-42", { seq: 7, part: 1 });
    expect(calls[3]).toEqual({
      method: "POST",
      url: "https://cotask.test/api/projects/proj-1/channel/messages",
      body: {
        text: "Topic post",
        chatId: "chat-42",
      },
    });

    const routeResult = await client.channel.chooseRoute("proj-1", {
      sourceSeq: 7,
      part: 1,
      target: "task-1",
    });
    expect(routeResult).toEqual({ handling: "forwarded", identifier: "ENG-1" });
    expect(calls[4]).toEqual({
      method: "POST",
      url: "https://cotask.test/api/projects/proj-1/channel/routes",
      body: {
        sourceSeq: 7,
        part: 1,
        target: "task-1",
      },
    });
  });
});
