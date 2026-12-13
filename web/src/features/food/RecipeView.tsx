import { useState } from "react";

import type { FoodMeal, FoodPlanEntry } from "../../api/client";
import { useHostBackButton } from "../../host/HostContext";
import { usePageTitle } from "../../router/router";
import { IconClose } from "../../ui/icons";
import type { CardPlanEntry } from "./RecipeCard";
import { RecipeCardContent } from "./RecipeCard";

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
  onChoose = null,
  onClose,
}: {
  workspaceId: string;
  recipeId: string;
  /** Plan entry the view was opened from (portions persist, cook writes off). */
  entry?: FoodPlanEntry | null;
  /** Replacement flow: the primary button applies the dish to the slot. */
  chooseLabel?: string | null;
  onChoose?: ((recipeId: string) => void) | null;
  onClose: () => void;
}) {
  useHostBackButton(onClose);
  const [title, setTitle] = useState("Рецепт");
  usePageTitle(title);

  const planEntry: CardPlanEntry | null =
    entry && entry.recipe_id
      ? { day: entry.day, slot: entry.slot as FoodMeal, version: entry.version, servings: entry.servings }
      : null;

  return (
    <div className="page food-recipeview">
      <header className="food-recipeview__head">
        <button type="button" className="cv-iconbtn" aria-label="Назад" onClick={onClose}>
          <span aria-hidden="true">←</span>
        </button>
        <h2 className="food-recipeview__title">{title}</h2>
        <button type="button" className="cv-iconbtn" aria-label="Закрыть рецепт" onClick={onClose}>
          <IconClose />
        </button>
      </header>
      <div className="food-recipeview__hero">
        <RecipeCardContent
          workspaceId={workspaceId}
          recipeId={recipeId}
          planEntry={planEntry}
          planEntryFull={entry ?? null}
          onClose={onClose}
          primaryCook
          chooseLabel={chooseLabel}
          onChoose={onChoose ? () => onChoose(recipeId) : null}
          onTitle={setTitle}
        />
      </div>
    </div>
  );
}
