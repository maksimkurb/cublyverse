// Geometry of the day's photos in the head of «Неделя»: equal vertical pieces
// with slanted cuts between them.

import type { FoodPlanEntry } from "../../api/client";
import { MEAL_ORDER } from "./week";

/** Lean of the cuts from the vertical. */
const LEAN = Math.tan((15 * Math.PI) / 180);
/** Half of the gap between two pieces, px. */
const HALF_GAP = 2;

export interface CollagePiece {
  left: string;
  width: string;
  clipPath: string;
}

const pct = (value: number) => `${Math.round(value * 10000) / 100}%`;

/** Boxes of `count` pieces in a frame of height / width `ratio`. Each box holds its slanted piece, so a photo is centred in what is seen of it. */
export function collagePieces(count: number, ratio: number): CollagePiece[] {
  const half = (LEAN * ratio) / 2;
  return Array.from({ length: count }, (_, index) => {
    const first = index === 0;
    const last = index === count - 1;
    // The cut leans to the right at the top; the outer edges stay straight.
    const from = index / count;
    const to = (index + 1) / count;
    const left = first ? 0 : from - half;
    const right = last ? 1 : to + half;
    const x = (at: number, gap: number) => {
      const share = pct((at - left) / (right - left));
      return gap === 0 ? share : `calc(${share} ${gap > 0 ? "+" : "-"} ${HALF_GAP}px)`;
    };
    const points = [
      `${x(first ? 0 : from + half, first ? 0 : 1)} 0`,
      `${x(last ? 1 : to + half, last ? 0 : -1)} 0`,
      `${x(last ? 1 : to - half, last ? 0 : -1)} 100%`,
      `${x(first ? 0 : from - half, first ? 0 : 1)} 100%`,
    ];
    return { left: pct(left), width: pct(right - left), clipPath: `polygon(${points.join(", ")})` };
  });
}

/** The dishes of a day in the order of its meals. */
export function dayDishes(entries: ReadonlyArray<FoodPlanEntry>, day: string): FoodPlanEntry[] {
  return entries.filter((entry) => entry.day === day).sort((a, b) => MEAL_ORDER.indexOf(a.slot) - MEAL_ORDER.indexOf(b.slot));
}
