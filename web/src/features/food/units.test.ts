import { describe, expect, it } from "vitest";

import vectors from "../../../../internal/features/food/units/testdata/vectors.json";
import { format, formatMass, formatQtyUnit, formatWithGrams, grams, parse, plural, scale, type Amount } from "./units";

// The same file is checked by the Go test in internal/features/food/units.
interface ParseVector {
  name: string;
  input: string;
  piece_grams: number;
  ml_grams: number;
  factor: number;
  expect: {
    kind: string;
    qty: number;
    qty_max: number;
    unit: string;
    full: string;
    short: string;
    with_grams: string;
    grams: number | null;
    grams_max: number | null;
  };
}

const near = (a: number | null, b: number | null) =>
  a === null || b === null ? a === b : Math.abs(a - b) < 1e-9;

describe("shared vectors", () => {
  it("has 100+ parse vectors", () => {
    expect(vectors.parse.length).toBeGreaterThanOrEqual(100);
  });

  for (const v of vectors.parse as ParseVector[]) {
    it(`parse ${JSON.stringify(v.input)} (${v.name}) x${v.factor}`, () => {
      const a = parse(v.input);
      expect(a.kind).toBe(v.expect.kind);
      expect(a.unit).toBe(v.expect.unit);
      expect(near(a.qty, v.expect.qty)).toBe(true);
      expect(near(a.qtyMax, v.expect.qty_max)).toBe(true);
      const s = scale(a, v.factor);
      expect(format(s, false)).toBe(v.expect.full);
      expect(format(s, true)).toBe(v.expect.short);
      expect(formatWithGrams(s, true, v.piece_grams, v.ml_grams)).toBe(v.expect.with_grams);
      let g: number | null = null;
      let gm: number | null = null;
      if (a.kind === "qty") {
        g = grams(s.qty, s.unit, v.piece_grams, v.ml_grams);
        if (g !== null && s.qtyMax !== 0) gm = grams(s.qtyMax, s.unit, v.piece_grams, v.ml_grams);
      }
      expect(near(g, v.expect.grams)).toBe(true);
      expect(near(gm, v.expect.grams_max)).toBe(true);
    });
  }

  it.each(vectors.round)("formatMass($value, $unit) = $text", ({ value, unit, text }) => {
    expect(formatMass(value, unit as "g" | "ml")).toBe(text);
  });

  it.each(vectors.plural)("plural($n) = $text", ({ n, forms, text }) => {
    expect(plural(n, forms as [string, string, string])).toBe(text);
  });
});

describe("robustness", () => {
  it("never throws on junk", () => {
    for (const s of ["", " ", "&#;", "&#99999999999;", "1/0", "9999999999999999999999 г", "-", "2-", "\\", "½½", "1...", "ёё", "3-1 г", "1 \u0000 г", "&bogus;"]) {
      const a: Amount = parse(s);
      format(scale(a, 2), false);
      formatWithGrams(a, true, 5, 1);
    }
  });
});

describe("formatQtyUnit", () => {
  it.each([
    [25, "g", "25 г"],
    [133.33, "g", "130 г"],
    [450, "g", "450 г"],
    [500, "g", "0,5 кг"],
    [1000, "g", "1 кг"],
    [1016.67, "g", "1,02 кг"],
    [500, "ml", "0,5 л"],
    [1000, "ml", "1 л"],
    [2, "kg", "2 кг"],
    [0.25, "kg", "250 г"],
    [3, "pcs", "3 шт"],
    [1.333, "", "1,33"],
  ])("%s %s -> %s", (qty, unit, want) => {
    expect(formatQtyUnit(qty, unit)).toBe(want);
  });
});
