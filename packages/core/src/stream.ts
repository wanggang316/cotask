/**
 * One server-sent events stream that follows the rules of ADR 0017, the same
 * rules as `StreamConnection` of the iOS app:
 *
 * - every open, but the first unless `resyncOnFirstOpen`, calls `resync`,
 *   because events are lost while the stream is down;
 * - a loss pauses 1, 2, 4 … 30 seconds with ±20 % jitter; a connection that
 *   stayed open `stableAfterMs` starts the pauses again;
 * - no bytes for `idleTimeoutMs` closes a half-open connection (the server
 *   sends a keepalive every 15 seconds);
 * - `wake()` (page visible again, network back) connects again at once;
 * - 401 goes to `onUnauthorized` with the token that opened the stream and
 *   stops; any other 4xx calls `resync` once and stops.
 *
 * Unlike `EventSource`, it sees the status of the response and sends the
 * token in the Authorization header instead of the URL.
 */

export interface StreamPolicy {
  initialDelayMs: number;
  maxDelayMs: number;
  stableAfterMs: number;
  idleTimeoutMs: number;
  jitter: (ms: number) => number;
}

export const defaultStreamPolicy: StreamPolicy = {
  initialDelayMs: 1000,
  maxDelayMs: 30_000,
  stableAfterMs: 10_000,
  idleTimeoutMs: 45_000,
  jitter: (ms) => ms * (0.8 + Math.random() * 0.4),
};

export type StreamEnd = { kind: "closed" } | { kind: "expired" } | { kind: "rejected"; status: number };

export interface StreamHandlers {
  /** Called with the name and data of each event. */
  onEvent: (event: string, data: string) => void;
  /** Reads the state that the stream reports changes of. */
  resync?: () => void;
  resyncOnFirstOpen?: boolean;
  /** Called once when the stream ends for good, but not on `close()`. */
  onEnd?: (end: StreamEnd) => void;
}

export interface StreamDeps {
  url: string;
  headers: () => Record<string, string>;
  fetch: typeof fetch;
  /** The token that the request carried, to tell a late 401 from a current one. */
  onUnauthorized: (token: string | null) => void;
  policy?: Partial<StreamPolicy>;
  sleep?: (ms: number, signal: AbortSignal) => Promise<void>;
  now?: () => number;
}

export interface StreamHandle {
  close(): void;
  /** Connects again at once, skipping the pause. */
  wake(): void;
}

const abortableSleep = (ms: number, signal: AbortSignal): Promise<void> =>
  new Promise((resolve) => {
    if (signal.aborted) return resolve();
    const t = setTimeout(done, ms);
    function done() {
      clearTimeout(t);
      signal.removeEventListener("abort", done);
      resolve();
    }
    signal.addEventListener("abort", done);
  });

/** Splits a server-sent events body into events. Comment lines count as activity only. */
export class SseParser {
  private buffer = "";
  private event = "";
  private data: string[] = [];
  lastEventId: string | null = null;

  constructor(private readonly emit: (event: string, data: string) => void) {}

  push(chunk: string): void {
    this.buffer += chunk;
    let i: number;
    while ((i = this.buffer.search(/\r\n|\r|\n/)) >= 0) {
      const line = this.buffer.slice(0, i);
      const nl = this.buffer[i] === "\r" && this.buffer[i + 1] === "\n" ? 2 : 1;
      this.buffer = this.buffer.slice(i + nl);
      this.line(line);
    }
  }

  private line(line: string): void {
    if (line === "") {
      if (this.data.length > 0) this.emit(this.event || "message", this.data.join("\n"));
      this.event = "";
      this.data = [];
      return;
    }
    if (line.startsWith(":")) return;
    const colon = line.indexOf(":");
    const field = colon < 0 ? line : line.slice(0, colon);
    let value = colon < 0 ? "" : line.slice(colon + 1);
    if (value.startsWith(" ")) value = value.slice(1);
    if (field === "event") this.event = value;
    else if (field === "data") this.data.push(value);
    else if (field === "id") this.lastEventId = value;
  }
}

export function openStream(deps: StreamDeps, handlers: StreamHandlers): StreamHandle {
  const policy = { ...defaultStreamPolicy, ...deps.policy };
  const sleep = deps.sleep ?? abortableSleep;
  const now = deps.now ?? Date.now;
  const closed = new AbortController();
  let wakeup = new AbortController();
  let lastEventId: string | null = null;

  const end = (e: StreamEnd) => {
    if (closed.signal.aborted) return;
    closed.abort();
    handlers.onEnd?.(e);
  };

  async function run(): Promise<void> {
    let delay = policy.initialDelayMs;
    let opens = 0;
    while (!closed.signal.aborted) {
      let woke = false;
      const attempt = new AbortController();
      const abortAttempt = () => attempt.abort();
      closed.signal.addEventListener("abort", abortAttempt);
      const wakeSignal = wakeup.signal;
      const onWake = () => {
        woke = true;
        attempt.abort();
      };
      wakeSignal.addEventListener("abort", onWake);
      let idleTimer: ReturnType<typeof setTimeout> | undefined;
      const touch = () => {
        clearTimeout(idleTimer);
        idleTimer = setTimeout(abortAttempt, policy.idleTimeoutMs);
      };
      try {
        const headers: Record<string, string> = { ...deps.headers(), Accept: "text/event-stream" };
        if (lastEventId !== null) headers["Last-Event-ID"] = lastEventId;
        const token = headers["Authorization"]?.replace(/^Bearer /, "") ?? null;
        const res = await deps.fetch(deps.url, { headers, signal: attempt.signal, cache: "no-store" });
        if (res.status >= 400 && res.status < 500) {
          void res.body?.cancel().catch(() => {});
          handlers.resync?.();
          if (res.status === 401) {
            deps.onUnauthorized(token);
            end({ kind: "expired" });
          } else {
            end({ kind: "rejected", status: res.status });
          }
          return;
        }
        if (res.status !== 200 || !res.body) {
          void res.body?.cancel().catch(() => {});
          throw new Error(`stream ${res.status}`);
        }
        const openedAt = now();
        opens += 1;
        if (opens > 1 || handlers.resyncOnFirstOpen) handlers.resync?.();
        touch();
        const parser = new SseParser((event, data) => {
          if (!closed.signal.aborted) handlers.onEvent(event, data);
        });
        const reader = res.body.getReader();
        const decoder = new TextDecoder();
        for (;;) {
          const { done, value } = await reader.read();
          if (done) break;
          touch();
          parser.push(decoder.decode(value, { stream: true }));
          if (parser.lastEventId !== null) lastEventId = parser.lastEventId;
        }
        if (now() - openedAt >= policy.stableAfterMs) delay = policy.initialDelayMs;
      } catch {
        // A lost connection, a timeout or a wake: decided below.
      } finally {
        clearTimeout(idleTimer);
        closed.signal.removeEventListener("abort", abortAttempt);
        wakeSignal.removeEventListener("abort", onWake);
      }
      if (closed.signal.aborted) return;
      if (woke || wakeup.signal.aborted) {
        wakeup = new AbortController();
        delay = policy.initialDelayMs;
        continue;
      }
      const pauseWake = wakeup.signal;
      const pause = new AbortController();
      const stopPause = () => pause.abort();
      pauseWake.addEventListener("abort", stopPause);
      closed.signal.addEventListener("abort", stopPause);
      await sleep(policy.jitter(delay), pause.signal);
      pauseWake.removeEventListener("abort", stopPause);
      closed.signal.removeEventListener("abort", stopPause);
      if (pauseWake.aborted) {
        wakeup = new AbortController();
        delay = policy.initialDelayMs;
      } else {
        delay = Math.min(delay * 2, policy.maxDelayMs);
      }
    }
  }

  void run();
  return {
    close: () => closed.abort(),
    wake: () => wakeup.abort(),
  };
}
