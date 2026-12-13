import { useState } from "react";

import { usePageTitle } from "../../router/router";
import { Segmented } from "../../ui/controls";
import { SpaceButton, SpaceState } from "../workspaces/SpaceBar";
import { useCurrentWorkspace } from "../workspaces/selection";
import { CatalogPanel } from "./CatalogPanel";
import { useFoodPrefs, useMyFoodPrefs } from "./data";
import { ListsPanel } from "./ListsPanel";
import { Onboarding } from "./Onboarding";
import { needsOnboarding } from "./prefs";
import { SettingsPanel } from "./SettingsPanel";
import { WeekPanel } from "./WeekPanel";

type FoodTab = "week" | "recipes" | "shopping" | "settings";

const TABS: ReadonlyArray<{ value: FoodTab; label: string }> = [
  { value: "week", label: "Неделя" },
  { value: "recipes", label: "Рецепты" },
  { value: "shopping", label: "Купить" },
  { value: "settings", label: "Настройки" },
];

/**
 * «Покушать»: week plan, catalogue, «Дома» and «Купить», onboarding and settings.
 */
export default function FoodScreen() {
  const [tab, setTab] = useState<FoodTab>("week");
  usePageTitle("Покушать");

  const space = useCurrentWorkspace("food");
  const current = space.current;
  const prefs = useFoodPrefs(current?.id ?? "");
  const myPrefs = useMyFoodPrefs(current?.id ?? "");
  const showOnboarding =
    current !== undefined &&
    current !== null &&
    !prefs.isPending &&
    !myPrefs.isPending &&
    prefs.data !== undefined &&
    prefs.data !== null &&
    needsOnboarding(prefs.data, myPrefs.data ?? null);

  return (
    <div className="page">
      <header className="page__head page__head--bar">
        <h1 className="page__title">Покушать</h1>
        <SpaceButton app="food" space={space} />
      </header>

      <SpaceState app="food" space={space} />

      {current && showOnboarding && prefs.data && (
        <Onboarding workspaceId={current.id} prefs={prefs.data} myPrefs={myPrefs.data ?? null} onDone={() => setTab("week")} />
      )}

      {current && !showOnboarding && (
        <>
          <div className="food-tabs">
            <Segmented label="Раздел" value={tab} options={TABS} onChange={setTab} />
          </div>
          {tab === "week" && <WeekPanel key={current.id} workspaceId={current.id} />}
          {tab === "recipes" && <CatalogPanel key={current.id} workspaceId={current.id} />}
          {tab === "shopping" && <ListsPanel key={current.id} workspaceId={current.id} />}
          {tab === "settings" && <SettingsPanel key={current.id} workspaceId={current.id} />}
        </>
      )}
    </div>
  );
}
