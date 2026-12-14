import { useEffect, useRef, useState } from "react";

import type {
  FoodMeal,
  FoodPlanAlternative,
  FoodPlanEntry,
  FoodWriteoffAction,
} from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, Checkbox, Notice, Sheet, TextField } from "../../ui/controls";
import { Photo } from "../../ui/photo";
import { pushToast } from "../../ui/toasts";
import {
  asFoodConflict,
  newOpId,
  useCookFoodPlanSlot,
  useFoodWriteoff,
  useMoveFoodPlanSlot,
  useSetFoodFeedback,
  useSetFoodPlanSlot,
  useSuggestFoodAlternatives,
  type FoodCookedBody,
} from "./data";
import { $api } from "../../api/query";
import { addDaysISO, formatNeed, leftoverLabel, mealLabel, MEAL_ORDER, unsafeLabel, weekDays } from "./week";

/** Short accessible name of an entry for dialogs and alerts. */
function entryName(entry: FoodPlanEntry): string {
  return `«${entry.title}»`;
}

interface CloseProps {
  onClose: () => void;
}

/* ---------- Replace ---------- */

const LEFTOVER_CHOICES = [0, 1, 2, 3] as const;

/** One replacement candidate: tap opens the full recipe, «Выбрать» applies it. */
function AlternativeRow({
  item,
  busy,
  onOpen,
  onPick,
}: {
  item: FoodPlanAlternative;
  busy: boolean;
  onOpen: (item: FoodPlanAlternative) => void;
  onPick: (item: FoodPlanAlternative) => void;
}) {
  const reasons = item.reasons.join(" · ");
  return (
    <li className="card food-alt">
      <div className="food-tile">
        <span className="food-tile__thumb">
          <Photo url={item.photo} alt={item.title} />
        </span>
        <button
          type="button"
          className="food-tile__body"
          disabled={busy}
          aria-label={`Открыть рецепт: ${item.title}`}
          onClick={() => onOpen(item)}
        >
          <span className="food-tile__title">{item.title}</span>
          <span className="food-tile__meta">
            {item.total_min !== null && item.total_min !== undefined ? `${item.total_min} мин · ` : ""}
            {mealProteinLabel(item.protein_kind)}
          </span>
          {reasons !== "" && <span className="food-tile__sub">{reasons}</span>}
        </button>
        <Button size="s" disabled={busy} aria-label={`Выбрать: ${item.title}`} onClick={() => onPick(item)}>
          Выбрать
        </Button>
      </div>
    </li>
  );
}

/** Protein kind in Russian for the replacement list. */
function mealProteinLabel(kind: string): string {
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

/**
 * Replacement sheet of a slot: three candidates with photos and reasons (tap
 * opens the recipe, «Выбрать» applies), plus «Варим ещё на N дней» for the
 * new dish.
 */
export function ReplaceDialog({
  workspaceId,
  day,
  slot,
  entry,
  onClose,
  onOpenRecipe,
}: CloseProps & {
  workspaceId: string;
  day: string;
  slot: FoodMeal;
  entry: FoodPlanEntry | undefined;
  onOpenRecipe: (recipeId: string, choose: (recipeId: string) => void) => void;
}) {
  const host = useHost();
  const alternatives = useSuggestFoodAlternatives();
  const setSlot = useSetFoodPlanSlot();
  const [items, setItems] = useState<FoodPlanAlternative[] | null>(null);
  const [failed, setFailed] = useState<string | null>(null);
  const [leftoverDays, setLeftoverDays] = useState(0);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [unsafe, setUnsafe] = useState<{ recipeId: string; message: string } | null>(null);

  useEffect(() => {
    let alive = true;
    alternatives
      .mutateAsync({ params: { path: { id: workspaceId, day, slot } }, body: {} })
      .then((result) => {
        if (alive) {
          setItems(result.items);
        }
      })
      .catch((cause: unknown) => {
        if (alive) {
          setFailed(describeApiError(cause));
        }
      });
    return () => {
      alive = false;
    };
    // Loaded once per opened slot.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [workspaceId, day, slot]);

  async function apply(recipeId: string, allowUnsafe: boolean) {
    setBusyId(recipeId);
    setUnsafe(null);
    try {
      await setSlot.mutateAsync({
        params: { path: { id: workspaceId, day, slot } },
        body: {
          recipe_id: recipeId,
          leftover_days: leftoverDays,
          ...(entry ? { version: entry.version } : {}),
          ...(allowUnsafe ? { allow_allergen: true } : {}),
        },
      });
      host.haptic("success");
      onClose();
    } catch (cause) {
      const conflict = asFoodConflict(cause);
      if (conflict?.code === "unsafe_recipe") {
        host.haptic("warning");
        setUnsafe({ recipeId, message: conflict.message ?? "Блюдо небезопасно для участника." });
      } else if (conflict?.code === "plan_changed") {
        host.haptic("error");
        await host.showAlert("План изменился: подгрузите неделю заново.");
        onClose();
      } else {
        host.haptic("error");
        await host.showAlert(`Не удалось заменить блюдо: ${describeApiError(cause)}`);
      }
    } finally {
      setBusyId(null);
    }
  }

  return (
    <Sheet title={`Заменить: ${mealLabel(slot).toLowerCase()}`} onClose={onClose}>
      <div className="cv-form">
        {unsafe ? (
          <Notice tone="error" title="Блюдо небезопасно">
            <span>{unsafe.message} Всё равно поставить?</span>
            <span className="food-dialog__actions">
              <Button size="s" variant="primary" disabled={busyId !== null} onClick={() => void apply(unsafe.recipeId, true)}>
                Всё равно поставить
              </Button>
              <Button size="s" onClick={() => setUnsafe(null)}>
                Назад
              </Button>
            </span>
          </Notice>
        ) : (
          <>
            <fieldset className="food-leftover">
              <legend className="cv-field__label">Варим впрок</legend>
              <div className="food-leftover__row" role="group" aria-label="Варим ещё на N дней">
                {LEFTOVER_CHOICES.map((days) => (
                  <button
                    key={days}
                    type="button"
                    className="cv-btn cv-btn--s"
                    aria-pressed={leftoverDays === days}
                    aria-label={leftoverLabel(days)}
                    onClick={() => setLeftoverDays(days)}
                  >
                    {days === 0 ? "0" : `+${days}`}
                  </button>
                ))}
              </div>
              <p className="cv-field__hint">{leftoverLabel(leftoverDays)}: остатки займут следующие пустые слоты того же приёма.</p>
            </fieldset>

            {items === null && failed === null && (
              <p className="page__state" role="status">
                Подбираю замены…
              </p>
            )}
            {failed !== null && (
              <Notice tone="error">
                <span>Не удалось подобрать замены: {failed}</span>
                <Button size="s" onClick={onClose}>
                  Закрыть
                </Button>
              </Notice>
            )}
            {items !== null && items.length === 0 && <p className="page__state">Подходящих замен нет.</p>}
            {items !== null && items.length > 0 && (
              <ul className="card-list" aria-label="Варианты замены">
                {items.map((item) => (
                  <AlternativeRow
                    key={item.recipe_id}
                    item={item}
                    busy={busyId !== null}
                    onOpen={(opened) => onOpenRecipe(opened.recipe_id, (chosen) => void apply(chosen, false))}
                    onPick={(picked) => void apply(picked.recipe_id, false)}
                  />
                ))}
              </ul>
            )}
          </>
        )}
      </div>
    </Sheet>
  );
}

/* ---------- Cooked with write-off ---------- */

interface WriteoffRow {
  pantryId: string;
  action: FoodWriteoffAction;
  included: boolean;
  qty: string;
}

/** Action names of the write-off dialog. */
const WRITEOFF_ACTIONS: ReadonlyArray<{ value: FoodWriteoffAction; label: string }> = [
  { value: "subtract", label: "Вычесть" },
  { value: "low", label: "Мало" },
  { value: "out", label: "Кончилось" },
  { value: "remove", label: "Убрать из «Дома»" },
];

/**
 * «Приготовили»: an unsafe dish asks for confirmation first, then the
 * matched «Дома» rows are checked off (all on by default) and written off
 * in one request. The parent opens the rating prompt on success.
 */
export function CookedDialog({
  workspaceId,
  entry,
  onClose,
  onCooked,
}: CloseProps & { workspaceId: string; entry: FoodPlanEntry; onCooked: (entry: FoodPlanEntry) => void }) {
  const host = useHost();
  const unsafeNames = entry.unsafe_for.map((member) => member.display_name);
  const unsafeWho = unsafeNames.map((name) => name.trim()).filter((name) => name !== "").join(", ") || "участника";
  const [confirmed, setConfirmed] = useState(entry.unsafe_for.length === 0);
  const needsPreview = confirmed && entry.cook_mode !== "leftover" && entry.recipe_id !== null;
  const preview = useFoodWriteoff(workspaceId, entry.day, entry.slot, needsPreview);
  const cook = useCookFoodPlanSlot();
  const [rows, setRows] = useState<WriteoffRow[] | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (preview.data && rows === null) {
      setRows(
        preview.data.items.map((item) => ({
          pantryId: item.pantry_id,
          action: "subtract",
          included: true,
          qty: item.need_qty === null || item.need_qty === undefined ? "" : String(item.need_qty),
        })),
      );
    }
  }, [preview.data, rows]);

  function updateRow(pantryId: string, patch: Partial<WriteoffRow>) {
    setRows((current) => (current ?? []).map((row) => (row.pantryId === pantryId ? { ...row, ...patch } : row)));
  }

  /** Parses the «1,5»-style amount of a row; null keeps the server default. */
  function parseQty(raw: string): number | null {
    const trimmed = raw.trim().replace(",", ".");
    if (trimmed === "") {
      return null;
    }
    const value = Number(trimmed);
    return Number.isFinite(value) && value >= 0 ? value : null;
  }

  async function submit() {
    setBusy(true);
    const body: FoodCookedBody = {
      writeoff: (rows ?? [])
        .filter((row) => row.included)
        .map((row) => {
          const qty = row.action === "subtract" ? parseQty(row.qty) : null;
          return qty === null
            ? { pantry_id: row.pantryId, action: row.action }
            : { pantry_id: row.pantryId, action: row.action, qty };
        }),
      version: entry.version,
      op_id: newOpId(),
      ...(entry.unsafe_for.length > 0 ? { confirm_unsafe: true } : {}),
    };
    try {
      await cook.mutateAsync({ params: { path: { id: workspaceId, day: entry.day, slot: entry.slot } }, body });
      host.haptic("success");
      onCooked(entry);
    } catch (cause) {
      const conflict = asFoodConflict(cause);
      if (conflict?.code === "plan_changed") {
        host.haptic("error");
        await host.showAlert("План изменился: подгрузите неделю заново.");
        onClose();
      } else if (conflict?.code === "pantry_changed") {
        host.haptic("error");
        await host.showAlert("«Дома» изменились: проверьте список и попробуйте ещё раз.");
      } else {
        host.haptic("error");
        await host.showAlert(`Не удалось отметить: ${describeApiError(cause)}`);
      }
    } finally {
      setBusy(false);
    }
  }

  return (
    <Sheet title={`Приготовили: ${entry.title}`} onClose={onClose}>
      <div className="cv-form">
        {!confirmed ? (
          <Notice tone="error" title={unsafeLabel(unsafeNames)}>
            <span>Блюдо {entryName(entry)} небезопасно для: {unsafeWho}. Сначала подтвердите.</span>
            <span className="food-dialog__actions">
              <Button size="s" variant="primary" onClick={() => setConfirmed(true)}>
                Всё равно приготовлено
              </Button>
              <Button size="s" onClick={onClose}>
                Отмена
              </Button>
            </span>
          </Notice>
        ) : preview.isPending && needsPreview ? (
          <p className="page__state" role="status">
            Смотрю, что есть дома…
          </p>
        ) : preview.isError && needsPreview ? (
          <Notice tone="error">
            <span>Не удалось посмотреть «Дома»: {preview.error?.message ?? "неизвестная ошибка"}</span>
            <Button size="s" onClick={() => void preview.refetch()}>
              Повторить
            </Button>
          </Notice>
        ) : (
          <>
            {!needsPreview && <p className="page__state">Списание не требуется: отметка без вычета из «Дома».</p>}
            {needsPreview && (rows ?? []).length === 0 && <p className="page__state">Подходящих строк в «Дома» нет: отметка без списания.</p>}
            {needsPreview && (rows ?? []).length > 0 && (
              <ul className="card-list" aria-label="Списание из «Дома»">
                {(preview.data?.items ?? []).map((item) => {
                  const row = (rows ?? []).find((candidate) => candidate.pantryId === item.pantry_id);
                  if (!row) {
                    return null;
                  }
                  return (
                    <li key={item.pantry_id} className="card food-writeoff">
                      <label className="food-writeoff__head">
                        <Checkbox
                          checked={row.included}
                          onCheckedChange={(checked) => updateRow(item.pantry_id, { included: checked })}
                          aria-label={`Списать: ${item.name}`}
                        />
                        <span className="food-writeoff__name">{item.name}</span>
                      </label>
                      <span className="food-writeoff__need">Нужно: {formatNeed(item.need_qty ?? null, item.need_unit ?? null)}</span>
                      <span className="food-writeoff__row">
                        <label className="cv-field__label" htmlFor={`wo-action-${item.pantry_id}`}>
                          Действие
                        </label>
                        <select
                          id={`wo-action-${item.pantry_id}`}
                          className="cv-input cv-input--select"
                          value={row.action}
                          disabled={!row.included}
                          onChange={(event) => updateRow(item.pantry_id, { action: event.target.value as FoodWriteoffAction })}
                        >
                          {WRITEOFF_ACTIONS.map((option) => (
                            <option key={option.value} value={option.value}>
                              {option.label}
                            </option>
                          ))}
                        </select>
                      </span>
                      {row.action === "subtract" && (
                        <TextField
                          label="Количество"
                          inputMode="decimal"
                          placeholder={item.need_qty === null || item.need_qty === undefined ? "По рецепту" : String(item.need_qty)}
                          value={row.qty}
                          disabled={!row.included}
                          onChange={(event) => updateRow(item.pantry_id, { qty: event.target.value })}
                        />
                      )}
                    </li>
                  );
                })}
              </ul>
            )}
            <Button variant="primary" block loading={busy} onClick={() => void submit()}>
              Приготовили
            </Button>
          </>
        )}
      </div>
    </Sheet>
  );
}

/* ---------- Rating after cooking ---------- */

/** Stars 1–5 prompt after «Приготовили»; skippable. A star tap saves at
 * once (keeping the caller's stored never/reason/note) and closes on
 * success; a failure toasts and keeps the stars selected. */
export function RatingDialog({
  workspaceId,
  recipeId,
  title,
  onClose,
}: CloseProps & { workspaceId: string; recipeId: string; title: string }) {
  const host = useHost();
  const feedback = useSetFoodFeedback();
  const card = $api.useQuery(
    "get",
    "/workspaces/{id}/food/recipes/{rid}",
    { params: { path: { id: workspaceId, rid: recipeId } } },
    { enabled: workspaceId !== "" },
  );
  const [stars, setStars] = useState(0);
  const queueRef = useRef<Promise<unknown>>(Promise.resolve());

  function pickStars(value: number) {
    setStars(value);
    const run = async () => {
      try {
        const mine = card.data;
        await feedback.mutateAsync({
          params: { path: { id: workspaceId, rid: recipeId } },
          body: {
            stars: value,
            ...(mine && mine.my_never_suggest ? { never_suggest: true } : {}),
            ...(mine && mine.my_reason ? { reason: mine.my_reason } : {}),
            ...(mine && mine.my_note ? { note: mine.my_note } : {}),
          },
        });
        host.haptic("success");
        pushToast("Оценка сохранена.");
        onClose();
      } catch (cause) {
        host.haptic("error");
        pushToast(`Не удалось сохранить оценку: ${describeApiError(cause)}`);
      }
    };
    queueRef.current = queueRef.current.then(run, run);
    void queueRef.current;
  }

  return (
    <Sheet title="Как получилось?" onClose={onClose}>
      <div className="cv-form">
        <p className="page__state">
          Оцените {`«${title}»`}: оценка видна всем участникам.
        </p>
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
        <span className="food-dialog__actions">
          <Button onClick={onClose}>Пропустить</Button>
        </span>
      </div>
    </Sheet>
  );
}

/* ---------- Move ---------- */

/** Moves a skipped entry to an empty slot of its week or of the next one. */
export function MoveDialog({
  workspaceId,
  entry,
  week,
  onClose,
}: CloseProps & { workspaceId: string; entry: FoodPlanEntry; week: string }) {
  const host = useHost();
  const move = useMoveFoodPlanSlot();
  const days = [...weekDays(week), ...weekDays(addDaysISO(week, 7))];
  const [toDay, setToDay] = useState(days[0]);
  const [toSlot, setToSlot] = useState<FoodMeal>(entry.slot);
  const [confirmed, setConfirmed] = useState(entry.unsafe_for.length === 0);
  const [busy, setBusy] = useState(false);
  const names = entry.unsafe_for.map((member) => member.display_name);
  const unsafeWho = names.map((name) => name.trim()).filter((name) => name !== "").join(", ") || "участника";

  async function submit() {
    setBusy(true);
    try {
      await move.mutateAsync({
        params: { path: { id: workspaceId, day: entry.day, slot: entry.slot } },
        body: {
          to_day: toDay,
          to_slot: toSlot,
          version: entry.version,
          ...(confirmed && names.length > 0 ? { confirm_unsafe: true } : {}),
        },
      });
      host.haptic("success");
      onClose();
    } catch (cause) {
      const conflict = asFoodConflict(cause);
      if (conflict?.code === "unsafe_recipe") {
        host.haptic("warning");
        setConfirmed(false);
      } else {
        host.haptic("error");
        await host.showAlert(conflict?.code === "plan_changed" ? "Слот занят или план изменился." : `Не удалось перенести: ${describeApiError(cause)}`);
        if (conflict?.code === "plan_changed") {
          onClose();
        }
      }
    } finally {
      setBusy(false);
    }
  }

  return (
    <Sheet title={`Перенести ${entryName(entry)}`} onClose={onClose}>
      <div className="cv-form">
        {!confirmed && (
          <Notice tone="error" title={unsafeLabel(names)}>
            <span>Блюдо {entryName(entry)} небезопасно для: {unsafeWho}. Сначала подтвердите перенос.</span>
            <span className="food-dialog__actions">
              <Button size="s" variant="primary" onClick={() => setConfirmed(true)}>
                Всё равно перенести
              </Button>
              <Button size="s" onClick={onClose}>
                Отмена
              </Button>
            </span>
          </Notice>
        )}
        <label className="cv-field">
          <span className="cv-field__label">День</span>
          <select className="cv-input cv-input--select" value={toDay} onChange={(event) => setToDay(event.target.value)}>
            {days.map((day) => (
              <option key={day} value={day}>
                {day}
              </option>
            ))}
          </select>
        </label>
        <label className="cv-field">
          <span className="cv-field__label">Приём пищи</span>
          <select
            className="cv-input cv-input--select"
            value={toSlot}
            onChange={(event) => setToSlot(event.target.value as FoodMeal)}
          >
            {MEAL_ORDER.map((meal) => (
              <option key={meal} value={meal}>
                {mealLabel(meal)}
              </option>
            ))}
          </select>
        </label>
        {confirmed && (
          <Button variant="primary" block loading={busy} onClick={() => void submit()}>
            Перенести
          </Button>
        )}
      </div>
    </Sheet>
  );
}
