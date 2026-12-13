import { useEffect, useMemo, useState } from "react";

import type { FoodIngredientRef, FoodShoppingLine, FoodShoppingManualCreate } from "../../api/client";
import { api } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, Checkbox, EmptyState, Notice, Sheet, TextField } from "../../ui/controls";
import { pushToast } from "../../ui/toasts";
import { IngredientNameField, parseQtyInput, QtyChips, UnitField } from "./IngredientField";
import {
  newOpId,
  useAddFoodShoppingManual,
  useAdjustFoodShoppingManual,
  useDeleteFoodShoppingManual,
  useFoodPrefs,
  useFoodShopping,
  useSetFoodShoppingBought,
  useSetFoodShoppingOverride,
  type FoodShoppingBatchBody,
  type FoodShoppingBoughtBody,
} from "./data";
import { buildShoppingExport, groupShopping, shoppingLineQty, storeLines } from "./lists";
import { enqueueFoodOp, flushFoodQueue, isRowDeletedError, listFoodOps, type StoredFoodOp } from "./offline";
import { useOnline } from "./PantryPanel";
import { useFoodStream } from "./stream";
import { VoiceMic } from "./VoiceSheet";
import { addWeeksISO, browserTimeZone, currentMonday, formatNeed, weekRangeLabel, zonedToday } from "./week";

/** One computed row: bought mark, sources, hand-added parts, edits. */
function ShoppingRow({
  line,
  storeMode,
  workspaceId,
  week,
  online,
  onBought,
  onHidden,
  onEdit,
}: {
  line: FoodShoppingLine;
  storeMode: boolean;
  workspaceId: string;
  week: string;
  online: boolean;
  onBought: (line: FoodShoppingLine, bought: boolean) => void;
  onHidden: (line: FoodShoppingLine, hidden: boolean) => void;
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

  return (
    <li className={`card food-shop__row${storeMode ? " food-shop__row--store" : ""}${line.bought ? " food-shop__row--bought" : ""}`}>
      <label className="food-shop__main">
        <Checkbox
          checked={line.bought}
          onCheckedChange={(checked) => onBought(line, checked)}
          aria-label={line.bought ? `Снять отметку: ${line.name}` : `Куплено: ${line.name}`}
        />
        <span className="food-shop__text">
          <span className="food-shop__name">{line.name}</span>
          <span className="food-shop__meta">
            {qty === "" ? "по вкусу" : qty}
            {line.edited ? " · исправлено" : ""}
            {line.hidden ? " · скрыто" : ""}
          </span>
          {line.sources.length > 0 && (
            <span className="food-shop__sources">Для: {line.sources.map((source) => source.title).join(", ")}</span>
          )}
          {line.manual.length > 0 && (
            <span className="food-shop__manual">
              {line.manual.map((part) => (
                <span key={part.id} className="food-shop__part">
                  {part.name}
                  {part.qty !== null && part.qty !== undefined ? ` · ${formatNeed(part.qty, part.unit)}` : ""}
                  {part.added_by_name ? ` · ${part.added_by_name}` : ""}
                  <Button
                    size="s"
                    variant="ghost"
                    aria-label={`Убрать вручную добавленное: ${part.name}`}
                    onClick={(event) => {
                      event.preventDefault();
                      void eraseManual(part.id, part.name);
                    }}
                  >
                    Убрать
                  </Button>
                  <Button
                    size="s"
                    variant="ghost"
                    aria-label={`Меньше: ${part.name}`}
                    onClick={(event) => {
                      event.preventDefault();
                      void stepManual(part.id, -1);
                    }}
                  >
                    −1
                  </Button>
                  <Button
                    size="s"
                    variant="ghost"
                    aria-label={`Больше: ${part.name}`}
                    onClick={(event) => {
                      event.preventDefault();
                      void stepManual(part.id, 1);
                    }}
                  >
                    +1
                  </Button>
                </span>
              ))}
            </span>
          )}
        </span>
      </label>
      <div className="food-shop__actions">
        <Button size="s" variant="ghost" onClick={() => onEdit(line)}>
          Исправить
        </Button>
        {line.hidden ? (
          <Button size="s" variant="ghost" onClick={() => onHidden(line, false)}>
            Вернуть
          </Button>
        ) : (
          <Button size="s" variant="ghost" aria-label={`Скрыть ${line.name}`} onClick={() => onHidden(line, true)}>
            Скрыть
          </Button>
        )}
      </div>
      {!online && <span className="pill">без сети</span>}
      <span className="food-shop__week" hidden>
        {week}
      </span>
    </li>
  );
}

/** Edit sheet of a computed row: replacement quantity or hide. */
function EditShoppingSheet({
  workspaceId,
  week,
  line,
  onClose,
}: {
  workspaceId: string;
  week: string;
  line: FoodShoppingLine;
  onClose: () => void;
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
          Сохранить
        </Button>
        <Button variant="ghost" onClick={() => void save(true)}>
          Скрыть строку
        </Button>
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
      <div className="food-shop__add">
        <IngredientNameField
          workspaceId={workspaceId}
          label="Что купить"
          placeholder="Например: хлеб"
          name={name}
          onName={changeName}
          onPick={pick}
        />
        {picked && picked.suggestions.length > 0 && (
          <QtyChips
            suggestions={picked.suggestions}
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
        <Button variant="primary" loading={add.isPending} onClick={() => void submit()}>
          Добавить в «Купить»
        </Button>
      </div>
    </section>
  );
}

/**
 * «Купить»: computed rows by aisle in the space order, the «В магазине» mode
 * (bought hidden, large rows), marks, quantities, hide/restore and the share
 * text. Offline marks wait in the queue and apply after reconnect in order.
 */
export function ShoppingPanel({ workspaceId }: { workspaceId: string }) {
  const host = useHost();
  const online = useOnline();
  const prefs = useFoodPrefs(workspaceId);
  const timeZone = prefs.data?.timezone ?? browserTimeZone();
  const [week, setWeek] = useState<string | null>(null);
  const shownWeek = week ?? currentMonday(timeZone);
  const shopping = useFoodShopping(workspaceId, shownWeek);
  useFoodStream(workspaceId, shownWeek);
  const bought = useSetFoodShoppingBought();
  const override = useSetFoodShoppingOverride();
  const addManual = useAddFoodShoppingManual();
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
      const ops = await listFoodOps();
      setQueued(ops.filter((op) => op.spaceId === workspaceId).length);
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
    void listFoodOps().then((ops) => setQueued(ops.filter((op) => op.spaceId === workspaceId).length));
  }, [workspaceId, message, shopping.dataUpdatedAt]);

  useEffect(() => {
    if (online) {
      void flushNow();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [online]);

  useEffect(() => {
    // A fresh snapshot just replaced the cache: queued ops are newer than
    // it, so send them now; the flush refetches and the screen converges.
    const resync = () => {
      void flushNow();
    };
    window.addEventListener("food:stream-resync", resync);
    return () => window.removeEventListener("food:stream-resync", resync);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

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
      const ops = await listFoodOps();
      setQueued(ops.filter((op) => op.spaceId === workspaceId).length);
      return;
    }
    try {
      await bought.mutateAsync({ params: { path: { id: workspaceId, key: line.product_key } }, body });
      host.haptic("selection");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось отметить: ${describeApiError(cause)}`);
    }
  }

  async function toggleHidden(line: FoodShoppingLine, hidden: boolean) {
    try {
      await override.mutateAsync({
        params: { path: { id: workspaceId, key: line.product_key } },
        body: hidden ? { week: shownWeek, hidden: true } : { week: shownWeek, hidden: false },
      });
      host.haptic("selection");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось ${hidden ? "скрыть" : "вернуть"}: ${describeApiError(cause)}`);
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
        pushToast("Никто не получил список: нет привязанных мессенджеров.", {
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
        {shownWeek !== currentMonday(timeZone) && (
          <Button size="s" onClick={() => setWeek(null)}>
            Сегодня
          </Button>
        )}
      </div>

      <div className="food-shop__modes" role="group" aria-label="Режим списка">
        <label className="food-check">
          <Checkbox checked={storeMode} onCheckedChange={(checked) => setStoreMode(checked)} aria-label="В магазине" />
          <span>В магазине</span>
        </label>
        <label className="food-check">
          <Checkbox checked={showHidden} onCheckedChange={(checked) => setShowHidden(checked)} aria-label="Показать скрытые строки" />
          <span>Показать скрытые{hiddenCount > 0 ? ` (${hiddenCount})` : ""}</span>
        </label>
        <VoiceMic workspaceId={workspaceId} screen="shop" week={shownWeek} />
      </div>
      {storeMode && <p className="page__state">В магазине: купленное скрыто, отделы в порядке вашего магазина, строки крупные.</p>}
      {!online && <p className="page__state">Без сети: отметки сохраняются и отправятся, когда появится связь.</p>}
      {queued > 0 && (
        <Notice title={`В очереди: ${queued}`}>
          <span>Отметки уйдут по порядку, старше 7 дней — с сообщением.</span>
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

      {shopping.isPending && (
        <p className="page__state" role="status">
          Загрузка…
        </p>
      )}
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
            <h2 className="page__subtitle">{group.title}</h2>
            <ul className="card-list" aria-label={`Купить: ${group.title}`}>
              {group.lines.map((line) => (
                <ShoppingRow
                  key={line.product_key}
                  line={line}
                  storeMode={storeMode}
                  workspaceId={workspaceId}
                  week={shownWeek}
                  online={online}
                  onBought={(row, next) => void toggleBought(row, next)}
                  onHidden={(row, next) => void toggleHidden(row, next)}
                  onEdit={setEditing}
                />
              ))}
            </ul>
          </section>
        ))}

      <div className="food-shop__share">
        <Button size="s" onClick={() => void share()}>
          Поделиться списком
        </Button>
      </div>

      <AddShoppingForm workspaceId={workspaceId} week={shownWeek} online={online} />
      {editing && <EditShoppingSheet workspaceId={workspaceId} week={shownWeek} line={editing} onClose={() => setEditing(null)} />}
      <p className="page__state">
        Неделя: {shownWeek}, сегодня: {zonedToday(timeZone)}. Формат чисел — русский.
      </p>
    </div>
  );
}
