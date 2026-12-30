import { Fragment, useContext, useEffect, useMemo, useState, type ReactNode } from "react";

import type { FoodPantryItem, FoodShoppingManualCreate } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Badge, Button, Chips, EmptyState, Menu, Notice, SearchField, SelectField, Sheet, Skeleton, Stepper, TextField } from "../../ui/controls";
import { HeroButton } from "../../ui/HeroHeader";
import { FillRing, Kubi } from "../../ui/kubi/Kubi";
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
import { ProductComposer } from "./ProductComposer";
import { SwipeToDeleteRow } from "./SwipeToDeleteRow";
import { useOnline, useStreamResync } from "./online";
import {
  expiryBadge,
  expiryLabel,
  groupPantry,
  isUnrecognisedPantry,
  LEVEL_NAMES,
  LOCATION_NAMES,
  unitChoices,
} from "./lists";
import { lookupUnit } from "./units";
import { countQueuedOps, enqueueFoodOp, flushFoodQueue, isRowDeletedError, OFFLINE_MARKS_TEXT, OFFLINE_QUEUE_TEXT, type StoredFoodOp } from "./offline";
import { browserTimeZone, formatAmount, zonedToday } from "./week";
import "../../ui/rows.css";

type Level = "have" | "low" | "out";

interface PantryActions {
  mark: (item: FoodPantryItem, level: Level) => void;
  onEdit: (item: FoodPantryItem) => void;
  onDelete: (item: FoodPantryItem) => void;
}

/** One «Дома» row: the ring cycles the level, a tap on the rest opens the edit sheet. */
function PantryRow({ item, today, actions }: { item: FoodPantryItem; today: string; actions: PantryActions }) {
  const badge = expiryBadge(item.expires_on, today);
  const state = badge && <Badge tone={badge.kind === "expired" ? "danger" : "warn"}>{badge.text}</Badge>;
  const parts: ReactNode[] = [];
  if (item.level !== "have") {
    parts.push(<span className="food-pantry__levelname">{LEVEL_NAMES[item.level] ?? item.level}</span>);
  }
  if (isUnrecognisedPantry(item)) {
    parts.push("не распознано");
  }
  if (item.expires_on) {
    parts.push(<span>{expiryLabel(item.expires_on)}</span>);
  }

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
      <div className="kb-row food-pantry__row">
        <span className="kb-row__lead kb-row__lead--ring">
          <button
            type="button"
            className="food-pantry__level"
            data-level={item.level}
            aria-label={`Отметка: ${LEVEL_NAMES[item.level] ?? item.level}. Нажать, чтобы сменить`}
            onClick={cycleLevel}
          >
            <FillRing fill={HAVE_FILL[item.level === "out" ? "none" : item.level]} />
          </button>
        </span>
        <button type="button" className="kb-row__main food-pantry__text" aria-label={`Изменить: ${item.name}`} onClick={() => actions.onEdit(item)}>
          <span className="kb-row__title">{item.name}</span>
          {(state || parts.length > 0) && (
            <span className="kb-row__sub">
              {state}
              {state && parts.length > 0 && " "}
              {parts.map((part, index) => (
                <Fragment key={index}>
                  {index > 0 && " · "}
                  {part}
                </Fragment>
              ))}
            </span>
          )}
        </button>
        {item.level !== "out" && item.qty !== null && <span className="kb-row__value">{formatAmount(item.qty, item.unit)}</span>}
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
  onDelete,
  onQueued,
}: {
  workspaceId: string;
  item: FoodPantryItem;
  online: boolean;
  onClose: () => void;
  onDelete: () => void;
  onQueued: (message: string) => void;
}) {
  const host = useHost();
  const update = useUpdateFoodPantry();
  const [initial] = useState(() => {
    const own = item.unit ? (lookupUnit(item.unit) ?? item.unit) : null;
    return {
      qty: item.qty === null ? "" : String(item.qty).replace(".", ","),
      unit: own ?? (item.qty === null ? item.default_unit : null) ?? "pcs",
    };
  });
  const [amount, setAmount] = useState(initial);
  const [location, setLocation] = useState<string>(item.location);
  const [expires, setExpires] = useState(item.expires_on ?? "");

  /** Offline the removal cannot be taken back, so it is asked about first. */
  async function erase() {
    if (!online && !(await host.showConfirm(`Убрать «${item.name}» из «Дома»?`))) {
      return;
    }
    onClose();
    onDelete();
  }

  async function save() {
    const trimmedQty = amount.qty.trim();
    const parsed = trimmedQty === "" ? null : Number(trimmedQty.replace(",", "."));
    if (trimmedQty !== "" && !(parsed !== null && Number.isFinite(parsed) && parsed >= 0)) {
      await host.showAlert("Количество — число от 0.");
      return;
    }
    // An untouched amount sends no unit: the person may not have chosen the shown one.
    const changed = amount.qty !== initial.qty || amount.unit !== initial.unit;
    const clear: Array<"qty" | "expires_on"> = [];
    if (parsed === null) {
      clear.push("qty");
    }
    if (expires === "") {
      clear.push("expires_on");
    }
    const body = {
      ...(parsed === null ? {} : { qty: parsed, ...(changed ? { unit: amount.unit } : {}) }),
      location: location as "fridge" | "freezer" | "pantry",
      ...(expires === "" ? {} : { expires_on: expires }),
      ...(clear.length > 0 ? { clear } : {}),
    };
    if (!online) {
      await enqueueFoodOp({
        opId: newOpId(),
        at: Date.now(),
        kind: "pantry.patch",
        label: `${item.name}: правка`,
        spaceId: workspaceId,
        targetId: item.id,
        body,
      });
      onQueued("Без сети: правка уйдёт, когда появится связь.");
      onClose();
      return;
    }
    try {
      await update.mutateAsync({
        params: { path: { id: workspaceId, pid: item.id } },
        body: { op_id: newOpId(), ...body },
      });
      host.haptic("success");
      onClose();
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось сохранить: ${describeApiError(cause)}`);
    }
  }

  return (
    <Sheet
      title={`Изменить: ${item.name}`}
      onClose={onClose}
      footer={
        <Button type="submit" form="food-pantry-edit" variant="primary" big block loading={update.isPending}>
          Сохранить
        </Button>
      }
      deleteAction={{ label: "Убрать из «Дома»", onClick: () => void erase() }}
    >
      <form
        id="food-pantry-edit"
        className="cv-form"
        onSubmit={(event) => {
          event.preventDefault();
          void save();
        }}
      >
        <Stepper
          label="Количество"
          value={amount.qty}
          unit={amount.unit}
          units={unitChoices(item.default_unit, initial.unit)}
          placeholder="Без количества"
          onChange={(qty) => setAmount((now) => ({ ...now, qty }))}
          onUnitChange={(unit, qty) => setAmount({ qty, unit })}
        />
        <SelectField label="Место" value={location} onChange={(event) => setLocation(event.target.value)}>
          {(Object.keys(LOCATION_NAMES) as Array<keyof typeof LOCATION_NAMES>).map((code) => (
            <option key={code} value={code}>
              {LOCATION_NAMES[code]}
            </option>
          ))}
        </SelectField>
        <TextField label="Срок годности" type="date" value={expires} onChange={(event) => setExpires(event.target.value)} />
      </form>
    </Sheet>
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
  const [query, setQuery] = useState("");
  const [conflicts, setConflicts] = useState<FoodPantryItem[] | null>(null);
  const [conflictBusy, setConflictBusy] = useState<string | null>(null);
  const [pending, setPending] = useState<FoodPantryItem[]>([]);

  /** Adds one typed or suggested product; offline it waits in the queue. */
  async function addItem(item: Omit<FoodShoppingManualCreate, "id">): Promise<boolean> {
    const body: FoodPantryCreateBody = { id: newOpId(), ...item };
    if (!online) {
      await enqueueFoodOp({
        opId: body.id as string,
        at: Date.now(),
        kind: "pantry.create",
        label: item.name,
        spaceId: workspaceId,
        body,
      });
      // The row added offline shows as entered with the client-generated id.
      setPending((current) => [...current, { id: body.id, name: item.name, qty: item.qty ?? null, unit: item.unit ?? null } as FoodPantryItem]);
      pushToast("Без сети: строка показана как введена и уйдёт, когда появится связь.");
      return true;
    }
    try {
      await create.mutateAsync({ params: { path: { id: workspaceId } }, body });
      host.haptic("success");
      kubiReact("drop");
      return true;
    } catch (cause) {
      host.haptic("error");
      kubiReact("shake");
      await host.showAlert(`Не удалось добавить: ${describeApiError(cause)}`);
      return false;
    }
  }

  /** «Вернуть»: the removed row again, with its mark, place and date. */
  async function restoreItem(item: FoodPantryItem) {
    const id = newOpId();
    try {
      await create.mutateAsync({
        params: { path: { id: workspaceId } },
        body: {
          id,
          name: item.name,
          level: item.level as Level,
          location: item.location as "fridge" | "freezer" | "pantry",
          ...(item.ingredient_id ? { ingredient_id: item.ingredient_id } : {}),
          ...(item.qty === null ? {} : { qty: item.qty }),
          // A bare count must not take the product's default unit.
          ...(item.unit ? { unit: item.unit } : item.qty && item.ingredient_id ? { unit: "pcs" } : {}),
          ...(item.expires_on ? { expires_on: item.expires_on } : {}),
        },
      });
      // Without a date the server would set one from the shelf life.
      if (!item.expires_on) {
        await update.mutateAsync({ params: { path: { id: workspaceId, pid: id } }, body: { op_id: newOpId(), clear: ["expires_on"] } });
      }
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось вернуть: ${describeApiError(cause)}`);
    }
  }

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
      pushToast(`Убрано из «Дома»: ${item.name}`, { action: { label: "Вернуть", onPress: () => void restoreItem(item) } });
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
    <>
      <ProductComposer workspaceId={workspaceId} label="Что дома" placeholder="Добавить в «Дома»…" submitLabel="Добавить в «Дома»" withAmount onAdd={addItem} />
      {pending.length > 0 && (
        <ul className="kb-rows" aria-label="Ожидают отправки">
          {pending.map((item) => (
            <li key={item.id} className="kb-row">
              <span className="kb-row__main">
                <span className="kb-row__title">{item.name}</span>
                <span className="kb-row__sub">ожидает отправки</span>
              </span>
              <span className="kb-row__value">{formatAmount(item.qty, item.unit)}</span>
            </li>
          ))}
        </ul>
      )}
      {items.length > 0 && (
        <SearchField label="Поиск в «Дома»" value={query} onChange={setQuery}>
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
        </SearchField>
      )}
      {pantry.isPending && <Skeleton rows={4} />}
      {pantry.isError && (
        <div className="kb-stack">
          <Notice tone="error">
            <span>
              Не удалось загрузить «Дома»: {describeApiError(pantry.error)}{" "}
              <button type="button" className="kb-link" onClick={() => void pantry.refetch()}>
                Повторить
              </button>
            </span>
          </Notice>
        </div>
      )}
      {pantry.isSuccess && items.length === 0 && <EmptyState title="Дома пусто">Добавьте первое — достаточно названия.</EmptyState>}
      {pantry.isSuccess && items.length > 0 && filteredItems.length === 0 && <EmptyState title="Ничего не найдено." />}
      {pantry.isSuccess &&
        filteredItems.length > 0 &&
        groupPantry(filteredItems).map((group) => (
          <section key={group.location} aria-label={group.title}>
            <h2 className="kb-group food-pantry__group" data-count={group.items.length}>
              {group.title}
            </h2>
            <ul className="kb-rows" aria-label={`Дома: ${group.title}`}>
              {group.items.map((item) => (
                <PantryRow key={item.id} item={item} today={today} actions={{ mark, onEdit: setEditing, onDelete: (entry) => void removeItem(entry) }} />
              ))}
            </ul>
          </section>
        ))}
      {editing && (
        <EditPantrySheet
          workspaceId={workspaceId}
          item={editing}
          online={online}
          onClose={() => setEditing(null)}
          onDelete={() => void removeItem(editing)}
          onQueued={(text) => pushToast(text)}
        />
      )}
      {conflicts && conflicts.length > 0 && (
        <Sheet
          title="Уже в «Купить»"
          onClose={() => {
            if (conflictBusy === null) {
              setConflicts(null);
            }
          }}
          footer={
            <>
              <Button variant="primary" big block loading={conflictBusy === "all"} disabled={conflictBusy !== null} onClick={() => void resolveAllConflicts("merge")}>
                {conflicts.length > 1 ? "Объединить всё" : "Объединить"}
              </Button>
              <Button big block loading={conflictBusy === "all"} disabled={conflictBusy !== null} onClick={() => void resolveAllConflicts("add")}>
                {conflicts.length > 1 ? "Добавить всё" : "Добавить сверху"}
              </Button>
              {conflicts.length === 1 && (
                <button type="button" className="kb-link" disabled={conflictBusy !== null} onClick={() => setConflicts(null)}>
                  Пропустить
                </button>
              )}
            </>
          }
        >
          {conflicts.length === 1 ? (
            <p className="page__state">
              «{conflicts[0]?.name}» уже есть в списке. Объединить с ним или добавить сверху, увеличив количество?
            </p>
          ) : (
            <div className="cv-form" role="group" aria-label="Уже в «Купить»">
              <p className="page__state">
                Эти продукты уже есть в списке. Выберите действие для каждого или примените его ко всем.
              </p>
              {conflicts.map((item) => (
                <div key={item.id} className="cv-field">
                  <span className="cv-field__label">{item.name}</span>
                  <Chips
                    label={item.name}
                    disabled={conflictBusy !== null}
                    options={[
                      { value: "merge", label: "Объединить", ariaLabel: `Объединить: ${item.name}` },
                      { value: "add", label: "Добавить сверху", ariaLabel: `Добавить сверху: ${item.name}` },
                    ]}
                    onChange={(mode) => void resolveConflict(item, mode as "merge" | "add")}
                  />
                </div>
              ))}
            </div>
          )}
        </Sheet>
      )}
    </>
  );

  if (!inShell) {
    return body;
  }
  const hero = pantry.isSuccess ? pickPantryHero(items) : null;
  const main = hero?.item ?? null;

  /** Offline the removal cannot be taken back, so it is asked about first. */
  async function discard(item: FoodPantryItem) {
    if (online || (await host.showConfirm(`Убрать «${item.name}» из «Дома»?`))) {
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
