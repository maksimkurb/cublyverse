import { useState, type ReactNode } from "react";

import type { FoodRecipeSummary } from "../../api/client";
import { HeroButton } from "../../ui/HeroHeader";
import { Kubi } from "../../ui/kubi/Kubi";
import { FoodFrame } from "./chrome";
import { useFoodSearch } from "./data";
import { openRecipe } from "./FoodScreen";
import { daySeed, pickRecipeHero } from "./hero";

/**
 * Hero of «Рецепты»: the dish of the day with everything at home. A random
 * pick of one with a fixed daily seed: `have_min` on the default order could
 * scan the whole catalogue, so it is only ever asked this way.
 */
export function RecipesHero({
  workspaceId,
  first,
  children,
}: {
  workspaceId: string;
  /** First recipe of the loaded list, used when nothing is fully at home. */
  first: FoodRecipeSummary | undefined;
  children: ReactNode;
}) {
  const [seed] = useState(() => daySeed());
  const search = useFoodSearch(workspaceId, { sort: "random", seed, have_min: 1, limit: 1 }, true);
  const hero = pickRecipeHero(search.data?.items[0], search.isPending ? undefined : first);
  const recipeId = hero.recipeId;

  return (
    <FoodFrame
      shortTitle={hero.title ?? "Покушать"}
      heroTitle={hero.title}
      heroText={hero.text}
      visual={<Kubi app="food" mood={hero.mood} fill={hero.fill} label={hero.kubiLabel} />}
      actions={
        recipeId !== null ? (
          <HeroButton ariaLabel={`Посмотреть рецепт: ${hero.title ?? ""}`} onClick={() => openRecipe(recipeId)}>
            Посмотреть рецепт
          </HeroButton>
        ) : undefined
      }
    >
      {children}
    </FoodFrame>
  );
}
