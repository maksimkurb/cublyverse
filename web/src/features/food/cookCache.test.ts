// Offline storage of cook-mode recipes (story F8-3, NFR-OFF-2): the card
// opened once stays on the device and the cook screen shows it without a
// network. Backed by `fake-indexeddb` in tests.

import "fake-indexeddb/auto";

import { beforeEach, describe, expect, it } from "vitest";

import type { FoodRecipeCard } from "../../api/client";
import { clearCookCacheForTests, loadCookRecipe, saveCookRecipe } from "./cookCache";

function card(id: string, title: string): FoodRecipeCard {
  return {
    id,
    title,
    description: "",
    image_url: null,
    image_proxy_url: null,
    total_min: 30,
    servings: 4,
    base_servings: 4,
    cuisine: null,
    course: [],
    dish_type: "soup",
    protein_kind: "none",
    rating_value: null,
    rating_count: 0,
    views: 10,
    likes: null,
    rating_bayes: 3.5,
    kcal: null,
    protein: null,
    fat: null,
    carbs: null,
    fiber: null,
    fiber_partial: false,
    labels: [],
    allergens: [],
    all_matched: true,
    source_code: "manual",
    source_name: "Свои",
    source_url: null,
    source_disabled: false,
    source_note: null,
    equipment: [],
    missing_equipment: [],
    ingredients: [],
    extra_photos: [],
    steps: [],
    variants: [],
    variants_count: 0,
    have_have: 0,
    have_total: 0,
    have_share: null,
    unsafe_for: [],
    warning: null,
    my_stars: null,
    my_never_suggest: false,
    my_reason: null,
    my_note: null,
    feedback: [],
    favorite: false,
  };
}

beforeEach(async () => {
  await clearCookCacheForTests();
});

describe("cook recipe cache", () => {
  it("returns the recipe saved after the first opening", async () => {
    expect(await loadCookRecipe("missing")).toBeNull();
    await saveCookRecipe(card("r-1", "Борщ"));
    const loaded = await loadCookRecipe("r-1");
    expect(loaded?.title).toBe("Борщ");
    expect(loaded?.steps).toEqual([]);
  });

  it("keeps recipes by id and overwrites on reopen", async () => {
    await saveCookRecipe(card("r-1", "Борщ"));
    await saveCookRecipe(card("r-2", "Плов"));
    await saveCookRecipe(card("r-1", "Борщ новый"));
    expect((await loadCookRecipe("r-1"))?.title).toBe("Борщ новый");
    expect((await loadCookRecipe("r-2"))?.title).toBe("Плов");
  });
});
