import type { CraftStockEntry } from "../../api/client";
import type { KubiMood } from "../../ui/kubi/Kubi";
import { plural } from "../../ui/plural";

/** Threshold of the low-stock filter. */
export const LOW_STOCK_MAX = 5;

export type StockLevel = "none" | "low" | "have";

export function stockLevel(qty: number): StockLevel {
  if (qty <= 0) {
    return "none";
  }
  return qty <= LOW_STOCK_MAX ? "low" : "have";
}

/** How full the cube of a level is drawn. */
export const LEVEL_FILL: Record<StockLevel, number> = { none: 0, low: 0.35, have: 1 };

export interface CraftHero {
  mood: KubiMood;
  fill: number;
  title: string;
  text: string;
  /** Number of positions that are out or running low. */
  count: number;
  kubiLabel: string;
}

/** The one main thing of the warehouse: what is out or running low. */
export function pickCraftHero(rows: CraftStockEntry[]): CraftHero {
  const short = rows.filter((row) => stockLevel(row.qty) !== "have").sort((a, b) => a.qty - b.qty);
  const count = short.length;
  if (count === 0) {
    return {
      mood: "calm",
      fill: 1,
      title: "Докупать нечего",
      text: `Нет позиций с остатком ${LOW_STOCK_MAX} и меньше`,
      count,
      kubiLabel: "Куби спокоен",
    };
  }
  const names = short.slice(0, 2).map((row) => row.item.name);
  const rest = count - names.length;
  return {
    mood: "worry",
    fill: short[0].qty <= 0 ? LEVEL_FILL.none : LEVEL_FILL.low,
    title: `Докупить ${count} ${plural(count, "материал", "материала", "материалов")}`,
    text: rest > 0 ? `${names.join(", ")} и ещё ${rest}` : names.join(" и "),
    count,
    kubiLabel: "Куби беспокоится: материалы заканчиваются",
  };
}
