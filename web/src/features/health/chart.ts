import type { HealthBucket, HealthMetric, HealthPoint, HealthSeries } from "../../api/client";
import { LINES, startOfDay } from "./format";

/** Geometry and loading of the chart: pure functions of the visible period. */

export const DAY = 86_400_000;
/** The closest zoom. */
export const MIN_SPAN = 3 * DAY;

/** The visible period, in milliseconds. */
export interface View {
  start: number;
  end: number;
}

/** The view cannot leave the diary: from its first day to the end of today. */
export interface Limits {
  min: number;
  max: number;
}

export function limitsOf(firstAt: string | undefined, now: Date): Limits {
  const today = startOfDay(now);
  const max = new Date(today.getFullYear(), today.getMonth(), today.getDate() + 1).getTime();
  const first = firstAt ? startOfDay(new Date(firstAt)).getTime() : max;
  // A young diary still shows a week, so one reading does not fill the screen.
  return { min: Math.min(first, max - 7 * DAY), max };
}

/** Keeps the length and the position of a view inside the limits. */
export function clampView(view: View, limits: Limits): View {
  const span = Math.min(Math.max(view.end - view.start, MIN_SPAN), limits.max - limits.min);
  const end = Math.min(Math.max(view.end, limits.min + span), limits.max);
  return { start: end - span, end };
}

export const panView = (view: View, by: number, limits: Limits) => clampView({ start: view.start + by, end: view.end + by }, limits);

/** Changes the length `factor` times; the moment at the share `anchor` stays in place. */
export function zoomView(view: View, factor: number, anchor: number, limits: Limits): View {
  const span = view.end - view.start;
  const next = Math.min(Math.max(span * factor, MIN_SPAN), limits.max - limits.min);
  const start = view.start + span * anchor - next * anchor;
  return clampView({ start, end: start + next }, limits);
}

export const PERIODS: ReadonlyArray<{ label: string; name: string; days: number }> = [
  { label: "7 д", name: "7 дней", days: 7 },
  { label: "1 мес", name: "Месяц", days: 30 },
  { label: "3 мес", name: "3 месяца", days: 91 },
  { label: "1 год", name: "Год", days: 365 },
  { label: "Всё", name: "Вся история", days: Infinity },
];

/** The button of a period, pressed when the view has its length. */
export function isPeriod(view: View, days: number, limits: Limits): boolean {
  const whole = limits.max - limits.min;
  const span = view.end - view.start;
  // A diary shorter than a period shows whole; then only «Всё» is pressed.
  return days === Infinity ? span >= whole - 1 : span < whole - 1 && Math.abs(span - days * DAY) < DAY / 2;
}

/** How readings are grouped at this zoom, so there are always few points. */
export function bucketOf(view: View): HealthBucket {
  const days = (view.end - view.start) / DAY;
  return days <= 31.1 ? "raw" : days <= 120 ? "day" : days <= 731 ? "week" : "month";
}

/** One request of the chart. Without borders it is the whole history. */
export interface Chunk {
  from?: number;
  to?: number;
}

const WEEKS_IN_CHUNK = 52;
/** A Monday long before any reading. */
const MONDAY = { year: 1950, month: 0, day: 2 };

/** The piece number `index` of the time axis; pieces of a bucket never cut it. */
function chunkAt(bucket: HealthBucket, index: number): Chunk {
  const month = (at: number) => new Date(0, at, 1).getTime();
  switch (bucket) {
    case "raw":
      return { from: month(index), to: month(index + 1) };
    case "day":
      return { from: month(index * 3), to: month(index * 3 + 3) };
    case "week": {
      const week = (at: number) => new Date(MONDAY.year, MONDAY.month, MONDAY.day + at * WEEKS_IN_CHUNK * 7).getTime();
      return { from: week(index), to: week(index + 1) };
    }
    default:
      return {};
  }
}

function chunkIndex(bucket: HealthBucket, at: number): number {
  const date = new Date(at);
  // Months are counted the way `new Date(0, months)` does: from 1900.
  const months = (date.getFullYear() - 1900) * 12 + date.getMonth();
  switch (bucket) {
    case "raw":
      return months;
    case "day":
      return Math.floor(months / 3);
    case "week": {
      const days = Math.round((startOfDay(date).getTime() - new Date(MONDAY.year, MONDAY.month, MONDAY.day).getTime()) / DAY);
      return Math.floor(days / (WEEKS_IN_CHUNK * 7));
    }
    default:
      return 0;
  }
}

/** The pieces to load: those in sight and one neighbour on each side. */
export function chunksOf(view: View, limits: Limits): Chunk[] {
  const bucket = bucketOf(view);
  if (bucket === "month") {
    return [{}];
  }
  const first = Math.max(chunkIndex(bucket, view.start) - 1, chunkIndex(bucket, limits.min));
  const last = Math.min(chunkIndex(bucket, view.end - 1) + 1, chunkIndex(bucket, limits.max - 1));
  return Array.from({ length: last - first + 1 }, (_, index) => chunkAt(bucket, first + index));
}

/** Where a point stands on the time axis: a bucket stands in its middle. */
export function pointTime(point: HealthPoint, bucket: HealthBucket, now: number): number {
  const at = new Date(point.at).getTime();
  const length = { raw: 0, day: DAY, week: 7 * DAY, month: 30.4 * DAY }[bucket];
  return length === 0 ? at : Math.min(at + length / 2, Math.max(at, now));
}

/** The value axis. */
export interface Scale {
  min: number;
  max: number;
  step: number;
}

const BASE: Record<Exclude<HealthMetric, "weight">, Scale> = {
  pressure: { min: 60, max: 160, step: 20 },
  pulse: { min: 50, max: 110, step: 10 },
  glucose: { min: 3, max: 11, step: 2 },
};

/**
 * The value axis of the whole history: it does not jump while the chart moves
 * and grows only when a reading does not fit.
 */
export function scaleOf(metric: HealthMetric, points: HealthPoint[]): Scale {
  // The points of the pressure carry the pulse too: it has an axis of its own.
  const stats = points.flatMap((point) => LINES[metric].flatMap(({ key }) => point.values[key] ?? []));
  const low = Math.min(...stats.map((stat) => stat.min));
  const high = Math.max(...stats.map((stat) => stat.max));
  if (metric === "weight") {
    if (stats.length === 0) {
      return { min: 50, max: 100, step: 10 };
    }
    const step = [1, 2, 5, 10, 20, 50].find((size) => (high - low) / size <= 4) ?? 100;
    const min = Math.floor(low / step - 0.2) * step;
    return { min, max: Math.max(Math.ceil(high / step + 0.2) * step, min + 2 * step), step };
  }
  const base = BASE[metric];
  if (stats.length === 0) {
    return base;
  }
  let { min, max } = base;
  while (min > low) {
    min -= base.step;
  }
  while (max < high) {
    max += base.step;
  }
  // A tall axis gets sparser lines.
  const step = (max - min) / base.step > 7 ? base.step * 2 : base.step;
  return { min, max, step };
}

export function ticksOf(scale: Scale): number[] {
  return Array.from({ length: Math.floor((scale.max - scale.min) / scale.step + 1e-9) + 1 }, (_, index) => scale.min + index * scale.step);
}

export type LineZone = HealthSeries["zones"][number];

/** The zone of a value as it is shown, rounded; undefined below all of them. */
export const zoneAt = (zones: LineZone[], value: number) => zones.filter((zone) => Math.round(value) >= zone.from).pop()?.zone;

/** The point nearest to a moment, no farther than `reach`. */
export function nearestPoint(points: HealthPoint[], bucket: HealthBucket, at: number, reach: number, now: number): HealthPoint | null {
  let best: HealthPoint | null = null;
  let distance = reach;
  for (const point of points) {
    const gap = Math.abs(pointTime(point, bucket, now) - at);
    if (gap <= distance) {
      best = point;
      distance = gap;
    }
  }
  return best;
}

/** Fewer readings than this say nothing about a trend. */
export const ENOUGH = 5;

export interface MonthRow {
  at: string;
  /** Averages by line; undefined when there are none. */
  averages: Array<number | undefined>;
  /** Differences with `previous`; undefined when either has too few readings. */
  changes: Array<number | undefined>;
  /** The average pulse of the month, next to the pressure. */
  pulse?: number;
  count: number;
  above: number;
  /** Too few readings to speak of a trend. */
  few: boolean;
  current: boolean;
  /** The month compared with; named when it is not the one before. */
  previous?: string;
  adjacent: boolean;
}

/** Rows of «По месяцам», newest first. The points come oldest first. */
export function monthRows(metric: HealthMetric, points: HealthPoint[], now: Date): MonthRow[] {
  const keys = LINES[metric].map((line) => line.key).filter((key) => key !== "other");
  const digits = metric === "glucose" || metric === "weight" ? 10 : 1;
  const round = (value: number) => Math.round(value * digits) / digits;
  const index = (at: string) => new Date(at).getFullYear() * 12 + new Date(at).getMonth();
  const shown = points.filter((point) => keys.some((key) => point.values[key]));
  return shown
    .map((point, position): MonthRow => {
      const previous = shown[position - 1];
      return {
        at: point.at,
        count: point.count,
        above: point.above,
        pulse: point.values.pulse?.avg,
        averages: keys.map((key) => (point.values[key] ? round(point.values[key].avg) : undefined)),
        changes: keys.map((key) => {
          const [now, before] = [point.values[key], previous?.values[key]];
          return now && before && now.count >= ENOUGH && before.count >= ENOUGH ? round(round(now.avg) - round(before.avg)) : undefined;
        }),
        few: keys.every((key) => (point.values[key]?.count ?? 0) < ENOUGH),
        current: index(point.at) === now.getFullYear() * 12 + now.getMonth(),
        previous: previous?.at,
        adjacent: previous !== undefined && index(point.at) - index(previous.at) === 1,
      };
    })
    .reverse();
}

/** The whole month as a view. */
export function monthView(at: string): View {
  const date = new Date(at);
  return { start: new Date(date.getFullYear(), date.getMonth(), 1).getTime(), end: new Date(date.getFullYear(), date.getMonth() + 1, 1).getTime() };
}

/** A label of the time axis. */
export interface TimeTick {
  at: number;
  label: string;
}

const DAY_STEPS = [1, 2, 3, 5, 10, 15];
const MONTH_STEPS = [1, 2, 3, 6, 12, 24, 60];

/** At most about `count` dates that stay on their days while the chart moves. */
export function timeTicks(view: View, count: number): TimeTick[] {
  const days = (view.end - view.start) / DAY;
  const out: TimeTick[] = [];
  const first = new Date(view.start);
  const step = DAY_STEPS.find((size) => days / size <= count);
  if (step) {
    // Counted from a fixed date, not from the edge of the view.
    const number = Math.round(Date.UTC(first.getFullYear(), first.getMonth(), first.getDate()) / DAY);
    for (let day = Math.floor(number / step) * step; ; day += step) {
      const utc = new Date(day * DAY);
      const at = new Date(utc.getUTCFullYear(), utc.getUTCMonth(), utc.getUTCDate());
      if (at.getTime() >= view.end) {
        return out;
      }
      if (at.getTime() >= view.start) {
        out.push({ at: at.getTime(), label: at.toLocaleDateString("ru-RU", { day: "numeric", month: "short" }).replace(".", "") });
      }
    }
  }
  const months = MONTH_STEPS.find((size) => days / 30.4 / size <= count + 0.5) ?? 120;
  for (let month = Math.floor((first.getFullYear() * 12 + first.getMonth()) / months) * months; ; month += months) {
    const at = new Date(Math.floor(month / 12), month % 12, 1);
    if (at.getTime() >= view.end) {
      return out;
    }
    if (at.getTime() >= view.start) {
      const year = at.getMonth() === 0 || months >= 12;
      out.push({ at: at.getTime(), label: year ? String(at.getFullYear()) : at.toLocaleDateString("ru-RU", { month: "short" }).replace(".", "") });
    }
  }
}

/** «28 ноя – 27 дек 2026»: both ends are days that are in sight. */
export function rangeLabel(view: View): string {
  const [from, to] = [new Date(view.start), new Date(view.end - 1)];
  const text = (date: Date, year: boolean) =>
    date.toLocaleDateString("ru-RU", { day: "numeric", month: "short", ...(year ? { year: "numeric" } : {}) }).replace(" г.", "").replace(".", "");
  return `${text(from, from.getFullYear() !== to.getFullYear())} – ${text(to, true)}`;
}
