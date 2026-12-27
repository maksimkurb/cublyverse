import type { ReactNode } from "react";

import type { HealthDiary } from "../../api/client";

/** What every tab of the section gets. */
export interface HealthPanelProps {
  diary: HealthDiary;
  /** The section tabs above the header. */
  tabs: ReactNode;
  /** The button with the current diary, when there is a choice. */
  switcher: ReactNode;
}
