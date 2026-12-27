import { useEffect, useRef, useState } from "react";

import type {
  FoodMeal,
  FoodPlanAlternative,
  FoodPlanEntry,
  FoodWriteoffAction,
} from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost, useHostBackButton } from "../../host/HostContext";
import { Button, Checkbox, Notice, Sheet, TextField } from "../../ui/controls";
import { IconBack } from "../../ui/icons";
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
import { kubiReact } from "../../ui/kubi/motion";
import { $api } from "../../api/query";
import { closeNested, openNested, useQueryParam } from "../../router/router";
import { CatalogPanel } from "./CatalogPanel";
import { NestedScreen } from "./NestedScreen";
import { RecipeView } from "./RecipeView";
import type { SlotTarget } from "./slotParam";
import { addDaysISO, dayHeading, dayMonthLabel, formatNeed, mealLabel, MEAL_ORDER, unsafeLabel, weekDays } from "./week";

/** How many planner candidates the replacement list starts from. */
const REPLACE_CANDIDATES_LIMIT = 20;

/** Short accessible name of an entry for dialogs and alerts. */
function entryName(entry: FoodPlanEntry): string {
  return `«${entry.title}»`;
}

interface CloseProps {
  onClose: () => void;
}

/** «Ужин, 27 дек.: «Щи»» — what the plan has now. */
export function placedText(day: string, slot: FoodMeal, title: string | undefined): string {
  const place = `${mealLabel(slot)}, ${dayMonthLabel(day)}`;
  return title ? `${place}: «${title}».` : `${place}: блюдо поставлено.`;
}

/** Note of a recipe being chosen for a slot: what it replaces, or where it goes. */
export function slotNote({ day, slot }: SlotTarget, instead?: string): string {
  const place = `${mealLabel(slot).toLowerCase()}, ${dayMonthLabel(day)}`;
  return instead ? `Вместо «${instead}» · ${place}` : `Добавить: ${place}`;
}

/* ---------- Replace ---------- */

/**
 * Replacement of a slot by searching: the catalogue screen in choose mode
 * (meal preset for the slot, search focused, planner candidates first,
 * «Случайные» next to the field). Tapping a dish opens it with «Выбрать» as
 * the primary action, «Выбрать» in the list applies at once; «Варим ещё на
 * N дней» applies to the new dish. Back returns to the week.
 */
export function ReplaceSearch({
  workspaceId,
  day,
  slot,
  entry,
  onClose,
}: {
  workspaceId: string;
  day: string;
  slot: FoodMeal;
  entry: FoodPlanEntry | undefined;
  /** `done`: the dish is in the plan. */
  onClose: (done: boolean) => void;
}) {
  const host = useHost();
  // The recipe opened from the list lies over it; the list keeps its state.
  const viewing = useQueryParam("view");
  useHostBackButton(() => onClose(false));
  const alternatives = useSuggestFoodAlternatives();
  const setSlot = useSetFoodPlanSlot();
  const [candidates, setCandidates] = useState<FoodPlanAlternative[] | null>(null);
  const [candidatesError, setCandidatesError] = useState<string | null>(null);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [unsafe, setUnsafe] = useState<{ recipeId: string; message: string } | null>(null);

  useEffect(() => {
    let alive = true;
    alternatives
      .mutateAsync({ params: { path: { id: workspaceId, day, slot } }, body: { limit: REPLACE_CANDIDATES_LIMIT } })
      .then((result) => {
        if (alive) {
          setCandidates(result.items);
        }
      })
      .catch((cause: unknown) => {
        if (alive) {
          setCandidatesError(describeApiError(cause));
        }
      });
    return () => {
      alive = false;
    };
    // Loaded once per opened slot.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [workspaceId, day, slot]);

  async function apply(recipeId: string, allowUnsafe: boolean, leftoverDays = 0) {
    setBusyId(recipeId);
    setUnsafe(null);
    try {
      const saved = await setSlot.mutateAsync({
        params: { path: { id: workspaceId, day, slot } },
        body: {
          recipe_id: recipeId,
          // An explicit 0 would cancel «Ужин доедаем на обед» of the settings.
          ...(leftoverDays > 0 ? { leftover_days: leftoverDays } : {}),
          ...(entry ? { version: entry.version } : {}),
          ...(allowUnsafe ? { allow_allergen: true } : {}),
        },
      });
      host.haptic("success");
      pushToast(placedText(day, slot, saved?.title));
      onClose(true);
    } catch (cause) {
      const conflict = asFoodConflict(cause);
      if (conflict?.code === "unsafe_recipe") {
        host.haptic("warning");
        if (viewing !== null) {
          closeNested(["view"]); // The question stands over the list.
        }
        setUnsafe({ recipeId, message: conflict.message ?? "Блюдо небезопасно для участника." });
      } else if (conflict?.code === "plan_changed") {
        host.haptic("error");
        await host.showAlert("План изменился: подгрузите неделю заново.");
        onClose(true);
      } else {
        host.haptic("error");
        await host.showAlert(`Не удалось ${entry ? "заменить" : "добавить"} блюдо: ${describeApiError(cause)}`);
      }
    } finally {
      setBusyId(null);
    }
  }

  return (
    <>
    <div className="kb-hero-wrap food-replace" hidden={viewing !== null}>
      <header className={host.isTelegram ? "kb-strip" : "kb-strip kb-strip--back"}>
        {!host.isTelegram && (
          <button type="button" className="cv-iconbtn kb-back" aria-label="Назад" onClick={() => onClose(false)}>
            <IconBack />
          </button>
        )}
        <h2 className="kb-strip__title">
          {`${entry ? "Заменить" : "Добавить"}: ${mealLabel(slot).toLowerCase()}`}
        </h2>
      </header>
      <p className="food-replace__now">
        <span>{dayHeading(day)}</span>
        {entry && <span>Сейчас: {entry.title}</span>}
      </p>
      <div className="kb-sheet">
      {unsafe && (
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
      )}
      <div className="food-sheet" hidden={unsafe !== null}>
        <CatalogPanel
          workspaceId={workspaceId}
          choose={{
            slot,
            candidates,
            candidatesError,
            busy: busyId !== null,
            onChoose: (recipeId) => void apply(recipeId, false, 0),
            onChooseAhead: (recipeId, days) => void apply(recipeId, false, days),
            onOpen: (recipeId) => openNested({ view: recipeId }),
          }}
        />
      </div>
      </div>
    </div>
    {viewing !== null && (
      <NestedScreen key={viewing}>
        <RecipeView
          workspaceId={workspaceId}
          recipeId={viewing}
          note={slotNote({ day, slot }, entry?.title)}
          chooseLabel={`Поставить на ${mealLabel(slot).toLowerCase()}`}
          chooseBusy={busyId !== null}
          onChoose={(chosen, days) => void apply(chosen, false, days)}
          onClose={() => closeNested(["view"])}
        />
      </NestedScreen>
    )}
    </>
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
      kubiReact("celebrate");
      onCooked(entry);
    } catch (cause) {
      kubiReact("shake");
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
            <span>Не удалось посмотреть «Дома»: {describeApiError(preview.error)}</span>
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
  const [toDay, setToDay] = useState(() => days.find((day) => day > entry.day) ?? days[0]);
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
                {dayHeading(day)}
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
