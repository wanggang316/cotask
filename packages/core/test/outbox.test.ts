import { describe, expect, it, vi } from "vitest";
import { ApiError, ChannelOutbox, MemoryOutboxStorage, sentClientIds, type ChannelEvent, type OutboxApi } from "../src";

const event = (clientId: string, userId = "u1", seq = 1): ChannelEvent => ({
  parts: [],
  seq,
  type: "message",
  payload: { userId, clientId, by: "person", text: "hi" },
  author: "U",
  createdAt: "",
});

function setup(api: Partial<OutboxApi>, opts: { online?: boolean; storage?: MemoryOutboxStorage } = {}) {
  let n = 0;
  let scope = "login-1";
  const accepted: ChannelEvent[] = [];
  const full: OutboxApi = {
    upload: vi.fn(async () => ({ id: `f${++n}` })),
    send: vi.fn(async (_p, id) => event(id)),
    receipt: vi.fn(async () => null),
    ...api,
  };
  const storage = opts.storage ?? new MemoryOutboxStorage();
  const box = new ChannelOutbox({
    api: full,
    storage,
    projectId: "p",
    userId: "u1",
    teamId: "t",
    scope: () => scope,
    onAccepted: (e) => accepted.push(e),
    isOnline: () => opts.online ?? true,
    newId: () => `id${n++}`,
  });
  return { box, api: full, storage, accepted, setScope: (s: string) => (scope = s) };
}

const blob = (s: string) => new Blob([s], { type: "text/plain" });

describe("ChannelOutbox", () => {
  it("sends with a client id and drops the message when the server keeps it", async () => {
    const s = setup({});
    await s.box.send("  hi  ");
    expect(s.api.send).toHaveBeenCalledWith("p", "id0", "hi", []);
    expect(s.box.getSnapshot()).toEqual([]);
    expect(s.accepted.map((e) => e.payload.clientId)).toEqual(["id0"]);
    expect(await s.storage.load("u1", "t", "p")).toEqual([]);
  });

  it("marks a refused message failed and a timeout unknown", async () => {
    const refused = setup({ send: vi.fn(async () => Promise.reject(new ApiError(413, "too big"))) });
    await refused.box.send("a");
    expect(refused.box.getSnapshot()[0].status).toBe("failed");

    const timeout = setup({ send: vi.fn(async () => Promise.reject(new TypeError("network"))) });
    await timeout.box.send("a");
    expect(timeout.box.getSnapshot()[0].status).toBe("unknown");

    const offline = setup({ send: vi.fn(async () => Promise.reject(new TypeError("network"))) }, { online: false });
    await offline.box.send("a");
    expect(offline.box.getSnapshot()[0].status).toBe("failed");

    const upload = setup({ upload: vi.fn(async () => Promise.reject(new ApiError(503, "x"))) });
    await upload.box.send("a", [{ blob: blob("x"), name: "x.txt" }]);
    expect(upload.box.getSnapshot()[0].status).toBe("failed");
  });

  it("reads the receipt before it sends an unknown message again", async () => {
    let fail = true;
    const send = vi.fn(async (_p: string, id: string) => {
      if (fail) throw new ApiError(502, "bad gateway");
      return event(id);
    });
    const receipt = vi.fn(async (_p: string, id: string) => event(id));
    const s = setup({ send, receipt });
    await s.box.send("a");
    expect(s.box.getSnapshot()[0].status).toBe("unknown");
    fail = false;
    await s.box.retry("id0");
    expect(receipt).toHaveBeenCalledTimes(1);
    expect(send).toHaveBeenCalledTimes(1);
    expect(s.box.getSnapshot()).toEqual([]);
  });

  it("sends again with the same id when the receipt says the server has none", async () => {
    let fail = true;
    const send = vi.fn(async (_p: string, id: string) => {
      if (fail) throw new ApiError(500, "x");
      return event(id);
    });
    const s = setup({ send });
    await s.box.send("a");
    fail = false;
    await s.box.retry("id0");
    expect(send.mock.calls.map((c) => c[1])).toEqual(["id0", "id0"]);
    expect(s.box.getSnapshot()).toEqual([]);
  });

  it("does not upload a file again on retry", async () => {
    let fail = true;
    const send = vi.fn(async (_p: string, id: string) => {
      if (fail) throw new ApiError(400, "x");
      return event(id);
    });
    const s = setup({ send });
    await s.box.send("a", [{ blob: blob("1"), name: "1.txt" }, { blob: blob("2"), name: "2.txt" }]);
    expect(s.box.getSnapshot()[0].status).toBe("failed");
    fail = false;
    await s.box.retry(s.box.getSnapshot()[0].id);
    expect(s.api.upload).toHaveBeenCalledTimes(2);
    expect(send.mock.calls[1][3]).toEqual(send.mock.calls[0][3]);
  });

  it("turns a message that was sending when the page closed into unknown", async () => {
    const storage = new MemoryOutboxStorage();
    await storage.save({
      id: "old", projectId: "p", userId: "u1", teamId: "t", createdAt: 1, text: "a", files: [], status: "sending",
    });
    await storage.save({
      id: "other", projectId: "p", userId: "u2", teamId: "t", createdAt: 1, text: "b", files: [], status: "failed",
    });
    const s = setup({}, { storage });
    await s.box.restore();
    expect(s.box.getSnapshot().map((i) => [i.id, i.status])).toEqual([["old", "unknown"]]);
  });

  it("stops a send when the login changes and keeps the message", async () => {
    let release!: () => void;
    const s = setup({
      upload: vi.fn(async () => {
        await new Promise<void>((r) => (release = r));
        return { id: "f" };
      }),
    });
    const p = s.box.send("a", [{ blob: blob("1"), name: "1.txt" }, { blob: blob("2"), name: "2.txt" }])!;
    await new Promise((r) => setTimeout(r, 0));
    s.setScope("login-2");
    release();
    await p;
    expect(s.api.send).not.toHaveBeenCalled();
    expect(s.api.upload).toHaveBeenCalledTimes(1);
    expect(s.box.getSnapshot()[0].status).toBe("failed");
  });

  it("sends one message at a time and drops what the channel already shows", async () => {
    const s = setup({ send: vi.fn(async () => Promise.reject(new ApiError(500, "x"))) });
    const first = s.box.send("a");
    expect(s.box.send("b")).toBeNull();
    await first;
    s.box.reconcile(sentClientIds([event("id0", "someone-else"), event("zzz")], "u1"));
    expect(s.box.getSnapshot()).toHaveLength(1);
    s.box.reconcile(sentClientIds([event("id0")], "u1"));
    expect(s.box.getSnapshot()).toHaveLength(0);
  });

  it("preserves replyTo metadata across retries and reloads", async () => {
    const storage = new MemoryOutboxStorage();
    let fail = true;
    const send = vi.fn(async (_p: string, id: string) => {
      if (fail) throw new ApiError(400, "retryable");
      return event(id);
    });
    const s = setup({ send }, { storage });
    await s.box.send("CSV only", [], { seq: 12, part: 2, quote: "Which format?" });
    expect(send).toHaveBeenCalledWith("p", "id0", "CSV only", [], { seq: 12, part: 2, quote: "Which format?" });
    expect(s.box.getSnapshot()[0].replyTo).toEqual({ seq: 12, part: 2, quote: "Which format?" });

    const reloaded = setup({ send }, { storage });
    await reloaded.box.restore();
    expect(reloaded.box.getSnapshot()[0].replyTo).toEqual({ seq: 12, part: 2, quote: "Which format?" });

    fail = false;
    await reloaded.box.retry("id0");
    expect(send).toHaveBeenLastCalledWith("p", "id0", "CSV only", [], { seq: 12, part: 2, quote: "Which format?" });
    expect(reloaded.box.getSnapshot()).toEqual([]);
  });
});
