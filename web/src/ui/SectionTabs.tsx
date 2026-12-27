import type { FeatureTab } from "../features/types";
import { setQueryParam, useQueryParam } from "../router/router";
import { Segmented } from "./controls";

/** The open tab of a section: `?tab=`, or the first tab without it. */
export function useSectionTab<T extends string>(tabs: ReadonlyArray<FeatureTab<T>>): T {
  const raw = useQueryParam("tab");
  return (tabs.find((tab) => tab.value === raw) ?? tabs[0]).value;
}

/** Opens a tab without a new history entry; the first tab needs no parameter. */
export function openSectionTab<T extends string>(tabs: ReadonlyArray<FeatureTab<T>>, tab: T): void {
  setQueryParam("tab", tab === tabs[0].value ? null : tab, true);
}

/** The tabs of a section on a phone; with the side menu they are its nested items (AppShell). */
export function SectionTabs<T extends string>({
  tabs,
  value,
  onChange,
}: {
  tabs: ReadonlyArray<FeatureTab<T>>;
  value: T;
  onChange: (tab: T) => void;
}) {
  return (
    <div className="cv-section-tabs">
      <Segmented label="Раздел" value={value} options={tabs} onChange={onChange} />
    </div>
  );
}
