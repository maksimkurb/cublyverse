import type {
  FoodMeal,
  FoodPantryItem,
  FoodPlanEntry,
  FoodRecipeIngredient,
  FoodRecipeSummary,
  FoodShoppingLine,
} from "../../api/client";
import type { KubiMood } from "../../ui/kubi/Kubi";
import { plural } from "../../ui/plural";
import { expiryLabel } from "./lists";
import { formatNum, formatQtyTimes, MEAL_ORDER } from "./week";

/*
 * The one main thing of each food screen, as pure functions of the data the
 * screen already has (unit-tested in hero.test.ts).
 */

export interface FoodHero {
  mood: KubiMood;
  /** 0..1: how much there is. */
  fill: number;
  title?: string;
  text?: string;
  kubiLabel: string;
}

const MEAL_SUFFIX: Record<FoodMeal, string> = {
  breakfast: "на завтрак",
  lunch: "на обед",
  dinner: "на ужин",
  snack: "на перекус",
};

export function portionsLabel(count: number): string {
  return `${formatNum(count)} ${plural(count, "порция", "порции", "порций")}`;
}

export interface WeekHero extends FoodHero {
  /** The next planned meal of today, when there is one. */
  entry: FoodPlanEntry | null;
  /** The shown week has no dishes at all. */
  empty: boolean;
}

/** Week: the next planned meal of today. */
export function pickWeekHero(entries: ReadonlyArray<FoodPlanEntry>, today: string, currentWeek: boolean): WeekHero {
  if (entries.length === 0) {
    return {
      entry: null,
      empty: true,
      mood: "listen",
      fill: 0,
      title: "Неделя пустая",
      text: "Подбор учтёт посуду, аллергии и время.",
      kubiLabel: "Куби ждёт план",
    };
  }
  if (!currentWeek) {
    return {
      entry: null,
      empty: false,
      mood: "calm",
      fill: 0.5,
      title: `${formatNum(entries.length)} ${plural(entries.length, "блюдо", "блюда", "блюд")} в плане`,
      text: "Другая неделя",
      kubiLabel: "Куби спокоен",
    };
  }
  const todays = entries.filter((entry) => entry.day === today);
  const next = [...todays]
    .filter((entry) => entry.status === "planned")
    .sort((a, b) => MEAL_ORDER.indexOf(a.slot as FoodMeal) - MEAL_ORDER.indexOf(b.slot as FoodMeal))[0];
  if (next) {
    return {
      entry: next,
      empty: false,
      mood: "cook",
      fill: 0.7,
      title: `${next.title} ${MEAL_SUFFIX[next.slot as FoodMeal]}`,
      text: next.cook_mode === "leftover" ? "Остатки, готовить не нужно" : portionsLabel(next.servings),
      kubiLabel: "Куби готовит",
    };
  }
  return todays.length > 0
    ? {
        entry: null,
        empty: false,
        mood: "glad",
        fill: 1,
        title: "На сегодня всё",
        text: "Блюда дня уже отмечены",
        kubiLabel: "Куби доволен",
      }
    : {
        entry: null,
        empty: false,
        mood: "calm",
        fill: 0.5,
        title: "Сегодня без готовки",
        text: "На этот день ничего не запланировано",
        kubiLabel: "Куби спокоен",
      };
}

/** The seed of the day's suggestion: the same dish until midnight. */
export function daySeed(now: Date = new Date()): number {
  return now.getFullYear() * 10000 + (now.getMonth() + 1) * 100 + now.getDate();
}

export interface RecipeHero extends FoodHero {
  recipeId: string | null;
}

/**
 * Recipes: the day's dish with everything at home, else the first dish of the
 * list with its honest «N из M».
 */
export function pickRecipeHero(
  pick: FoodRecipeSummary | undefined,
  fallback: FoodRecipeSummary | undefined,
): RecipeHero {
  const recipe = pick ?? fallback;
  if (!recipe) {
    return { recipeId: null, mood: "calm", fill: 0, kubiLabel: "Куби спокоен" };
  }
  const all = recipe.have_total > 0 && recipe.have_have >= recipe.have_total;
  const have = all ? "все продукты дома" : `дома ${formatNum(recipe.have_have)} из ${formatNum(recipe.have_total)}`;
  const time = recipe.total_min ? `${formatNum(recipe.total_min)} мин, ` : "";
  const text = `${time}${have}`;
  return {
    recipeId: recipe.id,
    mood: all ? "glad" : "almost",
    fill: recipe.have_total > 0 ? recipe.have_have / recipe.have_total : 0,
    title: recipe.title,
    text: text.charAt(0).toUpperCase() + text.slice(1),
    kubiLabel: all ? "Куби доволен: всё есть дома" : "Куби: часть продуктов нужно купить",
  };
}

/** How full the cube of an ingredient is drawn. */
export const HAVE_FILL: Record<FoodRecipeIngredient["have"], number> = { have: 1, low: 0.35, none: 0 };

export interface RecipeRemark {
  mood: KubiMood;
  fill: number;
  title: string;
  text: string;
}

/** Recipe: what Kubi says, computed from what is at home. */
export function recipeRemark(ingredients: ReadonlyArray<FoodRecipeIngredient>): RecipeRemark | null {
  if (ingredients.length === 0) {
    return null;
  }
  const missing = ingredients.filter((line) => line.have !== "have");
  const fill = (ingredients.length - missing.length) / ingredients.length;
  if (missing.length === 0) {
    return { mood: "glad", fill: 1, title: "Всё есть дома", text: "Можно готовить" };
  }
  const names = missing.slice(0, 2).map((line) => line.ingredient_name ?? line.raw);
  const rest = missing.length - names.length;
  return {
    mood: "almost",
    fill,
    title: missing.length <= 2 ? "Почти всё есть" : `Не хватает ${formatNum(missing.length)} из ${formatNum(ingredients.length)}`,
    text: `Купить: ${names.join(", ")}${rest > 0 ? ` и ещё ${formatNum(rest)}` : ""}`,
  };
}

/** Shopping: how much of the list is already bought. Hidden rows don't count. */
export function pickShopHero(lines: ReadonlyArray<FoodShoppingLine>): FoodHero {
  const shown = lines.filter((line) => !line.hidden);
  const bought = shown.filter((line) => line.bought).length;
  const left = shown.length - bought;
  if (shown.length === 0) {
    return { mood: "listen", fill: 0, title: "Покупать нечего", text: "Список пуст", kubiLabel: "Куби ждёт список" };
  }
  if (left === 0) {
    return { mood: "glad", fill: 1, title: "Всё куплено", text: `${formatNum(bought)} из ${formatNum(shown.length)} в корзине`, kubiLabel: "Куби доволен" };
  }
  return {
    mood: bought > 0 ? "almost" : "calm",
    fill: bought / shown.length,
    title: `Осталось ${formatNum(left)} ${plural(left, "продукт", "продукта", "продуктов")}`,
    text: `${formatNum(bought)} из ${formatNum(shown.length)} уже в корзине`,
    kubiLabel: "Куби следит за покупками",
  };
}

export interface PantryHero extends FoodHero {
  /** The product to act on: expired first, then expiring soon. */
  item: FoodPantryItem | null;
}

export function pickPantryHero(items: ReadonlyArray<FoodPantryItem>): PantryHero {
  const present = items.filter((item) => item.level !== "out");
  const byDate = (a: FoodPantryItem, b: FoodPantryItem) => (a.expires_on ?? "").localeCompare(b.expires_on ?? "");
  const expired = present.filter((item) => item.expired).sort(byDate);
  const soon = present.filter((item) => item.expiring_soon && !item.expired).sort(byDate);
  const item = expired[0] ?? soon[0] ?? null;
  if (item) {
    const when = item.expires_on ? expiryLabel(item.expires_on) : "";
    const amount = item.qty === null ? "" : `, ${formatQtyTimes(item.qty, item.unit)}`;
    const others = expired.length + soon.length - 1;
    return {
      item,
      mood: "worry",
      fill: item.level === "low" ? 0.35 : 1,
      title: `Проверьте: ${item.name}`,
      text: `${item.expired ? "Срок был" : "Съесть"} ${when}${amount}${others > 0 ? `. Ещё ${formatNum(others)}` : ""}`,
      kubiLabel: "Куби волнуется за срок",
    };
  }
  return items.length === 0
    ? { item: null, mood: "listen", fill: 0, title: "Дома пусто", text: "Добавьте первое — достаточно названия", kubiLabel: "Куби ждёт продукты" }
    : {
        item: null,
        mood: "glad",
        fill: present.length / items.length,
        title: "Всё свежее",
        text: `${formatNum(present.length)} из ${formatNum(items.length)} есть дома`,
        kubiLabel: "Куби доволен",
      };
}
