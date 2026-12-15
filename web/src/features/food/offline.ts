// Offline queue of the «Дома» and «Купить» marks (DESIGN §6, §13): every
// change carries `op_id`, waits in IndexedDB (`idb`) and is sent in order
// after reconnect. Entries older than 7 days are dropped with a message.

import { openDB, type DBSchema, type IDBPDatabase } from "idb";

/** A queued change with its stable operation id. */
export interface FoodQueuedOp {
  opId: string;
  at: number;
  kind:
    | "pantry.adjust"
    | "pantry.patch"
    | "pantry.create"
    | "pantry.delete"
    | "shopping.bought"
    | "shopping.override"
    | "shopping.manual.adjust"
    | "shopping.manual.create"
    | "shopping.manual.delete";
  label: string;
  run: () => Promise<unknown>;
}

/** Stored form: the runner is injected back by `flushFoodQueue`. */
export interface StoredFoodOp {
  opId: string;
  at: number;
  kind: FoodQueuedOp["kind"];
  label: string;
  spaceId: string;
  week?: string;
  targetId?: string;
  productKey?: string;
  delta?: number;
  body?: Record<string, unknown>;
}

interface FoodQueueDB extends DBSchema {
  ops: {
    key: string;
    value: StoredFoodOp;
  };
}

const DB_NAME = "food-offline";
const STORE = "ops";

/** Operations older than 7 days never reach the server (DESIGN §6). */
export const FOOD_QUEUE_TTL_MS = 7 * 24 * 60 * 60 * 1000;

let dbPromise: Promise<IDBPDatabase<FoodQueueDB>> | null = null;
let memoryOps: StoredFoodOp[] | null = null;

function memoryDB(): StoredFoodOp[] {
  if (!memoryOps) {
    memoryOps = [];
  }
  return memoryOps;
}

/** Opens the queue database; falls back to memory when IndexedDB is missing. */
function queueDB(): Promise<IDBPDatabase<FoodQueueDB> | null> {
  if (typeof indexedDB === "undefined") {
    return Promise.resolve(null);
  }
  if (!dbPromise) {
    dbPromise = openDB<FoodQueueDB>(DB_NAME, 1, {
      upgrade(db) {
        db.createObjectStore(STORE, { keyPath: "opId" });
      },
    }).catch(() => {
      dbPromise = null;
      return null as unknown as IDBPDatabase<FoodQueueDB>;
    });
  }
  return dbPromise;
}

/** Queues an offline change under its `op_id`; a repeat replaces the entry. */
export async function enqueueFoodOp(op: StoredFoodOp): Promise<void> {
  const db = await queueDB();
  if (!db) {
    const store = memoryDB();
    const at = store.findIndex((entry) => entry.opId === op.opId);
    if (at >= 0) {
      store[at] = op;
    } else {
      store.push(op);
    }
    return;
  }
  await db.put(STORE, op);
}

/** Queued entries in the order they were made. */
export async function listFoodOps(): Promise<StoredFoodOp[]> {
  const db = await queueDB();
  if (!db) {
    return [...memoryDB()].sort((a, b) => a.at - b.at);
  }
  const all = await db.getAll(STORE);
  return all.sort((a, b) => a.at - b.at);
}

/** How many queued entries belong to one space. */
export async function countQueuedOps(spaceId: string): Promise<number> {
  return (await listFoodOps()).filter((op) => op.spaceId === spaceId).length;
}

/** Shared offline wording of the «Дома» and «Купить» panels. */
export const OFFLINE_MARKS_TEXT = "Без сети: отметки сохраняются и отправятся, когда появится связь.";
export const OFFLINE_QUEUE_TEXT = "Отметки уйдут по порядку, старше 7 дней — с сообщением.";

/** Drops one entry after it was sent (or dropped as stale). */
export async function removeFoodOp(opId: string): Promise<void> {
  const db = await queueDB();
  if (!db) {
    memoryOps = memoryDB().filter((entry) => entry.opId !== opId);
    return;
  }
  await db.delete(STORE, opId);
}

/** True when the queued entry is older than 7 days and must be dropped. */
export function isFoodOpStale(op: StoredFoodOp, now: number = Date.now()): boolean {
  return now - op.at > FOOD_QUEUE_TTL_MS;
}

export interface FoodQueueRunner {
  /** Finds the queued entry by its `op_id` and sends it; rejects like the API. */
  run: (op: StoredFoodOp) => Promise<unknown>;
  /** Shows one message per dropped or rejected entry. */
  notify: (message: string) => void | Promise<unknown>;
}

function conflictCode(cause: unknown): string | null {
  if (cause !== null && typeof cause === "object") {
    const record = cause as Record<string, unknown>;
    const code = record["code"];
    if (typeof code === "string") {
      return code;
    }
    const error = record["error"];
    if (error !== null && typeof error === "object") {
      const nested = (error as Record<string, unknown>)["code"];
      if (typeof nested === "string") {
        return nested;
      }
    }
  }
  return null;
}

/** True for the API answer «the row is gone» (404 `row_deleted`). */
export function isRowDeletedError(cause: unknown): boolean {
  const code = conflictCode(cause);
  if (code === "row_deleted") {
    return true;
  }
  if (cause instanceof Error && cause.message.includes("row_deleted")) {
    return true;
  }
  return false;
}

/**
 * Sends the queue in order after reconnect: stale entries are dropped with a
 * message, an operation on a deleted row reports «строка удалена», other
 * failures stop the flush so the order is kept.
 */
export async function flushFoodQueue(runner: FoodQueueRunner, now: number = Date.now()): Promise<void> {
  const ops = await listFoodOps();
  for (const op of ops) {
    if (isFoodOpStale(op, now)) {
      await runner.notify(`Не отправлено (старше 7 дней): ${op.label}`);
      await removeFoodOp(op.opId);
      continue;
    }
    try {
      await runner.run(op);
      await removeFoodOp(op.opId);
    } catch (cause) {
      if (isRowDeletedError(cause)) {
        await runner.notify(`Строка удалена: ${op.label}`);
        await removeFoodOp(op.opId);
        continue;
      }
      throw cause;
    }
  }
}

/** Clears the queue; used only in tests. */
export async function clearFoodQueueForTests(): Promise<void> {
  memoryOps = [];
  const db = await queueDB();
  if (db) {
    await db.clear(STORE);
  }
}
