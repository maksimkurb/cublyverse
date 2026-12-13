import type { FeatureScreen } from "../types";
import { IconUtensils } from "../../ui/icons";
import FoodScreen from "./FoodScreen";

/** «Покушать»: meal plan, recipes, pantry and shopping list of a food space. */
export const foodFeature: FeatureScreen = {
  id: "food",
  title: "Покушать",
  icon: IconUtensils,
  route: "/food",
  component: FoodScreen,
};
