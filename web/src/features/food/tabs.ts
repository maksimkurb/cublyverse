import type { FeatureTab } from "../types";

export type FoodTab = "week" | "recipes" | "shopping" | "pantry";

export const FOOD_TABS: ReadonlyArray<FeatureTab<FoodTab>> = [
  { value: "week", label: "Неделя" },
  { value: "recipes", label: "Рецепты" },
  { value: "shopping", label: "Купить" },
  { value: "pantry", label: "Дома" },
];
