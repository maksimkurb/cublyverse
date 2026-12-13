// Live updates of the «Покушать» module (DESIGN §6, story F8-5).
//
// The server fans every committed change out over `GET /stream?week=` as
// server-sent events read through `fetch` + `ReadableStream` (an
// `EventSource` cannot carry the `Authorization` header of the Telegram
// session). The first frame is always a full `snapshot` in the same shapes as
// the REST responses, so it replaces the react-query cache of the open week;
// later `change` frames carry only `entity`/`key`/`op` and invalidate just
// the affected query, while `shopping` frames carry the whole recomputed
// «Купить» list.

import { useEffect, useSyncExternalStore } from "react";
import { useQueryClient, type QueryClient } from "@tanstack/react-query";

import { getSessionToken, refreshSessionToken } from "../../auth/session";
import type {
  FoodMemberPrefs,
  FoodPantryList,
  FoodPlan,
  FoodPlanCommentList,
  FoodPrefs,
  FoodProposal,
  FoodShoppingList,
} from "../../api/client";
import { listFoodOps } from "./offline";

/** One member with the module open, as the stream reports them. */
export interface FoodPresenceMember {
  user_id: string;
  display_name: string;
}

/** Full state of the open week; section shapes match the REST responses. */
export interface FoodStreamSnapshot {
  week: string;
  plan: FoodPlan;
  pantry: FoodPantryList;
  shopping: FoodShoppingList;
  comments: FoodPlanCommentList;
  prefs: FoodPrefs;
  me: FoodMemberPrefs;
  /** Pending proposals ride redacted (F9-2, shown by F9-4). */
  proposals?: FoodProposal[] | null;
  presence: FoodPresenceMember[];
  server_time: string;
}

/** One parsed SSE frame of the food stream. */
export type FoodStreamMessage =
  | { type: "snapshot"; snapshot: FoodStreamSnapshot }
  | { type: "change"; entity: string; key?: string; op?: string }
  | { type: "shopping"; shopping: FoodShoppingList }
  | { type: "presence"; presence: FoodPresenceMember[] }
  | { type: "keepalive"; server_time?: string };

/** Reconnect delays after a drop: 1, 2, 5, 10 s, then 10 s (DESIGN §6). */
export const FOOD_STREAM_BACKOFF_MS = [1000, 2000, 5000, 10000];

/**
 * Silence after which the client reconnects on its own: three missed
 * `keepalive` frames. A hung connection that no proxy closed looks exactly
 * like this.
 */
export const FOOD_STREAM_WATCHDOG_MS = 45000;

/** Own mutations suppress the echo toast this long. */
export const FOOD_STREAM_OWN_ECHO_MS = 2000;

let lastOwnMutationAt = 0;

/** Marks a mutation of this client; its stream echo shows no toast. */
export function markFoodMutation(now: number = Date.now()): void {
  lastOwnMutationAt = now;
}

/** True right after one of our own mutations went out. */
export function isOwnFoodEcho(now: number = Date.now()): boolean {
  return now - lastOwnMutationAt < FOOD_STREAM_OWN_ECHO_MS;
}

/** Splits an SSE buffer into complete `data:` frames, keeping the tail. */
export function parseFoodStreamBuffer(buffer: string): { messages: FoodStreamMessage[]; rest: string } {
  const messages: FoodStreamMessage[] = [];
  const parts = buffer.split("\n\n");
  const rest = parts.pop() ?? "";
  for (const part of parts) {
    const data = part
      .split("\n")
      .filter((line) => line.startsWith("data:"))
      .map((line) => line.slice("data:".length).trimStart())
      .join("\n");
    if (data === "") {
      continue;
    }
    try {
      const parsed = JSON.parse(data) as FoodStreamMessage;
      if (parsed !== null && typeof parsed === "object" && typeof (parsed as { type?: unknown }).type === "string") {
        messages.push(parsed);
      }
    } catch {
      // A malformed frame never kills the stream; the next snapshot heals it.
    }
  }
  return { messages, rest };
}

/** Concise Russian toast for somebody else's change; null means silence. */
export function toastForFoodChange(entity: string): string | null {
  switch (entity) {
    case "plan":
      return "План обновлён";
    case "comment":
      return "Новый комментарий";
    case "pantry":
      return "«Дома» обновлено";
    case "manual":
    case "override":
    case "purchase":
      return "«Купить» обновлено";
    case "prefs":
    case "member_prefs":
      return "Настройки обновлены";
    case "recipe":
    case "feedback":
    case "favorite":
      return "Рецепты обновлены";
    case "proposal":
      return "Новое предложение";
    default:
      return null;
  }
}

type FoodQueryInit = {
  params?: {
    path?: { id?: string };
    query?: { week?: string };
  };
};

function queryInit(queryKey: readonly unknown[]): FoodQueryInit | null {
  const init = queryKey[2] as FoodQueryInit | undefined;
  return init !== undefined && init !== null && typeof init === "object" ? init : null;
}

/** True for a GET query of one path, space and (when given) week. */
function foodQueryPredicate(path: string, spaceId: string, week: string | null, exact: boolean) {
  return (query: { queryKey: readonly unknown[] }): boolean => {
    const queryKey = query.queryKey;
    if (queryKey[0] !== "get" || typeof queryKey[1] !== "string") {
      return false;
    }
    const candidate = queryKey[1] as string;
    if (exact ? candidate !== path : !candidate.includes(path)) {
      return false;
    }
    const init = queryInit(queryKey);
    if (init?.params?.path?.id !== undefined && init.params.path.id !== spaceId) {
      return false;
    }
    if (week !== null && init?.params?.query?.week !== undefined && init.params.query.week !== week) {
      return false;
    }
    return true;
  };
}

function planPredicate(spaceId: string, week: string) {
  return foodQueryPredicate("/workspaces/{id}/food/plan", spaceId, week, true);
}

function commentsPredicate(spaceId: string, week: string) {
  return foodQueryPredicate("/workspaces/{id}/food/plan/comments", spaceId, week, true);
}

function pantryPredicate(spaceId: string) {
  return foodQueryPredicate("/workspaces/{id}/food/pantry", spaceId, null, true);
}

function shoppingPredicate(spaceId: string, week: string) {
  return foodQueryPredicate("/workspaces/{id}/food/shopping", spaceId, week, true);
}

function prefsPredicate(spaceId: string) {
  return foodQueryPredicate("/workspaces/{id}/food/prefs", spaceId, null, true);
}

function myPrefsPredicate(spaceId: string) {
  return foodQueryPredicate("/workspaces/{id}/food/prefs/me", spaceId, null, true);
}

/** Hook point for F9-2/F9-4: matches the proposals list once it exists. */
export function proposalsPredicate(spaceId: string) {
  return foodQueryPredicate("/workspaces/{id}/food/proposals", spaceId, null, false);
}

function recipesPredicate(spaceId: string) {
  return foodQueryPredicate("/workspaces/{id}/food/recipes", spaceId, null, false);
}

/**
 * Replaces the cache of the open week with the snapshot (server truth).
 * Sections the server does not know yet stay untouched.
 */
export function applyFoodSnapshot(queryClient: QueryClient, spaceId: string, snapshot: FoodStreamSnapshot): void {
  const week = snapshot.week;
  if (snapshot.plan !== undefined && snapshot.plan !== null) {
    queryClient.setQueriesData({ predicate: planPredicate(spaceId, week) }, snapshot.plan);
  }
  if (snapshot.comments !== undefined && snapshot.comments !== null) {
    queryClient.setQueriesData({ predicate: commentsPredicate(spaceId, week) }, snapshot.comments);
  }
  if (snapshot.pantry !== undefined && snapshot.pantry !== null) {
    queryClient.setQueriesData({ predicate: pantryPredicate(spaceId) }, snapshot.pantry);
  }
  if (snapshot.shopping !== undefined && snapshot.shopping !== null) {
    queryClient.setQueriesData({ predicate: shoppingPredicate(spaceId, week) }, snapshot.shopping);
  }
  if (snapshot.prefs !== undefined && snapshot.prefs !== null) {
    queryClient.setQueriesData({ predicate: prefsPredicate(spaceId) }, snapshot.prefs);
  }
  if (snapshot.me !== undefined && snapshot.me !== null) {
    queryClient.setQueriesData({ predicate: myPrefsPredicate(spaceId) }, snapshot.me);
  }
  if (snapshot.proposals !== undefined && snapshot.proposals !== null) {
    // F9-4 hook: the suggestions list refreshes from the stream when it exists.
    queryClient.invalidateQueries({ predicate: proposalsPredicate(spaceId) });
  }
}

/**
 * Invalidates precisely the query a `change` event touches; the observer
 * refetches it. Returns true when at least one cached query was marked.
 */
export function applyFoodChange(queryClient: QueryClient, spaceId: string, week: string, entity: string): boolean {
  const targets: Array<(query: { queryKey: readonly unknown[] }) => boolean> = [];
  switch (entity) {
    case "plan":
      targets.push(planPredicate(spaceId, week));
      break;
    case "comment":
      targets.push(commentsPredicate(spaceId, week));
      break;
    case "pantry":
      targets.push(pantryPredicate(spaceId));
      break;
    case "manual":
    case "override":
    case "purchase":
      targets.push(shoppingPredicate(spaceId, week));
      break;
    case "prefs":
    case "member_prefs":
      // Shared and personal updates share the `prefs` entity on the wire;
      // both queries are cheap, so both go stale.
      targets.push(prefsPredicate(spaceId), myPrefsPredicate(spaceId));
      break;
    case "recipe":
    case "feedback":
    case "favorite":
      targets.push(recipesPredicate(spaceId));
      break;
    case "proposal":
      // F9-4 hook: see applyFoodSnapshot.
      targets.push(proposalsPredicate(spaceId));
      break;
    default:
      return false;
  }
  let touched = false;
  for (const predicate of targets) {
    const found = queryClient.getQueryCache().findAll({ predicate });
    if (found.length > 0) {
      touched = true;
    }
    void queryClient.invalidateQueries({ predicate });
  }
  return touched;
}

/** Applies the full recomputed «Купить» list without a refetch. */
export function applyFoodShopping(queryClient: QueryClient, spaceId: string, shopping: FoodShoppingList): void {
  queryClient.setQueriesData({ predicate: shoppingPredicate(spaceId, shopping.week) }, shopping);
}

// --- toasts ----------------------------------------------------------------

export interface FoodToast {
  id: string;
  text: string;
  at: number;
}

const MAX_TOASTS = 3;
const TOAST_TTL_MS = 8000;

let toasts: FoodToast[] = [];
let toastSeq = 0;
const toastListeners = new Set<() => void>();

function emitToasts(): void {
  for (const listener of toastListeners) {
    listener();
  }
}

/** Shows one toast; an identical text within 3 s shows only once. */
export function pushFoodToast(text: string, now: number = Date.now()): FoodToast | null {
  const recent = toasts.find((toast) => toast.text === text && now - toast.at < 3000);
  if (recent) {
    return null;
  }
  toastSeq += 1;
  const toast: FoodToast = { id: `toast-${toastSeq}`, text, at: now };
  toasts = [...toasts, toast].slice(-MAX_TOASTS);
  emitToasts();
  window.setTimeout(() => {
    toasts = toasts.filter((entry) => entry.id !== toast.id);
    emitToasts();
  }, TOAST_TTL_MS);
  return toast;
}

/** Dismisses one toast. */
export function dismissFoodToast(id: string): void {
  toasts = toasts.filter((toast) => toast.id !== id);
  emitToasts();
}

function subscribeFoodToasts(listener: () => void): () => void {
  toastListeners.add(listener);
  return () => {
    toastListeners.delete(listener);
  };
}

const NO_TOASTS: FoodToast[] = [];

function getFoodToastsSnapshot(): FoodToast[] {
  return toasts.length === 0 ? NO_TOASTS : toasts;
}

/** Live toast list of the food stream. */
export function useFoodToasts(): FoodToast[] {
  return useSyncExternalStore(subscribeFoodToasts, getFoodToastsSnapshot, getFoodToastsSnapshot);
}

// --- presence ----------------------------------------------------------------

const presenceByStream = new Map<string, FoodPresenceMember[]>();
const presenceListeners = new Map<string, Set<() => void>>();
const NO_MEMBERS: FoodPresenceMember[] = [];

function streamKey(spaceId: string, week: string): string {
  return `${spaceId}\n${week}`;
}

function setStreamPresence(spaceId: string, week: string, members: FoodPresenceMember[]): void {
  presenceByStream.set(streamKey(spaceId, week), members);
  for (const listener of presenceListeners.get(streamKey(spaceId, week)) ?? []) {
    listener();
  }
}

function subscribeFoodPresence(spaceId: string, week: string, listener: () => void): () => void {
  const key = streamKey(spaceId, week);
  let listeners = presenceListeners.get(key);
  if (!listeners) {
    listeners = new Set();
    presenceListeners.set(key, listeners);
  }
  listeners.add(listener);
  return () => {
    listeners?.delete(listener);
  };
}

/** Members with the module open on this week, from the stream. */
export function useFoodPresence(spaceId: string, week: string | null): FoodPresenceMember[] {
  const key = spaceId !== "" && week !== null ? streamKey(spaceId, week) : "";
  return useSyncExternalStore(
    (listener) => (key === "" ? () => undefined : subscribeFoodPresence(spaceId, week as string, listener)),
    () => (key === "" ? NO_MEMBERS : (presenceByStream.get(key) ?? NO_MEMBERS)),
    () => (key === "" ? NO_MEMBERS : (presenceByStream.get(key) ?? NO_MEMBERS)),
  );
}

// --- connection status -------------------------------------------------------

export type FoodStreamStatus = "connecting" | "live" | "offline";

const statusByStream = new Map<string, FoodStreamStatus>();
const statusListeners = new Map<string, Set<() => void>>();

function setStreamStatus(spaceId: string, week: string, status: FoodStreamStatus): void {
  const key = streamKey(spaceId, week);
  if (statusByStream.get(key) === status) {
    return;
  }
  statusByStream.set(key, status);
  for (const listener of statusListeners.get(key) ?? []) {
    listener();
  }
}

function subscribeFoodStreamStatus(spaceId: string, week: string, listener: () => void): () => void {
  const key = streamKey(spaceId, week);
  let listeners = statusListeners.get(key);
  if (!listeners) {
    listeners = new Set();
    statusListeners.set(key, listeners);
  }
  listeners.add(listener);
  return () => {
    listeners?.delete(listener);
  };
}

/** Connection status of one stream; lets screens keep focus-refresh as a fallback. */
export function useFoodStreamStatus(spaceId: string, week: string | null): FoodStreamStatus {
  const key = spaceId !== "" && week !== null ? streamKey(spaceId, week) : "";
  return useSyncExternalStore(
    (listener) => (key === "" ? () => undefined : subscribeFoodStreamStatus(spaceId, week as string, listener)),
    () => (key === "" ? "offline" : (statusByStream.get(key) ?? "connecting")),
    () => (key === "" ? "offline" : (statusByStream.get(key) ?? "connecting")),
  );
}

/** True while the stream of this week delivers live updates. */
export function isFoodStreamConnected(spaceId: string, week: string): boolean {
  return statusByStream.get(streamKey(spaceId, week)) === "live";
}

// --- connection --------------------------------------------------------------

type FetchImpl = (url: string, init: RequestInit) => Promise<Response>;

let fetchOverride: FetchImpl | null = null;

/** Overrides the fetch implementation; used only in tests. */
export function setFoodStreamFetchForTests(fetchImpl: FetchImpl | null): void {
  fetchOverride = fetchImpl;
}

function streamFetch(url: string, init: RequestInit): Promise<Response> {
  if (fetchOverride) {
    return fetchOverride(url, init);
  }
  return globalThis.fetch(url, init);
}

interface StreamSlot {
  queryClient: QueryClient;
}

class FoodStreamConnection {
  private slots = new Set<StreamSlot>();
  private aborter: AbortController | null = null;
  private reader: ReadableStreamDefaultReader<Uint8Array> | null = null;
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private watchdogTimer: ReturnType<typeof setTimeout> | null = null;
  private lastEventAt = 0;
  private backoffStep = 0;
  private busy = false;
  private wakePending = false;
  private stopped = false;

  constructor(
    readonly spaceId: string,
    readonly week: string,
  ) {}

  add(slot: StreamSlot): void {
    this.slots.add(slot);
    void this.ensureRunning();
  }

  remove(slot: StreamSlot): boolean {
    this.slots.delete(slot);
    if (this.slots.size === 0) {
      this.shutdown();
      return true;
    }
    return false;
  }

  private async ensureRunning(): Promise<void> {
    if (this.stopped) {
      return;
    }
    if (this.busy) {
      // A run is draining (e.g. the abort from backgrounding races the
      // wake-up): reconnect when it lands.
      this.wakePending = true;
      return;
    }
    if (typeof document !== "undefined" && document.hidden) {
      setStreamStatus(this.spaceId, this.week, "offline");
      return;
    }
    if (typeof navigator !== "undefined" && !navigator.onLine) {
      setStreamStatus(this.spaceId, this.week, "offline");
      return;
    }
    setStreamStatus(this.spaceId, this.week, "connecting");
    this.busy = true;
    try {
      await this.run();
    } finally {
      this.busy = false;
      if (this.wakePending && !this.stopped) {
        this.wakePending = false;
        void this.ensureRunning();
      }
    }
  }

  private streamUrl(): string {
    return `/api/v1/workspaces/${encodeURIComponent(this.spaceId)}/food/stream?week=${encodeURIComponent(this.week)}`;
  }

  private async fetchStream(signal: AbortSignal): Promise<Response> {
    const headers: Record<string, string> = { Accept: "text/event-stream" };
    const token = getSessionToken();
    if (token) {
      headers.Authorization = `Bearer ${token}`;
    }
    let response = await streamFetch(this.streamUrl(), { headers, signal });
    if (response.status === 401 && token) {
      const fresh = await refreshSessionToken();
      if (fresh) {
        headers.Authorization = `Bearer ${fresh}`;
        response = await streamFetch(this.streamUrl(), { headers, signal });
      }
    }
    return response;
  }

  private async run(): Promise<void> {
    this.aborter = new AbortController();
    const signal = this.aborter.signal;
    try {
      const response = await this.fetchStream(signal);
      if (signal.aborted || this.stopped) {
        return;
      }
      if (!response.ok || !response.body) {
        throw new Error(`food stream answered ${response.status}`);
      }
      this.touch();
      await this.readLoop(response.body, signal);
    } catch {
      if (signal.aborted || this.stopped) {
        return;
      }
      this.scheduleReconnect();
      return;
    } finally {
      this.clearWatchdog();
    }
    if (signal.aborted || this.stopped) {
      return;
    }
    // A clean EOF means the server closed the stream (listener loss,
    // overflow, departed member): reconnect for a new snapshot.
    this.scheduleReconnect();
  }

  private async readLoop(body: ReadableStream<Uint8Array>, signal: AbortSignal): Promise<void> {
    const reader = body.getReader();
    this.reader = reader;
    const decoder = new TextDecoder();
    let buffer = "";
    try {
      for (;;) {
        const { done, value } = await reader.read();
        if (signal.aborted || this.stopped) {
          return;
        }
        if (done) {
          return;
        }
        buffer += decoder.decode(value, { stream: true });
        const { messages, rest } = parseFoodStreamBuffer(buffer);
        buffer = rest;
        for (const message of messages) {
          this.touch();
          this.handle(message);
        }
      }
    } finally {
      this.reader = null;
      try {
        reader.releaseLock();
      } catch {
        // The reader is already closed; nothing to release.
      }
    }
  }

  private touch(): void {
    this.lastEventAt = Date.now();
    this.resetWatchdog();
  }

  private resetWatchdog(): void {
    this.clearWatchdog();
    this.watchdogTimer = setTimeout(() => {
      if (this.stopped) {
        return;
      }
      if (Date.now() - this.lastEventAt >= FOOD_STREAM_WATCHDOG_MS) {
        // No event (not even keepalive) for 45 s: the connection hangs
        // somewhere silent, so drop it and reconnect. The drop aborts the
        // read loop; the reconnect is scheduled here, not there.
        this.drop();
        this.scheduleReconnect();
      } else {
        this.resetWatchdog();
      }
    }, FOOD_STREAM_WATCHDOG_MS);
  }

  private clearWatchdog(): void {
    if (this.watchdogTimer !== null) {
      clearTimeout(this.watchdogTimer);
      this.watchdogTimer = null;
    }
  }

  private handle(message: FoodStreamMessage): void {
    switch (message.type) {
      case "snapshot": {
        this.backoffStep = 0;
        if (message.snapshot.week !== this.week) {
          for (const slot of this.slots) {
            void slot.queryClient.invalidateQueries({
              predicate: (query) => typeof query.queryKey[1] === "string" && (query.queryKey[1] as string).includes("/food/"),
            });
          }
          break;
        }
        for (const slot of this.slots) {
          applyFoodSnapshot(slot.queryClient, this.spaceId, message.snapshot);
        }
        setStreamPresence(this.spaceId, this.week, message.snapshot.presence ?? []);
        setStreamStatus(this.spaceId, this.week, "live");
        void this.resyncOfflineQueue();
        break;
      }
      case "change": {
        let touched = false;
        for (const slot of this.slots) {
          touched = applyFoodChange(slot.queryClient, this.spaceId, this.week, message.entity) || touched;
        }
        const text = toastForFoodChange(message.entity);
        if (text && (touched || message.entity === "proposal") && !isOwnFoodEcho()) {
          pushFoodToast(text);
        }
        break;
      }
      case "shopping": {
        for (const slot of this.slots) {
          applyFoodShopping(slot.queryClient, this.spaceId, message.shopping);
        }
        break;
      }
      case "presence": {
        setStreamPresence(this.spaceId, this.week, message.presence ?? []);
        break;
      }
      case "keepalive": {
        break;
      }
    }
  }

  /**
   * The snapshot is the server truth, but queued offline ops are newer than
   * it: they stay in IndexedDB and flush now, and the flush refetches, so
   * the screen converges on the server state plus our marks.
   */
  private async resyncOfflineQueue(): Promise<void> {
    try {
      const ops = await listFoodOps();
      if (ops.some((op) => op.spaceId === this.spaceId)) {
        window.dispatchEvent(new CustomEvent<string>("food:stream-resync", { detail: this.spaceId }));
      }
    } catch {
      // The queue is best-effort; the panels flush it on their own too.
    }
  }

  private scheduleReconnect(): void {
    if (this.stopped) {
      return;
    }
    if (typeof document !== "undefined" && document.hidden) {
      setStreamStatus(this.spaceId, this.week, "offline");
      return;
    }
    if (typeof navigator !== "undefined" && !navigator.onLine) {
      setStreamStatus(this.spaceId, this.week, "offline");
      return;
    }
    const delay = FOOD_STREAM_BACKOFF_MS[Math.min(this.backoffStep, FOOD_STREAM_BACKOFF_MS.length - 1)];
    this.backoffStep += 1;
    setStreamStatus(this.spaceId, this.week, "connecting");
    this.clearReconnect();
    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null;
      void this.ensureRunning();
    }, delay);
  }

  private clearReconnect(): void {
    if (this.reconnectTimer !== null) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
  }

  /** Drops the current request; the run loop routes to a reconnect. */
  private drop(): void {
    this.clearWatchdog();
    try {
      void this.reader?.cancel();
    } catch {
      // Already closed.
    }
    this.aborter?.abort();
  }

  /** Background or offline: close the stream, wait for a wake-up event. */
  background(): void {
    setStreamStatus(this.spaceId, this.week, "offline");
    this.clearReconnect();
    this.drop();
  }

  /** Foreground or online: reconnect now. */
  wake(): void {
    if (this.stopped) {
      return;
    }
    this.clearReconnect();
    void this.ensureRunning();
  }

  private shutdown(): void {
    this.stopped = true;
    this.clearReconnect();
    this.clearWatchdog();
    this.drop();
  }

  /** Stops the connection from tests (shutdown is private). */
  shutdownForTests(): void {
    this.shutdown();
  }
}

const connections = new Map<string, FoodStreamConnection>();

function connectionFor(spaceId: string, week: string): FoodStreamConnection {
  const key = streamKey(spaceId, week);
  let connection = connections.get(key);
  if (!connection) {
    connection = new FoodStreamConnection(spaceId, week);
    connections.set(key, connection);
  }
  return connection;
}

/**
 * Opens (or joins) the stream of one week. Connections are shared between
 * every mounted screen of the same space and week; the last one out closes
 * the stream.
 */
export function acquireFoodStream(spaceId: string, week: string, queryClient: QueryClient): () => void {
  installGlobalHooks();
  const connection = connectionFor(spaceId, week);
  const slot: StreamSlot = { queryClient };
  connection.add(slot);
  return () => {
    if (connection.remove(slot)) {
      connections.delete(streamKey(spaceId, week));
    }
  };
}

let globalHooksInstalled = false;

/** Resets every module-level stream registry; used only in tests. */
export function resetFoodStreamForTests(): void {
  for (const connection of connections.values()) {
    connection.shutdownForTests();
  }
  connections.clear();
  presenceByStream.clear();
  presenceListeners.clear();
  statusByStream.clear();
  statusListeners.clear();
  toasts = [];
  toastListeners.clear();
  fetchOverride = null;
  lastOwnMutationAt = 0;
}

function installGlobalHooks(): void {
  if (globalHooksInstalled || typeof window === "undefined") {
    return;
  }
  globalHooksInstalled = true;
  document.addEventListener("visibilitychange", () => {
    for (const connection of connections.values()) {
      if (document.hidden) {
        connection.background();
      } else {
        connection.wake();
      }
    }
  });
  window.addEventListener("online", () => {
    for (const connection of connections.values()) {
      connection.wake();
    }
  });
  window.addEventListener("offline", () => {
    for (const connection of connections.values()) {
      connection.background();
    }
  });
}

/**
 * Subscribes the mounted screen to the live updates of one week: snapshots
 * replace the cache, changes invalidate precisely, presence and toasts flow
 * through their own hooks. Closed while the page hides.
 */
export function useFoodStream(workspaceId: string, week: string | null): void {
  const queryClient = useQueryClient();
  useEffect(() => {
    installGlobalHooks();
    if (workspaceId === "" || week === null) {
      return;
    }
    return acquireFoodStream(workspaceId, week, queryClient);
  }, [workspaceId, week, queryClient]);
}
