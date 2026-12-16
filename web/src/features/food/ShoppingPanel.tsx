import { useEffect, useMemo, useState } from "react";

import type { FoodIngredientRef, FoodShoppingLine, FoodShoppingManualCreate } from "../../api/client";
import { api } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, Checkbox, EmptyState, Menu, Notice, Sheet, Skeleton, TextField } from "../../ui/controls";
import { pushToast } from "../../ui/toasts";
import { IngredientNameField, parseQtyInput, QtyChips, UnitField } from "./IngredientField";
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
  useShareFoodShoppingWidget,
  type FoodShoppingBatchBody,
  type FoodShoppingBoughtBody,
} from "./data";
import { buildShoppingExport, groupShopping, shoppingLineQty, storeLines } from "./lists";
import { countQueuedOps, enqueueFoodOp, flushFoodQueue, isRowDeletedError, OFFLINE_MARKS_TEXT, OFFLINE_QUEUE_TEXT, type StoredFoodOp } from "./offline";
import { useOnline, useStreamResync } from "./online";
import { useFoodStream } from "./stream";
import { addWeeksISO, browserTimeZone, currentMonday, formatNeed, weekRangeLabel } from "./week";

/** One computed row: bought mark, sources, hand-added parts, edits. */
function ShoppingRow({
  line,
  storeMode,
  workspaceId,
  week,
  onBought,
  onEdit,
}: {
  line: FoodShoppingLine;
  storeMode: boolean;
  workspaceId: string;
  week: string;
  onBought: (line: FoodShoppingLine, bought: boolean) => void;
  onEdit: (line: FoodShoppingLine) => void;
}) {
  const removeManual = useDeleteFoodShoppingManual();
  const adjustManual = useAdjustFoodShoppingManual();
  const host = useHost();

  async function eraseManual(mid: string, name: string) {
    if (!(await host.showConfirm(`Убрать «${name}» из «Купить»?`))) {
      return;
    }
    try {
      await removeManual.mutateAsync({ params: { path: { id: workspaceId, mid } } });
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось убрать: ${describeApiError(cause)}`);
    }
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
  const haveText = line.have === "have" ? "есть дома" : line.have === "low" ? "мало дома" : "нет дома";
  const sub = [
    haveText,
    line.sources.length > 0 ? `нужно для: ${line.sources.map((source) => source.title).join(", ")}` : null,
    line.edited ? "исправлено" : null,
    line.hidden ? "скрыто" : null,
  ]
    .filter((part) => part !== null)
    .join(" · ");
  const singlePart = line.manual.length === 1;

  return (
    <li className={`card food-shop__row${storeMode ? " food-shop__row--store" : ""}${line.bought ? " food-shop__row--bought" : ""}`}>
      <div className="food-shop__main">
        <Checkbox
          checked={line.bought}
          onCheckedChange={(checked) => onBought(line, checked)}
          aria-label={line.bought ? `Снять отметку: ${line.name}` : `Куплено: ${line.name}`}
        />
        <button
          type="button"
          className="food-shop__text"
          aria-label={`Исправить: ${line.name}`}
          onClick={() => onEdit(line)}
        >
          <span className="food-shop__name">
            {line.name}
            {sub !== "" && <span className="food-shop__inline"> · {sub}</span>}
          </span>
          <span className="food-shop__qty">{qty === "" ? "по вкусу" : qty}</span>
        </button>
      </div>
      {line.manual.length > 0 && (
        <span className="food-shop__manual">
          {line.manual.map((part) => (
            <span key={part.id} className="food-shop__part">
              <span className="food-shop__partname">
                {singlePart
                  ? [
                      part.added_by_name ? `Добавил: ${part.added_by_name}` : null,
                      part.origin === "recipe" ? "из рецептов" : null,
                    ]
                      .filter((piece) => piece !== null)
                      .join(" · ")
                  : [
                      part.name,
                      part.qty !== null && part.qty !== undefined ? formatNeed(part.qty, part.unit) : null,
                      part.added_by_name,
                    ]
                      .filter((piece) => piece !== null && piece !== "")
                      .join(" · ")}
              </span>
              <span className="food-shop__stepper" role="group" aria-label={part.name}>
                <Button size="s" variant="ghost" aria-label={`Меньше: ${part.name}`} onClick={() => void stepManual(part.id, -1)}>
                  −1
                </Button>
                <Button size="s" variant="ghost" aria-label={`Больше: ${part.name}`} onClick={() => void stepManual(part.id, 1)}>
                  +1
                </Button>
                <Button size="s" variant="ghost" aria-label={`Убрать вручную добавленное: ${part.name}`} onClick={() => void eraseManual(part.id, part.name)}>
                  ×
                </Button>
              </span>
            </span>
          ))}
        </span>
      )}
      <span className="food-shop__week" hidden>
        {week}
      </span>
    </li>
  );
}

/** Edit sheet of a row: replacement quantity, delete, or restore a hidden row. */
function EditShoppingSheet({
  workspaceId,
  week,
  line,
  onClose,
  onDelete,
}: {
  workspaceId: string;
  week: string;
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
          ? { week, hidden: true }
          : {
              week,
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
      <TextField label="Количество" inputMode="decimal" value={qty} placeholder="Пусто — вернуть вычисленное" onChange={(event) => setQty(event.target.value)} />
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

/** Add form: a hand-written line with a quantity or none. */
function AddShoppingForm({ workspaceId, week, online }: { workspaceId: string; week: string; online: boolean }) {
  const host = useHost();
  const add = useAddFoodShoppingManual();
  const [name, setName] = useState("");
  const [qty, setQty] = useState("");
  const [unit, setUnit] = useState("");
  const [ingredientId, setIngredientId] = useState<string | null>(null);
  const [picked, setPicked] = useState<FoodIngredientRef | null>(null);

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

  function reset() {
    setName("");
    setQty("");
    setUnit("");
    setIngredientId(null);
    setPicked(null);
  }

  async function submit() {
    const trimmed = name.trim();
    if (trimmed === "") {
      await host.showAlert("Название — обязательно.");
      return;
    }
    const parsed = parseQtyInput(qty);
    if (parsed !== undefined && Number.isNaN(parsed)) {
      await host.showAlert("Количество — число от 0.");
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
              week,
              name: trimmed,
              ...(parsed === undefined ? {} : { qty: parsed }),
              ...(unit === "" ? {} : { unit }),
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

  return (
    <section aria-label="Добавить в «Купить»">
      <form
        className="food-shop__add"
        onSubmit={(event) => {
          event.preventDefault();
          void submit();
        }}
      >
        <div className="food-addrow">
          <IngredientNameField
            workspaceId={workspaceId}
            hideLabel
            label="Что купить"
            placeholder="Добавить…"
            name={name}
            onName={changeName}
            onPick={pick}
          />
        </div>
        {name.trim() !== "" && (
          <>
            {picked && picked.suggestions.length > 0 && (
              <QtyChips
                suggestions={picked.suggestions}
                qty={qty}
                unit={unit}
                onPick={(chip) => {
                  setQty(String(chip.qty));
                  setUnit(chip.unit);
                }}
              />
            )}
            <div className="food-pantry__addrow">
              <TextField label="Количество" inputMode="decimal" value={qty} placeholder="Необязательно" onChange={(event) => setQty(event.target.value)} />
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
 * «Купить»: computed rows by aisle in the space order, the «В магазине» mode
 * (bought hidden, large rows), marks, quantities, hide/restore and the share
 * text. Offline marks wait in the queue and apply after reconnect in order.
 */
export function ShoppingPanel({
  workspaceId,
  onShownWeekChange,
}: {
  workspaceId: string;
  /** Reports the paged week to the shell, whose voice FAB speaks for it. */
  onShownWeekChange?: (week: string) => void;
}) {
  const host = useHost();
  const online = useOnline();
  const prefs = useFoodPrefs(workspaceId);
  const timeZone = prefs.data?.timezone ?? browserTimeZone();
  const [week, setWeek] = useState<string | null>(null);
  const shownWeek = week ?? currentMonday(timeZone);

  useEffect(() => {
    onShownWeekChange?.(shownWeek);
  }, [shownWeek, onShownWeekChange]);
  const shopping = useFoodShopping(workspaceId, shownWeek);
  useFoodStream(workspaceId, shownWeek);
  const bought = useSetFoodShoppingBought();
  const addManual = useAddFoodShoppingManual();
  const addRecipes = useAddFoodShoppingRecipes();
  const removeManual = useDeleteFoodShoppingManual();
  const override = useSetFoodShoppingOverride();
  const shareWidgetMutation = useShareFoodShoppingWidget();
  const [storeMode, setStoreMode] = useState(false);
  const [showHidden, setShowHidden] = useState(false);
  const [editing, setEditing] = useState<FoodShoppingLine | null>(null);
  const [message, setMessage] = useState<string | null>(null);
  const [queued, setQueued] = useState(0);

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
      await flushFoodQueue({ run: runStored, notify: (text) => setMessage(String(text)) });
      setQueued(await countQueuedOps(workspaceId));
    } catch (cause) {
      if (isRowDeletedError(cause)) {
        setMessage("Строка удалена.");
        return;
      }
      host.haptic("error");
      await host.showAlert(`Не удалось отправить очередь: ${describeApiError(cause)}`);
    }
  }

  useEffect(() => {
    void countQueuedOps(workspaceId).then(setQueued);
  }, [workspaceId, message, shopping.dataUpdatedAt]);

  useEffect(() => {
    if (online) {
      void flushNow();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [online]);

  useStreamResync(() => void flushNow());

  async function toggleBought(line: FoodShoppingLine, next: boolean) {
    const body = { week: shownWeek, bought: next, op_id: newOpId() };
    if (!online) {
      await enqueueFoodOp({
        opId: body.op_id,
        at: Date.now(),
        kind: "shopping.bought",
        label: `${line.name}: ${next ? "куплено" : "не куплено"}`,
        spaceId: workspaceId,
        week: shownWeek,
        productKey: line.product_key,
        body: { week: shownWeek, bought: next },
      });
      setMessage("Без сети: отметка уйдёт, когда появится связь.");
      setQueued(await countQueuedOps(workspaceId));
      return;
    }
    try {
      await bought.mutateAsync({ params: { path: { id: workspaceId, key: line.product_key } }, body });
      host.haptic("selection");
      if (storeMode && next) {
        const qty = shoppingLineQty(line);
        pushToast(`Куплено: ${line.name}${qty === "" ? "" : ` · ${qty}`}`, {
          action: { label: "Вернуть", onPress: () => void toggleBought(line, false) },
        });
      }
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось отметить: ${describeApiError(cause)}`);
    }
  }

  /** «Добавить всё для рецептов недели»: turns the recipe needs into explicit lines. */
  async function addWeekRecipes() {
    try {
      const result = await addRecipes.mutateAsync({
        params: { path: { id: workspaceId } },
        body: { week: shownWeek },
      });
      host.haptic("success");
      const added = result?.added ?? 0;
      pushToast(added > 0 ? `Добавлено в «Купить»: ${added}.` : "Всё нужное уже в списке.");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось добавить рецепты: ${describeApiError(cause)}`);
    }
  }

  /** Removes a row from the user-managed list: deletes its explicit parts and
   * a row edit, so nothing brings it back until the person adds it again. */
  async function deleteLine(line: FoodShoppingLine) {
    if (!(await host.showConfirm(`Убрать «${line.name}» из «Купить»?`))) {
      return;
    }
    try {
      for (const part of line.manual) {
        await removeManual.mutateAsync({ params: { path: { id: workspaceId, mid: part.id } } });
      }
      if (line.manual.length === 0) {
        await override.mutateAsync({
          params: { path: { id: workspaceId, key: line.product_key } },
          body: { week: shownWeek, hidden: true },
        });
      } else if (line.edited || line.hidden) {
        await override.mutateAsync({
          params: { path: { id: workspaceId, key: line.product_key } },
          body: { week: shownWeek, hidden: false },
        });
      }
      host.haptic("success");
      setEditing(null);
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось убрать: ${describeApiError(cause)}`);
    }
  }

  /** Sends the week as an interactive Telegram widget to the caller or the family. */
  async function shareWidget(audience: "self" | "family") {
    if (audience === "family" && !(await host.showConfirm("Отправить виджет всей семье?"))) {
      return;
    }
    try {
      const data = await shareWidgetMutation.mutateAsync({
        params: { path: { id: workspaceId } },
        body: { week: shownWeek, audience },
      });
      if (data.empty) {
        pushToast("Список пуст — отправлять нечего.");
        return;
      }
      if (data.unavailable) {
        const fallback = buildShoppingExport(shownWeek, shopping.data?.lines ?? [], aisleOrder);
        pushToast("Telegram сейчас не принимает HTML-виджеты. Отправьте список через «Поделиться списком».", {
          action: {
            label: "Скопировать",
            onPress: () => {
              void navigator.clipboard.writeText(fallback).then(
                () => pushToast("Список скопирован — вставьте его, где удобно."),
                () => pushToast("Не удалось скопировать."),
              );
            },
          },
        });
        return;
      }
      host.haptic("success");
      if (data.reached === 0) {
        const fallback = buildShoppingExport(shownWeek, shopping.data?.lines ?? [], aisleOrder);
        const failed = data.unreached.length > 0 ? `Виджет не доставлен: ${data.unreached.join(", ")}.` : "Никто не получил виджет.";
        pushToast(failed, {
          action: {
            label: "Скопировать",
            onPress: () => {
              void navigator.clipboard.writeText(fallback).then(
                () => pushToast("Список скопирован — вставьте его, где удобно."),
                () => pushToast("Не удалось скопировать."),
              );
            },
          },
        });
        return;
      }
      const unreached = data.unreached.length > 0 ? ` Не дошли до: ${data.unreached.join(", ")}.` : "";
      pushToast(`Виджет отправлен: ${data.reached}.${unreached}`);
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось отправить виджет: ${describeApiError(cause)}`);
    }
  }

  /** Sends the week list to every member of the space through the bot. */
  async function share() {
    if (!(await host.showConfirm("Отправить список всем участникам?"))) {
      return;
    }
    try {
      const { data, error } = await api.POST("/workspaces/{id}/food/shopping/share", {
        params: { path: { id: workspaceId } },
        body: { week: shownWeek },
      });
      if (error) {
        const code = (error as { code?: string }).code;
        if (code === "rate_limited") {
          pushToast("Список уже отправляли меньше минуты назад, подождите.");
        } else {
          await host.showAlert(`Не удалось отправить: ${describeApiError(error)}`);
        }
        return;
      }
      if (data.empty) {
        pushToast("Список пуст — отправлять нечего.");
        return;
      }
      host.haptic("success");
      if (data.reached === 0) {
        const fallback = buildShoppingExport(shownWeek, shopping.data?.lines ?? [], aisleOrder);
        const failed = data.unreached.length > 0 ? `Список не доставлен: ${data.unreached.join(", ")}.` : "Никто не получил список.";
        pushToast(failed, {
          action: {
            label: "Скопировать",
            onPress: () => {
              void navigator.clipboard.writeText(fallback).then(
                () => pushToast("Список скопирован — вставьте его, где удобно."),
                () => pushToast("Не удалось скопировать."),
              );
            },
          },
        });
        return;
      }
      const unreached = data.unreached.length > 0 ? ` Не дошли до: ${data.unreached.join(", ")}.` : "";
      pushToast(`Отправлено: ${data.reached}.${unreached}`);
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось отправить: ${describeApiError(cause)}`);
    }
  }

  const lines = useMemo(() => {
    const all = shopping.data?.lines ?? [];
    const visible = showHidden ? all : all.filter((line) => !line.hidden);
    return storeMode ? storeLines(visible) : visible;
  }, [shopping.data, showHidden, storeMode]);

  const groups = useMemo(() => groupShopping(lines, aisleOrder), [lines, aisleOrder]);
  const hiddenCount = useMemo(() => (shopping.data?.lines ?? []).filter((line) => line.hidden).length, [shopping.data]);

  return (
    <div className={`food-shop${storeMode ? " food-shop--store" : ""}`}>
      <AddShoppingForm workspaceId={workspaceId} week={shownWeek} online={online} />

      <div className="food-week__pager" role="group" aria-label="Листание недель покупок">
        <button type="button" className="cv-iconbtn" aria-label="Предыдущая неделя покупок" onClick={() => setWeek(addWeeksISO(shownWeek, -1))}>
          <span aria-hidden="true">←</span>
        </button>
        <p className="food-week__title" aria-live="polite">
          {weekRangeLabel(shownWeek)}
        </p>
        <button type="button" className="cv-iconbtn" aria-label="Следующая неделя покупок" onClick={() => setWeek(addWeeksISO(shownWeek, 1))}>
          <span aria-hidden="true">→</span>
        </button>
        <span className="food-week__tools">
          <Menu
            label="Действия списка"
            active={storeMode || showHidden}
            items={[
              ...(shownWeek !== currentMonday(timeZone)
                ? [
                    {
                      label: "Сегодня",
                      onSelect: () => setWeek(null),
                    },
                  ]
                : []),
              { label: "В магазине", checked: storeMode, onSelect: () => setStoreMode((value) => !value) },
              {
                label: `Показать скрытые${hiddenCount > 0 ? ` (${hiddenCount})` : ""}`,
                checked: showHidden,
                onSelect: () => setShowHidden((value) => !value),
              },
              { label: "Поделиться списком", onSelect: () => void share() },
              { label: "Отправить виджет себе", onSelect: () => void shareWidget("self") },
              { label: "Отправить виджет семье", onSelect: () => void shareWidget("family") },
            ]}
          />
        </span>
      </div>

      <div className="food-shop__recipes">
        <Button size="s" loading={addRecipes.isPending} onClick={() => void addWeekRecipes()}>
          Добавить всё для рецептов недели
        </Button>
      </div>

      {storeMode && <p className="page__state">В магазине: купленное скрыто, отделы в порядке вашего магазина, строки крупные.</p>}
      {!online && (
        <Notice>
          <span>{OFFLINE_MARKS_TEXT}</span>
        </Notice>
      )}
      {queued > 0 && (
        <Notice title={`В очереди: ${queued}`}>
          <span>{OFFLINE_QUEUE_TEXT}</span>
          <Button size="s" onClick={() => void flushNow()}>
            Проверить очередь
          </Button>
        </Notice>
      )}
      {message && (
        <Notice title="Покупки">
          <span>{message}</span>
          <Button size="s" variant="ghost" onClick={() => setMessage(null)}>
            Скрыть
          </Button>
        </Notice>
      )}

      {shopping.isPending && <Skeleton rows={4} />}
      {shopping.isError && (
        <Notice tone="error">
          <span>Не удалось загрузить «Купить»: {describeApiError(shopping.error)}</span>
          <Button size="s" onClick={() => void shopping.refetch()}>
            Повторить
          </Button>
        </Notice>
      )}
      {shopping.isSuccess && lines.length === 0 && (
        <EmptyState title="Покупать нечего">Всё нужное уже дома — или план недели пустой.</EmptyState>
      )}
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
                  week={shownWeek}
                  onBought={(row, next) => void toggleBought(row, next)}
                  onEdit={setEditing}
                />
              ))}
            </ul>
          </section>
        ))}

      {editing && (
        <EditShoppingSheet
          workspaceId={workspaceId}
          week={shownWeek}
          line={editing}
          onClose={() => setEditing(null)}
          onDelete={() => void deleteLine(editing)}
        />
      )}
    </div>
  );
}
