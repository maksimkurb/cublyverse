// Pure helpers of the food week screen: dates in the space time zone,
// Russian labels and number formatting. No React, no network.

import type { FoodMeal, FoodPlanSummary } from "../../api/client";
import { plural, unitShort } from "./units";

/** Meal slots in serving order. */
export const MEAL_ORDER: ReadonlyArray<FoodMeal> = ["breakfast", "lunch", "dinner", "snack"];

/** Russian name of a meal slot. */
export function mealLabel(meal: FoodMeal): string {
  switch (meal) {
    case "breakfast":
      return "Завтрак";
    case "lunch":
      return "Обед";
    case "dinner":
      return "Ужин";
    case "snack":
      return "Перекус";
  }
}

/** Fallback meals while the space settings are loading. */
export const DEFAULT_MEALS: ReadonlyArray<FoodMeal> = ["breakfast", "lunch", "dinner"];

const YMD_RE = /^(\d{4})-(\d{2})-(\d{2})$/;

/** Calendar day as `YYYY-MM-DD` from parts. */
export function toYMD(year: number, month: number, day: number): string {
  const mm = String(month).padStart(2, "0");
  const dd = String(day).padStart(2, "0");
  return `${year}-${mm}-${dd}`;
}

/** Splits `YYYY-MM-DD`, or null when it is not a calendar day. */
export function parseYMD(value: string): { year: number; month: number; day: number } | null {
  const match = YMD_RE.exec(value);
  if (!match) {
    return null;
  }
  const year = Number(match[1]);
  const month = Number(match[2]);
  const day = Number(match[3]);
  if (month < 1 || month > 12 || day < 1 || day > 31) {
    return null;
  }
  const date = new Date(Date.UTC(year, month - 1, day));
  if (date.getUTCFullYear() !== year || date.getUTCMonth() !== month - 1 || date.getUTCDate() !== day) {
    return null;
  }
  return { year, month, day };
}

/** Shifts a calendar day by `delta` days; the input weekday never matters. */
export function addDaysISO(value: string, delta: number): string {
  const parsed = parseYMD(value);
  if (!parsed) {
    throw new Error(`Not a calendar day: ${value}`);
  }
  const date = new Date(Date.UTC(parsed.year, parsed.month - 1, parsed.day + delta));
  return toYMD(date.getUTCFullYear(), date.getUTCMonth() + 1, date.getUTCDate());
}

/** Shifts a Monday by whole weeks. */
export function addWeeksISO(monday: string, delta: number): string {
  return addDaysISO(monday, delta * 7);
}

/** Monday of the week that holds the calendar day (ISO weeks, zone-free). */
export function mondayOfISO(value: string): string {
  const parsed = parseYMD(value);
  if (!parsed) {
    throw new Error(`Not a calendar day: ${value}`);
  }
  const date = new Date(Date.UTC(parsed.year, parsed.month - 1, parsed.day));
  const mondayDelta = (date.getUTCDay() + 6) % 7;
  return addDaysISO(value, -mondayDelta);
}

/** The seven days of a week starting at `monday`. */
export function weekDays(monday: string): string[] {
  return Array.from({ length: 7 }, (_, index) => addDaysISO(monday, index));
}

/** Monday-based index (0=Monday..6=Sunday) of a calendar day. */
export function dayIndexOf(value: string): number {
  const parsed = parseYMD(value);
  if (!parsed) {
    return 0;
  }
  const weekday = new Date(Date.UTC(parsed.year, parsed.month - 1, parsed.day)).getUTCDay();
  return (weekday + 6) % 7;
}

/** Scheduled meals of one day from the per-day schedule (Monday..Sunday). */
export function mealsForDay(
  days: ReadonlyArray<ReadonlyArray<FoodMeal>> | null | undefined,
  value: string,
): ReadonlyArray<FoodMeal> {
  if (!days) {
    return DEFAULT_MEALS;
  }
  return days[dayIndexOf(value)] ?? [];
}

/** True for Saturday and Sunday; the weekday of a date is the same everywhere. */
export function isWeekendDay(value: string): boolean {
  const parsed = parseYMD(value);
  if (!parsed) {
    return false;
  }
  const weekday = new Date(Date.UTC(parsed.year, parsed.month - 1, parsed.day)).getUTCDay();
  return weekday === 0 || weekday === 6;
}

/** Today (`YYYY-MM-DD`) in the given IANA time zone. */
export function zonedToday(timeZone: string, now: Date = new Date()): string {
  return new Intl.DateTimeFormat("en-CA", { timeZone, year: "numeric", month: "2-digit", day: "2-digit" }).format(now);
}

/** Monday of the current week in the space time zone. */
export function currentMonday(timeZone: string, now: Date = new Date()): string {
  return mondayOfISO(zonedToday(timeZone, now));
}

/** Browser time zone for a space that has not set its own yet. */
export function browserTimeZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "Europe/Moscow";
  } catch {
    return "Europe/Moscow";
  }
}

/** Short weekday in Russian: «пн», «вт», … */
export function weekdayShort(value: string): string {
  const parsed = parseYMD(value);
  if (!parsed) {
    return "";
  }
  return new Intl.DateTimeFormat("ru-RU", { weekday: "short", timeZone: "UTC" }).format(
    new Date(Date.UTC(parsed.year, parsed.month - 1, parsed.day, 12)),
  );
}

/** Day and month: «15 дек». */
export function dayMonthLabel(value: string): string {
  const parsed = parseYMD(value);
  if (!parsed) {
    return value;
  }
  return new Intl.DateTimeFormat("ru-RU", { day: "numeric", month: "short", timeZone: "UTC" }).format(
    new Date(Date.UTC(parsed.year, parsed.month - 1, parsed.day, 12)),
  );
}

/** Week range for the pager: «15–21 дек» or «29 дек – 4 янв». */
export function weekRangeLabel(monday: string): string {
  const start = parseYMD(monday);
  const end = parseYMD(addDaysISO(monday, 6));
  if (!start || !end) {
    return monday;
  }
  if (start.month === end.month) {
    const month = new Intl.DateTimeFormat("ru-RU", { month: "short", timeZone: "UTC" }).format(
      new Date(Date.UTC(start.year, start.month - 1, 1, 12)),
    );
    return `${start.day}–${end.day} ${month}`;
  }
  return `${dayMonthLabel(monday)} – ${dayMonthLabel(addDaysISO(monday, 6))}`;
}

/** Full day heading: «Понедельник, 15 дек». */
export function dayHeading(value: string): string {
  const parsed = parseYMD(value);
  if (!parsed) {
    return value;
  }
  const weekday = new Intl.DateTimeFormat("ru-RU", { weekday: "long", timeZone: "UTC" }).format(
    new Date(Date.UTC(parsed.year, parsed.month - 1, parsed.day, 12)),
  );
  const title = weekday.charAt(0).toUpperCase() + weekday.slice(1);
  return `${title}, ${dayMonthLabel(value)}`;
}

const ruNumber = new Intl.NumberFormat("ru-RU", { maximumFractionDigits: 2 });

/** Russian number format: «1 049», «1,5». */
export function formatNum(value: number): string {
  return ruNumber.format(value);
}

/** Amount of a write-off row: «450 г», «1,5 кг» or «без количества». */
export function formatNeed(qty: number | null, unit: string | null): string {
  if (qty === null || qty === undefined) {
    return "без количества";
  }
  const shown = unit ? unitShort(unit) : "";
  return shown !== "" ? `${formatNum(qty)} ${shown}` : formatNum(qty);
}

/** Countable amount shown as «×3» (a bare number or pieces); other units as usual. */
export function formatQtyTimes(qty: number | null, unit: string | null): string {
  if (qty === null || qty === undefined) {
    return "без количества";
  }
  if (unit === null || unit === "" || unit === "pcs") {
    return `×${formatNum(qty)}`;
  }
  return formatNeed(qty, unit);
}

/** Week balance as label/text pairs for the summary block. */
export function summaryItems(summary: FoodPlanSummary): Array<{ label: string; text: string }> {
  const total = `из ${formatNum(summary.total)}`;
  return [
    { label: "Много клетчатки", text: `${formatNum(summary.fiber_high)} ${total}` },
    { label: "Нежирное", text: `${formatNum(summary.low_fat)} ${total}` },
    { label: "Рыба", text: `${formatNum(summary.fish)} ${plural(summary.fish, ["раз", "раза", "раз"])}` },
    { label: "Бобовые", text: `${formatNum(summary.legume)} ${plural(summary.legume, ["раз", "раза", "раз"])}` },
  ];
}

/** «Небезопасно для: Аня» from member names; falls back to a nameless form. */
export function unsafeLabel(names: ReadonlyArray<string>): string {
  const shown = names.map((name) => name.trim()).filter((name) => name !== "");
  if (shown.length === 0) {
    return "Небезопасно для участника";
  }
  return `Небезопасно для: ${shown.join(", ")}`;
}

/** «Варим ещё на N дней» label for the leftover picker. */
export function leftoverLabel(days: number): string {
  if (days <= 0) {
    return "Без запаса";
  }
  return `Варим ещё на ${formatNum(days)} ${plural(days, ["день", "дня", "дней"])}`;
}
