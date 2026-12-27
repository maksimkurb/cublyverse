import type { FoodMeal } from "../../api/client";
import { MEAL_ORDER } from "./week";

/** A meal of a day, as the address keeps it: `2026-12-27.dinner`. */
export interface SlotTarget {
  day: string;
  slot: FoodMeal;
}

export function slotParam({ day, slot }: SlotTarget): string {
  return `${day}.${slot}`;
}

/** Reads a slot from the address; null for a missing or broken value. */
export function parseSlotParam(raw: string | null): SlotTarget | null {
  const match = /^(\d{4}-\d{2}-\d{2})\.(\w+)$/.exec(raw ?? "");
  const slot = MEAL_ORDER.find((meal) => meal === match?.[2]);
  return match && slot && !Number.isNaN(Date.parse(match[1])) ? { day: match[1], slot } : null;
}
