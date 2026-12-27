import { lazy } from "react";

import type { FeatureScreen } from "../types";
import { IconHeart } from "../../ui/icons";
import { HEALTH_TABS } from "./tabs";

/** The health diary: blood pressure, blood sugar and weight. */
export const healthFeature: FeatureScreen = {
  id: "health",
  title: "Здоровье",
  icon: IconHeart,
  route: "/health",
  component: lazy(() => import("./HealthScreen")),
  tabs: HEALTH_TABS,
};
