// Pure helpers of the «Дома» and «Купить» lists: aisle grouping, places,
// expiry labels, quantities and the share text. No React, no network.

import type { FoodPantryItem, FoodShoppingLine } from "../../api/client";
import { formatQtyUnit, unitShort } from "./units";

const UNIT_PAIR: Record<string, string> = { g: "kg", kg: "g", ml: "l", l: "ml" };

/**
 * Units a quantity field goes through: the product's own, its pair and pieces;
 * a product counted in pieces (or unknown) gets all five. A row's other unit
 * (pack, bunch) stays one of the choices.
 */
export function unitChoices(own: string | null, current: string): Array<{ value: string; label: string }> {
  const pair = own === null ? undefined : UNIT_PAIR[own];
  const codes = own !== null && pair ? [own, pair, "pcs"] : ["pcs", "g", "kg", "ml", "l"];
  if (!codes.includes(current)) {
    codes.push(current);
  }
  return codes.map((value) => ({ value, label: unitShort(value) }));
}

/** Russian aisle names when the server sends an empty `aisle_name`. */
export const AISLE_FALLBACK_NAMES: Record<string, string> = {
  produce: "Овощи и фрукты",
  dairy: "Молочные продукты и яйца",
  meat_fish: "Мясо и рыба",
  grocery: "Бакалея",
  bread: "Хлеб и выпечка",
  frozen: "Заморозка",
  other: "Прочее",
};

/** Russian names of the pantry places. */
export const LOCATION_NAMES: Record<string, string> = {
  fridge: "Холодильник",
  freezer: "Морозилка",
  pantry: "Шкаф",
};

/** Russian names of the pantry levels. */
export const LEVEL_NAMES: Record<string, string> = {
  have: "Есть",
  low: "Мало",
  out: "Нет",
};

const LOCATION_ORDER = ["fridge", "freezer", "pantry"] as const;
type FoodLocation = (typeof LOCATION_ORDER)[number];

/** Days before the date when a row counts as expiring soon (DESIGN §2). */
export const EXPIRING_SOON_DAYS = 3;

/** Default place of a new «Дома» row by the product aisle (DESIGN §5). */
export function suggestLocation(aisle?: string | null): FoodLocation {
  if (aisle === "frozen") {
    return "freezer";
  }
  if (aisle === "produce" || aisle === "dairy" || aisle === "meat_fish") {
    return "fridge";
  }
  return "pantry";
}

/** Display name of an aisle: the server name, then the seed fallback. */
export function aisleDisplayName(aisle: string, aisleName?: string | null): string {
  const trimmed = (aisleName ?? "").trim();
  if (trimmed !== "") {
    return trimmed;
  }
  return AISLE_FALLBACK_NAMES[aisle] ?? aisle;
}

/** Display name of a pantry place. */
export function locationDisplayName(location: string): string {
  return LOCATION_NAMES[location] ?? location;
}

/** «не распознано» marker: the row has no reference ingredient. */
export function isUnrecognisedPantry(item: Pick<FoodPantryItem, "ingredient_id">): boolean {
  return item.ingredient_id === null || item.ingredient_id === undefined;
}

/** Days from `today` (`YYYY-MM-DD`) to `expiresOn`; null without a date. */
export function daysUntil(expiresOn: string | null | undefined, today: string): number | null {
  if (!expiresOn) {
    return null;
  }
  const dayMs = 24 * 60 * 60 * 1000;
  const end = Date.parse(`${expiresOn}T00:00:00Z`);
  const start = Date.parse(`${today}T00:00:00Z`);
  if (!Number.isFinite(end) || !Number.isFinite(start)) {
    return null;
  }
  return Math.round((end - start) / dayMs);
}

/** True when the row expires in 0–3 days (DESIGN §2); the past is not soon. */
export function isExpiringSoon(expiresOn: string | null | undefined, today: string): boolean {
  const days = daysUntil(expiresOn, today);
  return days !== null && days >= 0 && days <= EXPIRING_SOON_DAYS;
}

/** True when `expiresOn` is before `today`. */
export function isExpired(expiresOn: string | null | undefined, today: string): boolean {
  const days = daysUntil(expiresOn, today);
  return days !== null && days < 0;
}

/** Short Russian expiry label for the pantry row: «до пт, 19 дек». */
export function expiryLabel(expiresOn: string | null | undefined): string {
  if (!expiresOn) {
    return "";
  }
  const parsed = /^(\d{4})-(\d{2})-(\d{2})$/.exec(expiresOn);
  if (!parsed) {
    return expiresOn;
  }
  const date = new Date(Date.UTC(Number(parsed[1]), Number(parsed[2]) - 1, Number(parsed[3]), 12));
  const weekday = new Intl.DateTimeFormat("ru-RU", { weekday: "short", timeZone: "UTC" }).format(date);
  const dayMonth = new Intl.DateTimeFormat("ru-RU", { day: "numeric", month: "short", timeZone: "UTC" }).format(date);
  return `до ${weekday}, ${dayMonth}`;
}

/** Expiry badge of a pantry row, or null when there is no date. */
export function expiryBadge(
  expiresOn: string | null | undefined,
  today: string,
): { kind: "soon" | "expired"; text: string } | null {
  if (!expiresOn) {
    return null;
  }
  if (isExpired(expiresOn, today)) {
    return { kind: "expired", text: "просрочено" };
  }
  if (isExpiringSoon(expiresOn, today)) {
    return { kind: "soon", text: "скоро испортится" };
  }
  return null;
}

export interface PantryGroup {
  location: string;
  title: string;
  items: FoodPantryItem[];
}

/** Groups pantry rows by place: fridge, freezer, pantry; unknown places last. */
export function groupPantry(items: ReadonlyArray<FoodPantryItem>): PantryGroup[] {
  const byLocation = new Map<string, FoodPantryItem[]>();
  for (const item of items) {
    const list = byLocation.get(item.location) ?? [];
    list.push(item);
    byLocation.set(item.location, list);
  }
  const groups: PantryGroup[] = [];
  for (const location of LOCATION_ORDER) {
    const list = byLocation.get(location);
    if (list) {
      groups.push({ location, title: locationDisplayName(location), items: sortPantry(list) });
    }
  }
  for (const [location, list] of byLocation) {
    if (!(LOCATION_ORDER as ReadonlyArray<string>).includes(location)) {
      groups.push({ location, title: locationDisplayName(location), items: sortPantry(list) });
    }
  }
  return groups;
}

function sortPantry(items: FoodPantryItem[]): FoodPantryItem[] {
  return [...items].sort((a, b) => a.name.localeCompare(b.name, "ru"));
}

export interface ShoppingGroup {
  aisle: string;
  title: string;
  lines: FoodShoppingLine[];
}

/**
 * Groups shopping lines by aisle in the space order; aisles missing from the
 * order keep the server order at the end.
 */
export function groupShopping(
  lines: ReadonlyArray<FoodShoppingLine>,
  aisleOrder: ReadonlyArray<string>,
): ShoppingGroup[] {
  const order = new Map(aisleOrder.map((aisle, index) => [aisle, index]));
  const byAisle = new Map<string, FoodShoppingLine[]>();
  for (const line of lines) {
    const list = byAisle.get(line.aisle) ?? [];
    list.push(line);
    byAisle.set(line.aisle, list);
  }
  const aisles = [...byAisle.keys()].sort((a, b) => {
    const ia = order.get(a);
    const ib = order.get(b);
    if (ia !== undefined && ib !== undefined) {
      return ia - ib;
    }
    if (ia !== undefined) {
      return -1;
    }
    if (ib !== undefined) {
      return 1;
    }
    return 0;
  });
  return aisles.map((aisle) => {
    const group = byAisle.get(aisle) ?? [];
    const title = aisleDisplayName(aisle, group[0]?.aisle_name);
    const sorted = [...group].sort((a, b) => a.name.localeCompare(b.name, "ru"));
    return { aisle, title, lines: sorted };
  });
}

/**
 * Rows for the «В магазине» mode: bought rows are hidden, aisles stay in the
 * space order, hidden overrides stay visible so they can be restored.
 */
export function storeLines(lines: ReadonlyArray<FoodShoppingLine>): FoodShoppingLine[] {
  return lines.filter((line) => !line.bought);
}

/** Text of one shopping line for sharing: «морковь 450 г», «перец», «хлеб 1». */
export function shoppingLineQty(line: Pick<FoodShoppingLine, "qty" | "unit" | "no_qty" | "more">): string {
  if (line.no_qty || line.qty === null || line.qty === undefined) {
    return "";
  }
  // A bare number counts pieces.
  return [line, ...line.more].map((a) => formatQtyUnit(a.qty ?? 0, a.unit || "pcs")).join(" + ");
}

/** Exact quantity text of the share export (mirrors the server, no kg/l switch). */
function exportQty(line: Pick<FoodShoppingLine, "qty" | "unit" | "no_qty">): string {
  if (line.no_qty || line.qty === null || line.qty === undefined) {
    return "";
  }
  const num = new Intl.NumberFormat("ru-RU", { maximumFractionDigits: 2 }).format(Math.round(line.qty * 100) / 100);
  const shown = line.unit ? unitShort(line.unit) : "";
  return shown !== "" ? `${num} ${shown}` : num;
}

/**
 * Builds the share text like `GET /shopping/export` (F6-5): the first line is
 * «Купить» (the list is one per space), then each aisle gives its lines
 * («— морковь 450 г»); bought and hidden rows are skipped.
 */
export function buildShoppingExport(
  lines: ReadonlyArray<FoodShoppingLine>,
  aisleOrder: ReadonlyArray<string>,
): string {
  const visible = lines.filter((line) => !line.bought && !line.hidden);
  const groups = groupShopping(visible, aisleOrder);
  const out = ["Купить"];
  for (const group of groups) {
    out.push(group.title);
    for (const line of group.lines) {
      const qty = [line, ...line.more.map((a) => ({ ...a, no_qty: false }))].map(exportQty).filter((text) => text !== "").join(" + ");
      out.push(qty === "" ? `— ${line.name}` : `— ${line.name} ${qty}`);
    }
  }
  return out.join("\n");
}

const TYPED_UNITS: Record<string, string> = {
  шт: "pcs",
  г: "g",
  гр: "g",
  кг: "kg",
  мл: "ml",
  л: "l",
  уп: "pack",
  пачка: "pack",
  пачки: "pack",
  пачек: "pack",
  пучок: "bunch",
  пучка: "bunch",
};

/**
 * «молоко 2 л» is 2 l of молоко; anything else is a name as it is. A bare
 * number («молоко 2») carries no unit: the server takes the product's.
 */
export function parseShoppingText(text: string): { name: string; qty?: number; unit?: string } {
  const trimmed = text.trim();
  const match = /^(.*\S)\s+(\d+(?:[.,]\d+)?)\s*([а-я]+)?\.?$/i.exec(trimmed);
  if (!match) {
    return { name: trimmed };
  }
  const [, name = "", amount = "", word] = match;
  const qty = Number(amount.replace(",", "."));
  if (word === undefined) {
    return { name, qty };
  }
  const unit = TYPED_UNITS[word.toLowerCase()];
  return unit === undefined ? { name: trimmed } : { name, qty, unit };
}
