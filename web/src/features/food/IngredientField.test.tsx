import { describe, expect, it } from "vitest";

import { parseQtyInput, suggestionLabel } from "./IngredientField";

describe("parseQtyInput", () => {
  it.each([
    ["", undefined],
    ["  ", undefined],
    ["1,5", 1.5],
    ["200", 200],
    ["0", 0],
    ["-1", NaN],
    ["много", NaN],
  ])("reads «%s»", (raw, want) => {
    expect(parseQtyInput(raw)).toEqual(want);
  });
});

describe("suggestionLabel", () => {
  it("shows the amount with a Russian unit", () => {
    expect(suggestionLabel({ qty: 1, unit: "l" })).toBe("1 л");
    expect(suggestionLabel({ qty: 10, unit: "pcs" })).toBe("10 шт");
  });
});
