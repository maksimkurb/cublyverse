import { lazy } from "react";

import type { FeatureScreen } from "../types";
import { IconUtensils } from "../../ui/icons";
import { FOOD_TABS } from "./tabs";

/**
 * «Покушать»: meal plan, recipes, pantry and shopping list of a food space.
 * The screen loads lazily, so the first paint of the WebApp skips this chunk.
 */
const FoodScreen = lazy(() => import("./FoodScreen"));

export const foodFeature: FeatureScreen = {
  id: "food",
  title: "Покушать",
  icon: IconUtensils,
  route: "/food",
  component: FoodScreen,
  tabs: FOOD_TABS,
};
