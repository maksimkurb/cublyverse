import { describe, expect, it } from "vitest";

import type { CraftStockEntry } from "../../api/client";
import { qtyLabel, unitDisplay } from "./format";

function entry(qty: number, unit: string): Pick<CraftStockEntry, "qty" | "item"> {
  return { qty, item: { unit } as CraftStockEntry["item"] };
}

describe("craft units in Russian", () => {
  it("maps canonical codes and leaves custom units alone", () => {
    expect(unitDisplay("g")).toBe("г");
    expect(unitDisplay("kg")).toBe("кг");
    expect(unitDisplay("ml")).toBe("мл");
    expect(unitDisplay("l")).toBe("л");
    expect(unitDisplay("pcs")).toBe("шт");
    expect(unitDisplay("моток")).toBe("моток");
    expect(unitDisplay("")).toBe("");
  });

  it("renders quantities with the Russian unit", () => {
    expect(qtyLabel(entry(45, "g"))).toBe("45 г");
    expect(qtyLabel(entry(45, "г"))).toBe("45 г");
    expect(qtyLabel(entry(2, "моток"))).toBe("2 моток");
  });
});
