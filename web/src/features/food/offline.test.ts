import "fake-indexeddb/auto";

import { beforeEach, describe, expect, it, vi } from "vitest";

import {
  clearFoodQueueForTests,
  countQueuedOps,
  enqueueFoodOp,
  flushFoodQueue,
  isFoodOpStale,
  listFoodOps,
  removeFoodOp,
} from "./offline";

beforeEach(async () => {
  await clearFoodQueueForTests();
});

describe("food offline queue", () => {
  it("counts queued entries per space", async () => {
    const now = Date.now();
    await enqueueFoodOp({ opId: "op-1", at: now, kind: "shopping.bought", label: "морковь", spaceId: "s" });
    await enqueueFoodOp({ opId: "op-2", at: now, kind: "shopping.bought", label: "хлеб", spaceId: "other" });
    await enqueueFoodOp({ opId: "op-3", at: now, kind: "pantry.adjust", label: "молоко", spaceId: "s" });

    expect(await countQueuedOps("s")).toBe(2);
    expect(await countQueuedOps("other")).toBe(1);
    expect(await countQueuedOps("missing")).toBe(0);
  });

  it("applies marks after reconnect in queue order", async () => {
    const now = Date.now();
    await enqueueFoodOp({ opId: "op-1", at: now - 2000, kind: "shopping.bought", label: "морковь", spaceId: "s" });
    await enqueueFoodOp({ opId: "op-2", at: now - 1000, kind: "shopping.bought", label: "хлеб", spaceId: "s" });

    const seen: string[] = [];
    const run = vi.fn(async (op: { opId: string }) => {
      seen.push(op.opId);
    });
    const notify = vi.fn();
    await flushFoodQueue({ run, notify });

    expect(seen).toEqual(["op-1", "op-2"]);
    expect(await listFoodOps()).toEqual([]);
    expect(notify).not.toHaveBeenCalled();
  });

  it("drops operations older than 7 days with a message", async () => {
    const now = Date.now();
    await enqueueFoodOp({ opId: "op-old", at: now - 8 * 24 * 60 * 60 * 1000, kind: "pantry.adjust", label: "молоко +1", spaceId: "s" });

    const run = vi.fn();
    const notify = vi.fn();
    await flushFoodQueue({ run, notify }, now);

    expect(run).not.toHaveBeenCalled();
    expect(notify).toHaveBeenCalledTimes(1);
    expect(String(notify.mock.calls[0]?.[0])).toMatch(/старше 7 дней/);
    expect(await listFoodOps()).toEqual([]);
    expect(isFoodOpStale({ opId: "x", at: now - 8 * 24 * 60 * 60 * 1000, kind: "pantry.adjust", label: "x", spaceId: "s" }, now)).toBe(
      true,
    );
  });

  it("reports an operation on a deleted row and keeps the order", async () => {
    const now = Date.now();
    await enqueueFoodOp({ opId: "op-gone", at: now - 2000, kind: "pantry.adjust", label: "молоко", spaceId: "s" });
    await enqueueFoodOp({ opId: "op-next", at: now - 1000, kind: "pantry.adjust", label: "хлеб", spaceId: "s" });

    const run = vi.fn(async (op: { opId: string }) => {
      if (op.opId === "op-gone") {
        throw { code: "row_deleted", message: "строка удалена" };
      }
    });
    const notify = vi.fn();
    await flushFoodQueue({ run, notify });

    expect(notify).toHaveBeenCalledTimes(1);
    expect(String(notify.mock.calls[0]?.[0])).toMatch(/Строка удалена/);
    expect(run).toHaveBeenCalledTimes(2);
    expect(await listFoodOps()).toEqual([]);
  });

  it("replaces a repeat with the same op id and removes entries", async () => {
    const now = Date.now();
    await enqueueFoodOp({ opId: "op-1", at: now - 1000, kind: "pantry.adjust", label: "первая", spaceId: "s" });
    await enqueueFoodOp({ opId: "op-1", at: now - 1000, kind: "pantry.adjust", label: "вторая", spaceId: "s" });
    expect(await listFoodOps()).toHaveLength(1);

    await removeFoodOp("op-1");
    expect(await listFoodOps()).toEqual([]);
  });
});
