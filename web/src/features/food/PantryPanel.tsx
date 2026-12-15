import { useEffect, useMemo, useState } from "react";

import type { FoodIngredientRef, FoodPantryItem } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, EmptyState, Notice, SelectField, Sheet, TextField } from "../../ui/controls";
import {
  useAdjustFoodPantry,
  useCreateFoodPantry,
  useDeleteFoodPantry,
  useFoodPantry,
  useFoodPrefs,
  useUpdateFoodPantry,
  newOpId,
  type FoodPantryAdjustBody,
  type FoodPantryCreateBody,
  type FoodPantryPatchBody,
} from "./data";
import { IngredientNameField, parseQtyInput, QtyChips, UnitField } from "./IngredientField";
import {
  expiryBadge,
  expiryLabel,
  groupPantry,
  isUnrecognisedPantry,
  LEVEL_NAMES,
  LOCATION_NAMES,
} from "./lists";
import { enqueueFoodOp, flushFoodQueue, isRowDeletedError, listFoodOps, type StoredFoodOp } from "./offline";
import { VoiceMic } from "./VoiceSheet";
import { browserTimeZone, currentMonday, formatNeed, zonedToday } from "./week";

/** True while the browser reports a network connection. */
export function useOnline(): boolean {
  const [online, setOnline] = useState(() => (typeof navigator === "undefined" ? true : navigator.onLine));
  useEffect(() => {
    const down = () => setOnline(false);
    const up = () => setOnline(true);
    window.addEventListener("offline", down);
    window.addEventListener("online", up);
    return () => {
      window.removeEventListener("offline", down);
      window.removeEventListener("online", up);
    };
  }, []);
  return online;
}

type Level = "have" | "low" | "out";

interface PantryActions {
  mark: (item: FoodPantryItem, level: Level) => void;
  onEdit: (item: FoodPantryItem) => void;
}

/** One «Дома» row: name, quantity and a level chip that cycles on tap. */
function PantryRow({ item, today, actions }: { item: FoodPantryItem; today: string; actions: PantryActions }) {
  const badge = expiryBadge(item.expires_on, today);
  const unrecognised = isUnrecognisedPantry(item);

  function cycleLevel() {
    const order: Level[] = ["have", "low", "out"];
    const next = order[(order.indexOf(item.level as Level) + 1) % order.length] ?? "have";
    actions.mark(item, next);
  }

  return (
    <li className="card food-pantry__row">
      <div className="food-pantry__main">
        <button type="button" className="food-pantry__text" aria-label={`Изменить: ${item.name}`} onClick={() => actions.onEdit(item)}>
          <span className="food-pantry__name">{item.name}</span>
          <span className="food-pantry__qty">{formatNeed(item.qty, item.unit)}</span>
        </button>
        <button
          type="button"
          className="cv-btn cv-btn--s food-pantry__level"
          aria-label={`Отметка: ${LEVEL_NAMES[item.level] ?? item.level}. Нажать, чтобы сменить`}
          onClick={cycleLevel}
        >
          {LEVEL_NAMES[item.level] ?? item.level}
        </button>
      </div>
      {(unrecognised || badge || item.expires_on) && (
        <p className="food-pantry__sub">
          {[unrecognised ? "не распознано" : null, badge ? badge.text : null, item.expires_on ? expiryLabel(item.expires_on) : null]
            .filter((part) => part !== null)
            .join(" · ")}
        </p>
      )}
    </li>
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

  /** The stepper edits the quantity field; «Сохранить» writes it. */
  async function stepQty(delta: number) {
    const trimmed = qty.trim();
    const parsed = trimmed === "" ? 0 : Number(trimmed.replace(",", "."));
    if (!(Number.isFinite(parsed) && parsed >= 0)) {
      await host.showAlert("Количество — число от 0.");
      return;
    }
    setQty(String(Math.max(0, parsed + delta)));
  }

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

  const stepperNum = qty.trim() === "" ? null : Number(qty.trim().replace(",", "."));
  const stepperLabel =
    stepperNum !== null && Number.isFinite(stepperNum) && stepperNum >= 0
      ? formatNeed(stepperNum, unit || null)
      : qty.trim() === ""
        ? "без количества"
        : qty.trim();

  return (
    <Sheet title={`Изменить: ${item.name}`} onClose={onClose}>
      <TextField label="Количество" inputMode="decimal" value={qty} placeholder="Без количества — пусто" onChange={(event) => setQty(event.target.value)} />
      <div className="food-pantry__stepper" role="group" aria-label={`Количество: ${item.name}`}>
        <Button size="s" variant="ghost" aria-label={`Меньше: ${item.name}`} onClick={() => void stepQty(-1)}>
          −1
        </Button>
        <span className="food-pantry__stepper-value">{stepperLabel}</span>
        <Button size="s" variant="ghost" aria-label={`Больше: ${item.name}`} onClick={() => void stepQty(1)}>
          +1
        </Button>
      </div>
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
}: {
  workspaceId: string;
  online: boolean;
  onQueued: (message: string) => void;
}) {
  const host = useHost();
  const create = useCreateFoodPantry();
  const [name, setName] = useState("");
  const [qty, setQty] = useState("");
  const [unit, setUnit] = useState("");
  const [ingredientId, setIngredientId] = useState<string | null>(null);
  const [picked, setPicked] = useState<FoodIngredientRef | null>(null);
  const [pending, setPending] = useState<FoodPantryItem[]>([]);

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
    } catch (cause) {
      host.haptic("error");
      await host.showAlert(`Не удалось добавить: ${describeApiError(cause)}`);
    }
  }

  return (
    <section aria-label="Добавить в «Дома»">
      <div className="food-pantry__add">
        <div className="food-addrow">
          <IngredientNameField
            workspaceId={workspaceId}
            hideLabel
            label="Что дома"
            placeholder="Добавить…"
            name={name}
            onName={changeName}
            onPick={pick}
          />
          <VoiceMic workspaceId={workspaceId} screen="home" week={currentMonday(browserTimeZone())} />
        </div>
        {name.trim() !== "" && (
          <>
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
            <p className="page__state">Место подберём по отделу продукта (у нераспознанного — шкаф), его можно сменить.</p>
            <Button variant="primary" loading={create.isPending} onClick={() => void add()}>
              Добавить в «Дома»
            </Button>
          </>
        )}
      </div>
      {pending.length > 0 && (
        <ul className="card-list" aria-label="Ожидают отправки">
          {pending.map((item) => (
            <li key={item.id} className="card food-pantry__row">
              <div className="food-pantry__head">
                <span className="food-pantry__name">{item.name}</span>
                <span className="pill">ожидает отправки</span>
              </div>
              <p className="food-pantry__meta">
                Есть · {formatNeed(item.qty, item.unit)}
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
  const timeZone = prefs.data?.timezone ?? browserTimeZone();
  const today = zonedToday(timeZone);
  const [message, setMessage] = useState<string | null>(null);
  const [queued, setQueued] = useState(0);
  const [editing, setEditing] = useState<FoodPantryItem | null>(null);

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
  }, [workspaceId, message, pantry.dataUpdatedAt]);

  useEffect(() => {
    if (!online) {
      return;
    }
    void flushNow();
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

  const items = useMemo(() => pantry.data?.items ?? [], [pantry.data]);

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
      setMessage("Без сети: отметка уйдёт, когда появится связь.");
      const ops = await listFoodOps();
      setQueued(ops.filter((op) => op.spaceId === workspaceId).length);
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
        setMessage("Строка удалена.");
        return;
      }
      await host.showAlert(`Не удалось отметить: ${describeApiError(cause)}`);
    }
  }

  return (
    <div className="food-pantry">
      <AddPantryForm workspaceId={workspaceId} online={online} onQueued={setMessage} />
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
        <Notice title="Очередь">
          <span>{message}</span>
          <Button size="s" variant="ghost" onClick={() => setMessage(null)}>
            Скрыть
          </Button>
        </Notice>
      )}
      {pantry.isPending && (
        <p className="page__state" role="status">
          Загрузка…
        </p>
      )}
      {pantry.isError && (
        <Notice tone="error">
          <span>Не удалось загрузить «Дома»: {describeApiError(pantry.error)}</span>
          <Button size="s" onClick={() => void pantry.refetch()}>
            Повторить
          </Button>
        </Notice>
      )}
      {pantry.isSuccess && items.length === 0 && <EmptyState title="Дома пусто">Добавьте первое — достаточно названия.</EmptyState>}
      {pantry.isSuccess &&
        items.length > 0 &&
        groupPantry(items).map((group) => (
          <section key={group.location} aria-label={group.title}>
            <h2 className="page__subtitle">{group.title}</h2>
            <ul className="card-list" aria-label={`Дома: ${group.title}`}>
              {group.items.map((item) => (
                <PantryRow key={item.id} item={item} today={today} actions={{ mark, onEdit: setEditing }} />
              ))}
            </ul>
          </section>
        ))}
      {editing && (
        <EditPantrySheet workspaceId={workspaceId} item={editing} online={online} onClose={() => setEditing(null)} onQueued={setMessage} />
      )}
    </div>
  );
}
