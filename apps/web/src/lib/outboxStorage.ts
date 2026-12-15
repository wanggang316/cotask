import { MemoryOutboxStorage, outboxItemOf, type OutboxItem, type OutboxKind, type OutboxStorage } from "@cotask/core";

const DB = "cotask-outbox";
const STORE = "channel";

function request<T>(r: IDBRequest<T>): Promise<T> {
  return new Promise((resolve, reject) => {
    r.onsuccess = () => resolve(r.result);
    r.onerror = () => reject(r.error);
  });
}

/**
 * Keeps unsent messages, files included, across reloads (ADR 0017).
 * IndexedDB holds Blobs, which localStorage cannot.
 */
class IndexedDbOutboxStorage implements OutboxStorage {
  private db: Promise<IDBDatabase>;

  constructor() {
    this.db = new Promise((resolve, reject) => {
      const open = indexedDB.open(DB, 1);
      open.onupgradeneeded = () => open.result.createObjectStore(STORE, { keyPath: "id" });
      open.onsuccess = () => resolve(open.result);
      open.onerror = () => reject(open.error);
    });
  }

  private async store(mode: IDBTransactionMode): Promise<IDBObjectStore> {
    return (await this.db).transaction(STORE, mode).objectStore(STORE);
  }

  async load(userId: string, teamId: string, projectId: string, kind?: OutboxKind): Promise<OutboxItem[]> {
    const all = await request((await this.store("readonly")).getAll() as IDBRequest<OutboxItem[]>);
    return all.filter((i) => outboxItemOf(i, userId, teamId, projectId, kind));
  }

  async save(item: OutboxItem): Promise<void> {
    await request((await this.store("readwrite")).put(item));
  }

  async remove(id: string): Promise<void> {
    await request((await this.store("readwrite")).delete(id));
  }
}

let storage: OutboxStorage | null = null;

/** The outbox storage of the page: IndexedDB, or memory where it is missing. */
export function outboxStorage(): OutboxStorage {
  if (!storage) {
    storage = typeof indexedDB === "undefined" ? new MemoryOutboxStorage() : new IndexedDbOutboxStorage();
  }
  return storage;
}
