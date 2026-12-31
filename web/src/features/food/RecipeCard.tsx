import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";

import type {
  FoodMeal,
  FoodPlanEntry,
  FoodRecipeCard as FoodRecipeCardData,
} from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { AddButton, Badge, Button, Chips, Notice, SelectField, Sheet, Skeleton, Stepper, TextField } from "../../ui/controls";
import { navigate } from "../../router/router";
import { pushToast } from "../../ui/toasts";
import { slotParam } from "./slotParam";
import {
  allergenLabel,
  cuisineLabel,
  equipmentLabel,
  haveLabel,
  isCookPlanned,
  labelName,
  missingLines,
  ratingLine,
  scaleIngredient,
  servingsFactor,
  servingsMultiplier,
  variantsLine,
} from "./catalog";
import {
  asFoodConflict,
  newOpId,
  useAddFoodFavorite,
  useAddFoodShoppingManual,
  useDeleteFoodRecipe,
  useFoodPlan,
  useFoodPrefs,
  useFoodRecipe,
  useRemoveFoodFavorite,
  useSetFoodFeedback,
  useSetFoodPlanSlot,
} from "./data";
import { browserTimeZone, currentMonday, dayHeading, dayMonthLabel, formatNum, leftoverLabel, mealLabel, mealsForDay, unsafeLabel, weekDays, zonedToday } from "./week";
import { CookScreen } from "./CookScreen";
import { cookStepMarks, splitAnnotated } from "./cook";
import { CheckRow } from "./OptionRows";
import { OwnRecipeForm } from "./OwnRecipeForm";
import { CoverPhoto, isPhotoPlaceholder, Lightbox, Photo, useCoverPhoto } from "../../ui/photo";
import { HeroHeader } from "../../ui/HeroHeader";
import { DishArt, dishKindOf } from "../../ui/kubi/Dish";
import { FillRing, Kubi } from "../../ui/kubi/Kubi";
import { IconStar } from "../../ui/icons";
import { HAVE_FILL, recipeRemark } from "./hero";
import { plural } from "./units";

import "../../ui/rows.css";
import "./food.css";
import "./recipe.css";

/** Photo of the card: the proxy image or a placeholder block; tap zooms. */
function RecipePhoto({ url, title }: { url: string | null; title: string }) {
  const [zoom, setZoom] = useState(false);
  const zoomable = url !== null && !isPhotoPlaceholder(url);
  return (
    <>
      <Photo url={url} alt={title} ratio="16 / 9" eager onOpen={zoomable ? () => setZoom(true) : undefined} />
      {zoom && zoomable && <Lightbox url={url as string} alt={title} onClose={() => setZoom(false)} />}
    </>
  );
}

/**
 * One step of the card: the marked-up rewrite with scaled quantity badges
 * when the step has markup (the same rendering as the cook mode, minus the
 * timer buttons — timer phrases are only highlighted), the plain text
 * otherwise. Photo-only steps (no text) stay as they are.
 */
function CardStepText({
  step,
  linesByPos,
  factor,
}: {
  step: FoodRecipeCardData["steps"][number];
  linesByPos: Map<number, Parameters<typeof scaleIngredient>[0]>;
  factor: number;
}) {
  if (step.text_annotated === null) {
    return <>{step.text}</>;
  }
  const built = cookStepMarks(step, linesByPos, factor);
  const segments = splitAnnotated(built.text, built.marks);
  return (
    <>
      {segments.map((part, index) =>
        part.badge !== null ? (
          <span key={index} className="food-step__qty">
            {part.badge}
          </span>
        ) : part.timer ? (
          <span key={index} className="food-steps__time">
            {part.text}
          </span>
        ) : (
          <span key={index}>{part.text}</span>
        ),
      )}
    </>
  );
}

/** * Compact zoomable photo (a step photo or an extra article photo): tap opens
 * the same lightbox as the main photo; a broken address hides the photo
 * instead of leaving a placeholder block in the text flow.
 */
function ZoomablePhoto({ url, alt, className = "" }: { url: string | null | undefined; alt: string; className?: string }) {
  const [zoom, setZoom] = useState(false);
  const [broken, setBroken] = useState(false);
  if (isPhotoPlaceholder(url) || broken) {
    return null;
  }
  return (
    <>
      <button
        type="button"
        className={`food-zoomphoto__open ${className}`}
        aria-label={`Увеличить фото: ${alt}`}
        onClick={() => setZoom(true)}
      >
        <img
          className="food-zoomphoto"
          src={url as string}
          alt=""
          loading="lazy"
          draggable={false}
          onError={() => setBroken(true)}
        />
      </button>
      {zoom && <Lightbox url={url as string} alt={alt} onClose={() => setZoom(false)} />}
    </>
  );
}

/** «КБЖУ и клетчатка на порцию» grid; values never change with portions. */
function NutritionGrid({ card }: { card: FoodRecipeCardData }) {
  const cells: Array<{ label: string; value: number | null }> = [
    { label: "Ккал", value: card.kcal },
    { label: "Белки", value: card.protein },
    { label: "Жиры", value: card.fat },
    { label: "Углеводы", value: card.carbs },
    { label: "Клетчатка", value: card.fiber },
  ];
  return (
    <section aria-label="КБЖУ на порцию">
      <div className="food-nut">
        {cells.map((cell) => (
          <div key={cell.label} className="food-nut__cell">
            <b>{cell.value === null || cell.value === undefined ? "—" : formatNum(cell.value)}</b>
            <span>{cell.label}</span>
          </div>
        ))}
      </div>
      {card.fiber_partial && card.fiber !== null && (
        <p className="cv-field__hint">Клетчатка занижена: часть продуктов без граммов.</p>
      )}
    </section>
  );
}

/* ---------- «В план» ---------- */

interface PlanTarget {
  recipe_id: string;
  servings: number;
  leftover_days?: number;
  version?: number;
  allow_allergen?: boolean;
}

/**
 * Puts the recipe into a slot of the open week. An unsafe dish is placed
 * only through «Всё равно поставить»; missing equipment only warns.
 */
function PlanDialog({
  workspaceId,
  recipeId,
  recipeTitle,
  servings,
  week,
  unsafeNames,
  onClose,
}: {
  workspaceId: string;
  recipeId: string;
  recipeTitle: string;
  servings: number;
  week: string;
  unsafeNames: string[];
  onClose: () => void;
}) {
  const host = useHost();
  const prefs = useFoodPrefs(workspaceId);
  const plan = useFoodPlan(workspaceId, week);
  const setSlot = useSetFoodPlanSlot();
  const [day, setDay] = useState(() => {
    const today = zonedToday(prefs.data?.timezone ?? browserTimeZone());
    return weekDays(week).includes(today) ? today : week;
  });
  const [meal, setMeal] = useState<FoodMeal>("dinner");
  const [leftoverDays, setLeftoverDays] = useState(0);
  const [confirmed, setConfirmed] = useState(false);
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState<string | null>(null);
  const days = useMemo(() => weekDays(week), [week]);

  // The slot list follows the per-day schedule of the chosen day.
  const scheduled = useMemo<ReadonlyArray<FoodMeal>>(
    () => mealsForDay(prefs.data?.meals.days, day),
    [prefs.data, day],
  );
  useEffect(() => {
    if (!scheduled.includes(meal)) {
      setMeal(scheduled[0] ?? "dinner");
    }
  }, [scheduled, meal]);

  const entries = useMemo(() => plan.data?.entries ?? [], [plan.data]);
  const occupied = useMemo(
    () => entries.find((entry) => entry.day === day && entry.slot === meal),
    [entries, day, meal],
  );

  async function submit(allowUnsafe: boolean) {
    setBusy(true);
    setFailed(null);
    try {
      const body: PlanTarget = {
        recipe_id: recipeId,
        servings,
        // An explicit 0 would cancel «Ужин доедаем на обед» of the settings.
        ...(leftoverDays > 0 ? { leftover_days: leftoverDays } : {}),
        ...(occupied ? { version: occupied.version } : {}),
        ...(allowUnsafe ? { allow_allergen: true } : {}),
      };
      await setSlot.mutateAsync({ params: { path: { id: workspaceId, day, slot: meal } }, body });
      host.haptic("success");
      pushToast(`${mealLabel(meal)}, ${dayMonthLabel(day)}: «${recipeTitle}».`);
      onClose();
    } catch (cause) {
      const conflict = asFoodConflict(cause);
      if (conflict?.code === "unsafe_recipe") {
        host.haptic("warning");
        setConfirmed(false);
        setFailed(conflict.message ?? "Блюдо небезопасно для участника.");
      } else if (conflict?.code === "plan_changed") {
        host.haptic("error");
        setFailed("Слот занят или план изменился: обновите неделю и попробуйте ещё раз.");
      } else {
        host.haptic("error");
        setFailed(describeApiError(cause));
      }
    } finally {
      setBusy(false);
    }
  }

  const unsafe = unsafeNames.length > 0 && !confirmed;

  const footer =
    unsafeNames.length === 0 ? (
      <Button variant="primary" big block loading={busy} onClick={() => void submit(false)}>
        {occupied ? "Заменить" : "В план"}
      </Button>
    ) : unsafe ? (
      <>
        <Button variant="primary" big block loading={busy} onClick={() => setConfirmed(true)}>
          Всё равно поставить
        </Button>
        <Button block onClick={onClose}>
          Назад
        </Button>
      </>
    ) : (
      <Button variant="primary" big block loading={busy} onClick={() => void submit(true)}>
        Всё равно поставить
      </Button>
    );

  return (
    <Sheet title={`В план: ${recipeTitle}`} onClose={onClose} footer={footer}>
      <div className="cv-form">
        {unsafe && (
          <Notice tone="error" title={unsafeLabel(unsafeNames)}>
            <span>{failed ?? "Блюдо небезопасно для участника. Всё равно поставить?"}</span>
          </Notice>
        )}
        {failed !== null && !unsafe && (
          <Notice tone="error">
            <span>{failed}</span>
          </Notice>
        )}
        {occupied && (
          <Notice>
            <span>Сейчас здесь «{occupied.title}». Постановка заменит это блюдо.</span>
          </Notice>
        )}
        <SelectField label="День" value={day} onChange={(event) => setDay(event.target.value)}>
          {days.map((value) => (
            <option key={value} value={value}>
              {dayHeading(value)}
            </option>
          ))}
        </SelectField>
        <SelectField label="Приём пищи" value={meal} onChange={(event) => setMeal(event.target.value as FoodMeal)}>
          {scheduled.map((slot) => (
            <option key={slot} value={slot}>
              {mealLabel(slot)}
            </option>
          ))}
        </SelectField>
        <div className="cv-field">
          <span className="cv-field__label" aria-hidden="true">
            Варим впрок
          </span>
          <Chips
            label="Варим ещё на N дней"
            columns={4}
            value={leftoverDays}
            options={[0, 1, 2, 3].map((value) => ({
              value,
              label: value === 0 ? "0" : `+${value}`,
              ariaLabel: value === 0 ? "Без запаса" : `Варим ещё на ${value}`,
            }))}
            onChange={setLeftoverDays}
          />
        </div>
      </div>
    </Sheet>
  );
}

/* ---------- Feedback ---------- */

type ReasonMode = "none" | "fatty" | "long" | "spicy" | "dislike" | "text";

/** Rating, «больше не предлагать» and the reason; replaces the whole row.
 * Instant save: a star tap PUTs at once (reason/never included), a reason or
 * never change re-saves while rated, rapid taps queue sequentially
 * (last click wins). Before the first star everything stays local. */
function FeedbackSection({ workspaceId, card }: { workspaceId: string; card: FoodRecipeCardData }) {
  const host = useHost();
  const feedback = useSetFoodFeedback();
  const [stars, setStars] = useState(card.my_stars ?? 0);
  const [never, setNever] = useState(card.my_never_suggest);
  const [mode, setMode] = useState<ReasonMode>(
    card.my_reason === null ? (card.my_note !== null ? "text" : "none") : card.my_reason.startsWith("dislike:") ? "dislike" : (card.my_reason as ReasonMode),
  );
  const [dislikeId, setDislikeId] = useState(
    card.my_reason !== null && card.my_reason.startsWith("dislike:") ? card.my_reason.slice("dislike:".length) : "",
  );
  const [note, setNote] = useState(card.my_note ?? "");
  const queueRef = useRef<Promise<unknown>>(Promise.resolve());

  const recognized = card.ingredients.filter((line) => line.ingredient_id !== null);

  function reasonOf(nextMode: ReasonMode, nextDislikeId: string): string | null {
    return nextMode === "fatty" || nextMode === "long" || nextMode === "spicy"
      ? nextMode
      : nextMode === "dislike" && nextDislikeId !== ""
        ? `dislike:${nextDislikeId}`
        : null;
  }

  function save(next: { stars: number; never: boolean; mode: ReasonMode; dislikeId: string; note: string }) {
    const run = async () => {
      try {
        await feedback.mutateAsync({
          params: { path: { id: workspaceId, rid: card.id } },
          body: {
            stars: next.stars === 0 ? null : next.stars,
            never_suggest: next.never,
            reason: reasonOf(next.mode, next.dislikeId),
            note: next.mode === "text" && next.note.trim() !== "" ? next.note.trim() : null,
          },
        });
        host.haptic("success");
        pushToast("Оценка сохранена.");
      } catch (cause) {
        host.haptic("error");
        pushToast(`Не удалось сохранить оценку: ${describeApiError(cause)}`);
      }
    };
    queueRef.current = queueRef.current.then(run, run);
    void queueRef.current;
  }

  function pickStars(value: number) {
    setStars(value);
    save({ stars: value, never, mode, dislikeId, note });
  }

  function pickNever(value: boolean) {
    setNever(value);
    if (stars > 0) {
      save({ stars, never: value, mode, dislikeId, note });
    }
  }

  function pickMode(nextMode: ReasonMode) {
    setMode(nextMode);
    if (stars > 0) {
      save({ stars, never, mode: nextMode, dislikeId, note });
    }
  }

  function pickDislike(value: string) {
    setDislikeId(value);
    if (stars > 0) {
      save({ stars, never, mode, dislikeId: value, note });
    }
  }

  function saveNote() {
    if (stars > 0) {
      save({ stars, never, mode, dislikeId, note });
    }
  }

  return (
    <section aria-label="Оценка блюда">
      <h3 className="kb-group">Оценка</h3>
      {card.feedback.length > 0 && (
        <ul className="kb-rows" aria-label="Оценки участников">
          {card.feedback.map((member) => (
            <li key={member.user_id} className="kb-row">
              <span className="kb-row__main">
                <span className="kb-row__title">{member.display_name || "Участник"}</span>
                {member.never_suggest && <span className="kb-row__sub">больше не предлагать</span>}
              </span>
              {member.stars !== null && <span className="kb-row__value">★ {formatNum(member.stars)}</span>}
            </li>
          ))}
        </ul>
      )}
      <div className="food-block">
        <div className="food-stars" role="group" aria-label="Оценка от 1 до 5">
          {[1, 2, 3, 4, 5].map((value) => (
            <button
              key={value}
              type="button"
              className="food-stars__btn"
              aria-pressed={stars === value}
              aria-label={`Оценить на ${value}`}
              onClick={() => pickStars(value)}
            >
              <span aria-hidden="true">{value <= stars ? "★" : "☆"}</span>
            </button>
          ))}
        </div>
      </div>
      <ul className="kb-rows">
        <CheckRow label="Больше не предлагать" checked={never} disabled={stars === 0} onChange={pickNever} />
      </ul>
      {stars > 0 && (
        <div className="food-block">
          <span className="cv-field__label" aria-hidden="true">
            Почему не подошло
          </span>
          <Chips
            wrap
            label="Причина"
            value={mode}
            options={[
              { value: "none", label: "Без причины" },
              { value: "fatty", label: "Жирно" },
              { value: "long", label: "Долго" },
              { value: "spicy", label: "Остро" },
              { value: "dislike", label: "Не люблю" },
              { value: "text", label: "Свой текст" },
            ]}
            onChange={pickMode}
          />
          {mode === "dislike" && (
            <SelectField label="Какой продукт" value={dislikeId} onChange={(event) => pickDislike(event.target.value)}>
              <option value="">Выберите из рецепта</option>
              {recognized.map((line) => (
                <option key={line.pos} value={line.ingredient_id as string}>
                  {line.ingredient_name ?? line.raw}
                </option>
              ))}
            </SelectField>
          )}
          {mode === "text" && (
            <TextField
              label="Заметка"
              placeholder="Например: в следующий раз меньше соли"
              value={note}
              maxLength={1000}
              onChange={(event) => setNote(event.target.value)}
              onBlur={saveNote}
            />
          )}
        </div>
      )}
    </section>
  );
}

/* ---------- Card ---------- */

export interface CardPlanEntry {
  day: string;
  slot: FoodMeal;
  version: number;
  servings: number;
}

/**
 * Recipe card content: photo, rating, portions scaled locally, «есть дома»,
 * КБЖУ, labels, source, «ещё N вариантов», «добавить недостающее», dock with
 * the plan/cook actions, rating and the own-recipe form. Rendered in a sheet
 * (`RecipeCard`) or as a full-screen subpage (`RecipeView`).
 */
export function RecipeCardContent({
  workspaceId,
  recipeId,
  planEntry = null,
  planEntryFull = null,
  onClose,
  primaryCook = false,
  chooseLabel = null,
  chooseBusy = false,
  onChoose = null,
  onTitle = null,
  frame = null,
}: {
  workspaceId: string;
  recipeId: string;
  planEntry?: CardPlanEntry | null;
  planEntryFull?: FoodPlanEntry | null;
  onClose: () => void;
  /** Full-screen view: «Готовить» is the primary action. */
  primaryCook?: boolean;
  /** Replacement flow: the primary button applies the dish instead of «В план». */
  chooseLabel?: string | null;
  chooseBusy?: boolean;
  onChoose?: ((leftoverDays: number) => void) | null;
  onTitle?: ((title: string) => void) | null;
  /** Full screen: the dish gets the coloured header with this «Назад» and note. */
  frame?: { back: ReactNode; note?: string | null } | null;
}) {
  const host = useHost();
  const prefs = useFoodPrefs(workspaceId);
  const timeZone = prefs.data?.timezone ?? browserTimeZone();
  const week = currentMonday(timeZone);
  const plan = useFoodPlan(workspaceId, week);
  const [currentId, setCurrentId] = useState(recipeId);
  const card = useFoodRecipe(workspaceId, currentId);
  // Opened from a planned meal: the dish already has its place in the plan.
  const replaceable =
    planEntryFull?.status === "planned" ? { day: planEntryFull.day, slot: planEntryFull.slot as FoodMeal } : null;
  const [servings, setServings] = useState<number | null>(null);
  const [planning, setPlanning] = useState(false);
  const [cooking, setCooking] = useState(false);
  const [editing, setEditing] = useState(false);
  const [addedMsg, setAddedMsg] = useState<string | null>(null);
  const [portionsMsg, setPortionsMsg] = useState<string | null>(null);
  const addFavorite = useAddFoodFavorite();
  const removeFavorite = useRemoveFoodFavorite();
  const addMissing = useAddFoodShoppingManual();
  const setSlot = useSetFoodPlanSlot();
  const removeRecipe = useDeleteFoodRecipe();

  const data = card.data;
  const photo = useCoverPhoto(data?.image_proxy_url, 0.6, 1);
  const isInitial = currentId === recipeId;

  useEffect(() => {
    if (data && onTitle) {
      onTitle(data.title);
    }
  }, [data, onTitle]);

  // A new variant starts from the entry or space portions again.
  useEffect(() => {
    setServings(null);
    setAddedMsg(null);
    setPortionsMsg(null);
  }, [currentId]);

  // Bakes and desserts are made whole: they open with their own portions.
  const ownServings = data && (data.dish_type === "bake" || data.dish_type === "dessert") ? data.base_servings : undefined;
  const maxServings = Math.min(24, Math.max(12, ownServings ?? 12));
  const shownServings = Math.min(
    maxServings,
    Math.max(1, servings ?? (isInitial ? planEntry?.servings : undefined) ?? ownServings ?? prefs.data?.servings ?? data?.base_servings ?? 4),
  );
  const factor = data ? servingsFactor(data.servings, shownServings) : 1;
  const multiplier = data ? servingsMultiplier(data.servings, shownServings) : null;

  const scaled = useMemo(
    () =>
      (data?.ingredients ?? []).map((line) => ({
        line,
        ...scaleIngredient(line, factor),
      })),
    // Portions never refetch the card: the query key stays recipe-only.
    [data, factor],
  );

  const linesByPos = useMemo(
    () => new Map((data?.ingredients ?? []).map((line) => [line.pos, line])),
    [data],
  );
  const missing = useMemo(() => missingLines(data?.ingredients ?? []), [data]);
  const alreadyPlanned = useMemo(
    () => (data ? isCookPlanned(plan.data?.entries ?? [], data.id) : false),
    [plan.data, data],
  );
  const unsafeNames = useMemo(
    () => (data?.unsafe_for ?? []).map((member) => member.display_name),
    [data],
  );

  async function handleAddMissing() {
    if (!data) {
      return;
    }
    try {
      const items = scaled
        .filter((row) => row.line.have !== "have")
        .map((row) => ({
          id: newOpId(),
          week,
          ...(row.line.ingredient_id ? { ingredient_id: row.line.ingredient_id } : {}),
          name: row.line.ingredient_name ?? row.line.raw,
          ...(row.qty !== null ? { qty: row.qty } : {}),
          ...(row.line.unit ? { unit: row.line.unit } : {}),
          // Recipe amounts: the server reads «2 шт» of garlic as cloves.
          origin: "recipe",
        }));
      await addMissing.mutateAsync({ params: { path: { id: workspaceId } }, body: { items } });
      host.haptic("success");
      setAddedMsg(`Добавлено в «Купить»: ${items.length}.`);
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось добавить в покупки: ${describeApiError(cause)}`);
    }
  }

  async function handleFavorite() {
    if (!data) {
      return;
    }
    try {
      if (data.favorite) {
        await removeFavorite.mutateAsync({ params: { path: { id: workspaceId, rid: data.id } } });
      } else {
        await addFavorite.mutateAsync({ params: { path: { id: workspaceId, rid: data.id } } });
      }
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось изменить избранное: ${describeApiError(cause)}`);
    }
  }

  async function handleSavePortions() {
    if (!data || !planEntry || !isInitial) {
      return;
    }
    try {
      await setSlot.mutateAsync({
        params: { path: { id: workspaceId, day: planEntry.day, slot: planEntry.slot } },
        body: { recipe_id: data.id, servings: shownServings, version: planEntry.version },
      });
      host.haptic("success");
      setPortionsMsg("Порции сохранены в запись и меняют «Купить».");
    } catch (cause) {
      host.haptic("error");
      const conflict = asFoodConflict(cause);
      await host.showAlert(conflict?.code === "plan_changed" ? "План изменился: обновите неделю." : `Не удалось сохранить порции: ${describeApiError(cause)}`);
    }
  }

  async function handleDelete() {
    if (!data) {
      return;
    }
    if (!(await host.showConfirm(`Удалить свой рецепт «${data.title}»? В плане он останется под своим названием.`))) {
      return;
    }
    try {
      await removeRecipe.mutateAsync({ params: { path: { id: workspaceId, rid: data.id } } });
      host.haptic("success");
      onClose();
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось удалить рецепт: ${describeApiError(cause)}`);
    }
  }

  const portions = `${formatNum(shownServings)} ${plural(shownServings, ["порция", "порции", "порций"])}`;

  const content = (
    <>
      <div className="food-card food-inset">
        {card.isPending && (
          <div className="food-block">
            <Skeleton rows={2} card />
          </div>
        )}
        {card.isError && (
          <div className="food-block">
            <Notice tone="error">
              <span>
                Не удалось открыть рецепт: {describeApiError(card.error)}{" "}
                <button type="button" className="kb-link" onClick={() => void card.refetch()}>
                  Повторить
                </button>
              </span>
            </Notice>
          </div>
        )}
        {data && (
          <>
            <div className="food-block">
              {!frame && (
                <>
                  <RecipePhoto url={data.image_proxy_url} title={data.title} />
                  <p className="food-card__rating">{ratingLine(data)}</p>
                </>
              )}
              {(!frame || data.source_code === "manual") && (
                <div className="food-card__actions">
                  {!frame && (
                    <Button
                      aria-pressed={data.favorite}
                      aria-label={data.favorite ? "Убрать из избранного" : "В избранное"}
                      onClick={() => void handleFavorite()}
                    >
                      {data.favorite ? "★ В избранном" : "☆ В избранное"}
                    </Button>
                  )}
                  {data.source_code === "manual" && (
                    <>
                      <Button onClick={() => setEditing(true)}>Изменить</Button>
                      <button type="button" className="kb-link kb-link--danger" onClick={() => void handleDelete()}>
                        Удалить
                      </button>
                    </>
                  )}
                </div>
              )}
              <p className="food-card__meta">
                {data.total_min !== null && data.total_min !== undefined ? `${formatNum(data.total_min)} мин · ` : ""}
                {data.cuisine ? `${cuisineLabel(data.cuisine)} · ` : ""}
                {data.source_url ? (
                  <a href={data.source_url} target="_blank" rel="noreferrer">
                    {data.source_name}
                  </a>
                ) : (
                  data.source_name
                )}
              </p>
              {data.labels.length > 0 && (
                <p className="food-card__labels">
                  {data.labels.map((label) => (
                    <Badge key={label}>{labelName(label)}</Badge>
                  ))}
                </p>
              )}
              {data.warning && <p className="food-card__warn">{data.warning}</p>}
              {data.import_status === "running" && (
                <p className="food-card__warn" role="status">
                  Импорт… Рецепт ещё загружается.
                </p>
              )}
              {data.import_status === "awaiting_review" && (
                <Notice>
                  <span>Рецепт импортирован по ссылке и ждёт проверки.</span>
                  <Button variant="primary" onClick={() => setEditing(true)}>
                    Проверить рецепт
                  </Button>
                </Notice>
              )}
              {data.import_status === "failed" && (
                <Notice tone="error">
                  <span>Импорт не удался{data.import_error ? `: ${data.import_error}` : "."}</span>
                  <Button onClick={() => setEditing(true)}>Вставить вручную</Button>
                </Notice>
              )}
              {data.source_disabled && <p className="food-card__warn">{data.source_note ?? "Источник отключён."}</p>}
              {data.missing_equipment.length > 0 && (
                <p className="food-card__warn">Нет посуды: {data.missing_equipment.map(equipmentLabel).join(", ")}.</p>
              )}
              {unsafeNames.length > 0 && (
                <Notice tone="error" title={unsafeLabel(unsafeNames)}>
                  <span>Рецепт небезопасен для участника: в поиске его нет, сюда вы открыли его по ссылке.</span>
                </Notice>
              )}
              {data.allergens.length > 0 && (
                <p className="food-card__meta">Аллергены: {data.allergens.map(allergenLabel).join(", ")}.</p>
              )}
            </div>

            <section aria-label="Порции" className="food-block">
              <div className="food-card__serv">
                <Stepper
                  label="Порций"
                  hideLabel
                  value={portions}
                  decrementLabel="Меньше порций"
                  incrementLabel="Больше порций"
                  decrementDisabled={shownServings <= 1}
                  incrementDisabled={shownServings >= maxServings}
                  onStep={(direction) => setServings(shownServings + direction)}
                />
              </div>
              {planEntry && isInitial && shownServings !== planEntry.servings && (
                <>
                  {portionsMsg !== null && (
                    <p className="cv-field__hint" role="status">
                      {portionsMsg}
                    </p>
                  )}
                  <Button onClick={() => void handleSavePortions()}>Сохранить порции</Button>
                </>
              )}
            </section>

            <div className="food-block">
              <NutritionGrid card={data} />
            </div>

            <section aria-label="Ингредиенты">
              <h3 className="kb-group">Ингредиенты</h3>
              <ul className="kb-rows">
                {scaled.map((row) => (
                  <li key={row.line.pos} className="kb-row">
                    <span className="kb-row__lead">
                      <FillRing fill={HAVE_FILL[row.line.have]} label={`Дома: ${haveLabel(row.line.have)}`} />
                    </span>
                    <span className="kb-row__main">
                      <span className="kb-row__title kb-row__title--wrap">{row.line.ingredient_name ?? row.line.raw}</span>
                    </span>
                    <span className="kb-row__value">{row.display}</span>
                  </li>
                ))}
              </ul>
              <div className="food-block">
                {alreadyPlanned ? (
                  <p className="cv-field__hint" role="status">
                    Уже в покупках: блюдо стоит готовкой на открытой неделе.
                  </p>
                ) : missing.length > 0 ? (
                  <>
                    {addedMsg !== null && (
                      <p className="cv-field__hint" role="status">
                        {addedMsg}
                      </p>
                    )}
                    <AddButton disabled={addMissing.isPending} onClick={() => void handleAddMissing()}>
                      Добавить недостающее ({formatNum(missing.length)})
                    </AddButton>
                  </>
                ) : (
                  <p className="cv-field__hint" role="status">
                    Всё нужное уже есть дома.
                  </p>
                )}
              </div>
            </section>

            <section aria-label="Шаги">
              <h3 className="kb-group">Шаги</h3>
              {(multiplier !== null || data.steps.length === 0) && (
                <div className="food-block">
                  {multiplier !== null && (
                    <p className="cv-field__hint">Количества в шагах — на {formatNum(data.base_servings)} порций ({multiplier}).</p>
                  )}
                  {data.steps.length === 0 && <p className="cv-field__hint">Шагов нет — готовьте по списку ингредиентов.</p>}
                </div>
              )}
              {data.steps.length > 0 && (
                <ol className="kb-rows food-steps">
                  {data.steps.map((step, index) => (
                    <li key={step.pos} className="kb-row kb-row--top">
                      {/* The number is drawn by CSS: the list already says it. */}
                      <span className="kb-row__lead kb-row__lead--icon food-steps__num" aria-hidden="true" />
                      <div className="kb-row__main">
                        <CardStepText step={step} linesByPos={linesByPos} factor={factor} />
                        {step.image_proxy_url && (
                          <ZoomablePhoto url={step.image_proxy_url} alt={`Шаг ${index + 1}`} className="food-steps__photo" />
                        )}
                      </div>
                    </li>
                  ))}
                </ol>
              )}
            </section>

            {data.extra_photos.length > 0 && (
              <section aria-label="Ещё фото">
                <h3 className="kb-group">Ещё фото</h3>
                <div className="food-block">
                  <div className="food-extra">
                    {data.extra_photos.map((url, index) => (
                      <ZoomablePhoto key={`${url}-${index}`} url={url} alt={`Ещё фото ${index + 1}`} className="food-extra__item" />
                    ))}
                  </div>
                </div>
              </section>
            )}

            <div className="food-block">
              <p className="food-card__meta">
                Посуда:{" "}
                {data.equipment.length === 0
                  ? "не нужна"
                  : data.equipment
                      .map((code) => (data.missing_equipment.includes(code) ? `${equipmentLabel(code)} (нет)` : equipmentLabel(code)))
                      .join(", ")}
                .
              </p>
              {data.description !== "" && <p className="food-card__desc">{data.description}</p>}
            </div>

            {data.variants_count > 0 && (
              <section aria-label="Другие варианты">
                <h3 className="kb-group">{variantsLine(data.variants_count)}</h3>
                <ul className="kb-rows">
                  {data.variants.map((variant) => (
                    <li key={variant.id} className="kb-row">
                      <button
                        type="button"
                        className="kb-row__main"
                        aria-label={`Открыть вариант: ${variant.title}`}
                        onClick={() => setCurrentId(variant.id)}
                      >
                        <span className="kb-row__title">{variant.title}</span>
                        <span className="kb-row__sub">
                          ★ {formatNum(Math.round(variant.rating_bayes * 10) / 10)} · {variant.source_name}
                        </span>
                      </button>
                      <span className="kb-row__chevron" aria-hidden="true" />
                    </li>
                  ))}
                </ul>
              </section>
            )}

            <FeedbackSection key={data.id} workspaceId={workspaceId} card={data} />

            <div className="food-dock">
              {onChoose && chooseLabel ? (
                <>
                  <Button variant="primary" big block loading={chooseBusy} onClick={() => onChoose(0)}>
                    {chooseLabel}
                  </Button>
                  <div className="food-dock__row">
                    {[1, 2, 3].map((days) => (
                      <Button
                        key={days}
                        disabled={chooseBusy}
                        aria-label={leftoverLabel(days)}
                        title={leftoverLabel(days)}
                        onClick={() => onChoose(days)}
                      >
                        +{days} дн.
                      </Button>
                    ))}
                  </div>
                </>
              ) : primaryCook ? (
                <div className="food-dock__row">
                  <Button variant="primary" big onClick={() => setCooking(true)}>
                    Готовить
                  </Button>
                  {replaceable ? (
                    <Button big onClick={() => navigate(`/food?replace=${slotParam(replaceable)}`)}>
                      Заменить блюдо
                    </Button>
                  ) : (
                    <Button big onClick={() => setPlanning(true)}>
                      В план
                    </Button>
                  )}
                </div>
              ) : (
                <div className="food-dock__row">
                  <Button variant="primary" big onClick={() => setPlanning(true)}>
                    В план
                  </Button>
                  <Button big onClick={() => setCooking(true)}>
                    Готовить
                  </Button>
                </div>
              )}
            </div>
          </>
        )}
      </div>
      {planning && data && (
        <PlanDialog
          workspaceId={workspaceId}
          recipeId={data.id}
          recipeTitle={data.title}
          servings={shownServings}
          week={week}
          unsafeNames={unsafeNames}
          onClose={() => setPlanning(false)}
        />
      )}
      {editing && data && (
        <OwnRecipeForm
          workspaceId={workspaceId}
          recipe={data}
          onClose={() => setEditing(false)}
          onSaved={() => setEditing(false)}
        />
      )}
      {cooking && (
        <CookScreen
          workspaceId={workspaceId}
          recipeId={currentId}
          entry={isInitial ? planEntryFull : null}
          onClose={() => setCooking(false)}
        />
      )}
    </>
  );

  if (!frame) {
    return content;
  }
  if (!data) {
    return (
      <HeroHeader title="Рецепт" back={frame.back} visual={null} sheetClassName="food-sheet">
        {content}
      </HeroHeader>
    );
  }
  const hasPhoto = photo.usable;
  const remark = recipeRemark(data.ingredients);
  const time = data.total_min !== null && data.total_min !== undefined ? `${formatNum(data.total_min)} мин` : null;
  return (
    <HeroHeader
      title="Рецепт"
      shortTitle={data.title}
      back={frame.back}
      right={
        <button
          type="button"
          className="cv-iconbtn food-fav"
          aria-pressed={data.favorite}
          aria-label={data.favorite ? "Убрать из избранного" : "В избранное"}
          onClick={() => void handleFavorite()}
        >
          <IconStar fill={data.favorite ? "currentColor" : "none"} />
        </button>
      }
      stacked={!hasPhoto}
      cover={hasPhoto ? photo.ratio : undefined}
      visualSize={172}
      visual={
        hasPhoto ? (
          <CoverPhoto photo={photo} alt={data.title} zoom />
        ) : (
          <div className="kb-plate food-plate">
            <DishArt kind={dishKindOf(data.dish_type)} size={172} />
          </div>
        )
      }
      heroTitle={data.title}
      heroText={
        <>
          {frame.note && <span className="food-recipeview__note">{frame.note}</span>}
          {time !== null && `${time} · `}
          {ratingLine(data)}
        </>
      }
      heroBottom={
        remark && (
          <div className="food-remark">
            <Kubi app="food" mood={remark.mood} fill={remark.fill} size={56} />
            <p>
              <strong>{remark.title}</strong>
              <span>{remark.text}</span>
            </p>
          </div>
        )
      }
      sheetClassName="food-sheet food-recipeview__sheet"
    >
      {content}
    </HeroHeader>
  );
}

/** Recipe card in a bottom sheet (catalogue search, older entry points). */
export function RecipeCard({
  workspaceId,
  recipeId,
  planEntry = null,
  planEntryFull = null,
  onClose,
}: {
  workspaceId: string;
  recipeId: string;
  planEntry?: CardPlanEntry | null;
  planEntryFull?: FoodPlanEntry | null;
  onClose: () => void;
}) {
  const [title, setTitle] = useState("Рецепт");
  return (
    <Sheet title={title} onClose={onClose}>
      <RecipeCardContent
        workspaceId={workspaceId}
        recipeId={recipeId}
        planEntry={planEntry}
        planEntryFull={planEntryFull}
        onClose={onClose}
        onTitle={setTitle}
      />
    </Sheet>
  );
}

/** Recipe card opened from a plan slot: portions persist into the entry. */
export function PlanRecipeCard({
  workspaceId,
  entry,
  onClose,
}: {
  workspaceId: string;
  entry: FoodPlanEntry;
  onClose: () => void;
}) {
  if (entry.recipe_id === null) {
    return null;
  }
  return (
    <RecipeCard
      workspaceId={workspaceId}
      recipeId={entry.recipe_id}
      planEntry={{ day: entry.day, slot: entry.slot, version: entry.version, servings: entry.servings }}
      planEntryFull={entry}
      onClose={onClose}
    />
  );
}
