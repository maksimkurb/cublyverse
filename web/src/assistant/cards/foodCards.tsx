// Ready cards of the food («Покушать») tools. Food results are the compact
// voice-tool rows, so the cards show what those carry: no aisles or expiry
// dates, no photos in lists; the single-recipe card asks the app API for the
// photo and the nutrition of the very same recipe.

import { useEffect, useState } from "react";

import { describeApiError } from "../../api/errors";
import {
  newOpId,
  useFoodRecipe,
  useRefreshFood,
  useSetFoodShoppingBought,
  useUndoFoodPantryBatch,
} from "../../features/food/data";
import { locationDisplayName } from "../../features/food/lists";
import { formatQtyUnit, plural } from "../../features/food/units";
import { mealLabel } from "../../features/food/week";
import { recipeRoute } from "../../features/food/RecipeView";
import { useHost } from "../../host/HostContext";
import { Checkbox } from "../../ui/controls";
import { IconBox, IconCalendar, IconStore, IconUtensils } from "../../ui/icons";
import { AssistantCard, CardBar, CardBody, CardPill, CardRow, CheckRow, type CardBlock } from "./AssistantCard";
import { needList, UnreadableResult, useCardEnv, useCardNavigate, type ToolCardProps } from "./env";
import {
  parsePantry,
  parsePantryUpdate,
  parsePlan,
  parseRecipe,
  parseRecipeRows,
  parseShopping,
  parseSuggest,
  type PantryChangeView,
  type PantryRowView,
  type ShoppingLineView,
} from "./shapes";

const FOOD = "/food";

function minutes(value: number | null): string {
  return value === null ? "" : `${value} мин`;
}

/** `food_recipe_search`. */
export function RecipeList({ data }: ToolCardProps) {
  const go = useCardNavigate();
  needList(data, "items");
  const rows = parseRecipeRows(data);
  const blocks: CardBlock[] = rows.map((r) => ({
    key: r.id || r.title,
    row: (
      <CardRow
        title={r.title}
        subtitle={[
          minutes(r.totalMin),
          r.kcal !== null ? `${Math.round(r.kcal)} ккал` : "",
          r.rating !== null ? `★ ${r.rating.toFixed(1)}` : "",
        ]
          .filter(Boolean)
          .join(" · ")}
        extra={
          r.haveTotal > 0 ? (
            <CardBar value={r.have / r.haveTotal} label={`дома ${r.have} из ${r.haveTotal} продуктов`} />
          ) : undefined
        }
        onClick={r.id ? () => go(recipeRoute(r.id)) : undefined}
      />
    ),
  }));
  return (
    <AssistantCard
      icon={IconUtensils}
      title="Рецепты"
      subtitle={rows.length === 0 ? "Ничего не нашлось" : `${rows.length} ${plural(rows.length, ["рецепт", "рецепта", "рецептов"])}`}
    >
      {blocks.length > 0 && <CardBody blocks={blocks} />}
    </AssistantCard>
  );
}

function round(value: number): number {
  return Math.round(value);
}

/** `food_recipe_get`: the whole recipe, never truncated. */
export function RecipeCard({ data }: ToolCardProps) {
  const go = useCardNavigate();
  const env = useCardEnv();
  const recipe = parseRecipe(data);
  const full = useFoodRecipe(env.workspaceId, recipe?.id || null);
  const [broken, setBroken] = useState(false);
  if (!recipe) {
    throw new UnreadableResult();
  }
  const card = full.data;
  const photo = card?.image_proxy_url && !card.image_proxy_url.endsWith("placeholder.svg") ? card.image_proxy_url : "";
  const nutrition =
    card && card.kcal !== null
      ? [
          `На порцию: ${round(card.kcal)} ккал`,
          card.protein !== null ? `белки ${round(card.protein)}` : "",
          card.fat !== null ? `жиры ${round(card.fat)}` : "",
          card.carbs !== null ? `углеводы ${round(card.carbs)} г` : "",
        ]
          .filter(Boolean)
          .join(" · ")
      : "";
  const portions = recipe.servings > 0 ? `${recipe.servings} ${plural(recipe.servings, ["порция", "порции", "порций"])}` : "";
  return (
    <AssistantCard
      icon={IconUtensils}
      title={recipe.title}
      subtitle={[minutes(recipe.totalMin), portions].filter(Boolean).join(" · ")}
      actions={recipe.id ? [{ label: "Открыть", onClick: () => go(recipeRoute(recipe.id)) }] : []}
    >
      {photo && !broken && (
        <img className="cv-card__photo" src={photo} alt="" loading="lazy" onError={() => setBroken(true)} />
      )}
      {nutrition && <p className="cv-card__note">{nutrition}</p>}
      {recipe.ingredients.length > 0 && (
        <>
          <div className="cv-card__band">Продукты</div>
          <ul className="cv-card__ingredients">
            {recipe.ingredients.map((ingredient, index) => (
              <li key={`${ingredient.name}:${index}`} className="cv-card__ingredient">
                <span>{ingredient.name || ingredient.display}</span>
                {ingredient.name && ingredient.display ? (
                  <span className="cv-card__qty">{ingredient.display}</span>
                ) : null}
              </li>
            ))}
          </ul>
        </>
      )}
      {recipe.steps.length > 0 && (
        <>
          <div className="cv-card__band">Приготовление</div>
          <ol className="cv-card__steps">
            {recipe.steps.map((step, index) => (
              <li key={index} className="cv-card__step">
                <span className="cv-card__stepno" aria-hidden="true">
                  {index + 1}
                </span>
                <span>{step}</span>
              </li>
            ))}
          </ol>
        </>
      )}
    </AssistantCard>
  );
}

const DAY_FORMAT = new Intl.DateTimeFormat("ru-RU", { weekday: "short", day: "numeric", timeZone: "UTC" });

/** «Пн 21» for a `YYYY-MM-DD` day; the raw text when it is not a date. */
export function dayLabel(day: string): string {
  const match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(day);
  if (!match) {
    return day;
  }
  const parts = DAY_FORMAT.formatToParts(new Date(Date.UTC(Number(match[1]), Number(match[2]) - 1, Number(match[3]), 12)));
  const weekday = parts.find((p) => p.type === "weekday")?.value ?? "";
  const date = parts.find((p) => p.type === "day")?.value ?? "";
  return `${weekday.charAt(0).toUpperCase()}${weekday.slice(1)} ${date}`.trim();
}

const SLOTS = ["breakfast", "lunch", "dinner", "snack"] as const;

function slotLabel(slot: string): string {
  return (SLOTS as readonly string[]).includes(slot) ? mealLabel(slot as (typeof SLOTS)[number]) : slot;
}

/** `food_plan_get` and `food_plan_suggest`. */
export function PlanWeek({ toolName, data }: ToolCardProps) {
  const go = useCardNavigate();
  const blocks: CardBlock[] = [];
  let subtitle = "";
  let title = "План недели";
  if (toolName === "food_plan_get") {
    needList(data, "entries");
    const entries = parsePlan(data);
    subtitle = `${entries.length} ${plural(entries.length, ["блюдо", "блюда", "блюд"])}`;
    const days = [...new Set(entries.map((e) => e.day))].sort();
    for (const day of days) {
      blocks.push({ band: dayLabel(day) });
      entries
        .filter((e) => e.day === day)
        .sort((a, b) => SLOTS.indexOf(a.slot as (typeof SLOTS)[number]) - SLOTS.indexOf(b.slot as (typeof SLOTS)[number]))
        .forEach((e, index) => {
          blocks.push({
            key: `${day}:${e.slot}:${index}`,
            row: (
              <CardRow
                title={e.title || "Блюдо"}
                subtitle={slotLabel(e.slot)}
                pill={
                  e.status === "cooked" ? (
                    <CardPill tone="ok">готово</CardPill>
                  ) : e.status === "skipped" ? (
                    <CardPill tone="muted">пропущено</CardPill>
                  ) : undefined
                }
                onClick={e.recipeId ? () => go(recipeRoute(e.recipeId)) : undefined}
              />
            ),
          });
        });
    }
  } else {
    title = "Варианты в план";
    needList(data, "slots", "items");
    const slots = parseSuggest(data);
    subtitle = `${slots.length} ${plural(slots.length, ["слот", "слота", "слотов"])}`;
    const single = typeof data.current_title === "string" && data.current_title !== "";
    slots.forEach((slot, si) => {
      blocks.push({ band: `${dayLabel(slot.day)} · ${slotLabel(slot.slot)}` });
      slot.items.forEach((item, index) => {
        blocks.push({
          key: `${slot.day}:${slot.slot}:${index}:${si}`,
          row: (
            <CardRow
              title={item.title}
              subtitle={item.reasons.slice(0, 2).join(" · ")}
              qty={minutes(item.totalMin)}
              pill={single && index === 0 ? <CardPill tone="accent">замена</CardPill> : undefined}
              onClick={item.recipeId ? () => go(recipeRoute(item.recipeId)) : undefined}
            />
          ),
        });
      });
    });
  }
  return (
    <AssistantCard icon={IconCalendar} title={title} subtitle={subtitle} actions={[{ label: "Открыть", onClick: () => go(FOOD) }]}>
      {blocks.length > 0 && <CardBody blocks={blocks} />}
    </AssistantCard>
  );
}

function ShoppingRow({ line, workspaceId }: { line: ShoppingLineView; workspaceId: string }) {
  const bought = useSetFoodShoppingBought();
  const host = useHost();
  const [done, setDone] = useState(line.bought);
  const [busy, setBusy] = useState(false);

  async function toggle(next: boolean) {
    if (busy || line.key === "") {
      return;
    }
    setBusy(true);
    try {
      await bought.mutateAsync({
        params: { path: { id: workspaceId, key: line.key } },
        body: { bought: next, op_id: newOpId() },
      });
      setDone(next);
      host.haptic("selection");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось отметить покупку: ${describeApiError(cause)}`);
    } finally {
      setBusy(false);
    }
  }

  return (
    <CheckRow
      done={done}
      check={
        <Checkbox
          checked={done}
          disabled={busy}
          onCheckedChange={(next) => void toggle(next)}
          aria-label={`Куплено: ${line.name}`}
        />
      }
      title={line.name}
      qty={line.qty !== null ? [formatQtyUnit(line.qty, line.unit), ...line.more].join(" + ") : undefined}
    />
  );
}

/** `food_shopping_list`. */
export function ShoppingList({ data }: ToolCardProps) {
  const go = useCardNavigate();
  const env = useCardEnv();
  needList(data, "lines");
  const lines = parseShopping(data).filter((l) => !l.hidden);
  const blocks: CardBlock[] = [];
  const todo = lines.filter((l) => !l.bought);
  const got = lines.filter((l) => l.bought);
  const add = (band: string, group: ShoppingLineView[]) => {
    if (group.length === 0) {
      return;
    }
    blocks.push({ band });
    group.forEach((line, index) => {
      blocks.push({
        key: `${line.key || line.name}:${index}`,
        row: <ShoppingRow line={line} workspaceId={env.workspaceId} />,
      });
    });
  };
  add("Нужно купить", todo);
  add("Куплено", got);
  return (
    <AssistantCard
      icon={IconStore}
      title="Список покупок"
      subtitle={lines.length === 0 ? "Список пуст" : `${lines.length} ${plural(lines.length, ["позиция", "позиции", "позиций"])} · ${got.length} куплено`}
      actions={[{ label: "Открыть", onClick: () => go(FOOD) }]}
    >
      {blocks.length > 0 && <CardBody blocks={blocks} />}
    </AssistantCard>
  );
}

const LOCATION_ORDER = ["fridge", "freezer", "pantry"];

/** `food_pantry_list`. */
export function PantryList({ data }: ToolCardProps) {
  const go = useCardNavigate();
  needList(data, "items");
  const rows = parsePantry(data);
  const places = [...new Set(rows.map((r) => r.location))].sort(
    (a, b) => (LOCATION_ORDER.indexOf(a) + 1 || 99) - (LOCATION_ORDER.indexOf(b) + 1 || 99),
  );
  const blocks: CardBlock[] = [];
  for (const place of places) {
    blocks.push({ band: locationDisplayName(place) || "Дома" });
    rows
      .filter((r) => r.location === place)
      .forEach((r, index) => {
        blocks.push({
          key: `${r.id || r.name}:${index}`,
          row: (
            <CardRow
              title={r.name}
              qty={r.qty !== null ? formatQtyUnit(r.qty, r.unit) : undefined}
              pill={
                r.level === "low" ? (
                  <CardPill tone="warn">мало</CardPill>
                ) : r.level === "out" ? (
                  <CardPill tone="danger">закончилось</CardPill>
                ) : undefined
              }
            />
          ),
        });
      });
  }
  return (
    <AssistantCard
      icon={IconBox}
      title="Дома"
      subtitle={rows.length === 0 ? "Ничего нет" : `${rows.length} ${plural(rows.length, ["продукт", "продукта", "продуктов"])}`}
      actions={[{ label: "Открыть", onClick: () => go(FOOD) }]}
    >
      {blocks.length > 0 && <CardBody blocks={blocks} />}
    </AssistantCard>
  );
}

const LEVEL_NAMES: Record<string, string> = { have: "есть", low: "мало", out: "закончилось" };

function amount(row: PantryRowView): string {
  return row.qty !== null ? formatQtyUnit(row.qty, row.unit) : "";
}

/** «4 → 2 шт»: the unit is written once when both sides share it. */
function amountChange(before: PantryRowView, after: PantryRowView): string {
  const was = amount(before);
  const now = amount(after);
  if (was === now) {
    return was;
  }
  const unit = now.indexOf(" ");
  const tail = unit < 0 ? "" : now.slice(unit);
  const short = tail !== "" && was.endsWith(tail) ? was.slice(0, -tail.length) : was;
  return `${short || "—"} → ${now || "—"}`;
}

/** Level and place changes, under the name. */
function changeNotes({ before, after }: PantryChangeView): string {
  const notes: string[] = [];
  if (before.level !== after.level) {
    notes.push(`${LEVEL_NAMES[before.level] ?? before.level} → ${LEVEL_NAMES[after.level] ?? after.level}`);
  }
  if (before.location !== after.location) {
    notes.push(`${locationDisplayName(before.location)} → ${locationDisplayName(after.location)}`);
  }
  return notes.join(" · ");
}

type UndoState =
  | { kind: "ready" }
  | { kind: "busy" }
  | { kind: "done"; skipped: string[] }
  | { kind: "error"; message: string };

/** `food_pantry_update`: what the assistant changed at home, with undo. */
export function PantryUpdate({ data }: ToolCardProps) {
  needList(data, "added");
  const env = useCardEnv();
  const host = useHost();
  const refresh = useRefreshFood();
  const undo = useUndoFoodPantryBatch();
  const [state, setState] = useState<UndoState>({ kind: "ready" });
  const { batchId, added, changed, removed, unchanged } = parsePantryUpdate(data);

  // The rows were written by the chat, not by a mutation of this app.
  useEffect(() => {
    if (batchId) {
      void refresh();
    }
  }, [batchId, refresh]);

  async function revert() {
    setState({ kind: "busy" });
    try {
      const result = await undo.mutateAsync({ params: { path: { id: env.workspaceId, bid: batchId } } });
      setState({ kind: "done", skipped: result.skipped });
      host.haptic("success");
    } catch (cause) {
      setState({ kind: "error", message: describeApiError(cause) });
      host.haptic("error");
    }
  }

  const section = (band: string, rows: CardBlock[]) =>
    rows.length > 0 && <CardBody key={band} blocks={[{ band }, ...rows]} />;
  const rowBlock = (row: PantryRowView, gone: boolean): CardBlock => ({
    key: row.id || row.name,
    row: (
      <CardRow
        title={row.name}
        subtitle={locationDisplayName(row.location)}
        qty={amount(row) || undefined}
        done={gone}
        pill={!gone && row.level !== "have" ? <CardPill tone="warn">{LEVEL_NAMES[row.level] ?? row.level}</CardPill> : undefined}
      />
    ),
  });
  const total = added.length + changed.length + removed.length;
  const busy = state.kind === "busy";

  return (
    <AssistantCard
      icon={IconBox}
      title="Обновил продукты"
      subtitle={
        total === 0
          ? "Ничего не поменялось"
          : [
              added.length > 0 ? `добавлено ${added.length}` : "",
              changed.length > 0 ? `изменено ${changed.length}` : "",
              removed.length > 0 ? `убрано ${removed.length}` : "",
            ]
              .filter(Boolean)
              .join(" · ")
      }
      actions={
        batchId && state.kind !== "done"
          ? [{ label: "Вернуть как было", variant: "outline", loading: busy, disabled: busy, onClick: () => void revert() }]
          : []
      }
    >
      {section("Добавлено", added.map((r) => rowBlock(r, false)))}
      {section(
        "Изменено",
        changed.map((change) => ({
          key: change.after.id || change.after.name,
          row: (
            <CardRow
              title={change.after.name}
              subtitle={changeNotes(change) || undefined}
              qty={amountChange(change.before, change.after) || undefined}
            />
          ),
        })),
      )}
      {section("Убрано", removed.map((r) => rowBlock(r, true)))}
      {unchanged > 0 && <p className="cv-card__note">Без изменений: {unchanged}</p>}
      {state.kind === "done" && (
        <p className="cv-card__note" role="status">
          {state.skipped.length === 0
            ? "Вернул как было"
            : `Вернул не всё. Эти продукты уже меняли после: ${state.skipped.join(", ")}`}
        </p>
      )}
      {state.kind === "error" && (
        <p className="cv-card__note" role="alert">
          Не получилось вернуть: {state.message}
        </p>
      )}
    </AssistantCard>
  );
}
