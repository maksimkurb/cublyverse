import { useState } from "react";

import { usePageTitle } from "../../router/router";
import { EmptyState, Segmented } from "../../ui/controls";
import { SpaceButton, SpaceState } from "../workspaces/SpaceBar";
import { useCurrentWorkspace } from "../workspaces/selection";
import { WeekPanel } from "./WeekPanel";

type FoodTab = "week" | "recipes" | "shopping";

const TABS: ReadonlyArray<{ value: FoodTab; label: string }> = [
  { value: "week", label: "Неделя" },
  { value: "recipes", label: "Рецепты" },
  { value: "shopping", label: "Купить" },
];

/**
 * «Покушать»: week plan first, the catalogue and the shopping lists arrive
 * with their own stories (F8-2, F8-4).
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
          {tab === "recipes" && <EmptyState title="Рецепты скоро появятся">Каталог и карточка блюда ещё готовятся.</EmptyState>}
          {tab === "shopping" && <EmptyState title="Списки скоро появятся">«Дома» и «Купить» ещё готовятся.</EmptyState>}
        </>
      )}
    </div>
  );
}
