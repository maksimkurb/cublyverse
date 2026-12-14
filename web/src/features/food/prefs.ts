// Pure helpers of the food onboarding and settings: option lists, notification
// schedule parsing and the "is the questionnaire done" checks. No React,
// no network.

import type { FoodMemberPrefs, FoodPlannedMeal, FoodPrefs } from "../../api/client";

/** Kitchen equipment the survey offers, in seed order. */
export const EQUIPMENT_OPTIONS: ReadonlyArray<string> = [
  "stove",
  "oven",
  "microwave",
  "multicooker",
  "pressure_cooker",
  "airfryer",
  "grill",
  "kazan",
  "blender",
  "mixer",
  "steamer",
  "food_processor",
  "bread_maker",
  "deep_fryer",
  "wok",
];

/** What a space without answers starts with: плита, духовка, блендер и миксер. */
export const DEFAULT_EQUIPMENT: ReadonlyArray<string> = ["stove", "oven", "blender", "mixer"];

/** Cuisines the survey offers; `other` is neutral and stays out. */
export const CUISINE_OPTIONS: ReadonlyArray<string> = [
  "russian",
  "kazakh",
  "uzbek",
  "ukrainian",
  "belarusian",
  "georgian",
  "caucasian",
  "european",
  "italian",
  "asian",
];

/** The fixed list of 14 allergens (DESIGN §2). */
export const ALLERGEN_CODES: ReadonlyArray<string> = [
  "gluten",
  "crustaceans",
  "eggs",
  "fish",
  "peanuts",
  "soy",
  "milk",
  "nuts",
  "celery",
  "mustard",
  "sesame",
  "sulphites",
  "lupin",
  "molluscs",
];

/** Shop aisles in seed order; the space may reorder them. */
export const AISLE_OPTIONS: ReadonlyArray<string> = [
  "bread",
  "meat_fish",
  "dairy",
  "grocery",
  "frozen",
  "other",
  "produce",
];

/** Russian name of a shop aisle code. */
export function aisleLabel(code: string): string {
  switch (code) {
    case "bread":
      return "Хлеб и выпечка";
    case "meat_fish":
      return "Мясо и рыба";
    case "dairy":
      return "Молочные продукты и яйца";
    case "grocery":
      return "Бакалея";
    case "frozen":
      return "Заморозка";
    case "other":
      return "Прочее";
    case "produce":
      return "Овощи и фрукты";
    default:
      return code;
  }
}

/** Weekday codes of `weekly_at`, Monday first. */
export const WEEKDAY_OPTIONS: ReadonlyArray<{ value: string; label: string }> = [
  { value: "mon", label: "Понедельник" },
  { value: "tue", label: "Вторник" },
  { value: "wed", label: "Среда" },
  { value: "thu", label: "Четверг" },
  { value: "fri", label: "Пятница" },
  { value: "sat", label: "Суббота" },
  { value: "sun", label: "Воскресенье" },
];

/** Full Russian name of a `weekly_at` weekday code. */
export function weekdayLabel(code: string): string {
  return WEEKDAY_OPTIONS.find((day) => day.value === code)?.label ?? code;
}

/** Short Russian name of a `weekly_at` weekday code for compact rows. */
export function weekdayShortLabel(code: string): string {
  switch (code) {
    case "mon":
      return "пн";
    case "tue":
      return "вт";
    case "wed":
      return "ср";
    case "thu":
      return "чт";
    case "fri":
      return "пт";
    case "sat":
      return "сб";
    case "sun":
      return "вс";
    default:
      return code;
  }
}

/** Splits `sun 18:00` into weekday and time; null when it is not that shape. */
export function parseWeeklyAt(value: string): { weekday: string; time: string } | null {
  const match = /^(mon|tue|wed|thu|fri|sat|sun) (\d{2}:\d{2})$/.exec(value.trim());
  if (!match) {
    return null;
  }
  if (!isValidTime(match[2])) {
    return null;
  }
  return { weekday: match[1], time: match[2] };
}

/** Builds `sun 18:00` from its parts. */
export function formatWeeklyAt(weekday: string, time: string): string {
  return `${weekday} ${time}`;
}

/** True for a `HH:MM` clock time. */
export function isValidTime(value: string): boolean {
  const match = /^(\d{2}):(\d{2})$/.exec(value);
  if (!match) {
    return false;
  }
  return Number(match[1]) < 24 && Number(match[2]) < 60;
}

/** «вс 18:00» for a stored `weekly_at`; the raw value when it is not that shape. */
export function weeklyAtLabel(value: string): string {
  const parsed = parseWeeklyAt(value);
  if (!parsed) {
    return value;
  }
  return `${weekdayShortLabel(parsed.weekday)} ${parsed.time}`;
}

/**
 * True while the shared part of the questionnaire still waits: the survey
 * shows the shared screens only then, so a second member only gets the
 * personal questions. Unknown (not loaded yet) counts as "not needed" —
 * the gate shows the survey only on a loaded answer.
 */
export function needsSharedOnboarding(prefs: FoodPrefs | null | undefined): boolean {
  return prefs !== null && prefs !== undefined && prefs.onboarded_at === null;
}

/** True while the personal part of the questionnaire still waits. */
export function needsPersonalOnboarding(myPrefs: FoodMemberPrefs | null | undefined): boolean {
  return myPrefs !== null && myPrefs !== undefined && myPrefs.onboarded_at === null;
}

/** The shared questionnaire is needed, the personal one, or either. */
export function needsOnboarding(
  prefs: FoodPrefs | null | undefined,
  myPrefs: FoodMemberPrefs | null | undefined,
): boolean {
  return needsSharedOnboarding(prefs) || needsPersonalOnboarding(myPrefs);
}

/** Toggles a code in a list, keeping the order of first appearance. */
export function toggleCode<T>(list: ReadonlyArray<T>, code: T): T[] {
  if (list.includes(code)) {
    return list.filter((item) => item !== code);
  }
  return [...list, code];
}

/** Meals generation schedules, in canonical order. Snack is on demand only. */
export const PLANNED_MEALS: ReadonlyArray<FoodPlannedMeal> = ["breakfast", "lunch", "dinner"];

/** Short Russian day names, Monday..Sunday. */
export const DAY_SHORT_LABELS: ReadonlyArray<string> = ["пн", "вт", "ср", "чт", "пт", "сб", "вс"];

/** Full Russian day names (nominative), Monday..Sunday. */
export const DAY_FULL_LABELS: ReadonlyArray<string> = [
  "понедельник",
  "вторник",
  "среда",
  "четверг",
  "пятница",
  "суббота",
  "воскресенье",
];

/** The default schedule: every day breakfast, lunch and dinner. */
export function defaultMealDays(): FoodPlannedMeal[][] {
  return Array.from({ length: 7 }, () => [...PLANNED_MEALS]);
}

/** Normalizes a stored schedule to seven canonical day lists. */
export function normalizeMealDays(
  days: ReadonlyArray<ReadonlyArray<string>> | null | undefined,
): FoodPlannedMeal[][] {
  const fallback = defaultMealDays();
  return Array.from({ length: 7 }, (_, index) => {
    const day = days?.[index];
    if (!day) {
      return fallback[index];
    }
    return PLANNED_MEALS.filter((meal) => day.includes(meal));
  });
}

/** Toggles a planned meal in one day, keeping canonical breakfast/lunch/dinner order. */
export function toggleMealDay(
  days: ReadonlyArray<ReadonlyArray<FoodPlannedMeal>>,
  dayIndex: number,
  meal: FoodPlannedMeal,
): FoodPlannedMeal[][] {
  return normalizeMealDays(days).map((day, index) =>
    index === dayIndex ? PLANNED_MEALS.filter((code) => (code === meal ? !day.includes(code) : day.includes(code))) : day,
  );
}

/** Moves an aisle one step in the order; out-of-range moves change nothing. */
export function moveAisle(order: ReadonlyArray<string>, code: string, delta: -1 | 1): string[] {
  const index = order.indexOf(code);
  const target = index + delta;
  if (index < 0 || target < 0 || target >= order.length) {
    return [...order];
  }
  const next = [...order];
  [next[index], next[target]] = [next[target], next[index]];
  return next;
}
