import type { FeatureTab } from "../types";

export type CraftTab = "inventory" | "purchases" | "projects" | "catalog";

export const CRAFT_TABS: ReadonlyArray<FeatureTab<CraftTab>> = [
  { value: "inventory", label: "Запасы" },
  { value: "purchases", label: "Закупки" },
  { value: "projects", label: "Проекты" },
  { value: "catalog", label: "Каталог" },
];
