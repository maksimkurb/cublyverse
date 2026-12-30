import { useState, type ReactNode } from "react";

import type { FoodIngredientRef, FoodMeal, FoodMemberPrefs, FoodPlannedMeal, FoodPrefs } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost, useHostBackButton } from "../../host/HostContext";
import { navigate, navigateBack } from "../../router/router";
import { Button, EmptyState, Notice, SelectField, Skeleton, Stepper, TextAreaField, TextField } from "../../ui/controls";
import { HeroHeader } from "../../ui/HeroHeader";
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
  useFetchMyFoodPrefs,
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
import { CheckRow, SwitchRow } from "./OptionRows";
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

import "../../ui/rows.css";
import "./food.css";
import "./recipe.css";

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
    <section aria-label={title}>
      {children}
      <div className="kb-stack">
        {error && <Notice tone="error">{error}</Notice>}
        <Button
          variant="primary"
          big
          block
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
      <ul className="kb-rows">
        <SwitchRow label="Порции по числу участников" checked={auto} onChange={setAuto} />
      </ul>
      {!auto && (
        <div className="food-block">
          <Stepper
            label="Порций"
            inputMode="numeric"
            value={servings}
            onChange={setServings}
            onStep={(direction) => setServings(String(Math.min(100, Math.max(1, (Number(servings) || 0) + direction))))}
            decrementDisabled={Number(servings) <= 1}
            incrementDisabled={Number(servings) >= 100}
          />
        </div>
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
      <ul className="kb-rows" aria-label="Посуда на кухне">
        {EQUIPMENT_OPTIONS.map((code) => (
          <CheckRow key={code} label={equipmentLabel(code)} checked={equipment.includes(code)} onChange={() => setEquipment(toggleCode(equipment, code))} />
        ))}
      </ul>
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
      <h2 className="kb-group">По дням недели</h2>
      <div className="food-block">
        <MealsByDayEditor value={days} onChange={setDays} />
        <p className="cv-field__hint">Перекуса в расписании нет: его можно добавить вручную в любой день на экране недели.</p>
      </div>
      <h2 className="kb-group">Время и клетчатка</h2>
      <div className="food-block">
        <TextField label="Времени на готовку в будни, минут" inputMode="numeric" value={weekdayMax} onChange={(event) => setWeekdayMax(event.target.value)} />
        <TextField label="Времени на готовку в выходные, минут" inputMode="numeric" value={weekendMax} onChange={(event) => setWeekendMax(event.target.value)} />
        <TextField label="Времени на завтрак, минут" inputMode="numeric" value={breakfastMax} onChange={(event) => setBreakfastMax(event.target.value)} />
        <p className="cv-field__hint">Завтрак — отдельный лимит на будни и выходные: блюда с неизвестным временем приготовления на завтрак не предлагаются, кроме избранных и любимых.</p>
        <TextField label="Клетчатки в день, г" inputMode="numeric" value={fiberGoal} onChange={(event) => setFiberGoal(event.target.value)} />
        <p className="cv-field__hint">Пусто — без цели: подбор не учитывает клетчатку. С целью блюда с клетчаткой поднимаются в подборе, мучных на завтрак становится меньше.</p>
      </div>
      <h2 className="kb-group">Как собирать неделю</h2>
      <ul className="kb-rows">
        <CheckRow label="Ужин доедаем на обед" checked={dinnerToLunch} onChange={setDinnerToLunch} />
      </ul>
      <div className="food-block">
        <p className="cv-field__hint">
          Приготовленный ужин оставляет порцию на обед следующего дня той же недели. Работает при сборке недели и когда ужин ставится вручную; «варим ещё на N дней» в ручной постановке имеет приоритет.
        </p>
      </div>
      <ul className="kb-rows">
        <CheckRow label="ИИ-планировщик (Hermes)" checked={agentPlanner} onChange={setAgentPlanner} />
      </ul>
      <div className="food-block">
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
      <h2 className="kb-group">Любимые — подбор их поднимает</h2>
      <ul className="kb-rows" aria-label="Любимые кухни">
        {CUISINE_OPTIONS.map((code) => (
          <CheckRow key={code} label={cuisineLabel(code)} checked={prefer.includes(code)} onChange={() => setPrefer(toggleCode(prefer, code))} />
        ))}
      </ul>
      <h2 className="kb-group">Нежелательные — подбор их опускает</h2>
      <ul className="kb-rows" aria-label="Нежелательные кухни">
        {CUISINE_OPTIONS.map((code) => (
          <CheckRow key={code} label={cuisineLabel(code)} checked={avoid.includes(code)} onChange={() => setAvoid(toggleCode(avoid, code))} />
        ))}
      </ul>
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
      <ul className="kb-rows" aria-label="Порядок отделов магазина">
        {order.map((code, position) => (
          <li key={code} className="kb-row">
            <span className="kb-row__main">
              <span className="kb-row__title kb-row__title--wrap">
                {formatNum(position + 1)}. {aisleLabel(code)}
              </span>
            </span>
            <span className="food-aisle__move">
              <button type="button" className="cv-iconbtn" aria-label={`Выше: ${aisleLabel(code)}`} disabled={position === 0} onClick={() => setOrder(moveAisle(order, code, -1))}>
                <span aria-hidden="true">↑</span>
              </button>
              <button
                type="button"
                className="cv-iconbtn"
                aria-label={`Ниже: ${aisleLabel(code)}`}
                disabled={position === order.length - 1}
                onClick={() => setOrder(moveAisle(order, code, 1))}
              >
                <span aria-hidden="true">↓</span>
              </button>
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
      <div className="food-block">
        <p className="cv-field__hint">Аллергии — блюда с ними не попадут в план.</p>
      </div>
      <ul className="kb-rows" aria-label="Мои аллергии">
        {ALLERGEN_CODES.map((code) => (
          <CheckRow key={code} label={allergenLabel(code)} checked={allergens.includes(code)} onChange={() => setAllergens(toggleCode(allergens, code))} />
        ))}
      </ul>
    </Section>
  );
}

type DietKind = "never_ingredients" | "dislike_ingredients";

/** Display name of an entry: the dictionary name, or the id when names are missing. */
function dietDisplayName(id: string, refs: ReadonlyArray<FoodIngredientRef>): string {
  return refs.find((ref) => ref.id === id)?.name ?? id;
}

/** «Вернуть» runs one at a time: each adds to what the one before has saved. */
let restoring: Promise<unknown> = Promise.resolve();

/**
 * One editable diet list («не ем» or «не люблю»): the combobox adds, picked
 * products are rows with a «×»; writes ids, shows names.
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
  const list = isNever ? "не ем" : "не люблю";
  const addLabel = isNever ? "Добавить в «не ем»" : "Добавить в «не люблю»";
  const host = useHost();
  const update = useUpdateMyFoodPrefs();
  const ids = isNever ? myPrefs.never_ingredients : myPrefs.dislike_ingredients;
  const refs = isNever ? (myPrefs.never ?? []) : (myPrefs.dislike ?? []);
  const [q, setQ] = useState("");
  const [error, setError] = useState<string | null>(null);
  const fetchMine = useFetchMyFoodPrefs();

  async function saveIds(nextIds: string[]) {
    setError(null);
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

  /**
   * The toast outlives the screen and a save replaces the whole list, so the
   * product is added to what the server holds now, not to what was here.
   */
  async function restore(id: string, name: string) {
    try {
      const fresh = (await fetchMine(workspaceId))[kind];
      if (fresh.includes(id) || (await saveIds([...fresh, id]))) {
        return;
      }
    } catch {
      // Told below: the screen may be closed by now.
    }
    await host.showAlert(`Не удалось вернуть в «${list}»: ${name}`);
  }

  async function remove(id: string, name: string) {
    if (!(await saveIds(ids.filter((item) => item !== id)))) {
      return;
    }
    pushToast(`Убрано из «${list}»: ${name}`, {
      action: {
        label: "Вернуть",
        onPress: () => {
          restoring = restoring.then(() => restore(id, name));
        },
      },
    });
  }

  async function clear() {
    if (await host.showConfirm(`Убрать всё из «${list}»?`)) {
      await saveIds([]);
    }
  }

  return (
    <>
      <h2 className="kb-group">{title}</h2>
      <div className="food-block food-diet">
        <IngredientNameField
          workspaceId={workspaceId}
          label={addLabel}
          placeholder="Начните вводить название продукта."
          name={q}
          onName={setQ}
          onPick={(ref) => {
            setQ("");
            if (!ids.includes(ref.id)) {
              void saveIds([...ids, ref.id]);
            }
          }}
        />
        {error && <Notice tone="error">{error}</Notice>}
        {ids.length === 0 && <p className="cv-field__hint">Пока пусто.</p>}
      </div>
      {ids.length > 0 && (
        <ul className="kb-rows" aria-label={title}>
          {ids.map((id) => {
            const name = dietDisplayName(id, refs);
            return (
              <li key={id} className="kb-row">
                <span className="kb-row__main">
                  <span className="kb-row__title kb-row__title--wrap">{name}</span>
                </span>
                <button type="button" className="cv-iconbtn" aria-label={`Убрать из «${list}»: ${name}`} disabled={update.isPending} onClick={() => void remove(id, name)}>
                  <span aria-hidden="true">×</span>
                </button>
              </li>
            );
          })}
        </ul>
      )}
      <div className="food-block">
        <Button disabled={ids.length === 0 || update.isPending} onClick={() => void clear()}>
          Очистить «{list}»
        </Button>
      </div>
    </>
  );
}

function DietListsSection({ workspaceId, myPrefs }: { workspaceId: string; myPrefs: FoodMemberPrefs }) {
  return (
    <section aria-label="Не ем и не люблю">
      <div className="kb-stack">
        <p className="cv-field__hint">«Не ем» исключает блюда из подбора и поиска, «не люблю» — опускает их ниже.</p>
      </div>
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
    <section aria-label="Запомненные заметки">
      {error && (
        <div className="kb-stack">
          <Notice tone="error">{error}</Notice>
        </div>
      )}
      {myPrefs.notes.length === 0 && (
        <div className="kb-stack">
          <EmptyState title="Заметок пока нет">Причины из оценок и голосовые «запомню» появятся здесь.</EmptyState>
        </div>
      )}
      {myPrefs.notes.length > 0 && (
        <ul className="kb-rows" aria-label="Мои запомненные заметки">
          {myPrefs.notes.map((note) => (
            <li key={note.id} className="kb-row">
              <span className="kb-row__main">
                <span className="kb-row__title kb-row__title--wrap">{note.text}</span>
                <span className="kb-row__sub kb-row__sub--wrap">
                  {noteSourceLabel(note.source)} ·{" "}
                  {new Intl.DateTimeFormat("ru-RU", { day: "numeric", month: "short" }).format(new Date(note.at))}
                  {note.tags.length > 0 && ` · ${note.tags.map(noteTagLabel).join(", ")}`}
                </span>
              </span>
              <button
                type="button"
                className="kb-link kb-link--danger"
                aria-label={`Забыть заметку: ${note.text}`}
                disabled={remove.isPending}
                onClick={() => void forget(note.id, note.text)}
              >
                Забыть
              </button>
            </li>
          ))}
        </ul>
      )}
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
      <ul className="kb-rows">
        <SwitchRow label="План на неделю готов" checked={weeklyOn} onChange={setWeeklyOn} />
      </ul>
      {weeklyOn && (
        <div className="food-block">
          <SelectField label="День недели" value={weeklyDay} onChange={(event) => setWeeklyDay(event.target.value)}>
            {WEEKDAY_OPTIONS.map((day) => (
              <option key={day.value} value={day.value}>
                {day.label}
              </option>
            ))}
          </SelectField>
          <TextField label="Время" type="time" value={weeklyTime} onChange={(event) => setWeeklyTime(event.target.value)} />
          <p className="cv-field__hint">Сейчас: {weekdayLabel(weeklyDay)} {weeklyTime}.</p>
        </div>
      )}
      <ul className="kb-rows">
        <SwitchRow label="Что сегодня готовим" checked={morningOn} onChange={setMorningOn} />
      </ul>
      {morningOn && (
        <div className="food-block">
          <TextField label="Время" type="time" value={morningTime} onChange={(event) => setMorningTime(event.target.value)} />
        </div>
      )}
      <div className="food-block">
        {!weeklyOn && !morningOn && <p className="cv-field__hint">Оба напоминания выключены.</p>}
        {weeklyOn && <p className="cv-field__hint">Недельное: {weeklyAtLabel(formatWeeklyAt(weeklyDay, weeklyTime))}.</p>}
      </div>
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
      {space?.current && (
        <div className="kb-stack">
          <SpaceControls app="food" space={space} />
        </div>
      )}
      {prefs.members.length > 0 && (
        <section aria-label="Участники">
          <h2 className="kb-group">Кто что не ест</h2>
          <ul className="kb-rows" aria-label="Что не едят участники">
            {prefs.members.map((member) => {
              const diet = [
                memberDietText(member.never_ingredients, member.never, "не ест"),
                memberDietText(member.dislike_ingredients, member.dislike, "не любит"),
              ].filter((part) => part !== null);
              return (
                <li key={member.user_id} className="kb-row">
                  <span className="kb-row__main">
                    <span className="kb-row__title kb-row__title--wrap">{member.display_name || "Участник"}</span>
                    <span className="kb-row__sub kb-row__sub--wrap">
                      {member.allergens.length > 0 ? `Аллергии: ${member.allergens.map(allergenLabel).join(", ")}` : "Без аллергий"}
                      {diet.map((part) => ` · ${part}`).join("")}
                    </span>
                  </span>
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

/** The settings screens: the section's coloured strip with «Назад», then the sheet. */
function SettingsScreen({ title, backLabel, onBack, children }: { title: string; backLabel: string; onBack: () => void; children: ReactNode }) {
  const host = useHost();
  return (
    <HeroHeader
      title={title}
      visual={null}
      back={
        host.isTelegram ? undefined : (
          <button type="button" className="cv-iconbtn kb-back" aria-label={backLabel} onClick={onBack}>
            <IconBack />
          </button>
        )
      }
    >
      {children}
    </HeroHeader>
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
  // The root goes back to the week, a subpage to the root.
  const goBack = () => navigateBack(section === null ? "/food" : "/food/settings");
  useHostBackButton(goBack);

  const title = section === null ? "Настройки" : SECTION_TITLES[section];
  const screen = (children: ReactNode) => (
    <SettingsScreen title={title} backLabel={section === null ? "Назад" : "Назад к настройкам"} onBack={goBack}>
      {children}
    </SettingsScreen>
  );

  if (prefs.isPending || myPrefs.isPending) {
    return screen(<Skeleton rows={4} />);
  }
  if (prefs.isError || myPrefs.isError || !prefs.data || !myPrefs.data) {
    return screen(
      <div className="kb-stack">
        <Notice tone="error">
          <span>
            Не удалось загрузить настройки.{" "}
            <button
              type="button"
              className="kb-link"
              onClick={() => {
                void prefs.refetch();
                void myPrefs.refetch();
              }}
            >
              Повторить
            </button>
          </span>
        </Notice>
      </div>,
    );
  }

  const shared = prefs.data;
  const mine = myPrefs.data;

  if (section !== null) {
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
    return screen(body);
  }

  return screen(
    ROOT_GROUPS.map((group) => (
      <section key={group.title} aria-label={group.title}>
        <h2 className="kb-group">{group.title}</h2>
        <ul className="kb-rows">
          {group.rows.map((row) => {
            const Icon = row.icon;
            return (
              <li key={row.id} className="kb-row">
                <span className="kb-row__lead" aria-hidden="true">
                  <Icon size={22} />
                </span>
                <button type="button" className="kb-row__main" onClick={() => navigate(`/food/settings/${row.id}`)}>
                  <span className="kb-row__title">{row.title}</span>
                  {/* A cut list of allergies would read as a shorter one; the rest ends with an ellipsis. */}
                  <span className={`kb-row__sub${row.id === "allergies" || row.id === "diet" ? " kb-row__sub--wrap" : ""}`}>{sectionValue(row.id, shared, mine)}</span>
                </button>
                <span className="kb-row__chevron" aria-hidden="true" />
              </li>
            );
          })}
        </ul>
      </section>
    )),
  );
}
