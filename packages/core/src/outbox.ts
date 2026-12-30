import { ApiError } from "./client";
import type { ChannelEvent } from "./schemas";

/**
 * The outbox of one person in one conversation (ADR 0017): the channel of a
 * project, the room of a task or a chat session. The same model as
 * `ChannelStore` and `PendingMessage` of the iOS app:
 *
 * - a message shows at once and is kept on the device until the server has
 *   it, with an id of its own that makes the send idempotent;
 * - `failed` means the server surely has no message (offline, an upload
 *   failed, the server refused it): Retry sends it again;
 * - `unknown` means the server may have it (a timeout, a 5xx, the page
 *   closed while sending): Retry reads the receipt first and sends again
 *   only when the server has no message with the id;
 * - a file that is up keeps its id, so a retry does not upload it again;
 * - a message belongs to the person and the team that wrote it, and is
 *   never sent under another login (`scope`).
 */

export type OutboxStatus = "sending" | "failed" | "unknown";

/** Where a message goes. An item saved before kinds existed is of the channel. */
export type OutboxKind = "channel" | "room" | "chat";

export interface OutboxFile {
  key: string;
  name: string;
  type: string;
  size: number;
  blob: Blob;
  uploadedId?: string;
}

export interface OutboxReplyTo {
  seq: number;
  part?: number;
  quote?: string;
}

export interface OutboxItem {
  id: string;
  kind?: OutboxKind;
  /** The project of the channel, the task of the room or the chat session. */
  projectId: string;
  userId: string;
  teamId: string;
  createdAt: number;
  text: string;
  files: OutboxFile[];
  status: OutboxStatus;
  /** Quoted-reply target for a Home Channel message, preserved across retries. */
  replyTo?: OutboxReplyTo;
}

export interface OutboxStorage {
  load(userId: string, teamId: string, projectId: string, kind?: OutboxKind): Promise<OutboxItem[]>;
  save(item: OutboxItem): Promise<void>;
  remove(id: string): Promise<void>;
}

export interface OutboxApi<E = ChannelEvent> {
  /** Uploads a file; a conversation without files leaves it out. */
  upload?(target: string, blob: Blob, name: string): Promise<{ id: string }>;
  send(target: string, clientId: string, text: string, fileIds: string[], replyTo?: OutboxReplyTo): Promise<E>;
  receipt(target: string, clientId: string): Promise<E | null>;
}

export interface OutboxOptions<E = ChannelEvent> {
  api: OutboxApi<E>;
  storage: OutboxStorage;
  kind?: OutboxKind;
  /** The project of the channel, the task of the room or the chat session. */
  projectId: string;
  userId: string;
  teamId: string;
  /** The current login and team; a send stops when it changes. */
  scope: () => string;
  /** Called with what the server answered for a message that it kept. */
  onAccepted?: (accepted: E) => void;
  /** Checks that an answer is the message of the item. */
  verify?: (accepted: E, item: OutboxItem) => boolean;
  isOnline?: () => boolean;
  newId?: () => string;
  now?: () => number;
}

/** Errors after which the server surely did not keep the message. */
function surelyNotSent(error: unknown, online: boolean): boolean {
  if (!online) return true;
  if (error instanceof ApiError) return [400, 401, 403, 404, 413].includes(error.status);
  return false;
}

class ScopeChanged extends Error {}

export class Outbox<E = ChannelEvent> {
  private items: OutboxItem[] = [];
  private readonly listeners = new Set<() => void>();
  private loadError: string | null = null;
  private readonly o: Required<OutboxOptions<E>>;

  constructor(opts: OutboxOptions<E>) {
    this.o = {
      kind: "channel",
      onAccepted: () => {},
      verify: () => true,
      isOnline: () => globalThis.navigator?.onLine ?? true,
      newId: () => globalThis.crypto.randomUUID(),
      now: Date.now,
      ...opts,
    };
  }

  /** Reads the saved messages. One that was sending when the page closed may have arrived. */
  async restore(): Promise<void> {
    try {
      const saved = await this.o.storage.load(this.o.userId, this.o.teamId, this.o.projectId, this.o.kind);
      const known = new Set(this.items.map((i) => i.id));
      const restored = saved
        .filter((i) => !known.has(i.id))
        .map((i) => (i.status === "sending" ? { ...i, status: "unknown" as const } : i));
      this.set([...this.items, ...restored].sort((a, b) => a.createdAt - b.createdAt));
    } catch {
      this.loadError = "Could not read saved messages.";
      this.emit();
    }
  }

  subscribe = (fn: () => void): (() => void) => {
    this.listeners.add(fn);
    return () => this.listeners.delete(fn);
  };

  getSnapshot = (): readonly OutboxItem[] => this.items;

  get error(): string | null {
    return this.loadError;
  }

  get isSending(): boolean {
    return this.items.some((i) => i.status === "sending");
  }

  /** Starts a message. Returns null when nothing is to be sent or another message is sending. */
  send(
    text: string,
    files: { blob: Blob; name: string; type?: string }[] = [],
    replyTo?: OutboxReplyTo,
  ): Promise<void> | null {
    const trimmed = text.trim();
    if (this.isSending || (trimmed === "" && files.length === 0)) return null;
    if (files.length > 0 && !this.o.api.upload) return null;
    const item: OutboxItem = {
      id: this.o.newId(),
      kind: this.o.kind,
      projectId: this.o.projectId,
      userId: this.o.userId,
      teamId: this.o.teamId,
      createdAt: this.o.now(),
      text: trimmed,
      files: files.map((f, i) => ({
        key: `${i}`,
        name: f.name,
        type: f.type ?? f.blob.type,
        size: f.blob.size,
        blob: f.blob,
      })),
      status: "sending",
      ...(replyTo ? { replyTo } : {}),
    };
    this.set([...this.items, item]);
    return this.deliver(item, false);
  }

  retry(id: string): Promise<void> | null {
    const item = this.items.find((i) => i.id === id);
    if (!item || item.status === "sending" || this.isSending) return null;
    const checkReceipt = item.status === "unknown";
    const next = { ...item, status: "sending" as const };
    this.replace(next);
    return this.deliver(next, checkReceipt);
  }

  async delete(id: string): Promise<void> {
    const item = this.items.find((i) => i.id === id);
    if (!item || item.status === "sending") return;
    await this.drop(id);
  }

  /** Drops the messages whose client ids the conversation already shows. */
  reconcile(sentIds: Iterable<string>): void {
    const sent = new Set(sentIds);
    for (const item of this.items) {
      if (item.status !== "sending" && sent.has(item.id)) void this.drop(item.id);
    }
  }

  private async deliver(original: OutboxItem, checkReceipt: boolean): Promise<void> {
    const scope = this.o.scope();
    const guard = () => {
      if (this.o.scope() !== scope) throw new ScopeChanged();
    };
    let item = original;
    let failure: OutboxStatus = checkReceipt ? "unknown" : "failed";
    try {
      await this.o.storage.save(item).catch(() => {});
      if (checkReceipt) {
        guard();
        const event = await this.o.api.receipt(item.projectId, item.id);
        if (event) return this.accept(event, item);
      }
      failure = "failed";
      const ids: string[] = [];
      for (const f of item.files) {
        if (f.uploadedId) {
          ids.push(f.uploadedId);
          continue;
        }
        guard();
        const upload = this.o.api.upload;
        if (!upload) throw new ApiError(400, "This conversation takes no files.");
        const att = await upload.call(this.o.api, item.projectId, f.blob, f.name);
        item = { ...item, files: item.files.map((x) => (x.key === f.key ? { ...x, uploadedId: att.id } : x)) };
        ids.push(att.id);
        await this.o.storage.save(item).catch(() => {});
        if (this.has(item.id)) this.replace(item);
      }
      guard();
      failure = "unknown";
      let event: E;
      try {
        event = item.replyTo
          ? await this.o.api.send(item.projectId, item.id, item.text, ids, item.replyTo)
          : await this.o.api.send(item.projectId, item.id, item.text, ids);
      } catch (e) {
        if (surelyNotSent(e, this.o.isOnline())) failure = "failed";
        throw e;
      }
      this.accept(event, item);
    } catch (e) {
      if (e instanceof ScopeChanged) failure = failure === "unknown" ? "unknown" : "failed";
      if (!this.has(item.id)) return;
      const next = { ...item, status: failure };
      await this.o.storage.save(next).catch(() => {});
      if (this.has(item.id)) this.replace(next);
    }
  }

  private accept(event: E, item: OutboxItem): void {
    if (!this.o.verify(event, item)) throw new ApiError(500, "The receipt names another message.");
    void this.drop(item.id);
    this.o.onAccepted(event);
  }

  private has(id: string): boolean {
    return this.items.some((i) => i.id === id);
  }

  private async drop(id: string): Promise<void> {
    this.set(this.items.filter((i) => i.id !== id));
    await this.o.storage.remove(id).catch(() => {});
  }

  private replace(item: OutboxItem): void {
    this.set(this.items.map((i) => (i.id === item.id ? item : i)));
  }

  private set(items: OutboxItem[]): void {
    this.items = items;
    this.emit();
  }

  private emit(): void {
    for (const fn of this.listeners) fn();
  }
}

/** Keeps the outbox in memory only, where IndexedDB is not available. */
export class MemoryOutboxStorage implements OutboxStorage {
  private readonly items = new Map<string, OutboxItem>();
  async load(userId: string, teamId: string, projectId: string, kind: OutboxKind = "channel"): Promise<OutboxItem[]> {
    return [...this.items.values()].filter((i) => outboxItemOf(i, userId, teamId, projectId, kind));
  }
  async save(item: OutboxItem): Promise<void> {
    this.items.set(item.id, item);
  }
  async remove(id: string): Promise<void> {
    this.items.delete(id);
  }
}

/** Whether a saved item belongs to the outbox of a person in a conversation. */
export function outboxItemOf(
  i: OutboxItem,
  userId: string,
  teamId: string,
  projectId: string,
  kind: OutboxKind = "channel",
): boolean {
  return i.userId === userId && i.teamId === teamId && i.projectId === projectId && (i.kind ?? "channel") === kind;
}

/** The outbox of a person in the channel of a project. */
export class ChannelOutbox extends Outbox<ChannelEvent> {
  constructor(opts: OutboxOptions<ChannelEvent>) {
    super({
      verify: (e, item) => isOwnMessage(e.payload, opts.userId, item.id),
      ...opts,
      kind: "channel",
    });
  }
}

function isOwnMessage(payload: Record<string, unknown>, userId: string, clientId: string): boolean {
  return payload.userId === userId && payload.clientId === clientId;
}

/** The client ids of the messages of a person in channel or room events. */
export function sentClientIds(
  events: readonly { type: string; payload: Record<string, unknown> | null | undefined }[],
  userId: string,
): string[] {
  const ids: string[] = [];
  for (const e of events) {
    const p = e.payload ?? {};
    if (e.type === "message" && p.userId === userId && typeof p.clientId === "string") ids.push(p.clientId);
  }
  return ids;
}
