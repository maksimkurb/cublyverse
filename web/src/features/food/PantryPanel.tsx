import { useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";

import type { FoodIngredientRef, FoodPantryItem } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, EmptyState, Menu, Notice, SelectField, Sheet, Skeleton, TextField } from "../../ui/controls";
import { useFabAction } from "../../ui/fabs";
import { HeroButton } from "../../ui/HeroHeader";
import { FillCube, Kubi } from "../../ui/kubi/Kubi";
import { kubiReact } from "../../ui/kubi/motion";
import { pushToast } from "../../ui/toasts";
import { IconPlus } from "../../ui/icons";
import {
  useAddFoodShoppingManual,
  useAdjustFoodPantry,
  useAdjustFoodShoppingManual,
  useCreateFoodPantry,
  useDeleteFoodPantry,
  useFoodPantry,
  useFoodPrefs,
  useFoodShopping,
  useUpdateFoodPantry,
  newOpId,
  type FoodPantryAdjustBody,
  type FoodPantryCreateBody,
  type FoodPantryPatchBody,
} from "./data";
import { FoodChrome, FoodFrame } from "./chrome";
import { HAVE_FILL, pickPantryHero } from "./hero";
import { IngredientNameField, parseQtyInput, QtyChips, UnitField } from "./IngredientField";
import { ListSearchField } from "./ListSearchField";
import { SwipeToDeleteRow } from "./SwipeToDeleteRow";
import { useOnline, useStreamResync } from "./online";
import {
  expiryBadge,
  expiryLabel,
  groupPantry,
  isUnrecognisedPantry,
  LEVEL_NAMES,
  LOCATION_NAMES,
} from "./lists";
import { countQueuedOps, enqueueFoodOp, flushFoodQueue, isRowDeletedError, OFFLINE_MARKS_TEXT, OFFLINE_QUEUE_TEXT, type StoredFoodOp } from "./offline";
import { browserTimeZone, formatQtyTimes, zonedToday } from "./week";

type Level = "have" | "low" | "out";

interface PantryActions {
  mark: (item: FoodPantryItem, level: Level) => void;
  onEdit: (item: FoodPantryItem) => void;
  onDelete: (item: FoodPantryItem) => void;
}

/** One «Дома» row: name, quantity and a level chip that cycles on tap. */
function PantryRow({ item, today, actions }: { item: FoodPantryItem; today: string; actions: PantryActions }) {
  const badge = expiryBadge(item.expires_on, today);
  const unrecognised = isUnrecognisedPantry(item);
  const status = [unrecognised ? "не распознано" : null, badge ? badge.text : null]
    .filter((part) => part !== null)
    .join(" · ");
  const expiry = item.expires_on ? expiryLabel(item.expires_on) : "";

  function cycleLevel() {
    const order: Level[] = ["have", "low", "out"];
    const next = order[(order.indexOf(item.level as Level) + 1) % order.length] ?? "have";
    actions.mark(item, next);
  }

  return (
    <SwipeToDeleteRow
      deleteLabel={`Убрать «${item.name}» из «Дома»`}
      onDelete={() => actions.onDelete(item)}
    >
      <div className="card food-pantry__row">
        <div className="food-pantry__main">
          <button
            type="button"
            className="food-pantry__level"
            data-level={item.level}
            aria-label={`Отметка: ${LEVEL_NAMES[item.level] ?? item.level}. Нажать, чтобы сменить`}
            onClick={cycleLevel}
          >
            <FillCube fill={HAVE_FILL[item.level === "out" ? "none" : item.level]} size={28} />
          </button>
          <button type="button" className="food-pantry__text" aria-label={`Изменить: ${item.name}`} onClick={() => actions.onEdit(item)}>
            <span className="food-pantry__info">
              <span className="food-pantry__name">{item.name}</span>
              <span className="food-pantry__sub">
                {item.level !== "have" && <span className="food-pantry__levelname">{LEVEL_NAMES[item.level] ?? item.level}</span>}
                {item.level !== "have" && status !== "" && " · "}
                {status}
                {expiry !== "" && (
                  <>
                    {(item.level !== "have" || status !== "") && " · "}
                    <span className={`food-pantry__expiry${badge ? ` food-pantry__expiry--${badge.kind}` : ""}`}>{expiry}</span>
                  </>
                )}
              </span>
            </span>
            {item.level !== "out" && (
              <span className="food-pantry__qty">{formatQtyTimes(item.qty, item.unit)}</span>
            )}
          </button>
        </div>
      </div>
    </SwipeToDeleteRow>
  );
}

/** Edit sheet of a pantry row: quantity, place, expiry. */
function EditPantrySheet({
  workspaceId,
  item,
  online,
  onClose,
  onQueued,
}: {
  workspaceId: string;
  item: FoodPantryItem;
  online: boolean;
  onClose: () => void;
  onQueued: (message: string) => void;
}) {
  const host = useHost();
  const update = useUpdateFoodPantry();
  const remove = useDeleteFoodPantry();
  const [qty, setQty] = useState(item.qty === null ? "" : String(item.qty));
  const [unit, setUnit] = useState(item.unit ?? "");
  const [location, setLocation] = useState<string>(item.location);
  const [expires, setExpires] = useState(item.expires_on ?? "");

  async function erase() {
    if (!(await host.showConfirm(`Убрать «${item.name}» из «Дома»?`))) {
      return;
    }
    if (!online) {
      await enqueueFoodOp({
        opId: newOpId(),
        at: Date.now(),
        kind: "pantry.delete",
        label: `${item.name}: убрать`,
        spaceId: workspaceId,
        targetId: item.id,
      });
      onQueued("Без сети: удаление уйдёт, когда появится связь.");
      onClose();
      return;
    }
    try {
      await remove.mutateAsync({ params: { path: { id: workspaceId, pid: item.id } } });
      host.haptic("success");
      onClose();
    } catch (cause) {
      host.haptic("error");
      if (isRowDeletedError(cause)) {
        onQueued("Строка удалена.");
        onClose();
        return;
      }
      await host.showAlert(`Не удалось убрать: ${describeApiError(cause)}`);
    }
  }

  async function save() {
    const trimmedQty = qty.trim();
    const parsed = trimmedQty === "" ? null : Number(trimmedQty.replace(",", "."));
    if (trimmedQty !== "" && !(parsed !== null && Number.isFinite(parsed) && parsed >= 0)) {
      await host.showAlert("Количество — число от 0.");
      return;
    }
    if (!online) {
      await enqueueFoodOp({
        opId: newOpId(),
        at: Date.now(),
        kind: "pantry.patch",
        label: `${item.name}: правка`,
        spaceId: workspaceId,
        targetId: item.id,
        body: {
          ...(parsed === null ? {} : { qty: parsed }),
          ...(unit.trim() === "" ? {} : { unit: unit.trim() }),
          location,
          ...(expires === "" ? {} : { expires_on: expires }),
          clear: [...(parsed === null ? ["qty"] : []), ...(expires === "" ? ["expires_on"] : [])],
        },
      });
      onQueued("Без сети: правка уйдёт, когда появится связь.");
      onClose();
      return;
    }
    try {
      await update.mutateAsync({
        params: { path: { id: workspaceId, pid: item.id } },
        body: {
          op_id: newOpId(),
          ...(parsed === null ? { clear: ["qty"] } : { qty: parsed }),
          ...(unit.trim() === "" ? {} : { unit: unit.trim() }),
          location: location as "fridge" | "freezer" | "pantry",
          ...(expires === "" ? { clear: ["expires_on"] } : { expires_on: expires }),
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
    <Sheet title={`Изменить: ${item.name}`} onClose={onClose}>
      <TextField label="Количество" inputMode="decimal" value={qty} placeholder="Без количества — пусто" onChange={(event) => setQty(event.target.value)} />
      <UnitField label="Единица" value={unit} onChange={setUnit} />
      <SelectField label="Место" value={location} onChange={(event) => setLocation(event.target.value)}>
        {(Object.keys(LOCATION_NAMES) as Array<keyof typeof LOCATION_NAMES>).map((code) => (
          <option key={code} value={code}>
            {LOCATION_NAMES[code]}
          </option>
        ))}
      </SelectField>
      <TextField label="Срок годности" type="date" value={expires} onChange={(event) => setExpires(event.target.value)} />
      <div className="food-dialog__actions">
        <Button variant="primary" loading={update.isPending} onClick={() => void save()}>
          Сохранить
        </Button>
        <Button variant="danger" loading={remove.isPending} onClick={() => void erase()}>
          Убрать из «Дома»
        </Button>
      </div>
    </Sheet>
  );
}

/** Add form: name with suggestions, quick chips, amount and unit. */
function AddPantryForm({
  workspaceId,
  online,
  onQueued,
  focusSignal = 0,
  search,
  menu,
}: {
  workspaceId: string;
  online: boolean;
  onQueued: (message: string) => void;
  focusSignal?: number;
  /** Search box that shares the add row (the unfocused one shrinks to an icon). */
  search?: ReactNode;
  /** List actions at the end of the add row. */
  menu?: ReactNode;
}) {
  const host = useHost();
  const create = useCreateFoodPantry();
  const [name, setName] = useState("");
  const [qty, setQty] = useState("");
  const [unit, setUnit] = useState("");
  const [ingredientId, setIngredientId] = useState<string | null>(null);
  const [picked, setPicked] = useState<FoodIngredientRef | null>(null);
  const [pending, setPending] = useState<FoodPantryItem[]>([]);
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

  function reset() {
    setName("");
    setQty("");
    setUnit("");
    setIngredientId(null);
    setPicked(null);
  }

  async function add() {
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
    const id = newOpId();
    const createBody = {
      id,
      name: trimmed,
      ...(parsed === undefined ? {} : { qty: parsed }),
      ...(unit === "" ? {} : { unit }),
      ...(ingredientId ? { ingredient_id: ingredientId } : {}),
    };
    if (!online) {
      await enqueueFoodOp({
        opId: id,
        at: Date.now(),
        kind: "pantry.create",
        label: trimmed,
        spaceId: workspaceId,
        body: createBody,
      });
      // The row added offline shows as entered with the client-generated id.
      setPending((current) => [
        ...current,
        {
          id,
          ingredient_id: ingredientId,
          ingredient_name: picked?.name ?? null,
          name: trimmed,
          qty: parsed ?? null,
          unit: unit === "" ? null : unit,
          level: "have",
          location: "pantry",
          expires_on: null,
          expiring_soon: false,
          expired: false,
          purchase_id: null,
          updated_at: new Date().toISOString(),
        } as FoodPantryItem,
      ]);
      reset();
      onQueued("Без сети: строка показана как введена и уйдёт, когда появится связь.");
      return;
    }
    try {
      await create.mutateAsync({ params: { path: { id: workspaceId } }, body: createBody });
      reset();
      host.haptic("success");
      kubiReact("drop");
    } catch (cause) {
      host.haptic("error");
      kubiReact("shake");
      await host.showAlert(`Не удалось добавить: ${describeApiError(cause)}`);
    }
  }

  return (
    <section aria-label="Добавить в «Дома»" ref={rootRef}>
      <form
        className="food-pantry__add"
        onSubmit={(event) => {
          event.preventDefault();
          void add();
        }}
      >
        <div className={`food-addrow${search ? " food-addrow--find" : ""}`}>
          <IngredientNameField
            workspaceId={workspaceId}
            hideLabel
            label="Что дома"
            placeholder="Добавить…"
            name={name}
            onName={changeName}
            onPick={pick}
          />
          {search}
          {menu}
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
            <p className="page__state">Место подберём по отделу продукта (у нераспознанного — шкаф), его можно сменить.</p>
            <Button variant="primary" type="submit" loading={create.isPending}>
              Добавить в «Дома»
            </Button>
          </>
        )}
      </form>
      {pending.length > 0 && (
        <ul className="card-list" aria-label="Ожидают отправки">
          {pending.map((item) => (
            <li key={item.id} className="card food-pantry__row">
              <div className="food-pantry__head">
                <span className="food-pantry__name">{item.name}</span>
                <span className="pill">ожидает отправки</span>
              </div>
              <p className="food-pantry__meta">
                Есть · {formatQtyTimes(item.qty, item.unit)}
              </p>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

/**
 * «Дома»: rows by place (fridge, freezer, pantry), marks, quantities, expiry
 * with «скоро испортится» and «просрочено», and the offline queue.
 */
export function PantryPanel({ workspaceId }: { workspaceId: string }) {
  const host = useHost();
  const online = useOnline();
  const prefs = useFoodPrefs(workspaceId);
  const pantry = useFoodPantry(workspaceId);
  const adjust = useAdjustFoodPantry();
  const update = useUpdateFoodPantry();
  const remove = useDeleteFoodPantry();
  const create = useCreateFoodPantry();
  const shopping = useFoodShopping(workspaceId);
  const addShopping = useAddFoodShoppingManual();
  const adjustShopping = useAdjustFoodShoppingManual();
  const timeZone = prefs.data?.timezone ?? browserTimeZone();
  const today = zonedToday(timeZone);
  const [editing, setEditing] = useState<FoodPantryItem | null>(null);
  const [addFocus, setAddFocus] = useState(0);
  const [query, setQuery] = useState("");
  const [conflicts, setConflicts] = useState<FoodPantryItem[] | null>(null);
  const [conflictBusy, setConflictBusy] = useState<string | null>(null);

  useFabAction("Добавить продукт", () => setAddFocus((count) => count + 1));

  async function runStored(op: StoredFoodOp): Promise<unknown> {
    if (op.kind === "pantry.adjust") {
      return adjust.mutateAsync({
        params: { path: { id: op.spaceId, pid: op.targetId ?? "" } },
        body: { op_id: op.opId, delta: op.delta ?? 0 } as FoodPantryAdjustBody,
      });
    }
    if (op.kind === "pantry.patch") {
      return update.mutateAsync({
        params: { path: { id: op.spaceId, pid: op.targetId ?? "" } },
        body: { ...((op.body ?? {}) as Omit<FoodPantryPatchBody, "op_id">), op_id: op.opId },
      });
    }
    if (op.kind === "pantry.delete") {
      return remove.mutateAsync({ params: { path: { id: op.spaceId, pid: op.targetId ?? "" } } });
    }
    if (op.kind === "pantry.create") {
      return create.mutateAsync({
        params: { path: { id: op.spaceId } },
        body: { ...((op.body ?? {}) as FoodPantryCreateBody) },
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
    // Queue status is rechecked when the pantry data changes.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [workspaceId, pantry.dataUpdatedAt]);

  useStreamResync(() => void flushNow());

  const items = useMemo(() => pantry.data?.items ?? [], [pantry.data]);
  const normalizedQuery = query.trim().toLowerCase().replace(/ё/g, "е");
  const filteredItems =
    normalizedQuery === ""
      ? items
      : items.filter((item) => item.name.toLowerCase().replace(/ё/g, "е").includes(normalizedQuery));

  async function removeItem(item: FoodPantryItem) {
    if (!online) {
      await enqueueFoodOp({
        opId: newOpId(),
        at: Date.now(),
        kind: "pantry.delete",
        label: `${item.name}: убрать`,
        spaceId: workspaceId,
        targetId: item.id,
      });
      pushToast("Без сети: удаление уйдёт, когда появится связь.");
      host.haptic("success");
      return;
    }
    try {
      await remove.mutateAsync({ params: { path: { id: workspaceId, pid: item.id } } });
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      if (isRowDeletedError(cause)) {
        pushToast("Строка удалена.");
        return;
      }
      await host.showAlert(`Не удалось убрать: ${describeApiError(cause)}`);
    }
  }

  async function mark(item: FoodPantryItem, level: Level) {
    if (!online) {
      await enqueueFoodOp({
        opId: newOpId(),
        at: Date.now(),
        kind: "pantry.patch",
        label: `${item.name}: ${LEVEL_NAMES[level] ?? level}`,
        spaceId: workspaceId,
        targetId: item.id,
        body: { level },
      });
      pushToast("Без сети: отметка уйдёт, когда появится связь.");
      return;
    }
    try {
      await update.mutateAsync({
        params: { path: { id: workspaceId, pid: item.id } },
        body: { level, op_id: newOpId() },
      });
      host.haptic("selection");
    } catch (cause) {
      host.haptic("error");
      if (isRowDeletedError(cause)) {
        pushToast("Строка удалена.");
        return;
      }
      await host.showAlert(`Не удалось отметить: ${describeApiError(cause)}`);
    }
  }

  function normalizeProductName(name: string): string {
    return (name ?? "")
      .toLowerCase()
      .replace(/ё/g, "е")
      .trim()
      .replace(/\s+/g, " ");
  }

  function productKey(item: FoodPantryItem): string {
    if (item.ingredient_id) {
      return `ing:${item.ingredient_id}`;
    }
    return `name:${normalizeProductName(item.name)}`;
  }

  /** A shopping row may be keyed by ingredient id while the pantry row was
   * saved by name (or vice versa), so match by key or normalized name. */
  function findShoppingLine(item: FoodPantryItem) {
    const key = productKey(item);
    const name = normalizeProductName(item.name);
    return (shopping.data?.lines ?? []).find(
      (line) => line.product_key === key || normalizeProductName(line.name) === name,
    );
  }

  function shoppingItem(item: FoodPantryItem) {
    const qtyValue = item.qty !== null && item.qty !== undefined && item.qty > 0 ? item.qty : undefined;
    return {
      id: newOpId(),
      name: item.name,
      ...(item.ingredient_id ? { ingredient_id: item.ingredient_id } : {}),
      ...(qtyValue !== undefined ? { qty: qtyValue } : {}),
      ...(item.unit ? { unit: item.unit } : {}),
      origin: "manual",
    };
  }

  async function addShoppingItems(items: FoodPantryItem[]): Promise<number> {
    if (items.length === 0) {
      return 0;
    }
    try {
      await addShopping.mutateAsync({
        params: { path: { id: workspaceId } },
        body: { items: items.map(shoppingItem) },
      });
      host.haptic("success");
      return items.length;
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось добавить в «Купить»: ${describeApiError(cause)}`);
      return 0;
    }
  }

  async function addLevelToShopping(level: Level) {
    const targets = items.filter((entry) => entry.level === level);
    if (targets.length === 0) {
      pushToast(level === "low" ? "Нет продуктов с отметкой «Мало»." : "Нет продуктов с отметкой «Нет».");
      return;
    }
    const fresh = targets.filter((entry) => !findShoppingLine(entry));
    const clashing = targets.filter((entry) => Boolean(findShoppingLine(entry)));
    const added = await addShoppingItems(fresh);
    if (added > 0) {
      pushToast(`Добавлено в «Купить»: ${added}.`);
    }
    if (clashing.length > 0) {
      setConflicts(clashing);
    }
  }

  async function applyConflict(item: FoodPantryItem, mode: "merge" | "add"): Promise<{ added: number; adjusted: boolean }> {
    const existing = findShoppingLine(item);
    const compatible =
      mode === "merge" && item.qty !== null && item.qty !== undefined && item.qty > 0
        ? existing?.manual.find((part) => (part.unit ?? "") === (item.unit ?? ""))
        : undefined;
    if (compatible) {
      try {
        await adjustShopping.mutateAsync({
          params: { path: { id: workspaceId, mid: compatible.id } },
          body: { op_id: newOpId(), delta: item.qty as number },
        });
        host.haptic("success");
        return { added: 0, adjusted: true };
      } catch (cause) {
        host.haptic("error");
        await host.showAlert(`Не удалось объединить: ${describeApiError(cause)}`);
        return { added: 0, adjusted: false };
      }
    }
    const added = await addShoppingItems([item]);
    return { added, adjusted: false };
  }

  async function resolveConflict(item: FoodPantryItem, mode: "merge" | "add") {
    if (conflictBusy !== null) {
      return;
    }
    setConflictBusy(item.id);
    const result = await applyConflict(item, mode);
    if (result.added > 0) {
      pushToast(`Добавлено в «Купить»: ${result.added}.`);
    }
    advanceConflict(item);
    setConflictBusy(null);
  }

  async function resolveAllConflicts(mode: "merge" | "add") {
    if (!conflicts || conflicts.length === 0 || conflictBusy !== null) {
      return;
    }
    setConflictBusy("all");
    if (mode === "add") {
      const added = await addShoppingItems(conflicts);
      if (added > 0) {
        pushToast(`Добавлено в «Купить»: ${added}.`);
      }
    } else {
      let added = 0;
      let adjusted = 0;
      for (const item of conflicts) {
        const result = await applyConflict(item, "merge");
        added += result.added;
        adjusted += result.adjusted ? 1 : 0;
      }
      if (added > 0) {
        pushToast(`Добавлено в «Купить»: ${added}.`);
      } else if (adjusted > 0) {
        pushToast(`Объединено в «Купить»: ${adjusted}.`);
      }
    }
    setConflicts(null);
    setConflictBusy(null);
  }

  function advanceConflict(item: FoodPantryItem) {
    setConflicts((current) => {
      if (!current) {
        return null;
      }
      const rest = current.filter((entry) => entry.id !== item.id);
      return rest.length > 0 ? rest : null;
    });
  }

  const inShell = useContext(FoodChrome).tabs !== null;

  const body = (
    <div className="food-pantry">
      <AddPantryForm
        workspaceId={workspaceId}
        online={online}
        onQueued={(text) => pushToast(text)}
        focusSignal={addFocus}
        search={
          items.length > 0 ? (
            <ListSearchField label="Поиск в «Дома»" placeholder="Поиск в «Дома»…" value={query} onChange={setQuery} />
          ) : undefined
        }
        menu={
          items.length > 0 ? (
            <Menu
              label="Действия «Дома»"
              items={[
                {
                  label: "В «Купить»: чего мало",
                  icon: <IconPlus size={16} />,
                  onSelect: () => void addLevelToShopping("low"),
                },
                {
                  label: "В «Купить»: чего нет",
                  icon: <IconPlus size={16} />,
                  onSelect: () => void addLevelToShopping("out"),
                },
              ]}
            />
          ) : undefined
        }
      />
      {pantry.isPending && <Skeleton rows={4} />}
      {pantry.isError && (
        <Notice tone="error">
          <span>Не удалось загрузить «Дома»: {describeApiError(pantry.error)}</span>
          <Button size="s" onClick={() => void pantry.refetch()}>
            Повторить
          </Button>
        </Notice>
      )}
      {pantry.isSuccess && items.length === 0 && <EmptyState title="Дома пусто">Добавьте первое — достаточно названия.</EmptyState>}
      {pantry.isSuccess && items.length > 0 && filteredItems.length === 0 && (
        <p className="page__state">Ничего не найдено.</p>
      )}
      {pantry.isSuccess &&
        filteredItems.length > 0 &&
        groupPantry(filteredItems).map((group) => (
          <section key={group.location} aria-label={group.title}>
            <h2 className="page__subtitle" data-count={group.items.length}>
              {group.title}
            </h2>
            <ul className="card-list" aria-label={`Дома: ${group.title}`}>
              {group.items.map((item) => (
                <PantryRow key={item.id} item={item} today={today} actions={{ mark, onEdit: setEditing, onDelete: (entry) => void removeItem(entry) }} />
              ))}
            </ul>
          </section>
        ))}
      {editing && (
        <EditPantrySheet workspaceId={workspaceId} item={editing} online={online} onClose={() => setEditing(null)} onQueued={(text) => pushToast(text)} />
      )}
      {conflicts && conflicts.length > 0 && (
        <Sheet
          title="Уже в «Купить»"
          onClose={() => {
            if (conflictBusy === null) {
              setConflicts(null);
            }
          }}
        >
          {conflicts.length === 1 ? (
            <p className="page__state">
              «{conflicts[0]?.name}» уже есть в списке. Объединить с ним или добавить сверху, увеличив количество?
            </p>
          ) : (
            <>
              <p className="page__state">
                Эти продукты уже есть в списке. Выберите действие для каждого или примените его ко всем.
              </p>
              <ul className="food-pantry__conflicts" aria-label="Уже в «Купить»">
                {conflicts.map((item) => (
                  <li key={item.id} className="food-pantry__conflict">
                    <span className="food-pantry__conflict-name">{item.name}</span>
                    <span className="food-pantry__conflict-actions">
                      <Button
                        size="s"
                        aria-label={`Объединить: ${item.name}`}
                        disabled={conflictBusy !== null}
                        onClick={() => void resolveConflict(item, "merge")}
                      >
                        Объединить
                      </Button>
                      <Button
                        size="s"
                        aria-label={`Добавить сверху: ${item.name}`}
                        disabled={conflictBusy !== null}
                        onClick={() => void resolveConflict(item, "add")}
                      >
                        Добавить сверху
                      </Button>
                    </span>
                  </li>
                ))}
              </ul>
            </>
          )}
          <div className="food-dialog__actions">
            <Button
              variant="primary"
              loading={conflictBusy === "all"}
              disabled={conflictBusy !== null}
              onClick={() => void resolveAllConflicts("merge")}
            >
              {conflicts.length > 1 ? "Объединить всё" : "Объединить"}
            </Button>
            <Button
              loading={conflictBusy === "all"}
              disabled={conflictBusy !== null}
              onClick={() => void resolveAllConflicts("add")}
            >
              {conflicts.length > 1 ? "Добавить всё" : "Добавить сверху"}
            </Button>
            {conflicts.length === 1 && (
              <Button variant="ghost" disabled={conflictBusy !== null} onClick={() => setConflicts(null)}>
                Пропустить
              </Button>
            )}
          </div>
        </Sheet>
      )}
    </div>
  );

  if (!inShell) {
    return body;
  }
  const hero = pantry.isSuccess ? pickPantryHero(items) : null;
  const main = hero?.item ?? null;

  async function discard(item: FoodPantryItem) {
    if (await host.showConfirm(`Убрать «${item.name}» из «Дома»?`)) {
      await removeItem(item);
    }
  }

  return (
    <FoodFrame
      shortTitle={hero?.title}
      heroTitle={hero?.title}
      heroText={hero?.text}
      visual={<Kubi app="food" mood={hero?.mood ?? "calm"} fill={hero?.fill ?? 0.5} label={hero?.kubiLabel} />}
      actions={
        main ? (
          <>
            <HeroButton ariaLabel={`Сменить срок: ${main.name}`} onClick={() => setEditing(main)}>
              Сменить срок
            </HeroButton>
            <HeroButton variant="white" ariaLabel={`Выбросить: ${main.name}`} onClick={() => void discard(main)}>
              Выбросить
            </HeroButton>
          </>
        ) : undefined
      }
    >
      {body}
    </FoodFrame>
  );
}
