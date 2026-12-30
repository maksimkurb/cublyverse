import type { FeatureTab } from "../types";

export type FoodTab = "week" | "recipes" | "shopping" | "pantry";

export const FOOD_TABS: ReadonlyArray<FeatureTab<FoodTab>> = [
  { value: "week", label: "Неделя" },
  { value: "recipes", label: "Рецепты" },
  { value: "shopping", label: "Купить" },
  { value: "pantry", label: "Дома" },
];

/** Screen titles: they say more than the tab button above them. */
export const FOOD_TITLES: Readonly<Record<FoodTab, string>> = {
  week: "План на неделю",
  recipes: "Книга рецептов",
  shopping: "Список покупок",
  pantry: "Продукты дома",
};
