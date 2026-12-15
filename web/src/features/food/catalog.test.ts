import { describe, expect, it } from "vitest";

import type { FoodPlanEntry, FoodRecipeIngredient } from "../../api/client";
import {
  compactCount,
  cuisineLabel,
  equipmentLabel,
  haveLabel,
  haveLine,
  isCookPlanned,
  labelName,
  missingLines,
  proteinLabel,
  ratingLine,
  reasonLabel,
  scaleIngredient,
  servingsFactor,
  servingsMultiplier,
  variantsLine,
} from "./catalog";

type Line = Pick<FoodRecipeIngredient, "qty" | "qty_max" | "unit" | "grams" | "raw" | "optional">;

function line(overrides: Partial<Line>): Line {
  return { qty: null, qty_max: null, unit: null, grams: null, raw: "соль", optional: false, ...overrides };
}

function entry(overrides: Partial<FoodPlanEntry>): FoodPlanEntry {
  return {
    id: "entry-1",
    day: "2026-12-14",
    slot: "dinner",
    recipe_id: "recipe-1",
    title: "Борщ",
    servings: 4,
    cook_mode: "cook",
    leftover_of: null,
    status: "planned",
    version: 1,
    off_schedule: false,
    unsafe_for: [],
    missing_equipment: [],
    warning: null,
    ...overrides,
  } as FoodPlanEntry;
}

describe("catalog labels", () => {
  it("names nutrition labels in Russian", () => {
    expect(labelName("fiber_high")).toBe("много клетчатки");
    expect(labelName("low_fat")).toBe("нежирное");
  });

  it("names the have marks", () => {
    expect(haveLabel("have")).toBe("есть");
    expect(haveLabel("low")).toBe("мало");
    expect(haveLabel("none")).toBe("нет");
  });

  it("names cuisines and equipment", () => {
    expect(cuisineLabel("russian")).toBe("Русская");
    expect(equipmentLabel("multicooker")).toBe("Мультиварка");
    expect(equipmentLabel("wok")).toBe("Вок");
  });

  it("names the feedback reasons", () => {
    expect(reasonLabel("fatty")).toBe("жирно");
    expect(reasonLabel("long")).toBe("долго");
    expect(reasonLabel("dislike:ing-1")).toBe("не люблю");
  });

  it("names protein kinds in Russian", () => {
    expect(proteinLabel("chicken")).toBe("курица");
    expect(proteinLabel("fish")).toBe("рыба");
    expect(proteinLabel("none")).toBe("без мяса");
    expect(proteinLabel("tofu")).toBe("tofu");
  });

  it("counts the have share and the variants", () => {
    expect(haveLine(3, 5)).toBe("есть дома 3 из 5");
    expect(variantsLine(1)).toBe("ещё 1 вариант");
    expect(variantsLine(3)).toBe("ещё 3 варианта");
    expect(variantsLine(5)).toBe("ещё 5 вариантов");
  });
});

describe("rating lines", () => {
  // Intl "ru-RU" separates thousands with a non-breaking space (U+00A0).
  it("shows stars with the votes for a rated source", () => {
    expect(ratingLine({ rating_value: 4.8, rating_count: 3910, views: 412000, likes: null })).toBe(
      "★ 4,8 · 3 910 оценок",
    );
    expect(ratingLine({ rating_value: 4, rating_count: 1, views: 10, likes: null })).toBe("★ 4 · 1 оценка");
  });

  it("shows likes and views for povarenok-style sources", () => {
    expect(ratingLine({ rating_value: null, rating_count: 0, views: 412000, likes: 1240 })).toBe(
      "1 240 лайков · 412 тыс. просмотров",
    );
  });

  it("compacts big numbers with «тыс.»", () => {
    expect(compactCount(9999)).toBe("9 999");
    expect(compactCount(10000)).toBe("10 тыс.");
    expect(compactCount(412000)).toBe("412 тыс.");
  });
});

describe("portion scaling", () => {
  it("scales mass quantities without a server request", () => {
    const scaled = scaleIngredient(line({ qty: 350, qty_max: null, unit: "g", grams: 350 }), 1.5);
    expect(scaled.qty).toBeCloseTo(525, 9);
    expect(scaled.display).toBe("530 г");
  });

  it("scales piece amounts with the weight in brackets", () => {
    const scaled = scaleIngredient(line({ qty: 2, qty_max: null, unit: "clove", grams: 10 }), 3);
    expect(scaled.qty).toBe(6);
    expect(scaled.display).toBe("6 зубч. (30 г)");
  });

  it("keeps «по вкусу» lines without quantities", () => {
    const scaled = scaleIngredient(line({ qty: null, qty_max: null, unit: null, grams: null, optional: true }), 2);
    expect(scaled.display).toBe("по вкусу");
  });

  it("shows the amount tail, not the name, for quantity-less lines with an unparseable amount", () => {
    // Regression: «Мука пшеничная» (a bare name) used to be the quantity.
    expect(
      scaleIngredient(line({ raw: "Мука пшеничная", optional: false }), 2).display,
    ).toBe("—");
    expect(
      scaleIngredient(line({ raw: "Мука пшеничная — примерно 2 стакана", optional: false }), 2).display,
    ).toBe("примерно 2 стакана");
    expect(
      scaleIngredient(line({ raw: "Мука — Мука", optional: false }), 1).display,
    ).toBe("Мука");
    expect(
      scaleIngredient(line({ raw: "Соль — по вкусу", optional: true }), 2).display,
    ).toBe("по вкусу");
  });

  it("computes the servings factor and the step multiplier", () => {
    expect(servingsFactor(4, 6)).toBe(1.5);
    expect(servingsFactor(0, 6)).toBe(1);
    expect(servingsMultiplier(4, 4)).toBeNull();
    expect(servingsMultiplier(4, 6)).toBe("×1,5");
  });
});

describe("shopping helpers", () => {
  it("collects «мало» and «нет» lines in order", () => {
    const lines = [
      { pos: 0, have: "have" },
      { pos: 1, have: "low" },
      { pos: 2, have: "none" },
    ] as Array<Pick<FoodRecipeIngredient, "pos" | "have">>;
    expect(missingLines(lines)).toEqual([1, 2]);
  });

  it("spots a dish already planned as a cooked dish", () => {
    const entries = [entry({})];
    expect(isCookPlanned(entries, "recipe-1")).toBe(true);
    expect(isCookPlanned(entries, "recipe-2")).toBe(false);
    expect(isCookPlanned([entry({ status: "cooked" })], "recipe-1")).toBe(false);
    expect(isCookPlanned([entry({ status: "skipped" })], "recipe-1")).toBe(false);
    expect(isCookPlanned([entry({ cook_mode: "leftover" })], "recipe-1")).toBe(false);
  });
});
