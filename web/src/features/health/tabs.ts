import type { FeatureTab } from "../types";

export type HealthTab = "today" | "history" | "about";

export const HEALTH_TABS: ReadonlyArray<FeatureTab<HealthTab>> = [
  { value: "today", label: "Сегодня" },
  { value: "history", label: "История" },
  { value: "about", label: "Обо мне" },
];
