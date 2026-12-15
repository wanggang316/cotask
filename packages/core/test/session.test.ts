import { describe, expect, it, vi } from "vitest";
import { ApiClient, SseParser, openStream, type StreamEnd } from "../src";

/** A response that sends the chunks and then stays open until aborted, when `hold` is set. */
function sse(chunks: string[], { hold = false, signal }: { hold?: boolean; signal?: AbortSignal } = {}): Response {
  const enc = new TextEncoder();
  const body = new ReadableStream<Uint8Array>({
    start(c) {
      for (const ch of chunks) c.enqueue(enc.encode(ch));
      if (!hold) c.close();
      signal?.addEventListener("abort", () => c.error(new DOMException("aborted", "AbortError")));
    },
  });
  return new Response(body, { status: 200, headers: { "Content-Type": "text/event-stream" } });
}

type Reply = { status: number; chunks?: string[]; hold?: boolean };

function scriptedFetch(replies: Reply[]) {
  const calls: { url: string; headers: Record<string, string> }[] = [];
  const fn = vi.fn(async (url: string | URL | Request, init?: RequestInit) => {
    calls.push({ url: String(url), headers: { ...(init?.headers as Record<string, string>) } });
    const r = replies.shift() ?? { status: 404 };
    if (r.status !== 200) return new Response("", { status: r.status });
    return sse(r.chunks ?? [], { hold: r.hold, signal: init?.signal ?? undefined });
  });
  return { fetch: fn as unknown as typeof fetch, calls };
}

function run(replies: Reply[], opts: { resyncOnFirstOpen?: boolean; idleTimeoutMs?: number; stableAfterMs?: number } = {}) {
  const { fetch, calls } = scriptedFetch(replies);
  const pauses: number[] = [];
  const events: string[] = [];
  let resyncs = 0;
  const unauthorized: (string | null)[] = [];
  let resolveEnd!: (e: StreamEnd) => void;
  const ended = new Promise<StreamEnd>((r) => (resolveEnd = r));
  const handle = openStream(
    {
      url: "https://cotask.test/api/projects/stream",
      headers: () => ({ Authorization: "Bearer t1" }),
      fetch,
      onUnauthorized: (t) => unauthorized.push(t),
      policy: {
        jitter: (ms) => ms,
        idleTimeoutMs: opts.idleTimeoutMs ?? 45_000,
        stableAfterMs: opts.stableAfterMs ?? 10_000,
      },
      sleep: async (ms) => {
        pauses.push(ms);
      },
    },
    {
      onEvent: (e, d) => events.push(`${e} ${d}`),
      resync: () => (resyncs += 1),
      resyncOnFirstOpen: opts.resyncOnFirstOpen,
      onEnd: resolveEnd,
    },
  );
  return { handle, ended, calls, pauses, events, unauthorized, resyncs: () => resyncs };
}

describe("SseParser", () => {
  it("joins data lines, skips comments and keeps the last id", () => {
    const out: string[] = [];
    const p = new SseParser((e, d) => out.push(`${e}|${d}`));
    p.push(":keepalive\n\nevent: changed\ndata: a\r\ndata: b\n\nid: 7\nda");
    p.push("ta: x\n\n");
    expect(out).toEqual(["changed|a\nb", "message|x"]);
    expect(p.lastEventId).toBe("7");
  });
});

describe("openStream", () => {
  it("reads the snapshot on every reopen but the first", async () => {
    const s = run([{ status: 200, chunks: ["event: changed\ndata: {}\n\n"] }, { status: 200 }, { status: 404 }]);
    expect(await s.ended).toEqual({ kind: "rejected", status: 404 });
    expect(s.resyncs()).toBe(2);
    expect(s.events).toEqual(["changed {}"]);
    expect(s.pauses).toEqual([1000, 2000]);
  });

  it("reads the snapshot on the first open when asked", async () => {
    const s = run([{ status: 200 }, { status: 403 }], { resyncOnFirstOpen: true });
    await s.ended;
    expect(s.resyncs()).toBe(2);
  });

  it("doubles the pause up to the cap and starts again after a stable connection", async () => {
    const fails = Array.from({ length: 7 }, () => ({ status: 503 }));
    const s = run([...fails, { status: 404 }]);
    await s.ended;
    expect(s.pauses).toEqual([1000, 2000, 4000, 8000, 16000, 30000, 30000]);

    const t = run([{ status: 503 }, { status: 503 }, { status: 200 }, { status: 503 }, { status: 404 }], {
      stableAfterMs: 0,
    });
    await t.ended;
    expect(t.pauses).toEqual([1000, 2000, 1000, 2000]);
  });

  it("keeps the pause growing when a connection closes at once", async () => {
    const s = run([{ status: 503 }, { status: 200 }, { status: 503 }, { status: 404 }]);
    await s.ended;
    expect(s.pauses).toEqual([1000, 2000, 4000]);
  });

  it("reports 401 with the token that opened the stream and stops", async () => {
    const s = run([{ status: 401 }, { status: 200 }]);
    expect(await s.ended).toEqual({ kind: "expired" });
    expect(s.unauthorized).toEqual(["t1"]);
    expect(s.calls).toHaveLength(1);
    expect(s.pauses).toEqual([]);
  });

  it("closes an idle connection and opens it again", async () => {
    const s = run([{ status: 200, chunks: [":keepalive\n\n"], hold: true }, { status: 404 }], { idleTimeoutMs: 50 });
    expect(await s.ended).toEqual({ kind: "rejected", status: 404 });
    expect(s.calls).toHaveLength(2);
    expect(s.pauses).toEqual([1000]);
  });

  it("reconnects at once on a wake and resumes after the last event", async () => {
    const s = run([{ status: 200, chunks: ["id: 42\nevent: status\ndata: {}\n\n"], hold: true }, { status: 404 }]);
    await new Promise((r) => setTimeout(r, 20));
    s.handle.wake();
    await s.ended;
    expect(s.pauses).toEqual([]);
    expect(s.calls[1].headers["Last-Event-ID"]).toBe("42");
    expect(s.calls[0].headers["Authorization"]).toBe("Bearer t1");
    expect(s.calls[0].url).not.toContain("token=");
  });

  it("stops without onEnd when closed", async () => {
    const onEnd = vi.fn();
    const { fetch, calls } = scriptedFetch([{ status: 200, hold: true }]);
    const h = openStream(
      { url: "https://x/s", headers: () => ({}), fetch, onUnauthorized: () => {} },
      { onEvent: () => {}, onEnd },
    );
    await new Promise((r) => setTimeout(r, 20));
    h.close();
    await new Promise((r) => setTimeout(r, 20));
    expect(onEnd).not.toHaveBeenCalled();
    expect(calls).toHaveLength(1);
  });
});

describe("ApiClient 401", () => {
  function client(status: number) {
    let token: string | null = "first";
    const onUnauthorized = vi.fn(() => (token = null));
    let release!: () => void;
    const gate = new Promise<void>((r) => (release = r));
    const fetch = (async () => {
      await gate;
      return new Response(JSON.stringify({ error: "x" }), { status });
    }) as unknown as typeof globalThis.fetch;
    const api = new ApiClient({ baseUrl: "https://cotask.test/api", getToken: () => token, fetch, onUnauthorized });
    return { api, onUnauthorized, release, setToken: (t: string | null) => (token = t) };
  }

  it("reports a 401 of the current login once", async () => {
    const c = client(401);
    const a = c.api.auth.me().catch(() => {});
    const b = c.api.auth.me().catch(() => {});
    c.release();
    await Promise.all([a, b]);
    expect(c.onUnauthorized).toHaveBeenCalledTimes(1);
  });

  it("ignores a late 401 of an earlier login", async () => {
    const c = client(401);
    const late = c.api.auth.me().catch(() => {});
    c.setToken("second");
    c.release();
    await late;
    expect(c.onUnauthorized).not.toHaveBeenCalled();
  });

  it("does not report a 401 of a request without a token", async () => {
    const c = client(401);
    c.setToken(null);
    const p = c.api.auth.me().catch(() => {});
    c.release();
    await p;
    expect(c.onUnauthorized).not.toHaveBeenCalled();
  });
});
