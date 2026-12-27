import type { FeatureTab } from "../types";

export type RemindersTab = "reminders" | "lists";

export const REMINDERS_TABS: ReadonlyArray<FeatureTab<RemindersTab>> = [
  { value: "reminders", label: "Напоминания" },
  { value: "lists", label: "Списки дел" },
];
