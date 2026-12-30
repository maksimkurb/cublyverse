import { describe, expect, it } from "vitest";

import type { FoodPantryItem, FoodShoppingLine } from "../../api/client";
import {
  aisleDisplayName,
  buildShoppingExport,
  daysUntil,
  expiryBadge,
  expiryLabel,
  groupPantry,
  groupShopping,
  isExpired,
  isExpiringSoon,
  isUnrecognisedPantry,
  shoppingLineQty,
  storeLines,
  suggestLocation, parseShoppingText } from "./lists";

function pantry(overrides: Partial<FoodPantryItem> = {}): FoodPantryItem {
  return {
    id: "p1",
    name: "Молоко",
    ingredient_id: "ing-1",
    qty: 500,
    unit: "г",
    level: "have",
    location: "fridge",
    expires_on: null,
    expiring_soon: false,
    expired: false,
    purchase_id: null,
    updated_at: "2026-12-14T10:00:00Z",
    ...overrides,
  } as FoodPantryItem;
}

function line(overrides: Partial<FoodShoppingLine> = {}): FoodShoppingLine {
  return {
    product_key: "ing:1",
    name: "Морковь",
    aisle: "produce",
    aisle_name: "Овощи",
    qty: 450,
    unit: "г",
    more: [], no_qty: false,
    sources: [],
    have: "none",
    manual: [],
    bought: false,
    bought_qty: null,
    bought_unit: null,
    hidden: false,
    edited: false,
    ...overrides,
  } as FoodShoppingLine;
}

describe("suggestLocation", () => {
  it("follows the aisle: frozen to the freezer, produce to the fridge", () => {
    expect(suggestLocation("frozen")).toBe("freezer");
    expect(suggestLocation("produce")).toBe("fridge");
    expect(suggestLocation("dairy")).toBe("fridge");
    expect(suggestLocation("meat_fish")).toBe("fridge");
  });

  it("puts the rest and the unrecognised name to the pantry", () => {
    expect(suggestLocation("grocery")).toBe("pantry");
    expect(suggestLocation("bread")).toBe("pantry");
    expect(suggestLocation("other")).toBe("pantry");
    expect(suggestLocation(null)).toBe("pantry");
    expect(suggestLocation(undefined)).toBe("pantry");
  });
});

describe("unrecognised pantry rows", () => {
  it("marks rows without an ingredient", () => {
    expect(isUnrecognisedPantry(pantry({ ingredient_id: null }))).toBe(true);
    expect(isUnrecognisedPantry(pantry({ ingredient_id: "ing-1" }))).toBe(false);
  });
});

describe("expiry", () => {
  it("counts 0–3 days as soon and the past as expired", () => {
    expect(isExpiringSoon("2026-12-14", "2026-12-14")).toBe(true);
    expect(isExpiringSoon("2026-12-17", "2026-12-14")).toBe(true);
    expect(isExpiringSoon("2026-12-18", "2026-12-14")).toBe(false);
    expect(isExpired("2026-12-13", "2026-12-14")).toBe(true);
    expect(isExpired("2026-12-14", "2026-12-14")).toBe(false);
    expect(daysUntil(null, "2026-12-14")).toBe(null);
  });

  it("labels expired and soon rows in Russian", () => {
    expect(expiryBadge("2026-12-13", "2026-12-14")).toEqual({ kind: "expired", text: "просрочено" });
    expect(expiryBadge("2026-12-16", "2026-12-14")).toEqual({ kind: "soon", text: "скоро испортится" });
    expect(expiryBadge("2026-12-25", "2026-12-14")).toBe(null);
    expect(expiryBadge(null, "2026-12-14")).toBe(null);
    expect(expiryLabel("2026-12-19")).toMatch(/^до /);
  });
});

describe("groupPantry", () => {
  it("groups by place in fridge/freezer/pantry order with Russian titles", () => {
    const groups = groupPantry([
      pantry({ id: "a", name: "Хлеб", location: "pantry" }),
      pantry({ id: "b", name: "Молоко", location: "fridge" }),
      pantry({ id: "c", name: "Горошек", location: "freezer" }),
    ]);
    expect(groups.map((group) => group.location)).toEqual(["fridge", "freezer", "pantry"]);
    expect(groups.map((group) => group.title)).toEqual(["Холодильник", "Морозилка", "Шкаф"]);
  });
});

describe("groupShopping", () => {
  it("orders aisles in the space order and falls back to Russian names", () => {
    const lines = [
      line({ product_key: "a", name: "Хлеб", aisle: "bread", aisle_name: "" }),
      line({ product_key: "b", name: "Морковь", aisle: "produce", aisle_name: "" }),
    ];
    const groups = groupShopping(lines, ["produce", "bread"]);
    expect(groups.map((group) => group.aisle)).toEqual(["produce", "bread"]);
    expect(groups[0]?.title).toBe("Овощи и фрукты");
    expect(aisleDisplayName("produce", "")).toBe("Овощи и фрукты");
    expect(aisleDisplayName("produce", "Овощи")).toBe("Овощи");
  });

  it("hides bought rows in the store mode", () => {
    const lines = [line({ product_key: "a" }), line({ product_key: "b", bought: true })];
    expect(storeLines(lines).map((row) => row.product_key)).toEqual(["a"]);
  });
});

describe("shoppingLineQty", () => {
  it("renders grams and bare counts, «по вкусу» as empty", () => {
    expect(shoppingLineQty(line({ qty: 450, unit: "г", more: [], no_qty: false }))).toBe("450 г");
    expect(shoppingLineQty(line({ qty: 1, unit: "", more: [], no_qty: false }))).toBe("1 шт");
    expect(shoppingLineQty(line({ qty: null, unit: null, more: [], no_qty: true }))).toBe("");
  });
});

describe("buildShoppingExport", () => {
  it("matches the server text: single-list head, aisles, bought and hidden skipped", () => {
    const text = buildShoppingExport(
      [
        line({ product_key: "milk", name: "молоко", aisle: "dairy", aisle_name: "Молочка", qty: 700, unit: "г" }),
        line({ product_key: "bread", name: "хлеб", aisle: "other", aisle_name: "Прочее", qty: 1, unit: "" }),
        line({ product_key: "pepper", name: "перец", aisle: "other", aisle_name: "Прочее", qty: null, unit: null, more: [], no_qty: true }),
        line({ product_key: "hidden", name: "укроп", aisle: "other", aisle_name: "Прочее", hidden: true }),
        line({ product_key: "bought", name: "морковь", aisle: "produce", aisle_name: "Овощи", bought: true }),
      ],
      ["produce", "dairy", "other"],
    );
    expect(text).toBe("Купить\nМолочка\n— молоко 700 г\nПрочее\n— перец\n— хлеб 1");
  });
});

describe("parseShoppingText", () => {
  it.each([
    ["молоко 2 л", { name: "молоко", qty: 2, unit: "l" }],
    ["картошка 3", { name: "картошка", qty: 3 }],
    ["фарш 500", { name: "фарш", qty: 500 }],
    ["сыр 0,5 кг", { name: "сыр", qty: 0.5, unit: "kg" }],
    ["масло 82 процента", { name: "масло 82 процента" }],
    [" хлеб ", { name: "хлеб" }],
  ])("reads %s", (text, want) => {
    expect(parseShoppingText(text)).toEqual(want);
  });
});
