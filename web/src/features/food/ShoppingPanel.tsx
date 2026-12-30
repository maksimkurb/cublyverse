import { useContext, useEffect, useMemo, useRef, useState, type MouseEvent as ReactMouseEvent, type PointerEvent as ReactPointerEvent, } from "react";

import type { FoodShoppingLine, FoodShoppingManualCreate } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, Checkbox, EmptyState, Menu, Notice, SearchField, Sheet, Skeleton, Stepper } from "../../ui/controls";
import { HeroButton } from "../../ui/HeroHeader";
import { Kubi } from "../../ui/kubi/Kubi";
import { kubiReact } from "../../ui/kubi/motion";
import { IconPlus, IconSend, IconStore, IconTrash, IconUsers } from "../../ui/icons";
import { pushToast } from "../../ui/toasts";
import { parseQtyInput } from "./IngredientField";
import { lookupUnit } from "./units";
import {
  newOpId,
  useAddFoodShoppingManual,
  useAddFoodShoppingRecipes,
  useDeleteFoodShoppingManual,
  useFoodPrefs,
  useFoodShopping,
  useSetFoodShoppingBought,
  useSetFoodShoppingOverride,
  useRenameFoodShoppingLine,
  useShareFoodShoppingLive,
  useClearFoodShopping,
  type FoodShoppingBatchBody,
  type FoodShoppingBoughtBody,
} from "./data";
import { FoodChrome, FoodFrame } from "./chrome";
import { pickShopHero } from "./hero";
import { ProductComposer } from "./ProductComposer";
import { groupShopping, shoppingLineQty, storeLines, unitChoices } from "./lists";
import { SwipeToDeleteRow } from "./SwipeToDeleteRow";
import { countQueuedOps, enqueueFoodOp, flushFoodQueue, isRowDeletedError, OFFLINE_MARKS_TEXT, OFFLINE_QUEUE_TEXT, type StoredFoodOp } from "./offline";
import { useOnline, useStreamResync } from "./online";
import { useFoodStream } from "./stream";
import { addWeeksISO, browserTimeZone, currentMonday, weekRangeLabel, weekdayShort } from "./week";
import "../../ui/rows.css";

/** How long a press on a shopping row must be held to open its editor. */
export const SHOPPING_LONG_PRESS_MS = 500;

/** One computed row: tap toggles bought, long press edits, swipe left deletes. */
function ShoppingRow({
  line,
  storeMode,
  onBought,
  onEdit,
  onDelete,
}: {
  line: FoodShoppingLine;
  storeMode: boolean;
  onBought: (line: FoodShoppingLine, bought: boolean) => void;
  onEdit: (line: FoodShoppingLine) => void;
  onDelete: (line: FoodShoppingLine) => void;
}) {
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
    if (target?.closest(".cv-check, .food-shop__edit")) {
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
    if (target?.closest(".cv-check, .food-shop__text, .food-shop__edit")) {
      return;
    }
    if (longPressed.current) {
      longPressed.current = false;
      return;
    }
    onBought(line, !line.bought);
  }

  const qty = shoppingLineQty(line);
  const haveText = line.have === "have" ? "есть дома" : line.have === "low" ? "мало дома" : null;
  const note = line.bought ? null : haveText;
  const toggleLabel = line.bought ? `Снять отметку: ${line.name}` : `Куплено: ${line.name}`;

  return (
    <SwipeToDeleteRow
      deleteLabel={`Убрать «${line.name}» из «Купить»`}
      onDelete={() => onDelete(line)}
    >
      <div
        className={`kb-row food-shop__row${storeMode ? " food-shop__row--store" : ""}${line.bought ? " food-shop__row--bought" : ""}`}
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
        <span className="kb-row__lead">
          <Checkbox checked={line.bought} onCheckedChange={(checked) => onBought(line, checked)} aria-label={toggleLabel} />
        </span>
        <button
          type="button"
          className="kb-row__main food-shop__text"
          aria-label={toggleLabel}
          title="Нажмите, чтобы отметить; удерживайте, чтобы изменить"
          onClick={() => {
            if (longPressed.current) {
              longPressed.current = false;
              return;
            }
            onBought(line, !line.bought);
          }}
        >
          <span className="kb-row__title kb-row__title--wrap food-shop__name">
            <b>{line.name}</b>
            {note && <span className="food-shop__have"> · {note}</span>}
          </span>
        </button>
        <span className="kb-row__value">
          <span className="food-shop__qty">{qty}</span>
          <button type="button" className="cv-iconbtn food-shop__edit" aria-label={`Изменить строку: ${line.name}`} onClick={() => onEdit(line)}>
            <span aria-hidden="true">⋯</span>
          </button>
        </span>
      </div>
    </SwipeToDeleteRow>
  );
}

/** Who asked for the product and for which dish: text only, the sheet edits the total. */
function ShoppingOrigin({ line }: { line: FoodShoppingLine }) {
  const sources = line.sources
    .map((source) => `${source.title}, ${weekdayShort(source.day)}`.trim())
    .filter((text) => text !== "")
    .join("; ");
  const authors = [...new Set(line.manual.filter((part) => part.origin !== "recipe").map((part) => part.added_by_name ?? ""))]
    .filter((name) => name !== "")
    .join(", ");
  if (sources === "" && authors === "") {
    return null;
  }
  return (
    <p className="food-shop__origin">
      {sources !== "" && <span>Для: {sources}</span>}
      {authors !== "" && <span>Добавил: {authors}</span>}
    </p>
  );
}

/** A row amount as the edit sheet starts with it: grams and millilitres as kg and l, like the list. */
function sheetAmount({ qty, unit, default_unit }: FoodShoppingLine): { qty: string; unit: string } {
  if (qty === null) {
    return { qty: "", unit: default_unit ?? "pcs" };
  }
  const code = unit ? (lookupUnit(unit) ?? unit) : "pcs";
  const scale = code === "g" || code === "ml" ? 1000 : 1;
  return {
    qty: String(Math.round((qty / scale) * 1000) / 1000).replace(".", ","),
    unit: code === "g" ? "kg" : code === "ml" ? "l" : code,
  };
}

/** Edit sheet of a row: another product, another quantity, or delete. */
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
  const rename = useRenameFoodShoppingLine();
  const [name, setName] = useState(line.name);
  const [initial] = useState(() => sheetAmount(line));
  const [amount, setAmount] = useState(initial);
  const { qty, unit } = amount;

  async function save() {
    const parsed = parseQtyInput(qty);
    if (parsed !== undefined && Number.isNaN(parsed)) {
      await host.showAlert("Количество — число от 0.");
      return;
    }
    const newName = name.trim();
    if (newName === "") {
      await host.showAlert("Напишите, что купить.");
      return;
    }
    // An unchanged amount writes no override, so the row keeps following its parts.
    const amountChanged = qty !== initial.qty || (unit !== initial.unit && qty !== "");
    try {
      let key = line.product_key;
      if (newName !== line.name) {
        const renamed = await rename.mutateAsync({
          params: { path: { id: workspaceId, key } },
          body: { name: newName },
        });
        key = renamed.product_key;
      }
      if (amountChanged) {
        await override.mutateAsync({
          params: { path: { id: workspaceId, key } },
          body: parsed === undefined ? { hidden: false } : { qty: parsed, unit, hidden: false },
        });
      }
      host.haptic("success");
      onClose();
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось сохранить: ${describeApiError(cause)}`);
    }
  }

  return (
    <Sheet
      title={`Исправить: ${line.name}`}
      onClose={onClose}
      footer={
        <Button variant="primary" big block loading={rename.isPending || override.isPending} onClick={() => void save()}>
          Сохранить
        </Button>
      }
      deleteAction={{ label: "Убрать из списка", onClick: onDelete }}
      heading={
        <>
          <input
            className="cv-input food-shop__rename"
            aria-label="Название"
            value={name}
            maxLength={200}
            enterKeyHint="done"
            onChange={(event) => setName(event.target.value)}
            onKeyDown={(event) => {
              if (event.key === "Enter") {
                void save();
              }
            }}
          />
          <ShoppingOrigin line={line} />
        </>
      }
    >
      <Stepper
        label="Количество"
        value={qty}
        unit={unit}
        units={unitChoices(line.default_unit, initial.unit)}
        placeholder="Без количества"
        onChange={(next) => setAmount((now) => ({ ...now, qty: next }))}
        onUnitChange={(nextUnit, nextQty) => setAmount({ qty: nextQty, unit: nextUnit })}
      />
    </Sheet>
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
  const [editing, setEditing] = useState<FoodShoppingLine | null>(null);
  const [query, setQuery] = useState("");
  const [weekPickerOpen, setWeekPickerOpen] = useState(false);
  const [addingWeek, setAddingWeek] = useState<"current" | "next" | null>(null);
  const currentWeek = currentMonday(timeZone);
  const nextWeek = addWeeksISO(currentWeek, 1);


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

  /** Adds one typed or suggested product; offline it waits in the queue. */
  async function addLine(item: Omit<FoodShoppingManualCreate, "id">): Promise<boolean> {
    const body = { id: newOpId(), ...item };
    if (!online) {
      await enqueueFoodOp({
        opId: body.id,
        at: Date.now(),
        kind: "shopping.manual.create",
        label: `Добавить: ${body.name}`,
        spaceId: workspaceId,
        body,
      });
      pushToast("Без сети: добавим, когда появится связь.");
      return true;
    }
    try {
      await addManual.mutateAsync({ params: { path: { id: workspaceId } }, body: { items: [body] } });
      host.haptic("success");
      return true;
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось добавить: ${describeApiError(cause)}`);
      return false;
    }
  }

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
  async function deleteLine(line: FoodShoppingLine) {
    try {
      for (const part of line.manual) {
        await removeManual.mutateAsync({ params: { path: { id: workspaceId, mid: part.id } } });
      }
      if (line.edited) {
        await override.mutateAsync({
          params: { path: { id: workspaceId, key: line.product_key } },
          body: { hidden: false },
        });
      }
      host.haptic("success");
      setEditing(null);
      pushToast(`Убрано из «Купить»: ${line.name}`, { action: { label: "Вернуть", onPress: () => void restoreLine(line) } });
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось убрать: ${describeApiError(cause)}`);
    }
  }

  /** «Вернуть»: the parts again, then the row's edit and its bought mark. */
  async function restoreLine(line: FoodShoppingLine) {
    try {
      // The parts carry no product id of their own: the row's key does.
      const ingredient = line.product_key.startsWith("ing:") ? line.product_key.slice(4) : null;
      if (line.manual.length > 0) {
        await addManual.mutateAsync({
          params: { path: { id: workspaceId } },
          body: {
            items: line.manual.map((part) => ({
              id: newOpId(),
              name: part.name,
              origin: part.origin,
              ...(ingredient ? { ingredient_id: ingredient } : {}),
              ...(part.qty === null ? {} : { qty: part.qty }),
              // A bare count must not take the product's default unit.
              ...(part.unit ? { unit: part.unit } : part.qty && ingredient ? { unit: "pcs" } : {}),
            })),
          } as FoodShoppingBatchBody,
        });
      }
      if (line.edited && line.qty !== null) {
        await override.mutateAsync({
          params: { path: { id: workspaceId, key: line.product_key } },
          body: { qty: line.qty, unit: line.unit ?? "pcs", hidden: false },
        });
      }
      if (line.bought) {
        await bought.mutateAsync({
          params: { path: { id: workspaceId, key: line.product_key } },
          body: { bought: true, op_id: newOpId() },
        });
      }
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось вернуть: ${describeApiError(cause)}`);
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
        const failed = data.unreached.length > 0 ? `Список не отправлен, нет мессенджера: ${data.unreached.join(", ")}.` : "Никто не получил список.";
        pushToast(failed);
        return;
      }
      const unreached = data.unreached.length > 0 ? ` Нет мессенджера: ${data.unreached.join(", ")}.` : "";
      pushToast(`Отправляем список: ${data.reached}.${unreached}`);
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
    const visible = allLines.filter((line) => !line.hidden);
    if (normalizedQuery === "") {
      return visible;
    }
    return visible.filter((line) => line.name.toLowerCase().replace(/ё/g, "е").includes(normalizedQuery));
  }, [allLines, normalizedQuery]);
  const lines = useMemo(
    () => (storeMode ? storeLines(matchedLines) : matchedLines),
    [matchedLines, storeMode],
  );

  const groups = useMemo(() => groupShopping(lines, aisleOrder), [lines, aisleOrder]);

  const inShell = useContext(FoodChrome).tabs !== null;

  const body = (
    <>
      <SearchField label="Поиск в «Купить»" value={query} onChange={setQuery}>
        <Menu
          label="Действия списка"
          active={storeMode}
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
      </SearchField>
      <ProductComposer workspaceId={workspaceId} label="Что купить" placeholder="Добавить продукт…" submitLabel="Добавить в «Купить»" onAdd={addLine} />

      {storeMode && (
        <div className="kb-stack">
          <p className="page__state">В магазине: купленное скрыто, отделы в порядке вашего магазина, строки крупные.</p>
        </div>
      )}

      {shopping.isPending && <Skeleton rows={4} />}
      {shopping.isError && (
        <div className="kb-stack">
          <Notice tone="error">
            <span>
              Не удалось загрузить «Купить»: {describeApiError(shopping.error)}{" "}
              <button type="button" className="kb-link" onClick={() => void shopping.refetch()}>
                Повторить
              </button>
            </span>
          </Notice>
        </div>
      )}
      {shopping.isSuccess &&
        lines.length === 0 &&
        (normalizedQuery !== "" ? (
          <EmptyState title="Ничего не найдено." />
        ) : (
          <EmptyState title="Покупать нечего">
            Впишите продукт в поле внизу — или нажмите «Добавить всё для рецептов» в меню действий.
          </EmptyState>
        ))}
      {shopping.isSuccess &&
        lines.length > 0 &&
        groups.map((group) => (
          <section key={group.aisle} aria-label={group.title}>
            <h2 className="kb-group" data-count={group.lines.length}>
              {group.title}
            </h2>
            <ul className={storeMode ? "kb-rows food-shop--store" : "kb-rows"} aria-label={`Купить: ${group.title}`}>
              {group.lines.map((line) => (
                <ShoppingRow
                  key={line.product_key}
                  line={line}
                  storeMode={storeMode}
                  onBought={(row, next) => void toggleBought(row, next)}
                  onEdit={setEditing}
                  onDelete={(row) => void deleteLine(row)}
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
          footer={
            <>
              <Button variant="primary" big block loading={addingWeek === "current"} disabled={addingWeek !== null} onClick={() => void addWeekRecipes("current")}>
                Текущая неделя · {weekRangeLabel(currentWeek)}
              </Button>
              <Button big block loading={addingWeek === "next"} disabled={addingWeek !== null} onClick={() => void addWeekRecipes("next")}>
                Следующая неделя · {weekRangeLabel(nextWeek)}
              </Button>
            </>
          }
        >
          <p className="page__state">За какую неделю добавить продукты из плана?</p>
        </Sheet>
      )}

      {editing && (
        <EditShoppingSheet
          workspaceId={workspaceId}
          line={allLines.find((l) => l.product_key === editing.product_key) ?? editing}
          onClose={() => setEditing(null)}
          onDelete={() => void deleteLine(allLines.find((l) => l.product_key === editing.product_key) ?? editing)}
        />
      )}
    </>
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
