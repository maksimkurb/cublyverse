import "fake-indexeddb/auto";

import { QueryClient } from "@tanstack/react-query";
import { renderHook, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { FoodPlanEntry, FoodPlanSummary, FoodProposal } from "../../api/client";
import { resetSessionState, setSessionRefresher, setSessionToken } from "../../auth/session";
import { clearFoodQueueForTests, enqueueFoodOp, listFoodOps } from "./offline";
import {
  acquireFoodStream,
  applyFoodChange,
  applyFoodShopping,
  applyFoodSnapshot,
  isFoodStreamConnected,
  markFoodMutation,
  parseFoodStreamBuffer,
  resetFoodStreamForTests,
  setFoodStreamFetchForTests,
  toastForFoodChange,
  useFoodPresence,
  useFoodToasts,
  FOOD_STREAM_BACKOFF_MS,
  type FoodStreamMessage,
  type FoodStreamSnapshot,
} from "./stream";

const SPACE = "space-1";
const WEEK = "2026-12-14";

function planKey(week: string = WEEK): readonly unknown[] {
  return ["get", "/workspaces/{id}/food/plan", { params: { path: { id: SPACE }, query: { week } } }];
}

function commentsKey(): readonly unknown[] {
  return ["get", "/workspaces/{id}/food/plan/comments", { params: { path: { id: SPACE }, query: { week: WEEK } } }];
}

function pantryKey(): readonly unknown[] {
  return ["get", "/workspaces/{id}/food/pantry", { params: { path: { id: SPACE } } }];
}

function shoppingKey(week: string = WEEK): readonly unknown[] {
  return ["get", "/workspaces/{id}/food/shopping", { params: { path: { id: SPACE }, query: { week } } }];
}

function prefsKey(): readonly unknown[] {
  return ["get", "/workspaces/{id}/food/prefs", { params: { path: { id: SPACE } } }];
}

function meKey(): readonly unknown[] {
  return ["get", "/workspaces/{id}/food/prefs/me", { params: { path: { id: SPACE } } }];
}

function proposalsKey(): readonly unknown[] {
  return ["get", "/workspaces/{id}/food/proposals", { params: { path: { id: SPACE } } }];
}

function planEntry(id: string): FoodPlanEntry {
  return {
    id,
    day: WEEK,
    slot: "dinner",
    recipe_id: "recipe-1",
    title: "Борщ",
    servings: 4,
    cook_mode: "cook",
    leftover_of: null,
    status: "planned",
    version: 3,
    off_schedule: false,
    unsafe_for: [],
    missing_equipment: [],
    warning: null,
    photo: null,
    kcal: null,
    protein: null,
    fat: null,
    carbs: null,
    alternatives: [],
  };
}

function planSummary(): FoodPlanSummary {
  return { total: 0, fiber_high: 0, low_fat: 0, fish: 0, legume: 0 };
}

/** Minimal pending proposal for the snapshot hook test (story F9-4). */
export function streamProposal(): FoodProposal {
  return {
    id: "p-1",
    workspace_id: SPACE,
    author_id: "user-1",
    author_name: "Аня",
    source: "voice",
    screen: "week",
    transcript: "замени пятницу",
    explanation: "Заменю ужин пятницы.",
    ops: [{ op: "plan.clear", day: WEEK, slot: "dinner", expect_recipe_id: "recipe-1" }],
    memories: [],
    status: "pending",
    personal_status: "none",
    error: { code: "", op_index: null, reason: "" },
    created_at: "2026-12-14T10:00:00Z",
    apply_until: "2026-12-16T10:00:00Z",
    purge_at: "2027-01-13T10:00:00Z",
    updated_at: "2026-12-14T10:00:00Z",
    can_undo: false,
    undo_restored: 0,
    undo_skipped: [],
  };
}

function frame(message: FoodStreamMessage): string {
  return `data: ${JSON.stringify(message)}\n\n`;
}

function snapshot(sections: Partial<FoodStreamSnapshot> = {}): FoodStreamSnapshot {
  return {
    week: WEEK,
    plan: {
      week: WEEK,
      entries: [],
      summary: { total: 0, fiber_high: 0, low_fat: 0, fish: 0, legume: 0 },
    },
    pantry: { items: [] },
    shopping: { week: WEEK, lines: [] },
    comments: { items: [] },
    prefs: {
      timezone: "Europe/Moscow",
      equipment: [],
      meals: { days: [[], [], [], [], [], [], []] },
      servings: 2,
      servings_auto: true,
      weekday_max_min: 45,
      breakfast_max_min: 20,
      fiber_goal_g: null,
      dinner_to_lunch: false,
      agent_planner: false,
    planner_instructions: "",
      agent_configured: false,
      weekend_max_min: 90,
      cuisines_prefer: [],
      cuisines_avoid: [],
      aisle_order: [],
      onboarded_at: null,
      members: [],
    },
    me: {
      allergens: [],
      never_ingredients: [],
      dislike_ingredients: [],
      never: [],
      dislike: [],
      notes: [],
      notify: { weekly: false, weekly_at: "sun 18:00", morning: false, morning_at: "08:00" },
      onboarded_at: null,
    },
    proposals: [],
    presence: [{ user_id: "user-1", display_name: "Аня" }],
    server_time: "2026-12-14T10:00:00Z",
    ...sections,
  };
}

/** A fetch mock serving the given chunks, then closing the stream. */
function serveChunks(chunks: string[], status = 200) {
  return vi.fn(async () => {
    if (status !== 200) {
      return new Response("no", { status });
    }
    const body = new ReadableStream<Uint8Array>({
      start(controller) {
        const encoder = new TextEncoder();
        for (const chunk of chunks) {
          controller.enqueue(encoder.encode(chunk));
        }
        controller.close();
      },
    });
    return new Response(body, { status, headers: { "Content-Type": "text/event-stream" } });
  });
}

/** A fetch mock serving the chunks and keeping the stream open. */
function serveOpen(chunks: string[]) {
  return vi.fn(async () => {
    const body = new ReadableStream<Uint8Array>({
      start(controller) {
        const encoder = new TextEncoder();
        for (const chunk of chunks) {
          controller.enqueue(encoder.encode(chunk));
        }
        // Left open: the server only closes on listener loss or overflow.
      },
    });
    return new Response(body, { status: 200, headers: { "Content-Type": "text/event-stream" } });
  });
}

/** A fetch mock whose stream never yields, to trip the watchdog. */
function serveSilence() {
  const body = new ReadableStream<Uint8Array>({});
  return vi.fn(async () => new Response(body, { status: 200 }));
}

let client: QueryClient;

beforeEach(async () => {
  client = new QueryClient();
  resetFoodStreamForTests();
  resetSessionState();
  await clearFoodQueueForTests();
  vi.useRealTimers();
});

afterEach(() => {
  resetFoodStreamForTests();
  resetSessionState();
  setFoodStreamFetchForTests(null);
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("food stream frames", () => {
  it("splits frames, joins split chunks and skips garbage", () => {
    const first = frame({ type: "keepalive" });
    const second = frame({ type: "presence", presence: [] });
    const cut = first.length - 4;
    const { messages: head, rest } = parseFoodStreamBuffer(first.slice(0, cut));
    expect(head).toEqual([]);
    const { messages, rest: tail } = parseFoodStreamBuffer(rest + first.slice(cut) + "oops\n\n" + second);
    expect(messages).toHaveLength(2);
    expect(messages[0]).toEqual({ type: "keepalive" });
    expect(messages[1]).toEqual({ type: "presence", presence: [] });
    expect(tail).toBe("");
  });

  it("keeps the incomplete tail for the next chunk", () => {
    const { messages, rest } = parseFoodStreamBuffer("data: {\"type\":");
    expect(messages).toEqual([]);
    expect(rest).toBe("data: {\"type\":");
  });
});

describe("food stream cache", () => {
  it("replaces the cache of the open week with the snapshot", async () => {
    client.setQueryData(planKey(), { week: WEEK, entries: [planEntry("stale")], summary: planSummary() });
    client.setQueryData(pantryKey(), { items: [{ id: "stale" }] });
    client.setQueryData(shoppingKey(), { week: WEEK, lines: [] });
    client.setQueryData(commentsKey(), { items: [] });
    client.setQueryData(prefsKey(), { timezone: "UTC" });
    client.setQueryData(meKey(), { notes: [] });

    const snap = snapshot({
      plan: { week: WEEK, entries: [planEntry("fresh")], summary: { ...planSummary(), total: 1, low_fat: 1 } },
    });
    // The stream stays open: a server close would flap the status to
    // "connecting" while the client takes a new snapshot.
    setFoodStreamFetchForTests(serveOpen([frame({ type: "snapshot", snapshot: snap })]));
    const release = acquireFoodStream(SPACE, WEEK, client);

    await waitFor(() => {
      expect(client.getQueryData(planKey())).toEqual(snap.plan);
    });
    expect(client.getQueryData(pantryKey())).toEqual(snap.pantry);
    expect(client.getQueryData(shoppingKey())).toEqual(snap.shopping);
    expect(client.getQueryData(commentsKey())).toEqual(snap.comments);
    expect(client.getQueryData(prefsKey())).toEqual(snap.prefs);
    expect(client.getQueryData(meKey())).toEqual(snap.me);
    expect(isFoodStreamConnected(SPACE, WEEK)).toBe(true);
    release();
  });

  it("updates the open week only, not the paged one", async () => {
    client.setQueryData(planKey(), { week: WEEK, entries: [planEntry("stale")] });
    client.setQueryData(planKey("2026-12-21"), { week: "2026-12-21", entries: [{ ...planEntry("other"), day: "2026-12-21" }] });
    const snap = snapshot({ plan: { week: WEEK, entries: [planEntry("fresh")], summary: planSummary() } });
    setFoodStreamFetchForTests(serveOpen([frame({ type: "snapshot", snapshot: snap })]));
    const release = acquireFoodStream(SPACE, WEEK, client);

    await waitFor(() => {
      expect(client.getQueryData(planKey())).toEqual(snap.plan);
    });
    expect(client.getQueryData(planKey("2026-12-21"))).toEqual({ week: "2026-12-21", entries: [{ ...planEntry("other"), day: "2026-12-21" }] });
    release();
  });

  it("invalidates precisely the query a change touches", async () => {
    for (const key of [planKey(), shoppingKey(), pantryKey(), commentsKey(), prefsKey(), meKey()]) {
      client.setQueryData(key, { marker: String(key[1]) });
    }
    expect(applyFoodChange(client, SPACE, WEEK, "pantry")).toBe(true);
    expect(client.getQueryState(pantryKey())?.isInvalidated).toBe(true);
    expect(client.getQueryState(planKey())?.isInvalidated).not.toBe(true);
    expect(client.getQueryState(shoppingKey())?.isInvalidated).not.toBe(true);

    expect(applyFoodChange(client, SPACE, WEEK, "plan")).toBe(true);
    expect(client.getQueryState(planKey())?.isInvalidated).toBe(true);

    expect(applyFoodChange(client, SPACE, WEEK, "comment")).toBe(true);
    expect(client.getQueryState(commentsKey())?.isInvalidated).toBe(true);

    // Shared and personal settings share the wire entity.
    expect(applyFoodChange(client, SPACE, WEEK, "prefs")).toBe(true);
    expect(client.getQueryState(prefsKey())?.isInvalidated).toBe(true);
    expect(client.getQueryState(meKey())?.isInvalidated).toBe(true);

    expect(applyFoodChange(client, SPACE, WEEK, "something-new")).toBe(false);
  });

  it("applies the full shopping payload without a refetch", () => {
    client.setQueryData(shoppingKey(), { week: WEEK, lines: [] });
    const list = {
      week: WEEK,
      lines: [
        {
          product_key: "ing:1",
          name: "Свёкла",
          aisle: "produce",
          aisle_name: "Овощи",
          qty: 450,
          unit: "г",
          more: [], no_qty: false, default_unit: null,
          sources: [],
          have: "none" as const,
          manual: [],
          bought: false,
          bought_qty: null,
          bought_unit: null,
          hidden: false,
          edited: false,
        },
      ],
    };
    applyFoodShopping(client, SPACE, list);
    expect(client.getQueryData(shoppingKey())).toEqual(list);
  });

  it("invalidates the proposals list from the stream (F9-4 hook point)", () => {
    client.setQueryData(proposalsKey(), { items: [] });
    applyFoodSnapshot(client, SPACE, snapshot({ proposals: [streamProposal()] }));
    expect(client.getQueryState(proposalsKey())?.isInvalidated).toBe(true);
    expect(applyFoodChange(client, SPACE, WEEK, "proposal")).toBe(true);
  });
});

describe("food stream toasts and presence", () => {
  it("toasts concise Russian texts for others' changes", () => {
    expect(toastForFoodChange("plan")).toBe("План обновлён");
    expect(toastForFoodChange("comment")).toBe("Новый комментарий");
    expect(toastForFoodChange("pantry")).toBe("«Дома» обновлено");
    expect(toastForFoodChange("purchase")).toBe("«Купить» обновлено");
    expect(toastForFoodChange("prefs")).toBe("Настройки обновлены");
    expect(toastForFoodChange("favorite")).toBe("Рецепты обновлены");
    expect(toastForFoodChange("proposal")).toBe("Новое предложение");
    expect(toastForFoodChange("keepalive")).toBe(null);
  });

  it("shows one toast per change, none for our own echo", async () => {
    client.setQueryData(planKey(), { week: WEEK, entries: [] });
    setFoodStreamFetchForTests(
      serveChunks([frame({ type: "snapshot", snapshot: snapshot() }), frame({ type: "change", entity: "plan", op: "upsert" })]),
    );
    const release = acquireFoodStream(SPACE, WEEK, client);
    const { result } = renderHook(() => useFoodToasts());

    await waitFor(() => {
      expect(result.current.map((toast) => toast.text)).toEqual(["План обновлён"]);
    });
    release();
  });

  it("suppresses the echo of our own mutation", async () => {
    client.setQueryData(planKey(), { week: WEEK, entries: [] });
    // Our mutation just went out: the stream echo of it shows no toast.
    markFoodMutation();
    setFoodStreamFetchForTests(
      serveOpen([frame({ type: "snapshot", snapshot: snapshot() }), frame({ type: "change", entity: "plan", op: "upsert" })]),
    );
    const release = acquireFoodStream(SPACE, WEEK, client);
    const { result } = renderHook(() => useFoodToasts());

    await waitFor(() => {
      expect(client.getQueryState(planKey())?.isInvalidated).toBe(true);
    });
    // The change still lands in the cache, but silently.
    expect(result.current).toEqual([]);
    release();
  });

  it("shows stream members in the header hook", async () => {
    setFoodStreamFetchForTests(
      serveChunks([
        frame({ type: "snapshot", snapshot: snapshot({ presence: [{ user_id: "u-1", display_name: "Аня" }] }) }),
        frame({ type: "presence", presence: [{ user_id: "u-2", display_name: "Борис" }] }),
      ]),
    );
    const release = acquireFoodStream(SPACE, WEEK, client);
    const { result } = renderHook(() => useFoodPresence(SPACE, WEEK));

    await waitFor(() => {
      expect(result.current).toEqual([{ user_id: "u-2", display_name: "Борис" }]);
    });
    release();
  });
});

describe("food stream connection", () => {
  it("sends the Bearer token and recovers from a drop with the server state", async () => {
    setSessionToken("token-1");
    const calls: Array<Record<string, string>> = [];
    const first = frame({ type: "snapshot", snapshot: snapshot() });
    const second = frame({
      type: "snapshot",
      snapshot: snapshot({ plan: { week: WEEK, entries: [planEntry("v2")], summary: planSummary() } }),
    });
    let n = 0;
    setFoodStreamFetchForTests(
      vi.fn(async (_url: string, init: RequestInit) => {
        calls.push(Object.fromEntries(new Headers(init.headers).entries()));
        n += 1;
        const chunk = n === 1 ? first : second;
        return new Response(
          new ReadableStream<Uint8Array>({
            start(controller) {
              controller.enqueue(new TextEncoder().encode(chunk));
              controller.close();
            },
          }),
          { status: 200 },
        );
      }),
    );
    client.setQueryData(planKey(), { week: WEEK, entries: [], summary: planSummary() });
    const release = acquireFoodStream(SPACE, WEEK, client);

    // After the drop the client reconnects and the screen equals the server.
    await waitFor(
      () => {
        expect(n).toBeGreaterThanOrEqual(2);
      },
      { timeout: 5000 },
    );
    await waitFor(
      () => {
        expect(client.getQueryData(planKey())).toEqual({ week: WEEK, entries: [planEntry("v2")], summary: planSummary() });
      },
      { timeout: 5000 },
    );
    expect(calls[0]).toMatchObject({ authorization: "Bearer token-1", accept: "text/event-stream" });
    release();
  });

  it("refreshes the session once after a 401", async () => {
    setSessionToken("stale");
    setSessionRefresher(async () => "fresh");
    const seen: string[] = [];
    setFoodStreamFetchForTests(
      vi.fn(async (_url: string, init: RequestInit) => {
        const headers = new Headers(init.headers);
        seen.push(headers.get("authorization") ?? "");
        if (seen.length === 1) {
          return new Response("no", { status: 401 });
        }
        return new Response(
          new ReadableStream<Uint8Array>({
            start(controller) {
              controller.enqueue(new TextEncoder().encode(frame({ type: "snapshot", snapshot: snapshot() })));
              controller.close();
            },
          }),
          { status: 200 },
        );
      }),
    );
    const release = acquireFoodStream(SPACE, WEEK, client);
    await waitFor(() => {
      expect(seen).toEqual(["Bearer stale", "Bearer fresh"]);
    });
    release();
  });

  it("reconnects with backoff 1, 2, 5, 10 s", async () => {
    vi.useFakeTimers();
    const fetchMock = vi.fn(async () => {
      throw new Error("down");
    });
    setFoodStreamFetchForTests(fetchMock);
    const release = acquireFoodStream(SPACE, WEEK, client);
    await vi.advanceTimersByTimeAsync(0);
    expect(fetchMock).toHaveBeenCalledTimes(1);

    const delays = FOOD_STREAM_BACKOFF_MS;
    for (const delay of delays) {
      await vi.advanceTimersByTimeAsync(delay - 1);
      const before = fetchMock.mock.calls.length;
      await vi.advanceTimersByTimeAsync(1);
      expect(fetchMock.mock.calls.length).toBe(before + 1);
    }
    release();
  });

  it("reconnects on its own after 45 s without events", async () => {
    vi.useFakeTimers();
    const fetchMock = serveSilence();
    setFoodStreamFetchForTests(fetchMock);
    const release = acquireFoodStream(SPACE, WEEK, client);
    await vi.advanceTimersByTimeAsync(0);
    expect(fetchMock).toHaveBeenCalledTimes(1);

    // The watchdog drops the silent connection at 45 s; the backoff
    // schedules the reconnect 1 s later.
    await vi.advanceTimersByTimeAsync(44_999);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(1 + 1000);
    expect(fetchMock).toHaveBeenCalledTimes(2);
    release();
  });

  it("closes the stream while the page hides and reopens it", async () => {
    const fetchMock = serveSilence();
    setFoodStreamFetchForTests(fetchMock);
    const release = acquireFoodStream(SPACE, WEEK, client);
    await waitFor(() => {
      expect(fetchMock).toHaveBeenCalledTimes(1);
    });

    Object.defineProperty(document, "hidden", { value: true, configurable: true });
    document.dispatchEvent(new Event("visibilitychange"));
    expect(isFoodStreamConnected(SPACE, WEEK)).toBe(false);

    Object.defineProperty(document, "hidden", { value: false, configurable: true });
    document.dispatchEvent(new Event("visibilitychange"));
    await waitFor(() => {
      expect(fetchMock.mock.calls.length).toBeGreaterThanOrEqual(2);
    });
    release();
  });
});

describe("food stream and the offline queue", () => {
  it("keeps queued ops across a snapshot and signals them for flush", async () => {
    await enqueueFoodOp({ opId: "op-1", at: Date.now(), kind: "shopping.bought", label: "морковь", spaceId: SPACE });
    let resynced = false;
    const listener = () => {
      resynced = true;
    };
    window.addEventListener("food:stream-resync", listener);
    setFoodStreamFetchForTests(serveOpen([frame({ type: "snapshot", snapshot: snapshot() })]));
    client.setQueryData(planKey(), { week: WEEK, entries: [] });
    const release = acquireFoodStream(SPACE, WEEK, client);

    await waitFor(() => {
      expect(resynced).toBe(true);
    });
    // The snapshot (server truth) does not clobber the queued op: it stays
    // queued and flushes after, so the screen converges.
    expect(await listFoodOps()).toHaveLength(1);
    window.removeEventListener("food:stream-resync", listener);
    release();
  });
});
