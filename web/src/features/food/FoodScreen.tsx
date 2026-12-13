import { useState } from "react";

import { usePageTitle } from "../../router/router";
import { Segmented } from "../../ui/controls";
import { SpaceButton, SpaceState } from "../workspaces/SpaceBar";
import { useCurrentWorkspace } from "../workspaces/selection";
import { CatalogPanel } from "./CatalogPanel";
import { ListsPanel } from "./ListsPanel";
import { WeekPanel } from "./WeekPanel";

type FoodTab = "week" | "recipes" | "shopping";

const TABS: ReadonlyArray<{ value: FoodTab; label: string }> = [
  { value: "week", label: "Неделя" },
  { value: "recipes", label: "Рецепты" },
  { value: "shopping", label: "Купить" },
];

/**
 * «Покушать»: week plan, catalogue, and the «Дома» and «Купить» lists.
 */
export default function FoodScreen() {
  const [tab, setTab] = useState<FoodTab>("week");
  usePageTitle("Покушать");

  const space = useCurrentWorkspace("food");
  const current = space.current;

  return (
    <div className="page">
      <header className="page__head page__head--bar">
        <h1 className="page__title">Покушать</h1>
        <SpaceButton app="food" space={space} />
      </header>

      <SpaceState app="food" space={space} />

      {current && (
        <>
          <div className="food-tabs">
            <Segmented label="Раздел" value={tab} options={TABS} onChange={setTab} />
          </div>
          {tab === "week" && <WeekPanel key={current.id} workspaceId={current.id} />}
          {tab === "recipes" && <CatalogPanel key={current.id} workspaceId={current.id} />}
          {tab === "shopping" && <ListsPanel key={current.id} workspaceId={current.id} />}
        </>
      )}
    </div>
  );
}
