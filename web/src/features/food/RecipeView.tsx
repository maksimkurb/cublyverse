import { useState } from "react";

import type { FoodMeal, FoodPlanEntry } from "../../api/client";
import { useHost, useHostBackButton } from "../../host/HostContext";
import { usePageTitle } from "../../router/router";
import { IconBack } from "../../ui/icons";
import type { CardPlanEntry } from "./RecipeCard";
import { RecipeCardContent } from "./RecipeCard";

import "../../ui/rows.css";
import "./food.css";

/** Route of the full-screen recipe view, with the plan slot when from the week. */
export function recipeRoute(recipeId: string, day?: string, slot?: string): string {
  if (day && slot) {
    return `/food/recipe/${encodeURIComponent(recipeId)}?day=${encodeURIComponent(day)}&slot=${encodeURIComponent(slot)}`;
  }
  return `/food/recipe/${encodeURIComponent(recipeId)}`;
}

/**
 * Full-screen recipe view (WebApp rework, item 2): a subpage with the Telegram
 * back button and the browser back, a big photo, the whole recipe by
 * scrolling, «Готовить» as the primary action, plus «В план», favourites and
 * rating. Tapping a dish anywhere (week tile, search, alternatives) lands
 * here.
 */
export function RecipeView({
  workspaceId,
  recipeId,
  entry,
  chooseLabel = null,
  chooseBusy = false,
  onChoose = null,
  note = null,
  onClose,
}: {
  workspaceId: string;
  recipeId: string;
  /** Plan entry the view was opened from (portions persist, cook writes off). */
  entry?: FoodPlanEntry | null;
  /** Replacement flow: the primary button applies the dish to the slot. */
  chooseLabel?: string | null;
  /** The choice is being saved. */
  chooseBusy?: boolean;
  onChoose?: ((recipeId: string, leftoverDays: number) => void) | null;
  /** What this recipe is for: its place in the plan, or what it replaces. */
  note?: string | null;
  onClose: () => void;
}) {
  useHostBackButton(onClose);
  const host = useHost();
  const [title, setTitle] = useState("Рецепт");
  usePageTitle(title);

  const planEntry: CardPlanEntry | null =
    entry && entry.recipe_id
      ? { day: entry.day, slot: entry.slot as FoodMeal, version: entry.version, servings: entry.servings }
      : null;

  const back = host.isTelegram ? null : (
    <button type="button" className="cv-iconbtn kb-back" aria-label="Назад" onClick={onClose}>
      <IconBack />
    </button>
  );
  const content = (
    <RecipeCardContent
      workspaceId={workspaceId}
      recipeId={recipeId}
      planEntry={planEntry}
      planEntryFull={entry ?? null}
      onClose={onClose}
      primaryCook
      chooseLabel={chooseLabel}
      chooseBusy={chooseBusy}
      onChoose={onChoose ? (days) => onChoose(recipeId, days) : null}
      onTitle={setTitle}
      frame={{ back, note }}
    />
  );

  return (
    <div className="page food-recipeview">
      {content}
    </div>
  );
}
