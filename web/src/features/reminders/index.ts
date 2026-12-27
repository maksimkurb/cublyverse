import type { FeatureScreen } from "../types";
import { IconBell } from "../../ui/icons";
import RemindersScreen from "./RemindersScreen";
import { REMINDERS_TABS } from "./tabs";

/** The reminders feature: list + modal editor over the reminders API. */
export const remindersFeature: FeatureScreen = {
  id: "reminders",
  title: "Напоминания",
  icon: IconBell,
  route: "/reminders",
  component: RemindersScreen,
  tabs: REMINDERS_TABS,
};
