import { useContext, useEffect, useMemo, useRef, useState, type MouseEvent as ReactMouseEvent, type PointerEvent as ReactPointerEvent, type ReactNode } from "react";

import type { FoodIngredientRef, FoodShoppingLine, FoodShoppingManualCreate } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, Checkbox, EmptyState, Menu, Notice, Sheet, Skeleton } from "../../ui/controls";
import { useFabAction } from "../../ui/fabs";
import { HeroButton } from "../../ui/HeroHeader";
import { Kubi } from "../../ui/kubi/Kubi";
import { kubiReact } from "../../ui/kubi/motion";
import { IconEye, IconPlus, IconSend, IconStore, IconTrash, IconUsers } from "../../ui/icons";
import { pushToast } from "../../ui/toasts";
import {
  IngredientNameField,
  parseQtyInput,
  QtyChips,
  QtyStepperField,
  quickSuggestionsFor,
  qtyStep,
  UnitField,
  useIngredientSuggest,
} from "./IngredientField";
import {
  newOpId,
  useAddFoodShoppingManual,
  useAddFoodShoppingRecipes,
  useAdjustFoodShoppingManual,
  useDeleteFoodShoppingManual,
  useFoodPrefs,
  useFoodShopping,
  useSetFoodShoppingBought,
  useSetFoodShoppingOverride,
  useShareFoodShoppingLive,
  useClearFoodShopping,
  type FoodShoppingBatchBody,
  type FoodShoppingBoughtBody,
} from "./data";
import { FoodChrome, FoodFrame } from "./chrome";
import { pickShopHero } from "./hero";
import { groupShopping, shoppingLineQty, storeLines } from "./lists";
import { ListSearchField } from "./ListSearchField";
import { SwipeToDeleteRow } from "./SwipeToDeleteRow";
import { countQueuedOps, enqueueFoodOp, flushFoodQueue, isRowDeletedError, OFFLINE_MARKS_TEXT, OFFLINE_QUEUE_TEXT, type StoredFoodOp } from "./offline";
import { useOnline, useStreamResync } from "./online";
import { useFoodStream } from "./stream";
import { addWeeksISO, browserTimeZone, currentMonday, formatNeed, weekRangeLabel, weekdayShort } from "./week";

/** How long a press on a shopping row must be held to open its editor. */
export const SHOPPING_LONG_PRESS_MS = 500;

/** One computed row: tap toggles bought, long press edits, swipe left deletes. */
function ShoppingRow({
  line,
  storeMode,
  workspaceId,
  onBought,
  onEdit,
  onDelete,
}: {
  line: FoodShoppingLine;
  storeMode: boolean;
  workspaceId: string;
  onBought: (line: FoodShoppingLine, bought: boolean) => void;
  onEdit: (line: FoodShoppingLine) => void;
  onDelete: (line: FoodShoppingLine) => void;
}) {
  const adjustManual = useAdjustFoodShoppingManual();
  const host = useHost();
  const pressTimer = useRef<number | null>(null);
  const pressStart = useRef<{ x: number; y: number } | null>(null);
  const longPressed = useRef(false);

  useEffect(() => {
    return () => {
      if (pressTimer.current !== null) {
        window.clearTimeout(pressTimer.current);
      }
    };
  }, []);

  function clearPress() {
    if (pressTimer.current !== null) {
      window.clearTimeout(pressTimer.current);
      pressTimer.current = null;
    }
    pressStart.current = null;
  }

  function startPress(event: ReactPointerEvent<HTMLDivElement>) {
    if (event.pointerType === "mouse" && event.button !== 0) {
      return;
    }
    const target = event.target as HTMLElement | null;
    if (target?.closest(".cv-check, .food-shop__stepper, .food-shop__edit")) {
      return;
    }
    clearPress();
    longPressed.current = false;
    pressStart.current = { x: event.clientX, y: event.clientY };
    pressTimer.current = window.setTimeout(() => {
      pressTimer.current = null;
      longPressed.current = true;
      pressStart.current = null;
      host.haptic("selection");
      onEdit(line);
    }, SHOPPING_LONG_PRESS_MS);
  }

  function movePress(event: ReactPointerEvent<HTMLDivElement>) {
    const start = pressStart.current;
    if (!start) {
      return;
    }
    if (Math.abs(event.clientX - start.x) > 8 || Math.abs(event.clientY - start.y) > 8) {
      clearPress();
    }
  }

  function finishPress() {
    clearPress();
  }

  /** A tap anywhere on the row (outside controls) toggles the bought mark. */
  function toggleFromRow(event: ReactMouseEvent<HTMLDivElement>) {
    const target = event.target as HTMLElement | null;
    if (target?.closest(".cv-check, .food-shop__stepper, .food-shop__text, .food-shop__edit")) {
      return;
    }
    if (longPressed.current) {
      longPressed.current = false;
      return;
    }
    onBought(line, !line.bought);
  }

  async function stepManual(mid: string, delta: number) {
    try {
      await adjustManual.mutateAsync({
        params: { path: { id: workspaceId, mid } },
        body: { op_id: newOpId(), delta },
      });
      host.haptic("selection");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось изменить: ${describeApiError(cause)}`);
    }
  }

  const qty = shoppingLineQty(line);
  const haveText = line.have === "have" ? "есть дома" : line.have === "low" ? "мало дома" : null;
  const sourceParts = line.sources
    .map((source) => `${source.title}, ${weekdayShort(source.day)}`.trim())
    .filter((text) => text !== "");
  const sourcesText =
    sourceParts.length > 2
      ? `${sourceParts.slice(0, 2).join("; ")} и ещё ${sourceParts.length - 2}`
      : sourceParts.join("; ");
  const singlePart = line.manual.length === 1;
  const singleRecipe = singlePart && line.manual[0]?.origin === "recipe";
  const sub = [
    !singleRecipe && sourcesText !== "" ? `нужно для: ${sourcesText}` : null,
    line.edited ? "исправлено" : null,
    line.hidden ? "скрыто" : null,
  ]
    .filter((part) => part !== null)
    .join(" · ");

  function partLabel(part: FoodShoppingLine["manual"][number]): string {
    if (singlePart) {
      if (part.origin === "recipe") {
        return sourcesText !== "" ? `Для: ${sourcesText}` : "Из рецептов";
      }
      return part.added_by_name ? `Добавил: ${part.added_by_name}` : "Добавлено вручную";
    }
    return [
      part.name,
      part.qty !== null && part.qty !== undefined ? formatNeed(part.qty, part.unit) : null,
      part.origin === "recipe" ? (sourcesText !== "" ? `для: ${sourcesText}` : "из рецептов") : part.added_by_name,
    ]
      .filter((piece) => piece !== null && piece !== "")
      .join(" · ");
  }

  function renderStepper(part: FoodShoppingLine["manual"][number], full = false) {
    const step = qtyStep(part.unit ?? "", part.qty ?? 0);
    return (
      <span
        className={`food-shop__stepper${full ? " food-shop__stepper--full" : ""}`}
        role="group"
        aria-label={part.name}
      >
        <Button size="s" variant="ghost" aria-label={`Меньше: ${part.name}`} onClick={() => void stepManual(part.id, -step)}>
          −
        </Button>
        <span className="food-shop__stepvalue">
          {part.qty !== null && part.qty !== undefined ? formatNeed(part.qty, part.unit) : "—"}
        </span>
        <Button size="s" variant="ghost" aria-label={`Больше: ${part.name}`} onClick={() => void stepManual(part.id, step)}>
          +
        </Button>
      </span>
    );
  }

  return (
    <SwipeToDeleteRow
      deleteLabel={`Убрать «${line.name}» из «Купить»`}
      onDelete={() => onDelete(line)}
    >
      <div
        className={`card food-shop__row${singlePart ? " food-shop__row--single" : ""}${storeMode ? " food-shop__row--store" : ""}${line.bought ? " food-shop__row--bought" : ""}`}
        onPointerDown={startPress}
        onPointerMove={movePress}
        onPointerUp={finishPress}
        onPointerCancel={finishPress}
        onPointerLeave={finishPress}
        onContextMenu={(event) => {
          event.preventDefault();
          clearPress();
          onEdit(line);
        }}
        onClick={toggleFromRow}
      >
        <div className="food-shop__content">
          <div className="food-shop__main">
            <Checkbox
              checked={line.bought}
              onCheckedChange={(checked) => onBought(line, checked)}
              aria-label={line.bought ? `Снять отметку: ${line.name}` : `Куплено: ${line.name}`}
            />
            <button
              type="button"
              className="food-shop__text"
              aria-label={line.bought ? `Снять отметку: ${line.name}` : `Куплено: ${line.name}`}
              title="Нажмите, чтобы отметить; удерживайте, чтобы изменить"
              onClick={() => {
                if (longPressed.current) {
                  longPressed.current = false;
                  return;
                }
                onBought(line, !line.bought);
              }}
            >
              <span className="food-shop__name">
                <b>{line.name}</b>
                {haveText !== null && <span className="food-shop__have"> · {haveText}</span>}
                {sub !== "" && <span className="food-shop__inline">{sub}</span>}
              </span>
              {line.manual.length === 0 && (
                <span className="food-shop__qty">{qty === "" ? "по вкусу" : qty}</span>
              )}
            </button>
          </div>
          {line.manual.length > 0 && (
            <span className="food-shop__manual">
              {line.manual.map((part) => (
                <span key={part.id} className="food-shop__part">
                  <span className="food-shop__partname">{partLabel(part)}</span>
                  {!singlePart && renderStepper(part)}
                </span>
              ))}
            </span>
          )}
        </div>
        {singlePart && line.manual[0] && renderStepper(line.manual[0], true)}
        <button type="button" className="cv-iconbtn food-shop__edit" aria-label={`Изменить строку: ${line.name}`} onClick={() => onEdit(line)}>
          <span aria-hidden="true">⋯</span>
        </button>
      </div>
    </SwipeToDeleteRow>
  );
}

/** Edit sheet of a row: replacement quantity, delete, or restore a hidden row. */
function EditShoppingSheet({
  workspaceId,
  line,
  onClose,
  onDelete,
}: {
  workspaceId: string;
  line: FoodShoppingLine;
  onClose: () => void;
  onDelete: () => void;
}) {
  const host = useHost();
  const override = useSetFoodShoppingOverride();
  const [qty, setQty] = useState(line.qty === null ? "" : String(line.qty));
  const [unit, setUnit] = useState(line.unit ?? "");

  async function save(hidden: boolean) {
    const trimmed = qty.trim();
    const parsed = trimmed === "" ? null : Number(trimmed.replace(",", "."));
    if (!hidden && trimmed !== "" && !(parsed !== null && Number.isFinite(parsed) && parsed >= 0)) {
      await host.showAlert("Количество — число от 0.");
      return;
    }
    if (!hidden && trimmed !== "" && unit.trim() === "" && line.unit) {
      await host.showAlert("Укажите единицу.");
      return;
    }
    try {
      await override.mutateAsync({
        params: { path: { id: workspaceId, key: line.product_key } },
        body: hidden
          ? { hidden: true }
          : {
              ...(parsed === null ? { hidden: false } : { qty: parsed, unit: unit.trim() === "" ? line.unit ?? undefined : unit.trim(), hidden: false }),
            },
      });
      host.haptic("success");
      onClose();
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось сохранить: ${describeApiError(cause)}`);
    }
  }

  return (
    <Sheet title={`Исправить: ${line.name}`} onClose={onClose}>
      <QtyStepperField
        label="Количество"
        value={qty}
        unit={unit || line.unit || ""}
        placeholder="Пусто — вернуть вычисленное"
        onChange={setQty}
      />
      <UnitField label="Единица" value={unit} onChange={setUnit} />
      <div className="food-dialog__actions">
        <Button variant="primary" loading={override.isPending} onClick={() => void save(false)}>
          {line.hidden ? "Вернуть в список" : "Сохранить"}
        </Button>
        {!line.hidden && (
          <Button onClick={onDelete}>Убрать из списка</Button>
        )}
      </div>
    </Sheet>
  );
}

/** Add form: a streamlined combobox with one-tap quick chips and a manual row. */
function AddShoppingForm({
  workspaceId,
  online,
  focusSignal = 0,
  search,
  menu,
}: {
  workspaceId: string;
  online: boolean;
  focusSignal?: number;
  /** Search box that shares the add row (the unfocused one shrinks to an icon). */
  search?: ReactNode;
  /** List actions at the end of the add row. */
  menu?: ReactNode;
}) {
  const host = useHost();
  const add = useAddFoodShoppingManual();
  const [name, setName] = useState("");
  const [qty, setQty] = useState("");
  const [unit, setUnit] = useState("");
  const [ingredientId, setIngredientId] = useState<string | null>(null);
  const [picked, setPicked] = useState<FoodIngredientRef | null>(null);
  const { refs } = useIngredientSuggest(workspaceId, name);
  const rootRef = useRef<HTMLElement>(null);

  useEffect(() => {
    if (focusSignal > 0) {
      rootRef.current?.querySelector("input")?.focus();
    }
  }, [focusSignal]);

  function changeName(next: string) {
    setName(next);
    if (picked && next !== picked.name) {
      setPicked(null);
      setIngredientId(null);
    }
  }

  function pick(ref: FoodIngredientRef) {
    setPicked(ref);
    setIngredientId(ref.id);
    setName(ref.name);
    if (ref.default_qty !== null && ref.default_qty !== undefined && ref.default_unit) {
      setQty(String(ref.default_qty));
      setUnit(ref.default_unit);
    }
  }

  // Typing an exact product name selects it without an extra dropdown tap,
  // so its quick quantity buttons appear right away.
  useEffect(() => {
    if (picked || name.trim() === "") {
      return;
    }
    const wanted = name.trim().toLocaleLowerCase("ru-RU");
    const match = refs.find((ref) => ref.name.trim().toLocaleLowerCase("ru-RU") === wanted);
    if (match) {
      setPicked(match);
      setIngredientId(match.id);
      setName(match.name);
      if (match.default_qty !== null && match.default_qty !== undefined && match.default_unit) {
        setQty(String(match.default_qty));
        setUnit(match.default_unit);
      }
    }
  }, [refs, name, picked]);

  function reset() {
    setName("");
    setQty("");
    setUnit("");
    setIngredientId(null);
    setPicked(null);
  }

  async function addLine(qtyValue: number | undefined, unitValue: string) {
    const trimmed = name.trim();
    if (trimmed === "") {
      await host.showAlert("Название — обязательно.");
      return;
    }
    if (!online) {
      await host.showAlert("Без сети: ручную строку добавим, когда появится связь.");
      return;
    }
    try {
      await add.mutateAsync({
        params: { path: { id: workspaceId } },
        body: {
          items: [
            {
              id: newOpId(),
              name: trimmed,
              ...(qtyValue === undefined ? {} : { qty: qtyValue }),
              ...(unitValue === "" ? {} : { unit: unitValue }),
              ...(ingredientId ? { ingredient_id: ingredientId } : {}),
            },
          ],
        },
      });
      reset();
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось добавить: ${describeApiError(cause)}`);
    }
  }

  async function submit() {
    const parsed = parseQtyInput(qty);
    if (parsed !== undefined && Number.isNaN(parsed)) {
      await host.showAlert("Количество — число от 0.");
      return;
    }
    await addLine(parsed, unit.trim());
  }

  const quick = quickSuggestionsFor(picked);

  return (
    <section aria-label="Добавить в «Купить»" ref={rootRef}>
      <form
        className="food-shop__add"
        onSubmit={(event) => {
          event.preventDefault();
          void submit();
        }}
      >
        <div className={`food-addrow${search ? " food-addrow--find" : ""}`}>
          <IngredientNameField
            workspaceId={workspaceId}
            hideLabel
            label="Что купить"
            placeholder="Добавить продукт…"
            name={name}
            onName={changeName}
            onPick={pick}
          />
          {search}
          {menu}
        </div>
        {name.trim() !== "" && (
          <>
            <QtyChips
              suggestions={quick}
              immediate
              disabled={add.isPending}
              onPick={(chip) => void addLine(chip.qty, chip.unit)}
            />
            <div className="food-pantry__addrow">
              <QtyStepperField
                label="Количество"
                value={qty}
                unit={unit}
                placeholder="Необязательно"
                onChange={setQty}
              />
              <UnitField label="Единица" value={unit} onChange={setUnit} />
            </div>
            <Button variant="primary" type="submit" loading={add.isPending}>
              Добавить в «Купить»
            </Button>
          </>
        )}
      </form>
    </section>
  );
}

/**
 * «Купить»: one workspace list (no week paging) by aisle in the space order,
 * the «В магазине» mode (bought hidden, large rows), marks, quantities,
 * hide/restore and the share text. Offline marks wait in the queue and apply
 * after reconnect in order.
 */
export function ShoppingPanel({
  workspaceId,
  initialWeek,
  week: selectedWeek = undefined,
}: {
  workspaceId: string;
  /** Initial week deep link: targets recipe sources, never splits the list. */
  initialWeek?: string;
  /** Target week selected from the week tab or the food screen for recipe sources. */
  week?: string | null;
}) {
  const host = useHost();
  const online = useOnline();
  const prefs = useFoodPrefs(workspaceId);
  const timeZone = prefs.data?.timezone ?? browserTimeZone();
  const recipeWeek = selectedWeek ?? initialWeek ?? currentMonday(timeZone);

  const shopping = useFoodShopping(workspaceId, recipeWeek);
  useFoodStream(workspaceId, recipeWeek);
  const bought = useSetFoodShoppingBought();
  const addManual = useAddFoodShoppingManual();
  const addRecipes = useAddFoodShoppingRecipes();
  const removeManual = useDeleteFoodShoppingManual();
  const override = useSetFoodShoppingOverride();
  const shareLiveMutation = useShareFoodShoppingLive();
  const clearListMutation = useClearFoodShopping();
  const [storeMode, setStoreMode] = useState(false);
  const [showHidden, setShowHidden] = useState(false);
  const [editing, setEditing] = useState<FoodShoppingLine | null>(null);
  const [addFocus, setAddFocus] = useState(0);
  const [query, setQuery] = useState("");
  const [weekPickerOpen, setWeekPickerOpen] = useState(false);
  const [addingWeek, setAddingWeek] = useState<"current" | "next" | null>(null);
  const currentWeek = currentMonday(timeZone);
  const nextWeek = addWeeksISO(currentWeek, 1);

  useFabAction("Добавить продукт", () => setAddFocus((count) => count + 1));

  const aisleOrder = useMemo(() => prefs.data?.aisle_order ?? [], [prefs.data]);

  async function runStored(op: StoredFoodOp): Promise<unknown> {
    if (op.kind === "shopping.bought") {
      return bought.mutateAsync({
        params: { path: { id: op.spaceId, key: op.productKey ?? "" } },
        body: { ...((op.body ?? {}) as Omit<FoodShoppingBoughtBody, "op_id">), op_id: op.opId },
      });
    }
    if (op.kind === "shopping.manual.create") {
      return addManual.mutateAsync({
        params: { path: { id: op.spaceId } },
        body: { items: [op.body as unknown as FoodShoppingManualCreate] } as FoodShoppingBatchBody,
      });
    }
    return null;
  }

  async function flushNow(): Promise<void> {
    try {
      await flushFoodQueue({ run: runStored, notify: (text) => { pushToast(String(text)); } });
    } catch (cause) {
      if (isRowDeletedError(cause)) {
        pushToast("Строка удалена.");
        return;
      }
      host.haptic("error");
      pushToast(`Не удалось отправить очередь: ${describeApiError(cause)}`);
    }
  }

  useEffect(() => {
    if (!online) {
      pushToast(OFFLINE_MARKS_TEXT);
      return;
    }
    void flushNow();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [online]);

  useEffect(() => {
    let cancelled = false;
    void countQueuedOps(workspaceId).then((count) => {
      if (!cancelled && count > 0) {
        pushToast(`В очереди: ${count}. ${OFFLINE_QUEUE_TEXT}`, {
          action: { label: "Проверить очередь", onPress: () => void flushNow() },
        });
      }
    });
    return () => {
      cancelled = true;
    };
    // Queue status is rechecked when the shopping list changes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [workspaceId, shopping.dataUpdatedAt]);

  useStreamResync(() => void flushNow());

  async function toggleBought(line: FoodShoppingLine, next: boolean) {
    const body = { bought: next, op_id: newOpId() };
    if (!online) {
      await enqueueFoodOp({
        opId: body.op_id,
        at: Date.now(),
        kind: "shopping.bought",
        label: `${line.name}: ${next ? "куплено" : "не куплено"}`,
        spaceId: workspaceId,
        productKey: line.product_key,
        body: { bought: next },
      });
      pushToast("Без сети: отметка уйдёт, когда появится связь.");
      return;
    }
    try {
      await bought.mutateAsync({ params: { path: { id: workspaceId, key: line.product_key } }, body });
      host.haptic("selection");
      if (next) {
        const left = linesRef.current.filter((other) => !other.hidden && !other.bought && other.product_key !== line.product_key);
        kubiReact(left.length === 0 ? "celebrate" : "hop");
      }
      if (storeMode && next) {
        const qty = shoppingLineQty(line);
        pushToast(`Куплено: ${line.name}${qty === "" ? "" : ` · ${qty}`}`, {
          action: { label: "Вернуть", onPress: () => void toggleBought(line, false) },
        });
      }
    } catch (cause) {
      host.haptic("error");
      kubiReact("shake");
      await host.showAlert(`Не удалось отметить: ${describeApiError(cause)}`);
    }
  }

  /** «Добавить всё для рецептов»: turns the chosen plan week's needs into explicit lines. */
  async function addWeekRecipes(which: "current" | "next") {
    if (addingWeek !== null) {
      return;
    }
    const week = which === "current" ? currentWeek : nextWeek;
    setAddingWeek(which);
    try {
      const result = await addRecipes.mutateAsync({
        params: { path: { id: workspaceId } },
        body: { week },
      });
      host.haptic("success");
      const added = result?.added ?? 0;
      pushToast(added > 0 ? `Добавлено в «Купить»: ${added}.` : "Всё нужное уже в списке.");
      setWeekPickerOpen(false);
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось добавить рецепты: ${describeApiError(cause)}`);
    } finally {
      setAddingWeek(null);
    }
  }

  /** Removes a row from the user-managed list: deletes its explicit parts and
   * a row edit, so nothing brings it back until the person adds it again. */
  async function deleteLine(line: FoodShoppingLine, confirm = true) {
    if (confirm && !(await host.showConfirm(`Убрать «${line.name}» из «Купить»?`))) {
      return;
    }
    try {
      for (const part of line.manual) {
        await removeManual.mutateAsync({ params: { path: { id: workspaceId, mid: part.id } } });
      }
      if (line.manual.length === 0) {
        await override.mutateAsync({
          params: { path: { id: workspaceId, key: line.product_key } },
          body: { hidden: true },
        });
      } else if (line.edited || line.hidden) {
        await override.mutateAsync({
          params: { path: { id: workspaceId, key: line.product_key } },
          body: { hidden: false },
        });
      }
      host.haptic("success");
      setEditing(null);
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось убрать: ${describeApiError(cause)}`);
    }
  }

  /** Sends the live list message with the app link to the caller or the family. */
  async function shareLive(audience: "self" | "family") {
    if (audience === "family" && !(await host.showConfirm("Отправить список всей семье?"))) {
      return;
    }
    try {
      const data = await shareLiveMutation.mutateAsync({
        params: { path: { id: workspaceId } },
        body: { audience },
      });
      if (data.empty) {
        pushToast("Список пуст — отправлять нечего.");
        return;
      }
      host.haptic("success");
      if (data.reached === 0) {
        const failed = data.unreached.length > 0 ? `Список не доставлен: ${data.unreached.join(", ")}.` : "Никто не получил список.";
        pushToast(failed);
        return;
      }
      const unreached = data.unreached.length > 0 ? ` Не дошли до: ${data.unreached.join(", ")}.` : "";
      pushToast(`Список отправлен: ${data.reached}.${unreached}`);
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось отправить список: ${describeApiError(cause)}`);
    }
  }

  /** Empties the workspace list: explicit lines, edits and bought marks. */
  async function clearList() {
    if (!(await host.showConfirm("Очистить список «Купить»? Строки, правки и отметки покупок удалятся."))) {
      return;
    }
    try {
      const data = await clearListMutation.mutateAsync({
        params: { path: { id: workspaceId } },
      });
      host.haptic("success");
      setEditing(null);
      pushToast(data.cleared > 0 ? `Список очищен: ${data.cleared}.` : "Список уже пуст.");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось очистить список: ${describeApiError(cause)}`);
    }
  }

  const normalizedQuery = query.trim().toLowerCase().replace(/ё/g, "е");
  const allLines = useMemo(() => shopping.data?.lines ?? [], [shopping.data]);
  // The list as it is when a mark is saved, not when it was tapped.
  const linesRef = useRef(allLines);
  linesRef.current = allLines;
  const matchedLines = useMemo(() => {
    const visible = showHidden ? allLines : allLines.filter((line) => !line.hidden);
    if (normalizedQuery === "") {
      return visible;
    }
    return visible.filter((line) => line.name.toLowerCase().replace(/ё/g, "е").includes(normalizedQuery));
  }, [allLines, showHidden, normalizedQuery]);
  const lines = useMemo(
    () => (storeMode ? storeLines(matchedLines) : matchedLines),
    [matchedLines, storeMode],
  );

  const groups = useMemo(() => groupShopping(lines, aisleOrder), [lines, aisleOrder]);
  const hiddenCount = useMemo(() => allLines.filter((line) => line.hidden).length, [allLines]);

  const inShell = useContext(FoodChrome).tabs !== null;

  const body = (
    <div className={`food-shop${storeMode ? " food-shop--store" : ""}`}>
      <AddShoppingForm
        workspaceId={workspaceId}
        online={online}
        focusSignal={addFocus}
        search={
          shopping.isSuccess && allLines.length > 0 ? (
            <ListSearchField label="Поиск в «Купить»" placeholder="Поиск в «Купить»…" value={query} onChange={setQuery} />
          ) : undefined
        }
        menu={
          <Menu
            label="Действия списка"
            active={storeMode || showHidden}
            items={[
              {
                label: "Добавить всё для рецептов",
                icon: <IconPlus size={16} />,
                onSelect: () => setWeekPickerOpen(true),
              },
              {
                label: "В магазине",
                icon: <IconStore size={16} />,
                checked: storeMode,
                onSelect: () => setStoreMode((value) => !value),
              },
              {
                label: `Показать скрытые${hiddenCount > 0 ? ` (${hiddenCount})` : ""}`,
                icon: <IconEye size={16} />,
                checked: showHidden,
                onSelect: () => setShowHidden((value) => !value),
              },
              {
                label: "Отправить живой список себе",
                icon: <IconSend size={16} />,
                onSelect: () => void shareLive("self"),
              },
              {
                label: "Отправить живой список семье",
                icon: <IconUsers size={16} />,
                onSelect: () => void shareLive("family"),
              },
              {
                label: "Очистить список",
                icon: <IconTrash size={16} />,
                danger: true,
                onSelect: () => void clearList(),
              },
            ]}
          />
        }
      />

      {storeMode && <p className="page__state">В магазине: купленное скрыто, отделы в порядке вашего магазина, строки крупные.</p>}

      {shopping.isPending && <Skeleton rows={4} />}
      {shopping.isError && (
        <Notice tone="error">
          <span>Не удалось загрузить «Купить»: {describeApiError(shopping.error)}</span>
          <Button size="s" onClick={() => void shopping.refetch()}>
            Повторить
          </Button>
        </Notice>
      )}
      {shopping.isSuccess &&
        lines.length === 0 &&
        (normalizedQuery !== "" ? (
          <p className="page__state">Ничего не найдено.</p>
        ) : (
          <EmptyState title="Покупать нечего">
            Добавьте продукты в список — или нажмите «Добавить всё для рецептов» в меню действий.
          </EmptyState>
        ))}
      {shopping.isSuccess &&
        lines.length > 0 &&
        groups.map((group) => (
          <section key={group.aisle} aria-label={group.title}>
            <h2 className="page__subtitle" data-count={group.lines.length}>
              {group.title}
            </h2>
            <ul className="card-list" aria-label={`Купить: ${group.title}`}>
              {group.lines.map((line) => (
                <ShoppingRow
                  key={line.product_key}
                  line={line}
                  storeMode={storeMode}
                  workspaceId={workspaceId}
                  onBought={(row, next) => void toggleBought(row, next)}
                  onEdit={setEditing}
                  onDelete={(row) => void deleteLine(row, false)}
                />
              ))}
            </ul>
          </section>
        ))}

      {weekPickerOpen && (
        <Sheet
          title="Добавить всё для рецептов"
          onClose={() => {
            if (addingWeek === null) {
              setWeekPickerOpen(false);
            }
          }}
        >
          <p className="page__state">За какую неделю добавить продукты из плана?</p>
          <div className="food-dialog__actions food-week-choice">
            <Button
              variant="primary"
              loading={addingWeek === "current"}
              disabled={addingWeek !== null}
              onClick={() => void addWeekRecipes("current")}
            >
              Текущая неделя · {weekRangeLabel(currentWeek)}
            </Button>
            <Button
              loading={addingWeek === "next"}
              disabled={addingWeek !== null}
              onClick={() => void addWeekRecipes("next")}
            >
              Следующая неделя · {weekRangeLabel(nextWeek)}
            </Button>
          </div>
        </Sheet>
      )}

      {editing && (
        <EditShoppingSheet
          workspaceId={workspaceId}
          line={editing}
          onClose={() => setEditing(null)}
          onDelete={() => void deleteLine(editing)}
        />
      )}
    </div>
  );

  if (!inShell) {
    return body;
  }
  const hero = shopping.isSuccess ? pickShopHero(allLines) : null;
  return (
    <FoodFrame
      shortTitle={hero?.title}
      heroTitle={hero?.title}
      heroText={hero?.text}
      visual={<Kubi app="food" mood={hero?.mood ?? "calm"} fill={hero?.fill ?? 0.5} label={hero?.kubiLabel} />}
      actions={
        hero && allLines.length > 0 ? (
          <HeroButton variant="white" onClick={() => setStoreMode((value) => !value)}>
            <IconStore size={18} aria-hidden="true" />
            {storeMode ? "Обычный список" : "Режим магазина"}
          </HeroButton>
        ) : undefined
      }
    >
      {body}
    </FoodFrame>
  );
}
