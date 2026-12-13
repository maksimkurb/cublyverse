import type { CraftItem, CraftStockEntry } from "../../api/client";

/** Formats a quantity without trailing zeros, in the Russian locale. */
export function formatQty(value: number): string {
  return new Intl.NumberFormat("ru-RU", { maximumFractionDigits: 3 }).format(value);
}

/**
 * Russian display of a warehouse unit: the reference stores Russian names
 * already («г», «шт»), but catalogue and import rows may carry canonical
 * codes («g», «pcs») — those render in Russian too, never as codes.
 */
export function unitDisplay(unit: string): string {
  switch (unit) {
    case "g":
      return "г";
    case "kg":
      return "кг";
    case "ml":
      return "мл";
    case "l":
      return "л";
    case "pcs":
      return "шт";
    default:
      return unit;
  }
}

/**
 * The text of a quantity field after adding delta to it; never below zero. Text
 * that is not a number counts as zero.
 */
export function stepQty(value: string, delta: number): string {
  const parsed = Number(value.trim().replace(",", "."));
  const next = Math.max(0, (Number.isFinite(parsed) ? parsed : 0) + delta);
  return String(Math.round(next * 1000) / 1000).replace(".", ",");
}

/** Quantity with its unit, for example «12 шт». */
export function qtyLabel(entry: Pick<CraftStockEntry, "qty" | "item">): string {
  return `${formatQty(entry.qty)} ${unitDisplay(entry.item.unit)}`;
}

/** Manufacturer and article line of an item; empty when neither is known. */
export function itemMeta(item: CraftItem): string {
  return [item.manufacturer, item.article].filter(Boolean).join(" · ");
}

/** Colour name and finish line of an item; empty when neither is known. */
export function itemColorLabel(item: CraftItem): string {
  return [item.color_name, item.finish].filter(Boolean).join(" · ");
}

/** Inline style of the colour swatch of an item, or undefined when unknown. */
export function swatchStyle(item: Pick<CraftItem, "color_hex">): { background: string } | undefined {
  return item.color_hex ? { background: item.color_hex } : undefined;
}

/** Parses a `#RRGGBB` value typed by the user; null when it is invalid. */
export function normalizeHex(value: string): string | null {
  const trimmed = value.trim();
  if (!trimmed) {
    return "";
  }
  if (!/^#[0-9A-Fa-f]{6}$/.test(trimmed)) {
    return null;
  }
  return trimmed.toUpperCase();
}
