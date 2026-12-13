import { useState } from "react";

import { Segmented } from "../../ui/controls";
import { PantryPanel } from "./PantryPanel";
import { ShoppingPanel } from "./ShoppingPanel";

type ListsTab = "pantry" | "shopping";

const TABS: ReadonlyArray<{ value: ListsTab; label: string }> = [
  { value: "pantry", label: "Дома" },
  { value: "shopping", label: "Купить" },
];

/**
 * Shopping tab of «Покушать»: the «Дома» and «Купить» lists side by side,
 * each grouped by place or aisle.
 */
export function ListsPanel({ workspaceId }: { workspaceId: string }) {
  const [tab, setTab] = useState<ListsTab>("shopping");

  return (
    <div className="food-lists">
      <div className="food-tabs">
        <Segmented label="Списки" value={tab} options={TABS} onChange={setTab} />
      </div>
      {tab === "shopping" ? (
        <ShoppingPanel key={`shop-${workspaceId}`} workspaceId={workspaceId} />
      ) : (
        <PantryPanel key={`pantry-${workspaceId}`} workspaceId={workspaceId} />
      )}
    </div>
  );
}
