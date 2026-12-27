import { useState, type ReactNode } from "react";

import type { FoodIngredientRef, FoodMeal, FoodMemberPrefs, FoodPlannedMeal, FoodPrefs } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost, useHostBackButton } from "../../host/HostContext";
import { navigate, navigateBack } from "../../router/router";
import { Button, Checkbox, Notice, SelectField, Skeleton, Switch, TextAreaField, TextField } from "../../ui/controls";
import { pushToast } from "../../ui/toasts";
import {
  IconBack,
  IconBell,
  IconBox,
  IconEdit,
  IconHeart,
  IconLayers,
  IconPlus,
  IconUsers,
  IconUtensils,
} from "../../ui/icons";
import { allergenLabel, cuisineLabel, equipmentLabel, reasonLabel } from "./catalog";
import {
  useDeleteMyFoodNote,
  useFoodPrefs,
  useMyFoodPrefs,
  useUpdateFoodPrefs,
  useUpdateMyFoodPrefs,
  type FoodMyPrefsBody,
  type FoodPrefsBody,
} from "./data";
import { SpaceControls } from "../workspaces/SpaceBar";
import type { CurrentWorkspace } from "../workspaces/selection";
import { IngredientNameField } from "./IngredientField";
import { MealsByDayEditor } from "./MealsByDay";
import {
  AISLE_OPTIONS,
  ALLERGEN_CODES,
  CUISINE_OPTIONS,
  DAY_SHORT_LABELS,
  EQUIPMENT_OPTIONS,
  WEEKDAY_OPTIONS,
  normalizeMealDays,
  aisleLabel,
  formatWeeklyAt,
  isValidTime,
  moveAisle,
  parseWeeklyAt,
  toggleCode,
  weeklyAtLabel,
  weekdayLabel,
} from "./prefs";
import { plural } from "./units";
import { TimerAlarmSettings } from "./timers";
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

/** Shared wording of a failed settings save. */
function saveFailedText(cause: unknown): string {
  return `Не удалось сохранить: ${describeApiError(cause)}`;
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
  /** Resolves `true` only when the save landed; then the section toasts. */
  onSave: () => boolean | undefined | Promise<boolean | undefined>;
  children: ReactNode;
}) {
  return (
    <section className="page__section" aria-label={title}>
      <h2 className="page__subtitle">{title}</h2>
      {children}
      {error && <Notice tone="error">{error}</Notice>}
      <div className="food-prefs__actions">
        <Button
          size="s"
          loading={busy}
          onClick={() => {
            void Promise.resolve(onSave()).then((saved) => {
              if (saved === true) {
                pushToast("Сохранено");
              }
            });
          }}
        >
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
  const [auto, setAuto] = useState(prefs.servings_auto);
  const [servings, setServings] = useState(String(prefs.servings));
  const [error, setError] = useState<string | null>(null);

  async function save() {
    setError(null);
    const servingsNum = Number(servings);
    if (!auto && (!Number.isInteger(servingsNum) || servingsNum < 1 || servingsNum > 100)) {
      setError("Порций — от 1 до 100.");
      return;
    }
    const body: FoodPrefsBody = {
      servings_auto: auto,
      ...(auto ? {} : { servings: servingsNum }),
    };
    try {
      await update.mutateAsync({ params: { path: { id: workspaceId } }, body });
      host.haptic("success");
      return true;
    } catch (cause) {
      host.haptic("error");
      setError(saveFailedText(cause));
      return false;
    }
  }

  return (
    <Section title="Порции и лимиты" busy={update.isPending} error={error} onSave={() => save()}>
      <label className="food-switchrow">
        <Switch checked={auto} onCheckedChange={setAuto} aria-label="Порции по числу участников" />
        <span>Порции по числу участников</span>
      </label>
      {!auto && (
        <TextField label="Порций" inputMode="numeric" value={servings} onChange={(event) => setServings(event.target.value)} />
      )}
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
      return true;
    } catch (cause) {
      host.haptic("error");
      setError(saveFailedText(cause));
      return false;
    }
  }

  return (
    <Section title="Посуда" busy={update.isPending} error={error} onSave={() => save()}>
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
  const [days, setDays] = useState<FoodPlannedMeal[][]>(() => normalizeMealDays(prefs.meals.days));
  const [weekdayMax, setWeekdayMax] = useState(String(prefs.weekday_max_min));
  const [weekendMax, setWeekendMax] = useState(String(prefs.weekend_max_min));
  const [breakfastMax, setBreakfastMax] = useState(String(prefs.breakfast_max_min));
  const [fiberGoal, setFiberGoal] = useState(prefs.fiber_goal_g === null || prefs.fiber_goal_g === undefined ? "" : String(prefs.fiber_goal_g));
  const [dinnerToLunch, setDinnerToLunch] = useState(prefs.dinner_to_lunch ?? false);
  const [agentPlanner, setAgentPlanner] = useState(prefs.agent_planner ?? false);
  const [instructions, setInstructions] = useState(prefs.planner_instructions ?? "");
  const [error, setError] = useState<string | null>(null);

  async function save() {
    setError(null);
    const weekdayNum = Number(weekdayMax);
    const weekendNum = Number(weekendMax);
    const breakfastNum = Number(breakfastMax);
    if (!Number.isInteger(weekdayNum) || weekdayNum < 1 || weekdayNum > 1440) {
      setError("Время в будни — от 1 до 1440 минут.");
      return;
    }
    if (!Number.isInteger(weekendNum) || weekendNum < 1 || weekendNum > 1440) {
      setError("Время в выходные — от 1 до 1440 минут.");
      return;
    }
    if (!Number.isInteger(breakfastNum) || breakfastNum < 1 || breakfastNum > 1440) {
      setError("Время на завтрак — от 1 до 1440 минут.");
      return;
    }
    const fiberTrimmed = fiberGoal.trim();
    const fiberNum = fiberTrimmed === "" ? null : Number(fiberTrimmed);
    if (fiberNum !== null && (!Number.isInteger(fiberNum) || fiberNum < 1 || fiberNum > 200)) {
      setError("Цель по клетчатке — от 1 до 200 грамм в день, или пусто.");
      return;
    }
    try {
      const body: FoodPrefsBody = {
        meals: { days: days.map((day) => [...day]) },
        weekday_max_min: weekdayNum,
        weekend_max_min: weekendNum,
        breakfast_max_min: breakfastNum,
        dinner_to_lunch: dinnerToLunch,
        agent_planner: agentPlanner,
        planner_instructions: instructions.trim(),
        ...(fiberNum === null ? { fiber_goal_clear: true } : { fiber_goal_g: fiberNum }),
      };
      await update.mutateAsync({ params: { path: { id: workspaceId } }, body });
      host.haptic("success");
      return true;
    } catch (cause) {
      host.haptic("error");
      setError(saveFailedText(cause));
      return false;
    }
  }

  return (
    <Section title="Приёмы пищи и время" busy={update.isPending} error={error} onSave={() => save()}>
      <div className="food-prefs__group">
        <p className="cv-field__label">По дням недели</p>
        <MealsByDayEditor value={days} onChange={setDays} />
        <p className="cv-field__hint">Перекуса в расписании нет: его можно добавить вручную в любой день на экране недели.</p>
      </div>
      <TextField label="Времени на готовку в будни, минут" inputMode="numeric" value={weekdayMax} onChange={(event) => setWeekdayMax(event.target.value)} />
      <TextField label="Времени на готовку в выходные, минут" inputMode="numeric" value={weekendMax} onChange={(event) => setWeekendMax(event.target.value)} />
      <TextField label="Времени на завтрак, минут" inputMode="numeric" value={breakfastMax} onChange={(event) => setBreakfastMax(event.target.value)} />
      <p className="cv-field__hint">Завтрак — отдельный лимит на будни и выходные: блюда с неизвестным временем приготовления на завтрак не предлагаются, кроме избранных и любимых.</p>
      <TextField label="Клетчатки в день, г" inputMode="numeric" value={fiberGoal} onChange={(event) => setFiberGoal(event.target.value)} />
      <p className="cv-field__hint">Пусто — без цели: подбор не учитывает клетчатку. С целью блюда с клетчаткой поднимаются в подборе, мучных на завтрак становится меньше.</p>
      <div className="food-prefs__group">
        <CheckRow label="Ужин доедаем на обед" checked={dinnerToLunch} onChange={() => setDinnerToLunch((value) => !value)} />
        <p className="cv-field__hint">
          Приготовленный ужин оставляет порцию на обед следующего дня той же недели. Работает при сборке недели и когда ужин ставится вручную; «варим ещё на N дней» в ручной постановке имеет приоритет.
        </p>
      </div>
      <div className="food-prefs__group">
        <CheckRow label="ИИ-планировщик (Hermes)" checked={agentPlanner} onChange={() => setAgentPlanner((value) => !value)} />
        <p className="cv-field__hint">
          ИИ распределяет блюда по неделе из предложенных кандидатов; сервер проверяет каждое назначение, а обычный подбор доводит неделю до конца.
          {agentPlanner && !prefs.agent_configured ? " На сервере не настроен, будет обычный подбор." : ""}
        </p>
        {agentPlanner && (
          <>
            <TextAreaField
              label="Инструкции для ИИ"
              rows={5}
              maxLength={2000}
              placeholder="Например: мясо можно хоть каждый день, рыбу не обязательно; побольше клетчатки; на завтрак без сладкого."
              value={instructions}
              onChange={(event) => setInstructions(event.target.value)}
            />
            <p className="cv-field__hint">Учитываются при следующем составлении недели. Аллергии и продукты, которые вы не едите, задавайте в их разделах: там они проверяются строго.</p>
          </>
        )}
      </div>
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
      return true;
    } catch (cause) {
      host.haptic("error");
      setError(saveFailedText(cause));
      return false;
    }
  }

  return (
    <Section title="Кухни" busy={update.isPending} error={error} onSave={() => save()}>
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
      return true;
    } catch (cause) {
      host.haptic("error");
      setError(saveFailedText(cause));
      return false;
    }
  }

  return (
    <Section title="Порядок отделов" busy={update.isPending} error={error} onSave={() => save()}>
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
      return true;
    } catch (cause) {
      host.haptic("error");
      setError(saveFailedText(cause));
      return false;
    }
  }

  return (
    <Section title="Мои аллергии" busy={update.isPending} error={error} onSave={() => save()}>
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
 * One editable diet list («не ем» or «не люблю»): picked products are chips
 * with a «×», the search row is the tap target with a «+» affordance; writes
 * ids, shows names.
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
  const [error, setError] = useState<string | null>(null);

  async function saveIds(nextIds: string[], confirmText?: string) {
    setError(null);
    if (confirmText && !(await host.showConfirm(confirmText))) {
      return;
    }
    try {
      const body: FoodMyPrefsBody = { [kind]: nextIds };
      await update.mutateAsync({ params: { path: { id: workspaceId } }, body });
      host.haptic("success");
      return true;
    } catch (cause) {
      host.haptic("error");
      setError(saveFailedText(cause));
      return false;
    }
  }

  function add(id: string) {
    if (ids.includes(id)) {
      return;
    }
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
        <ul className="cv-chips" aria-label={title}>
          {ids.map((id) => {
            const name = dietDisplayName(id, refs);
            return (
              <li key={id} className="cv-chip">
                <span>{name}</span>
                <button
                  type="button"
                  className="cv-chip__x"
                  aria-label={`Убрать из «${isNever ? "не ем" : "не люблю"}»: ${name}`}
                  onClick={() => remove(id)}
                >
                  <span aria-hidden="true">×</span>
                </button>
              </li>
            );
          })}
        </ul>
      )}
      <IngredientNameField
        workspaceId={workspaceId}
        label={addLabel}
        placeholder="Начните вводить название продукта."
        name={q}
        onName={setQ}
        onPick={(ref) => {
          setQ("");
          add(ref.id);
        }}
      />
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
      return true;
    } catch (cause) {
      host.haptic("error");
      setError(saveFailedText(cause));
      return false;
    }
  }

  return (
    <Section title="Уведомления" busy={update.isPending} error={error} onSave={() => save()}>
      <label className="food-switchrow">
        <Switch checked={weeklyOn} onCheckedChange={setWeeklyOn} aria-label="План на неделю готов" />
        <span>План на неделю готов</span>
      </label>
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
      <label className="food-switchrow">
        <Switch checked={morningOn} onCheckedChange={setMorningOn} aria-label="Что сегодня готовим" />
        <span>Что сегодня готовим</span>
      </label>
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

/**
 * «Семья и участники»: first the space itself (switch, create, members,
 * rename, delete — the shared SpaceControls, the same selection object the
 * screen header uses elsewhere), then who eats what, read-only.
 */
function MembersSection({ prefs, space }: { prefs: FoodPrefs; space?: CurrentWorkspace }) {
  return (
    <>
      {space?.current && <SpaceControls app="food" space={space} />}
      {prefs.members.length > 0 && (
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
      )}
    </>
  );
}

/**
 * «Настройки» as Telegram-style grouped list (WebApp rework, item 10): the
 * root is rows with icons, current values and chevrons; each row opens a
 * subpage with a working back button.
 */
export type FoodSettingsSection =
  | "members"
  | "equipment"
  | "meals"
  | "cuisines"
  | "servings"
  | "aisles"
  | "allergies"
  | "diet"
  | "notes"
  | "notify"
  | "timers";

function mealShort(meal: FoodMeal): string {
  switch (meal) {
    case "breakfast":
      return "завтрак";
    case "lunch":
      return "обед";
    case "dinner":
      return "ужин";
    case "snack":
      return "перекус";
  }
}

/**
 * Compact per-day summary for the root row: «пн–пт: завтрак, обед, ужин ·
 * сб–вс: нет». Consecutive days with the same meals collapse into a range.
 */
function mealsSummary(days: ReadonlyArray<ReadonlyArray<FoodMeal>> | undefined): string {
  const normalized = normalizeMealDays(days);
  const parts: string[] = [];
  let start = 0;
  for (let index = 1; index <= 7; index++) {
    const same = index < 7 && normalized[index].join(",") === normalized[start].join(",");
    if (same) {
      continue;
    }
    const label = start === index - 1 ? DAY_SHORT_LABELS[start] : `${DAY_SHORT_LABELS[start]}–${DAY_SHORT_LABELS[index - 1]}`;
    const meals = normalized[start].map(mealShort).join(", ");
    parts.push(`${label}: ${meals || "нет"}`);
    start = index;
  }
  return parts.join(" · ");
}

/** Current value shown in the root row, in one line. */
function sectionValue(section: FoodSettingsSection, prefs: FoodPrefs, myPrefs: FoodMemberPrefs): string {
  switch (section) {
    case "members": {
      const count = prefs.members.length;
      return `${formatNum(count)} ${plural(count, ["участник", "участника", "участников"])}`;
    }
    case "equipment":
      return prefs.equipment.length === 0 ? "ничего" : prefs.equipment.map(equipmentLabel).join(", ");
    case "meals":
      return mealsSummary(prefs.meals.days);
    case "cuisines": {
      const prefer = prefs.cuisines_prefer.length;
      const avoid = prefs.cuisines_avoid.length;
      return prefer === 0 && avoid === 0 ? "все" : `любимые: ${formatNum(prefer)} · нежелательные: ${formatNum(avoid)}`;
    }
    case "servings": {
      const base = prefs.servings_auto ? "по участникам" : formatNum(prefs.servings);
      return `${base} · ${formatNum(prefs.weekday_max_min)}/${formatNum(prefs.weekend_max_min)} мин · завтрак ${formatNum(prefs.breakfast_max_min)} мин`;
    }
    case "aisles": {
      const order = prefs.aisle_order.length > 0 ? prefs.aisle_order : AISLE_OPTIONS;
      return `${formatNum(order.length)} ${plural(order.length, ["отдел", "отдела", "отделов"])}`;
    }
    case "allergies":
      return myPrefs.allergens.length === 0 ? "нет" : myPrefs.allergens.map(allergenLabel).join(", ");
    case "diet":
      return `не ем: ${formatNum(myPrefs.never_ingredients.length)} · не люблю: ${formatNum(myPrefs.dislike_ingredients.length)}`;
    case "notes": {
      const count = myPrefs.notes.length;
      return count === 0 ? "нет" : `${formatNum(count)} ${plural(count, ["заметка", "заметки", "заметок"])}`;
    }
    case "timers":
      return "телефон и колонки";
    case "notify": {
      const weekly = myPrefs.notify.weekly;
      const morning = myPrefs.notify.morning;
      if (weekly && morning) {
        return "неделя и утро";
      }
      if (weekly) {
        return `неделя: ${weekdayLabel(parseWeeklyAt(myPrefs.notify.weekly_at)?.weekday ?? "sun")} ${parseWeeklyAt(myPrefs.notify.weekly_at)?.time ?? ""}`.trim();
      }
      if (morning) {
        return `утро: ${myPrefs.notify.morning_at}`;
      }
      return "выключены";
    }
  }
}

const ROOT_GROUPS: ReadonlyArray<{
  title: string;
  rows: ReadonlyArray<{ id: FoodSettingsSection; title: string; icon: (props: { size?: number }) => ReactNode }>;
}> = [
  {
    title: "Семья",
    rows: [{ id: "members", title: "Семья и участники", icon: IconUsers }],
  },
  {
    title: "Готовка",
    rows: [
      { id: "equipment", title: "Посуда", icon: IconBox },
      { id: "meals", title: "Приёмы пищи и время", icon: IconUtensils },
      { id: "cuisines", title: "Кухни", icon: IconPlus },
      { id: "servings", title: "Порции и лимиты", icon: IconLayers },
      { id: "aisles", title: "Порядок отделов", icon: IconLayers },
    ],
  },
  {
    title: "Личное",
    rows: [
      { id: "allergies", title: "Мои аллергии", icon: IconPlus },
      { id: "diet", title: "Не ем и не люблю", icon: IconHeart },
      { id: "notes", title: "Заметки", icon: IconEdit },
      { id: "notify", title: "Уведомления", icon: IconBell },
      { id: "timers", title: "Сигналы таймера", icon: IconBell },
    ],
  },
];

export const SECTION_TITLES: Record<FoodSettingsSection, string> = {
  members: "Семья и участники",
  equipment: "Посуда",
  meals: "Приёмы пищи и время",
  cuisines: "Кухни",
  servings: "Порции и лимиты",
  aisles: "Порядок отделов",
  allergies: "Мои аллергии",
  diet: "Не ем и не люблю",
  notes: "Заметки",
  notify: "Уведомления",
  timers: "Сигналы таймера",
};

/** One subpage: a back row with the host back button and the section. */
function SectionPage({ title, onBack, children }: { title: string; onBack: () => void; children: ReactNode }) {
  useHostBackButton(onBack);
  const host = useHost();
  return (
    <div className="food-settings__page">
      <header className="food-recipeview__head">
        {!host.isTelegram && (
          <button type="button" className="cv-iconbtn" aria-label="Назад к настройкам" onClick={onBack}>
            <IconBack />
          </button>
        )}
        <h2 className="food-recipeview__title">{title}</h2>
      </header>
      {children}
    </div>
  );
}

/**
 * «Настройки»: shared settings any member may change, the caller's own
 * preferences with remembered notes and notification toggles. Other members'
 * notes and notification settings never reach this screen: they are not part
 * of either response the screen reads.
 */
export function SettingsPanel({
  workspaceId,
  section = null,
  space,
}: {
  workspaceId: string;
  section?: FoodSettingsSection | null;
  /** The screen's space selection, for the «Семья и участники» controls. */
  space?: CurrentWorkspace;
}) {
  const prefs = useFoodPrefs(workspaceId);
  const myPrefs = useMyFoodPrefs(workspaceId);
  // The root goes back to the week; a subpage's SectionPage registers its own
  // handler afterwards, so it wins while it is mounted.
  const goHome = () => navigateBack("/food");
  useHostBackButton(goHome);
  const host = useHost();

  if (prefs.isPending || myPrefs.isPending) {
    return <Skeleton rows={4} />;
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

  const shared = prefs.data;
  const mine = myPrefs.data;

  if (section !== null) {
    const back = () => navigateBack("/food/settings");
    const body = (() => {
      switch (section) {
        case "members":
          return <MembersSection prefs={shared} space={space} />;
        case "equipment":
          return <EquipmentSection workspaceId={workspaceId} prefs={shared} />;
        case "meals":
          return <MealsSection workspaceId={workspaceId} prefs={shared} />;
        case "cuisines":
          return <CuisinesSection workspaceId={workspaceId} prefs={shared} />;
        case "servings":
          return <GeneralSection workspaceId={workspaceId} prefs={shared} />;
        case "aisles":
          return <AislesSection workspaceId={workspaceId} prefs={shared} />;
        case "allergies":
          return <AllergiesSection workspaceId={workspaceId} myPrefs={mine} />;
        case "diet":
          return <DietListsSection workspaceId={workspaceId} myPrefs={mine} />;
        case "notes":
          return <NotesSection workspaceId={workspaceId} myPrefs={mine} />;
        case "notify":
          return <NotifySection workspaceId={workspaceId} myPrefs={mine} />;
        case "timers":
          return <TimerAlarmSettings workspaceId={workspaceId} />;
      }
    })();
    return (
      <SectionPage title={SECTION_TITLES[section]} onBack={back}>
        {body}
      </SectionPage>
    );
  }

  return (
    <div className="food-settings__page food-settings__root">
      <header className="food-recipeview__head">
        {!host.isTelegram && (
          <button type="button" className="cv-iconbtn" aria-label="Назад" onClick={goHome}>
            <IconBack />
          </button>
        )}
        <h2 className="food-recipeview__title">Настройки</h2>
      </header>
      <div className="cv-rows" role="group" aria-label="Настройки">
        {ROOT_GROUPS.map((group) => (
        <section key={group.title} aria-label={group.title}>
          <h2 className="cv-rows__title">{group.title}</h2>
          <ul className="cv-rows__group">
            {group.rows.map((row) => {
              const Icon = row.icon;
              return (
                <li key={row.id}>
                  <button type="button" className="cv-row" onClick={() => navigate(`/food/settings/${row.id}`)}>
                    <span className="cv-row__icon" aria-hidden="true">
                      <Icon size={16} />
                    </span>
                    <span className="cv-row__body">
                      <span className="cv-row__title">{row.title}</span>
                      <span className="cv-row__value">{sectionValue(row.id, shared, mine)}</span>
                    </span>
                    <span className="cv-row__chev" aria-hidden="true">
                      ›
                    </span>
                  </button>
                </li>
              );
            })}
          </ul>
          </section>
        ))}
      </div>
    </div>
  );
}
