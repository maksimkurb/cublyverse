import { useEffect, useState, type ReactNode } from "react";

import type { FoodIngredientRef, FoodMeal, FoodMemberPrefs, FoodPrefs } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, Checkbox, Notice, SelectField, Switch, TextField } from "../../ui/controls";
import { allergenLabel, cuisineLabel, equipmentLabel, reasonLabel } from "./catalog";
import {
  useDeleteMyFoodNote,
  useFoodIngredients,
  useFoodPrefs,
  useMyFoodPrefs,
  useUpdateFoodPrefs,
  useUpdateMyFoodPrefs,
  type FoodMyPrefsBody,
  type FoodPrefsBody,
} from "./data";
import {
  AISLE_OPTIONS,
  ALLERGEN_CODES,
  CUISINE_OPTIONS,
  EQUIPMENT_OPTIONS,
  WEEKDAY_OPTIONS,
  aisleLabel,
  formatWeeklyAt,
  isValidTime,
  moveAisle,
  parseWeeklyAt,
  toggleCode,
  weeklyAtLabel,
  weekdayLabel,
} from "./prefs";
import { formatNum } from "./week";

/** One checkbox with a text label; the box itself carries the accessible name. */
function CheckRow({ label, checked, onChange }: { label: string; checked: boolean; onChange: (next: boolean) => void }) {
  return (
    <label className="food-checkrow">
      <Checkbox checked={checked} onCheckedChange={onChange} aria-label={label} />
      <span className="food-checkrow__label">{label}</span>
    </label>
  );
}

/** A settings block with its own save button and error line. */
function Section({
  title,
  busy,
  error,
  onSave,
  children,
}: {
  title: string;
  busy: boolean;
  error: string | null;
  onSave: () => void;
  children: ReactNode;
}) {
  return (
    <section className="page__section" aria-label={title}>
      <h2 className="page__subtitle">{title}</h2>
      {children}
      {error && <Notice tone="error">{error}</Notice>}
      <div className="food-prefs__actions">
        <Button size="s" loading={busy} onClick={onSave}>
          Сохранить
        </Button>
      </div>
    </section>
  );
}

/** Russian name of a note source. */
function noteSourceLabel(source: string): string {
  switch (source) {
    case "voice":
      return "голос";
    case "ui":
      return "приложение";
    case "mcp":
      return "Hermes";
    default:
      return source;
  }
}

/** Russian name of a remembered-note tag. */
function noteTagLabel(tag: string): string {
  if (tag.startsWith("ing:")) {
    return "не люблю";
  }
  return reasonLabel(tag);
}

/* ---------- Shared sections ---------- */

function GeneralSection({ workspaceId, prefs }: { workspaceId: string; prefs: FoodPrefs }) {
  const host = useHost();
  const update = useUpdateFoodPrefs();
  const [timezone, setTimezone] = useState(prefs.timezone);
  const [auto, setAuto] = useState(prefs.servings_auto);
  const [servings, setServings] = useState(String(prefs.servings));
  const [weekdayMax, setWeekdayMax] = useState(String(prefs.weekday_max_min));
  const [weekendMax, setWeekendMax] = useState(String(prefs.weekend_max_min));
  const [error, setError] = useState<string | null>(null);

  async function save() {
    setError(null);
    const servingsNum = Number(servings);
    const weekdayNum = Number(weekdayMax);
    const weekendNum = Number(weekendMax);
    if (!auto && (!Number.isInteger(servingsNum) || servingsNum < 1 || servingsNum > 100)) {
      setError("Порций — от 1 до 100.");
      return;
    }
    if (!Number.isInteger(weekdayNum) || weekdayNum < 1 || weekdayNum > 1440) {
      setError("Время в будни — от 1 до 1440 минут.");
      return;
    }
    if (!Number.isInteger(weekendNum) || weekendNum < 1 || weekendNum > 1440) {
      setError("Время в выходные — от 1 до 1440 минут.");
      return;
    }
    const body: FoodPrefsBody = {
      timezone: timezone.trim(),
      servings_auto: auto,
      ...(auto ? {} : { servings: servingsNum }),
      weekday_max_min: weekdayNum,
      weekend_max_min: weekendNum,
    };
    try {
      await update.mutateAsync({ params: { path: { id: workspaceId } }, body });
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      setError(`Не удалось сохранить: ${describeApiError(cause)}`);
    }
  }

  return (
    <Section title="Общее" busy={update.isPending} error={error} onSave={() => void save()}>
      <TextField label="Часовой пояс" value={timezone} onChange={(event) => setTimezone(event.target.value)} hint="Название из базы IANA, например Europe/Moscow." />
      <div className="food-switchrow">
        <Switch checked={auto} onCheckedChange={setAuto} aria-label="Порции по числу участников" />
        <span>Порции по числу участников</span>
      </div>
      {!auto && (
        <TextField label="Порций" inputMode="numeric" value={servings} onChange={(event) => setServings(event.target.value)} />
      )}
      <TextField label="Времени на готовку в будни, минут" inputMode="numeric" value={weekdayMax} onChange={(event) => setWeekdayMax(event.target.value)} />
      <TextField label="Времени на готовку в выходные, минут" inputMode="numeric" value={weekendMax} onChange={(event) => setWeekendMax(event.target.value)} />
    </Section>
  );
}

function EquipmentSection({ workspaceId, prefs }: { workspaceId: string; prefs: FoodPrefs }) {
  const host = useHost();
  const update = useUpdateFoodPrefs();
  const [equipment, setEquipment] = useState<ReadonlyArray<string>>(prefs.equipment);
  const [error, setError] = useState<string | null>(null);

  async function save() {
    setError(null);
    try {
      const body: FoodPrefsBody = { equipment: [...equipment] };
      await update.mutateAsync({ params: { path: { id: workspaceId } }, body });
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      setError(`Не удалось сохранить: ${describeApiError(cause)}`);
    }
  }

  return (
    <Section title="Посуда" busy={update.isPending} error={error} onSave={() => void save()}>
      <div className="food-prefs__group">
        {EQUIPMENT_OPTIONS.map((code) => (
          <CheckRow key={code} label={equipmentLabel(code)} checked={equipment.includes(code)} onChange={() => setEquipment(toggleCode(equipment, code))} />
        ))}
      </div>
    </Section>
  );
}

function MealsSection({ workspaceId, prefs }: { workspaceId: string; prefs: FoodPrefs }) {
  const host = useHost();
  const update = useUpdateFoodPrefs();
  const [weekday, setWeekday] = useState<ReadonlyArray<FoodMeal>>(prefs.meals.weekday);
  const [weekend, setWeekend] = useState<ReadonlyArray<FoodMeal>>(prefs.meals.weekend);
  const [error, setError] = useState<string | null>(null);

  async function save() {
    setError(null);
    try {
      const body: FoodPrefsBody = { meals: { weekday: [...weekday], weekend: [...weekend] } };
      await update.mutateAsync({ params: { path: { id: workspaceId } }, body });
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      setError(`Не удалось сохранить: ${describeApiError(cause)}`);
    }
  }

  return (
    <Section title="Приёмы пищи" busy={update.isPending} error={error} onSave={() => void save()}>
      <fieldset className="food-prefs__group">
        <legend className="cv-field__label">Будни</legend>
        {(["breakfast", "lunch", "dinner", "snack"] as const).map((meal) => (
          <CheckRow
            key={meal}
            label={{ breakfast: "Завтрак", lunch: "Обед", dinner: "Ужин", snack: "Перекус" }[meal]}
            checked={weekday.includes(meal)}
            onChange={() => setWeekday(toggleCode(weekday, meal))}
          />
        ))}
      </fieldset>
      <fieldset className="food-prefs__group">
        <legend className="cv-field__label">Выходные</legend>
        {(["breakfast", "lunch", "dinner", "snack"] as const).map((meal) => (
          <CheckRow
            key={meal}
            label={{ breakfast: "Завтрак", lunch: "Обед", dinner: "Ужин", snack: "Перекус" }[meal]}
            checked={weekend.includes(meal)}
            onChange={() => setWeekend(toggleCode(weekend, meal))}
          />
        ))}
      </fieldset>
    </Section>
  );
}

function CuisinesSection({ workspaceId, prefs }: { workspaceId: string; prefs: FoodPrefs }) {
  const host = useHost();
  const update = useUpdateFoodPrefs();
  const [prefer, setPrefer] = useState<ReadonlyArray<string>>(prefs.cuisines_prefer);
  const [avoid, setAvoid] = useState<ReadonlyArray<string>>(prefs.cuisines_avoid);
  const [error, setError] = useState<string | null>(null);

  async function save() {
    setError(null);
    try {
      const body: FoodPrefsBody = { cuisines_prefer: [...prefer], cuisines_avoid: [...avoid] };
      await update.mutateAsync({ params: { path: { id: workspaceId } }, body });
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      setError(`Не удалось сохранить: ${describeApiError(cause)}`);
    }
  }

  return (
    <Section title="Кухни" busy={update.isPending} error={error} onSave={() => void save()}>
      <fieldset className="food-prefs__group">
        <legend className="cv-field__label">Любимые — подбор их поднимает</legend>
        {CUISINE_OPTIONS.map((code) => (
          <CheckRow key={code} label={cuisineLabel(code)} checked={prefer.includes(code)} onChange={() => setPrefer(toggleCode(prefer, code))} />
        ))}
      </fieldset>
      <fieldset className="food-prefs__group">
        <legend className="cv-field__label">Нежелательные — подбор их опускает</legend>
        {CUISINE_OPTIONS.map((code) => (
          <CheckRow key={code} label={cuisineLabel(code)} checked={avoid.includes(code)} onChange={() => setAvoid(toggleCode(avoid, code))} />
        ))}
      </fieldset>
    </Section>
  );
}

function AislesSection({ workspaceId, prefs }: { workspaceId: string; prefs: FoodPrefs }) {
  const host = useHost();
  const update = useUpdateFoodPrefs();
  const [order, setOrder] = useState<ReadonlyArray<string>>(prefs.aisle_order.length > 0 ? prefs.aisle_order : AISLE_OPTIONS);
  const [error, setError] = useState<string | null>(null);

  async function save() {
    setError(null);
    try {
      const body: FoodPrefsBody = { aisle_order: [...order] };
      await update.mutateAsync({ params: { path: { id: workspaceId } }, body });
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      setError(`Не удалось сохранить: ${describeApiError(cause)}`);
    }
  }

  return (
    <Section title="Порядок отделов" busy={update.isPending} error={error} onSave={() => void save()}>
      <ul className="card-list" aria-label="Порядок отделов магазина">
        {order.map((code, position) => (
          <li key={code} className="card food-aisle">
            <span className="food-aisle__name">
              {formatNum(position + 1)}. {aisleLabel(code)}
            </span>
            <span className="food-aisle__move">
              <Button size="s" variant="ghost" aria-label={`Выше: ${aisleLabel(code)}`} disabled={position === 0} onClick={() => setOrder(moveAisle(order, code, -1))}>
                ↑
              </Button>
              <Button
                size="s"
                variant="ghost"
                aria-label={`Ниже: ${aisleLabel(code)}`}
                disabled={position === order.length - 1}
                onClick={() => setOrder(moveAisle(order, code, 1))}
              >
                ↓
              </Button>
            </span>
          </li>
        ))}
      </ul>
    </Section>
  );
}

/* ---------- Personal sections ---------- */

function AllergiesSection({ workspaceId, myPrefs }: { workspaceId: string; myPrefs: FoodMemberPrefs }) {
  const host = useHost();
  const update = useUpdateMyFoodPrefs();
  const [allergens, setAllergens] = useState<ReadonlyArray<string>>(myPrefs.allergens);
  const [error, setError] = useState<string | null>(null);

  async function save() {
    setError(null);
    try {
      const body: FoodMyPrefsBody = { allergens: [...allergens] };
      await update.mutateAsync({ params: { path: { id: workspaceId } }, body });
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      setError(`Не удалось сохранить: ${describeApiError(cause)}`);
    }
  }

  return (
    <Section title="Мои аллергии" busy={update.isPending} error={error} onSave={() => void save()}>
      <div className="food-prefs__group">
        {ALLERGEN_CODES.map((code) => (
          <CheckRow key={code} label={allergenLabel(code)} checked={allergens.includes(code)} onChange={() => setAllergens(toggleCode(allergens, code))} />
        ))}
      </div>
    </Section>
  );
}

type DietKind = "never_ingredients" | "dislike_ingredients";

/** Display name of an entry: the dictionary name, or the id when names are missing. */
function dietDisplayName(id: string, refs: ReadonlyArray<FoodIngredientRef>): string {
  return refs.find((ref) => ref.id === id)?.name ?? id;
}

/**
 * One editable diet list («не ем» or «не люблю»): chips by name with per-chip
 * removal, a search-as-you-type picker from the ingredient dictionary, and a
 * «clear» action. Writes ids, shows names.
 */
function DietListEditor({
  workspaceId,
  myPrefs,
  kind,
}: {
  workspaceId: string;
  myPrefs: FoodMemberPrefs;
  kind: DietKind;
}) {
  const isNever = kind === "never_ingredients";
  const title = isNever ? "Не ем" : "Не люблю";
  const addLabel = isNever ? "Добавить в «не ем»" : "Добавить в «не люблю»";
  const host = useHost();
  const update = useUpdateMyFoodPrefs();
  const ids = isNever ? myPrefs.never_ingredients : myPrefs.dislike_ingredients;
  const refs = isNever ? (myPrefs.never ?? []) : (myPrefs.dislike ?? []);
  const [q, setQ] = useState("");
  const [debouncedQ, setDebouncedQ] = useState("");
  const [error, setError] = useState<string | null>(null);

  // The list updates while typing; the request waits 300 ms after a keystroke.
  useEffect(() => {
    const timer = window.setTimeout(() => setDebouncedQ(q.trim()), 300);
    return () => window.clearTimeout(timer);
  }, [q]);

  const suggestions = useFoodIngredients(workspaceId, debouncedQ);
  const found = (suggestions.data ?? []).filter((item) => !ids.includes(item.id));

  async function saveIds(nextIds: string[], confirmText?: string) {
    setError(null);
    if (confirmText && !(await host.showConfirm(confirmText))) {
      return;
    }
    try {
      const body: FoodMyPrefsBody = { [kind]: nextIds };
      await update.mutateAsync({ params: { path: { id: workspaceId } }, body });
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      setError(`Не удалось сохранить: ${describeApiError(cause)}`);
    }
  }

  function add(id: string) {
    if (ids.includes(id)) {
      return;
    }
    setQ("");
    setDebouncedQ("");
    void saveIds([...ids, id]);
  }

  function remove(id: string) {
    void saveIds(ids.filter((item) => item !== id));
  }

  function clear() {
    void saveIds([], isNever ? "Убрать всё из «не ем»?" : "Убрать всё из «не люблю»?");
  }

  return (
    <div className="food-prefs__group">
      <p className="cv-field__label">{title}</p>
      {ids.length === 0 ? (
        <p className="page__state">Пока пусто.</p>
      ) : (
        <ul className="card-list" aria-label={title}>
          {ids.map((id) => (
            <li key={id} className="card food-note">
              <p className="food-note__text">{dietDisplayName(id, refs)}</p>
              <Button
                size="s"
                variant="ghost"
                aria-label={`Убрать из «${isNever ? "не ем" : "не люблю"}»: ${dietDisplayName(id, refs)}`}
                loading={update.isPending}
                onClick={() => remove(id)}
              >
                Убрать
              </Button>
            </li>
          ))}
        </ul>
      )}
      <TextField label={addLabel} value={q} onChange={(event) => setQ(event.target.value)} hint="Начните вводить название продукта." />
      {debouncedQ !== "" && (
        <div className="food-prefs__group">
          {suggestions.isPending && (
            <p className="page__state" role="status">
              Ищем…
            </p>
          )}
          {suggestions.isError && <Notice tone="error">Не удалось найти продукты.</Notice>}
          {suggestions.isSuccess && found.length === 0 && <p className="page__state">Ничего не найдено.</p>}
          {found.length > 0 && (
            <ul className="card-list" aria-label={`Подсказки: ${title}`}>
              {found.map((item) => (
                <li key={item.id} className="card food-note">
                  <p className="food-note__text">{item.name}</p>
                  <Button size="s" variant="ghost" aria-label={`Добавить ${item.name}`} loading={update.isPending} onClick={() => add(item.id)}>
                    Добавить
                  </Button>
                </li>
              ))}
            </ul>
          )}
        </div>
      )}
      {error && <Notice tone="error">{error}</Notice>}
      <div className="food-prefs__actions">
        <Button size="s" disabled={ids.length === 0 || update.isPending} onClick={clear}>
          Очистить «{isNever ? "не ем" : "не люблю"}»
        </Button>
      </div>
    </div>
  );
}

function DietListsSection({ workspaceId, myPrefs }: { workspaceId: string; myPrefs: FoodMemberPrefs }) {
  return (
    <section className="page__section" aria-label="Не ем и не люблю">
      <h2 className="page__subtitle">Не ем и не люблю</h2>
      <p className="cv-field__hint">«Не ем» исключает блюда из подбора и поиска, «не люблю» — опускает их ниже.</p>
      <DietListEditor workspaceId={workspaceId} myPrefs={myPrefs} kind="never_ingredients" />
      <DietListEditor workspaceId={workspaceId} myPrefs={myPrefs} kind="dislike_ingredients" />
    </section>
  );
}

function NotesSection({ workspaceId, myPrefs }: { workspaceId: string; myPrefs: FoodMemberPrefs }) {
  const host = useHost();
  const remove = useDeleteMyFoodNote();
  const [error, setError] = useState<string | null>(null);

  async function forget(noteId: string, text: string) {
    setError(null);
    if (!(await host.showConfirm(`Забыть заметку «${text}»?`))) {
      return;
    }
    try {
      await remove.mutateAsync({ params: { path: { id: workspaceId, nid: noteId } } });
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      setError(`Не удалось удалить: ${describeApiError(cause)}`);
    }
  }

  return (
    <section className="page__section" aria-label="Запомненные заметки">
      <h2 className="page__subtitle">Запомненные заметки</h2>
      {myPrefs.notes.length === 0 && <p className="page__state">Пока пусто: причины из оценок и голосовые «запомню» появятся здесь.</p>}
      {myPrefs.notes.length > 0 && (
        <ul className="card-list" aria-label="Мои запомненные заметки">
          {myPrefs.notes.map((note) => (
            <li key={note.id} className="card food-note">
              <p className="food-note__text">{note.text}</p>
              <p className="food-note__meta">
                {noteSourceLabel(note.source)} ·{" "}
                {new Intl.DateTimeFormat("ru-RU", { day: "numeric", month: "short" }).format(new Date(note.at))}
                {note.tags.length > 0 && ` · ${note.tags.map(noteTagLabel).join(", ")}`}
              </p>
              <Button size="s" variant="ghost" aria-label={`Забыть заметку: ${note.text}`} loading={remove.isPending} onClick={() => void forget(note.id, note.text)}>
                Забыть
              </Button>
            </li>
          ))}
        </ul>
      )}
      {error && <Notice tone="error">{error}</Notice>}
    </section>
  );
}

function NotifySection({ workspaceId, myPrefs }: { workspaceId: string; myPrefs: FoodMemberPrefs }) {
  const host = useHost();
  const update = useUpdateMyFoodPrefs();
  const weekly = parseWeeklyAt(myPrefs.notify.weekly_at) ?? { weekday: "sun", time: "18:00" };
  const [weeklyOn, setWeeklyOn] = useState(myPrefs.notify.weekly);
  const [weeklyDay, setWeeklyDay] = useState(weekly.weekday);
  const [weeklyTime, setWeeklyTime] = useState(weekly.time);
  const [morningOn, setMorningOn] = useState(myPrefs.notify.morning);
  const [morningTime, setMorningTime] = useState(myPrefs.notify.morning_at);
  const [error, setError] = useState<string | null>(null);

  async function save() {
    setError(null);
    if (weeklyOn && !isValidTime(weeklyTime)) {
      setError("Время недельного напоминания — часы и минуты.");
      return;
    }
    if (morningOn && !isValidTime(morningTime)) {
      setError("Время утреннего напоминания — часы и минуты.");
      return;
    }
    try {
      const body: FoodMyPrefsBody = {
        notify: {
          weekly: weeklyOn,
          weekly_at: formatWeeklyAt(weeklyDay, weeklyTime),
          morning: morningOn,
          morning_at: morningTime,
        },
      };
      await update.mutateAsync({ params: { path: { id: workspaceId } }, body });
      host.haptic("success");
    } catch (cause) {
      host.haptic("error");
      setError(`Не удалось сохранить: ${describeApiError(cause)}`);
    }
  }

  return (
    <Section title="Уведомления" busy={update.isPending} error={error} onSave={() => void save()}>
      <div className="food-switchrow">
        <Switch checked={weeklyOn} onCheckedChange={setWeeklyOn} aria-label="План на неделю готов" />
        <span>План на неделю готов</span>
      </div>
      {weeklyOn && (
        <>
          <SelectField label="День недели" value={weeklyDay} onChange={(event) => setWeeklyDay(event.target.value)}>
            {WEEKDAY_OPTIONS.map((day) => (
              <option key={day.value} value={day.value}>
                {day.label}
              </option>
            ))}
          </SelectField>
          <TextField label="Время" type="time" value={weeklyTime} onChange={(event) => setWeeklyTime(event.target.value)} />
          <p className="cv-field__hint">Сейчас: {weekdayLabel(weeklyDay)} {weeklyTime}.</p>
        </>
      )}
      <div className="food-switchrow">
        <Switch checked={morningOn} onCheckedChange={setMorningOn} aria-label="Что сегодня готовим" />
        <span>Что сегодня готовим</span>
      </div>
      {morningOn && (
        <TextField label="Время" type="time" value={morningTime} onChange={(event) => setMorningTime(event.target.value)} />
      )}
      {!weeklyOn && !morningOn && <p className="cv-field__hint">Оба напоминания выключены.</p>}
      {weeklyOn && <p className="cv-field__hint">Недельное: {weeklyAtLabel(formatWeeklyAt(weeklyDay, weeklyTime))}.</p>}
    </Section>
  );
}

/** Names of a member's diet list, or the count when names are missing. */
function memberDietText(
  ids: ReadonlyArray<string>,
  refs: ReadonlyArray<FoodIngredientRef> | undefined,
  verb: string,
): string | null {
  if (refs !== undefined && refs.length > 0) {
    return `${verb}: ${refs.map((ref) => ref.name).join(", ")}`;
  }
  if (ids.length > 0) {
    return `${verb}: ${formatNum(ids.length)}`;
  }
  return null;
}

function MembersSection({ prefs }: { prefs: FoodPrefs }) {
  if (prefs.members.length === 0) {
    return null;
  }
  return (
    <section className="page__section" aria-label="Участники">
      <h2 className="page__subtitle">Участники</h2>
      <ul className="card-list" aria-label="Что не едят участники">
        {prefs.members.map((member) => {
          const diet = [
            memberDietText(member.never_ingredients, member.never, "не ест"),
            memberDietText(member.dislike_ingredients, member.dislike, "не любит"),
          ].filter((part) => part !== null);
          return (
            <li key={member.user_id} className="card food-member">
              <p className="food-member__name">{member.display_name || "Участник"}</p>
              <p className="food-member__diet">
                {member.allergens.length > 0 ? `Аллергии: ${member.allergens.map(allergenLabel).join(", ")}` : "Без аллергий"}
                {diet.map((part) => ` · ${part}`).join("")}
              </p>
            </li>
          );
        })}
      </ul>
    </section>
  );
}

/**
 * «Настройки»: shared settings any member may change, the caller's own
 * preferences with remembered notes and notification toggles. Other members'
 * notes and notification settings never reach this screen: they are not part
 * of either response the screen reads.
 */
export function SettingsPanel({ workspaceId }: { workspaceId: string }) {
  const prefs = useFoodPrefs(workspaceId);
  const myPrefs = useMyFoodPrefs(workspaceId);

  if (prefs.isPending || myPrefs.isPending) {
    return (
      <p className="page__state" role="status">
        Загрузка…
      </p>
    );
  }
  if (prefs.isError || myPrefs.isError || !prefs.data || !myPrefs.data) {
    return (
      <Notice tone="error">
        <span>Не удалось загрузить настройки.</span>
        <Button
          size="s"
          onClick={() => {
            void prefs.refetch();
            void myPrefs.refetch();
          }}
        >
          Повторить
        </Button>
      </Notice>
    );
  }

  return (
    <div className="food-settings">
      <GeneralSection workspaceId={workspaceId} prefs={prefs.data} />
      <EquipmentSection workspaceId={workspaceId} prefs={prefs.data} />
      <MealsSection workspaceId={workspaceId} prefs={prefs.data} />
      <CuisinesSection workspaceId={workspaceId} prefs={prefs.data} />
      <AislesSection workspaceId={workspaceId} prefs={prefs.data} />
      <MembersSection prefs={prefs.data} />
      <AllergiesSection workspaceId={workspaceId} myPrefs={myPrefs.data} />
      <DietListsSection workspaceId={workspaceId} myPrefs={myPrefs.data} />
      <NotesSection workspaceId={workspaceId} myPrefs={myPrefs.data} />
      <NotifySection workspaceId={workspaceId} myPrefs={myPrefs.data} />
    </div>
  );
}
