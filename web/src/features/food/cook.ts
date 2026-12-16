// Pure helpers of the cook mode (story F8-3): timer parsing from step text,
// end-time based countdowns, annotated step badges scaled to portions, cook
// font size, wake lock/audio/vibration feature detection and the photo service
// worker contract. No React, no network; covered by cook.test.ts.

import { qtylessDisplay, scaleIngredient } from "./catalog";
import type { FoodRecipeIngredient, FoodRecipeStep } from "../../api/client";

/* ---------- Timer text parsing (DESIGN §13) ---------- */

// The story acceptance list: «10–15 минут» → 15 min, «полчаса», «1 час», «N ч».
const MINUTE_UNIT = "(?:минут[ауы]?|мин(?:ут[ауы]?)?\\.?)";
const HOUR_UNIT = "(?:час(?:а|ов|у)?|ч(?!\\.?\\s*л(?![а-яё]))\\.?)";
const NUMBER = "(\\d+(?:[.,]\\d+)?)";
const RANGE_RE = new RegExp(`(?<![\\d/.,])${NUMBER}\\s*[\\-–—]\\s*${NUMBER}\\s*(${MINUTE_UNIT}|${HOUR_UNIT})`, "giu");
const SINGLE_RE = new RegExp(`(?<![\\d/.,])${NUMBER}\\s*(${MINUTE_UNIT}|${HOUR_UNIT})(?![а-яёa-z])`, "giu");
const HALF_HOUR_RE = /пол[-\s]?часа?/giu;

/** One timer found in a step text; start/end are Unicode code point offsets. */
export interface CookTimerMatch {
  seconds: number;
  label: string;
  start: number;
  end: number;
}

/** Parses a localized decimal («1,5» → 1.5). */
function parseTimerNumber(raw: string): number {
  return Number(raw.replace(",", "."));
}

/** Converts a UTF-16 slice of `text` to code point offsets. */
function codePointSpan(text: string, utf16Start: number, utf16Length: number): [number, number] {
  const start = Array.from(text.slice(0, utf16Start)).length;
  const end = start + Array.from(text.slice(utf16Start, utf16Start + utf16Length)).length;
  return [start, end];
}

function minutesToSeconds(value: number, unit: string): number {
  const low = unit.toLowerCase();
  return Math.round(value * (low.startsWith("мин") || low.startsWith("минут") ? 60 : 3600));
}

/**
 * Finds timers in a step text: «варить 15 минут», «10–15 минут» (the max),
 * «полчаса», «1 час», «2 ч», «1,5 часа». Ranges take the larger end,
 * overlapping matches resolve to the longest one at the same start.
 */
export function parseCookTimers(text: string): CookTimerMatch[] {
  const found: CookTimerMatch[] = [];
  const taken: Array<[number, number]> = [];

  function overlaps(start: number, end: number): boolean {
    return taken.some(([from, to]) => start < to && from < end);
  }

  for (const match of text.matchAll(HALF_HOUR_RE)) {
    const index = match.index ?? 0;
    const [start, end] = codePointSpan(text, index, match[0].length);
    if (!overlaps(start, end)) {
      taken.push([start, end]);
      found.push({ seconds: 1800, label: match[0], start, end });
    }
  }

  for (const match of text.matchAll(RANGE_RE)) {
    const index = match.index ?? 0;
    const first = parseTimerNumber(match[1] as string);
    const second = parseTimerNumber(match[2] as string);
    const [start, end] = codePointSpan(text, index, match[0].length);
    if (!overlaps(start, end)) {
      taken.push([start, end]);
      found.push({ seconds: minutesToSeconds(Math.max(first, second), (match[3] as string) ?? ""), label: match[0], start, end });
    }
  }

  for (const match of text.matchAll(SINGLE_RE)) {
    const index = match.index ?? 0;
    const [start, end] = codePointSpan(text, index, match[0].length);
    if (!overlaps(start, end)) {
      taken.push([start, end]);
      found.push({ seconds: minutesToSeconds(parseTimerNumber(match[1] as string), (match[2] as string) ?? ""), label: match[0], start, end });
    }
  }

  return found.sort((a, b) => a.start - b.start);
}

/**
 * Timers of a step: marked-up `timers` win (labels sliced from
 * `text_annotated` by code point spans), otherwise the text is parsed.
 */
export function stepTimers(step: Pick<FoodRecipeStep, "text" | "text_annotated" | "timers">): CookTimerMatch[] {
  if (step.timers.length > 0 && step.text_annotated !== null) {
    const chars = Array.from(step.text_annotated);
    const out: CookTimerMatch[] = [];
    for (const timer of step.timers) {
      const [start, end] = timer.span;
      if (!Number.isInteger(start) || !Number.isInteger(end) || start < 0 || end <= start || end > chars.length) {
        continue;
      }
      out.push({ seconds: timer.seconds, label: chars.slice(start, end).join(""), start, end });
    }
    return out;
  }
  return parseCookTimers(step.text_annotated ?? step.text);
}

/* ---------- Countdown (end-time based, DESIGN §13) ---------- */

/** Seconds left until `endsAtMs`; never negative, clock-based (not ticks). */
export function remainingSeconds(endsAtMs: number, nowMs: number): number {
  return Math.max(0, Math.round((endsAtMs - nowMs) / 1000));
}

/** «MM:SS» below an hour, «H:MM:SS» above. */
export function formatCountdown(totalSeconds: number): string {
  const total = Math.max(0, Math.floor(totalSeconds));
  const hours = Math.floor(total / 3600);
  const minutes = Math.floor((total % 3600) / 60);
  const seconds = total % 60;
  const tail = `${String(minutes).padStart(2, "0")}:${String(seconds).padStart(2, "0")}`;
  return hours > 0 ? `${hours}:${tail}` : tail;
}

/** Short Russian length for a timer button: «15 мин», «1 ч 5 мин», «40 с». */
export function describeCookTimer(seconds: number): string {
  const total = Math.max(0, Math.round(seconds));
  if (total < 60) {
    return `${total} с`;
  }
  const minutes = Math.floor(total / 60);
  if (minutes < 60) {
    return `${minutes} мин`;
  }
  const hours = Math.floor(minutes / 60);
  const rest = minutes % 60;
  return rest === 0 ? `${hours} ч` : `${hours} ч ${rest} мин`;
}

/* ---------- Annotated step rendering ---------- */

/** A highlight inside `text_annotated`: a quantity badge or a timer phrase. */
export interface CookMark {
  start: number;
  end: number;
  badge: string;
  timer: boolean;
}

/** Plain and highlighted pieces of a step text, in order. */
export interface CookSegment {
  text: string;
  badge: string | null;
  timer: boolean;
}

/**
 * Splits `text_annotated` by code point marks; invalid and overlapping marks
 * are dropped (the LLM markup is best-effort, F2-7), the text always survives.
 */
export function splitAnnotated(text: string, marks: CookMark[]): CookSegment[] {
  const chars = Array.from(text);
  const ordered = [...marks]
    .filter((mark) => Number.isInteger(mark.start) && Number.isInteger(mark.end) && mark.start >= 0 && mark.end > mark.start && mark.end <= chars.length)
    .sort((a, b) => a.start - b.start || b.end - a.end);
  const kept: CookMark[] = [];
  for (const mark of ordered) {
    if (kept.length === 0 || mark.start >= (kept[kept.length - 1] as CookMark).end) {
      kept.push(mark);
    }
  }
  const segments: CookSegment[] = [];
  let cursor = 0;
  for (const mark of kept) {
    if (mark.start > cursor) {
      segments.push({ text: chars.slice(cursor, mark.start).join(""), badge: null, timer: false });
    }
    segments.push({ text: chars.slice(mark.start, mark.end).join(""), badge: mark.badge === "" ? null : mark.badge, timer: mark.timer });
    cursor = mark.end;
  }
  if (cursor < chars.length) {
    segments.push({ text: chars.slice(cursor).join(""), badge: null, timer: false });
  }
  if (segments.length === 0) {
    segments.push({ text, badge: null, timer: false });
  }
  return segments;
}

type StepLine = Pick<FoodRecipeIngredient, "qty" | "qty_max" | "unit" | "grams" | "raw" | "optional">;

/**
 * Quantity badge of one marked-up step reference: the line share scaled to
 * the chosen portions («морковь 150 г» stays correct at any servings).
 */
export function scaleStepRef(line: StepLine, share: number, factor: number): string {
  if (!(share > 0)) {
    return line.optional ? "по вкусу" : line.raw;
  }
  if (line.qty === null && line.qty_max === null) {
    return qtylessDisplay(line.raw, line.optional);
  }
  return scaleIngredient(
    {
      qty: line.qty === null ? null : line.qty * share,
      qty_max: line.qty_max === null ? null : line.qty_max * share,
      unit: line.unit,
      grams: line.grams === null ? null : line.grams * share,
      raw: line.raw,
      optional: line.optional,
    },
    factor,
  ).display;
}

/**
 * Marks of a step for `splitAnnotated`: quantity badges from `refs` (scaled
 * by `share` and the portions `factor`) and highlights from `timers`.
 */
export function cookStepMarks(
  step: Pick<FoodRecipeStep, "text_annotated" | "refs" | "timers">,
  linesByPos: Map<number, StepLine>,
  factor: number,
): { text: string; annotated: boolean; marks: CookMark[] } {
  const text = step.text_annotated;
  if (text === null) {
    return {
      text: "",
      annotated: false,
      marks: [],
    };
  }
  const marks: CookMark[] = [];
  for (const ref of step.refs) {
    const [start, end] = ref.span;
    const line = linesByPos.get(ref.ingredient_pos);
    if (!line) {
      continue;
    }
    marks.push({ start, end, badge: scaleStepRef(line, ref.share, factor), timer: false });
  }
  for (const timer of step.timers) {
    const [start, end] = timer.span;
    marks.push({ start, end, badge: "", timer: true });
  }
  return { text, annotated: step.refs.length > 0 || step.timers.length > 0, marks };
}

/* ---------- Cook font size (A−/A+, localStorage) ---------- */

/** Font size bounds of the cook mode, in px. */
export const COOK_FONT_MIN = 16;
export const COOK_FONT_MAX = 32;
export const COOK_FONT_STEP = 2;
export const COOK_FONT_DEFAULT = 22;
const COOK_FONT_KEY = "food.cook.fontSize";

/** Clamps to 16–32 px and snaps to the 2 px step. */
export function clampCookFont(value: number): number {
  if (!Number.isFinite(value)) {
    return COOK_FONT_DEFAULT;
  }
  const snapped = Math.round(value / COOK_FONT_STEP) * COOK_FONT_STEP;
  return Math.min(COOK_FONT_MAX, Math.max(COOK_FONT_MIN, snapped));
}

/** Reads the remembered size; the default when nothing valid is stored. */
export function loadCookFont(): number {
  try {
    const raw = localStorage.getItem(COOK_FONT_KEY);
    if (raw === null) {
      return COOK_FONT_DEFAULT;
    }
    return clampCookFont(Number(raw));
  } catch {
    return COOK_FONT_DEFAULT;
  }
}

/** Remembers the size on the device; failures (private mode) are ignored. */
export function saveCookFont(value: number): void {
  try {
    localStorage.setItem(COOK_FONT_KEY, String(clampCookFont(value)));
  } catch {
    // Private mode: the size still applies to this session.
  }
}

/* ---------- Platform detection with fallbacks (F0-1 pending) ---------- */

/** True when the wake lock API can be tried; the banner shows otherwise. */
export function supportsWakeLock(): boolean {
  try {
    const nav = navigator as Navigator & { wakeLock?: { request: (kind: string) => Promise<unknown> } };
    return typeof nav.wakeLock?.request === "function";
  } catch {
    return false;
  }
}

/** True when `navigator.vibrate` can be tried (mobiles, mostly Android). */
export function supportsVibration(): boolean {
  try {
    return typeof navigator !== "undefined" && typeof (navigator as Navigator & { vibrate?: unknown }).vibrate === "function";
  } catch {
    return false;
  }
}

/** Best-effort vibration on timer end; false when unsupported. */
export function vibrateCookTimer(): boolean {
  try {
    const nav = navigator as Navigator & { vibrate?: (pattern: number | number[]) => boolean };
    if (typeof nav.vibrate !== "function") {
      return false;
    }
    return nav.vibrate([250, 120, 250]);
  } catch {
    return false;
  }
}

type AudioWindow = Window & {
  AudioContext?: new () => AudioContext;
  webkitAudioContext?: new () => AudioContext;
};

/**
 * Creates (and unlocks) a short-lived audio context on a user tap. The timer
 * end beep needs one: browsers only allow sound after a gesture.
 */
export function createCookAudio(): AudioContext | null {
  try {
    const ctor = (window as unknown as AudioWindow).AudioContext ?? (window as unknown as AudioWindow).webkitAudioContext;
    if (!ctor) {
      return null;
    }
    const ctx = new ctor();
    if (ctx.state === "suspended") {
      void ctx.resume().catch(() => undefined);
    }
    return ctx;
  } catch {
    return null;
  }
}

/** Three short beeps on the unlocked context; throws never. */
export function beepOn(ctx: AudioContext, times = 3): void {
  try {
    const t0 = ctx.currentTime;
    for (let index = 0; index < times; index += 1) {
      const osc = ctx.createOscillator();
      const gain = ctx.createGain();
      osc.connect(gain);
      gain.connect(ctx.destination);
      osc.frequency.value = 880;
      const start = t0 + index * 0.45;
      gain.gain.setValueAtTime(0.0001, start);
      gain.gain.exponentialRampToValueAtTime(0.4, start + 0.02);
      gain.gain.exponentialRampToValueAtTime(0.0001, start + 0.3);
      osc.start(start);
      osc.stop(start + 0.32);
    }
  } catch {
    // Sound is best-effort: the screen still blinks.
  }
}

/* ---------- Photo service worker contract ---------- */

/** API path the cook photo worker caches (Cache API, S in the story). */
export const FOOD_IMAGE_API_PATH = "/api/v1/images";

/** Service worker file: plain JS in `web/public`, no Vite plugins. */
export function foodSwUrl(): string {
  const base =
    (import.meta as unknown as { env?: { BASE_URL?: string } }).env?.BASE_URL ?? "/app/";
  return `${base}food-sw.js`;
}

/** True for same-origin image proxy requests the worker must serve offline. */
export function isFoodImageRequest(url: string): boolean {
  try {
    return new URL(url, "http://localhost").pathname === FOOD_IMAGE_API_PATH;
  } catch {
    return url.includes(FOOD_IMAGE_API_PATH);
  }
}

/**
 * Registers the photo worker when cook mode opens. It is the same root-scope
 * worker the app registers at startup (`src/pwa.ts`), so this call is
 * idempotent and keeps cook mode self-sufficient. The wider scope needs the
 * `Service-Worker-Allowed: /` header the backend sends for `food-sw.js`
 * (`web/embed.go`); without it (or without worker support) photos simply
 * stay online-only and the recipe still opens.
 */
export async function registerFoodSW(): Promise<boolean> {
  try {
    if (typeof navigator === "undefined") {
      return false;
    }
    const worker = (
      navigator as Navigator & { serviceWorker?: { register: (url: string, options?: { scope: string }) => Promise<unknown> } }
    ).serviceWorker;
    if (!worker) {
      return false;
    }
    await worker.register(foodSwUrl(), { scope: "/" });
    return true;
  } catch {
    return false;
  }
}
