// Pure helpers of the food catalogue and the recipe card: Russian labels,
// rating lines, client-side portion scaling and shopping helpers. No React,
// no network; the card fetches once and scales quantities locally.

import type { FoodPlanEntry, FoodRecipeIngredient } from "../../api/client";
import { format, formatMass, plural, type Amount } from "./units";
import { formatNum } from "./week";

/** Rating of a search card or of a full recipe card. */
export interface RatingSource {
  rating_value: number | null;
  rating_count: number;
  views: number;
  likes: number | null;
}

/**
 * Compact count for ratings and views: «3 910» below 10 000, «412 тыс.»
 * above; millions keep one decimal («1,2 млн»).
 */
export function compactCount(value: number): string {
  if (value < 10000) {
    return formatNum(value);
  }
  if (value < 1000000) {
    return `${formatNum(Math.round(value / 1000))} тыс.`;
  }
  const millions = Math.floor(value / 100000) / 10;
  return `${formatNum(millions)} млн`;
}

/**
 * Rating line of a card: «★ 4,8 · 3 910 оценок» for a rated source,
 * «1 240 лайков · 412 тыс. просмотров» for povarenok-style likes.
 */
export function ratingLine(source: RatingSource): string {
  if (source.rating_value !== null && source.rating_count > 0) {
    const stars = formatNum(Math.round(source.rating_value * 10) / 10);
    const votes = `${compactCount(source.rating_count)} ${plural(source.rating_count, ["оценка", "оценки", "оценок"])}`;
    return `★ ${stars} · ${votes}`;
  }
  if (source.likes !== null) {
    const likes = `${compactCount(source.likes)} ${plural(source.likes, ["лайк", "лайка", "лайков"])}`;
    const views = `${compactCount(source.views)} ${plural(source.views, ["просмотр", "просмотра", "просмотров"])}`;
    return `${likes} · ${views}`;
  }
  return `${compactCount(source.views)} ${plural(source.views, ["просмотр", "просмотра", "просмотров"])}`;
}

/** Russian name of a protein kind («курица», «без мяса», …). */
export function proteinLabel(kind: string): string {
  switch (kind) {
    case "chicken":
      return "курица";
    case "turkey":
      return "индейка";
    case "duck":
      return "утка";
    case "goose":
      return "гусь";
    case "beef":
      return "говядина";
    case "pork":
      return "свинина";
    case "lamb":
      return "баранина";
    case "rabbit":
      return "кролик";
    case "game":
      return "дичь";
    case "fish":
      return "рыба";
    case "legume":
      return "бобовые";
    case "dairy":
      return "молочное";
    case "egg":
      return "яйцо";
    case "none":
      return "без мяса";
    default:
      return kind;
  }
}

/** Russian name of a nutrition label. */
export function labelName(code: string): string {
  switch (code) {
    case "fiber_high":
      return "много клетчатки";
    case "low_fat":
      return "нежирное";
    default:
      return code;
  }
}

/** Russian name of a cuisine code. */
export function cuisineLabel(code: string): string {
  switch (code) {
    case "russian":
      return "Русская";
    case "kazakh":
      return "Казахская";
    case "uzbek":
      return "Узбекская";
    case "ukrainian":
      return "Украинская";
    case "belarusian":
      return "Белорусская";
    case "georgian":
      return "Грузинская";
    case "caucasian":
      return "Кавказская";
    case "european":
      return "Европейская";
    case "italian":
      return "Итальянская";
    case "asian":
      return "Азиатская";
    case "other":
      return "Другая";
    default:
      return code;
  }
}

/** Russian name of an equipment code. */
export function equipmentLabel(code: string): string {
  switch (code) {
    case "stove":
      return "Плита";
    case "oven":
      return "Духовка";
    case "microwave":
      return "Микроволновка";
    case "multicooker":
      return "Мультиварка";
    case "blender":
      return "Блендер";
    case "mixer":
      return "Миксер";
    case "kazan":
      return "Казан";
    case "grill":
      return "Гриль";
    case "airfryer":
      return "Аэрогриль";
    case "pressure_cooker":
      return "Скороварка";
    case "steamer":
      return "Пароварка";
    case "deep_fryer":
      return "Фритюрница";
    case "food_processor":
      return "Кухонный комбайн";
    case "wok":
      return "Вок";
    case "bread_maker":
      return "Хлебопечка";
    default:
      return code;
  }
}

/** Russian name of a «have at home» mark. */
export function haveLabel(have: FoodRecipeIngredient["have"]): string {
  switch (have) {
    case "have":
      return "есть";
    case "low":
      return "мало";
    case "none":
      return "нет";
  }
}

/** «Есть дома 3 из 5» for a search card. */
export function haveLine(haveHave: number, haveTotal: number): string {
  return `есть дома ${formatNum(haveHave)} из ${formatNum(haveTotal)}`;
}

/** «ещё 3 варианта» for a dish group. */
export function variantsLine(count: number): string {
  return `ещё ${formatNum(count)} ${plural(count, ["вариант", "варианта", "вариантов"])}`;
}

/**
 * Amount tail of a stored raw line: the text after the last « — » separator
 * («Мука — примерно 2 стакана» → «примерно 2 стакана»). A line without a
 * separator is only a name, so it has no tail (null).
 */
export function rawAmountTail(raw: string): string | null {
  const index = raw.lastIndexOf(" — ");
  if (index < 0) {
    return null;
  }
  const tail = raw.slice(index + " — ".length).trim();
  return tail === "" ? null : tail;
}

/**
 * Display of a line without a quantity: the amount tail of the raw line when
 * the source gave one (even unparseable), else «по вкусу» for optional lines,
 * else «—». Never the ingredient name itself. Mirrors `qtylessDisplay` in
 * internal/features/food/card.go.
 */
export function qtylessDisplay(raw: string, optional: boolean): string {
  const tail = rawAmountTail(raw);
  if (tail !== null) {
    return tail;
  }
  return optional ? "по вкусу" : "—";
}

/** Units the server renders as plain mass or volume: no weight brackets. */
const MASS_UNITS: ReadonlySet<string> = new Set(["g", "kg", "ml", "l"]);

/**
 * Quantities of one ingredient line scaled by `factor`, with the screen
 * text rebuilt by the same rules as the server: piece-like amounts keep
 * the weight in brackets from the scaled grams.
 */
export function scaleIngredient(
  line: Pick<FoodRecipeIngredient, "qty" | "qty_max" | "unit" | "grams" | "raw" | "optional">,
  factor: number,
): { qty: number | null; qtyMax: number | null; grams: number | null; display: string } {
  const qty = line.qty === null ? null : line.qty * factor;
  const qtyMax = line.qty_max === null ? null : line.qty_max * factor;
  const grams = line.grams === null ? null : line.grams * factor;
  if (qty === null && qtyMax === null) {
    return { qty, qtyMax, grams, display: qtylessDisplay(line.raw, line.optional) };
  }
  const unit = line.unit ?? "";
  const amount: Amount = { kind: "qty", qty: qty ?? 0, qtyMax: qtyMax ?? 0, unit, text: line.raw };
  const head = format(amount, true);
  if (MASS_UNITS.has(unit) || unit === "" || grams === null) {
    return { qty, qtyMax, grams, display: head };
  }
  let bracket = formatMass(grams, "g");
  if (qtyMax !== null && qty !== null && qty !== 0) {
    const gramsMax = (grams / qty) * qtyMax;
    if (Math.abs(gramsMax - grams) > 1e-9) {
      bracket = `${formatMass(grams, "g")}–${formatMass(gramsMax, "g")}`;
    }
  }
  return { qty, qtyMax, grams, display: `${head} (${bracket})` };
}

/** Scaling factor between the loaded card and the chosen portions. */
export function servingsFactor(base: number, target: number): number {
  if (base <= 0 || target <= 0) {
    return 1;
  }
  return target / base;
}

/** «×1,5» multiplier shown at unmarked steps when portions differ. */
export function servingsMultiplier(base: number, target: number): string | null {
  if (base <= 0 || target <= 0 || base === target) {
    return null;
  }
  const factor = target / base;
  const rounded = Math.round(factor * 10) / 10;
  return `×${formatNum(rounded)}`;
}

/** Lines that «добавить недостающее» posts: «мало» and «нет», in order. */
export function missingLines(
  ingredients: ReadonlyArray<Pick<FoodRecipeIngredient, "pos" | "have">>,
): number[] {
  return ingredients.filter((line) => line.have !== "have").map((line) => line.pos);
}

/**
 * True when the dish already stands in the open week as a cooked dish:
 * planned, not leftovers, not cooked and not skipped. The card then shows
 * «уже в покупках» instead of «добавить недостающее».
 */
export function isCookPlanned(entries: ReadonlyArray<FoodPlanEntry>, recipeId: string): boolean {
  return entries.some(
    (entry) =>
      entry.recipe_id === recipeId && entry.status === "planned" && entry.cook_mode !== "leftover",
  );
}

/** Russian name of an allergen code. */
export function allergenLabel(code: string): string {
  switch (code) {
    case "gluten":
      return "глютен";
    case "crustaceans":
      return "ракообразные";
    case "eggs":
      return "яйца";
    case "fish":
      return "рыба";
    case "peanuts":
      return "арахис";
    case "soy":
      return "соя";
    case "milk":
      return "молоко";
    case "nuts":
      return "орехи";
    case "celery":
      return "сельдерей";
    case "mustard":
      return "горчица";
    case "sesame":
      return "кунжут";
    case "sulphites":
      return "сульфиты";
    case "lupin":
      return "люпин";
    case "molluscs":
      return "моллюски";
    default:
      return code;
  }
}

/** Russian name of a feedback reason code shown in the card. */
export function reasonLabel(reason: string): string {
  switch (reason) {
    case "fatty":
      return "жирно";
    case "long":
      return "долго";
    case "spicy":
      return "остро";
    default:
      return reason.startsWith("dislike:") ? "не люблю" : reason;
  }
}

/** Import-step names in Russian (the failed-step label of a link import). */
export function importStepName(step: string | null | undefined): string {
  switch (step) {
    case "fetch":
      return "Загрузка страницы";
    case "parse":
      return "Разбор рецепта";
    case "photos":
      return "Загрузка фото";
    case "match":
      return "Ингредиенты";
    default:
      return "Импорт";
  }
}

/** The label of a recipe imported from a link («Импорт…» / «Ждёт проверки» / «Не удалось …»). */
export function importStatusLabel(status: string | null | undefined, step?: string | null): string | null {
  switch (status) {
    case "running":
      return "Импорт…";
    case "awaiting_review":
      return "Ждёт проверки";
    case "failed":
      return `Не удалось: ${importStepName(step)}`;
    default:
      return null;
  }
}
