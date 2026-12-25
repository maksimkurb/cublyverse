import { describe, expect, it } from "vitest";

import type { FoodPlanEntry, FoodRecipeIngredient, FoodRecipeSummary } from "../../api/client";
import { daySeed, pickRecipeHero, pickWeekHero, recipeRemark } from "./hero";

const entry = (overrides: Partial<FoodPlanEntry>) =>
  ({ day: "2026-12-26", slot: "dinner", status: "planned", title: "Борщ", servings: 4, ...overrides }) as FoodPlanEntry;

describe("pickWeekHero", () => {
  it("offers to build an empty week", () => {
    expect(pickWeekHero([], "2026-12-26", true)).toMatchObject({ empty: true, title: "Неделя пустая" });
  });

  it("takes the earliest meal of today still planned", () => {
    const hero = pickWeekHero(
      [entry({ slot: "dinner" }), entry({ slot: "lunch", title: "Щи" }), entry({ slot: "breakfast", status: "cooked" })],
      "2026-12-26",
      true,
    );
    expect(hero).toMatchObject({ title: "Щи на обед", text: "4 порции", mood: "cook" });
  });

  it("is glad when today is done and calm when nothing was planned", () => {
    expect(pickWeekHero([entry({ status: "cooked" })], "2026-12-26", true).mood).toBe("glad");
    expect(pickWeekHero([entry({ day: "2026-12-27" })], "2026-12-26", true).title).toBe("Сегодня без готовки");
  });

  it("only counts the dishes of another week", () => {
    expect(pickWeekHero([entry({})], "2026-12-26", false)).toMatchObject({ entry: null, title: "1 блюдо в плане" });
  });
});

const recipe = (overrides: Partial<FoodRecipeSummary>) =>
  ({ id: "r", title: "Гречка", total_min: 35, have_have: 5, have_total: 5, ...overrides }) as FoodRecipeSummary;

describe("pickRecipeHero", () => {
  it("uses the local date as the seed", () => {
    expect(daySeed(new Date(2026, 11, 26, 23, 59))).toBe(20261226);
  });

  it("prefers the dish with everything at home", () => {
    expect(pickRecipeHero(recipe({}), recipe({ id: "other" }))).toMatchObject({
      recipeId: "r",
      mood: "glad",
      text: "35 мин, все продукты дома",
    });
  });

  it("falls back to the first of the list with its real share", () => {
    expect(pickRecipeHero(undefined, recipe({ have_have: 2, total_min: null }))).toMatchObject({
      mood: "almost",
      fill: 0.4,
      text: "Дома 2 из 5",
    });
  });

  it("is calm with no recipes", () => {
    expect(pickRecipeHero(undefined, undefined)).toMatchObject({ recipeId: null, mood: "calm" });
  });
});

const line = (name: string, have: FoodRecipeIngredient["have"]) => ({ ingredient_name: name, raw: name, have }) as FoodRecipeIngredient;

describe("recipeRemark", () => {
  it("is computed from what is at home", () => {
    expect(recipeRemark([line("соль", "have")])).toMatchObject({ title: "Всё есть дома", fill: 1 });
    expect(recipeRemark([line("соль", "have"), line("паста", "none")])).toMatchObject({
      title: "Почти всё есть",
      text: "Купить: паста",
    });
    expect(recipeRemark([line("а", "none"), line("б", "low"), line("в", "none")])).toMatchObject({
      title: "Не хватает 3 из 3",
      text: "Купить: а, б и ещё 1",
    });
    expect(recipeRemark([])).toBeNull();
  });
});
