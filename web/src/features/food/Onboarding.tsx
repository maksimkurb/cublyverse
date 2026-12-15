import { useState } from "react";

import type { FoodMemberPrefs, FoodPlannedMeal, FoodPrefs } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, Checkbox, Notice, TextField } from "../../ui/controls";
import { allergenLabel, cuisineLabel, equipmentLabel } from "./catalog";
import { useUpdateFoodPrefs, useUpdateMyFoodPrefs, type FoodMyPrefsBody, type FoodPrefsBody } from "./data";
import { MealsByDayEditor } from "./MealsByDay";
import {
  ALLERGEN_CODES,
  CUISINE_OPTIONS,
  EQUIPMENT_OPTIONS,
  needsPersonalOnboarding,
  needsSharedOnboarding,
  normalizeMealDays,
  toggleCode,
} from "./prefs";
import { browserTimeZone } from "./week";

/** One checkbox with a text label; the box itself carries the accessible name. */
function CheckRow({ label, checked, onChange }: { label: string; checked: boolean; onChange: (next: boolean) => void }) {
  return (
    <label className="food-checkrow">
      <Checkbox checked={checked} onCheckedChange={onChange} aria-label={label} />
      <span className="food-checkrow__label">{label}</span>
    </label>
  );
}

type StepId = "equipment" | "meals" | "cuisines" | "allergies";

const STEP_TITLES: Record<StepId, string> = {
  equipment: "Что на кухне",
  meals: "Когда готовим",
  cuisines: "Какие кухни любим",
  allergies: "Ваши аллергии",
};

function stepsFor(prefs: FoodPrefs, myPrefs: FoodMemberPrefs | null): StepId[] {
  const steps: StepId[] = [];
  if (needsSharedOnboarding(prefs)) {
    steps.push("equipment", "meals", "cuisines");
  }
  if (myPrefs && needsPersonalOnboarding(myPrefs)) {
    steps.push("allergies");
  }
  return steps;
}

/**
 * First-run survey: at most four screens, every one skippable. Shared screens
 * show only while the shared part waits, so a second member answers just the
 * personal questions. Finishing (even by skipping everything) writes the
 * browser time zone and marks the questionnaire done; afterwards the screen
 * offers «Перейти к неделе».
 */
export function Onboarding({
  workspaceId,
  prefs,
  myPrefs,
  onDone,
}: {
  workspaceId: string;
  prefs: FoodPrefs;
  myPrefs: FoodMemberPrefs | null;
  onDone: () => void;
}) {
  const host = useHost();
  const updatePrefs = useUpdateFoodPrefs();
  const updateMyPrefs = useUpdateMyFoodPrefs();
  const steps = stepsFor(prefs, myPrefs);
  const [index, setIndex] = useState(0);
  const [finished, setFinished] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  const [equipment, setEquipment] = useState<ReadonlyArray<string>>(prefs.equipment);
  const [mealDays, setMealDays] = useState<FoodPlannedMeal[][]>(() => normalizeMealDays(prefs.meals.days));
  const [weekdayMax, setWeekdayMax] = useState(String(prefs.weekday_max_min));
  const [weekendMax, setWeekendMax] = useState(String(prefs.weekend_max_min));
  const [cuisinesPrefer, setCuisinesPrefer] = useState<ReadonlyArray<string>>(prefs.cuisines_prefer);
  const [allergens, setAllergens] = useState<ReadonlyArray<string>>(myPrefs?.allergens ?? []);
  const [fieldError, setFieldError] = useState<string | null>(null);

  if (steps.length === 0 || finished) {
    if (finished) {
      return (
        <section aria-label="Настройка завершена">
          <p className="page__state">Готово! Ответы сохранены, их можно изменить в настройках.</p>
          <Button variant="primary" block onClick={onDone}>
            Перейти к неделе
          </Button>
        </section>
      );
    }
    return null;
  }

  const step = steps[index];
  const last = index === steps.length - 1;

  async function saveStep(current: StepId): Promise<boolean> {
    setError(null);
    setFieldError(null);
    try {
      if (current === "equipment") {
        const body: FoodPrefsBody = { equipment: [...equipment] };
        await updatePrefs.mutateAsync({ params: { path: { id: workspaceId } }, body });
      } else if (current === "meals") {
        const weekday = Number(weekdayMax);
        const weekend = Number(weekendMax);
        if (!Number.isInteger(weekday) || weekday < 1 || weekday > 1440) {
          setFieldError("Время в будни — от 1 до 1440 минут.");
          return false;
        }
        if (!Number.isInteger(weekend) || weekend < 1 || weekend > 1440) {
          setFieldError("Время в выходные — от 1 до 1440 минут.");
          return false;
        }
        const body: FoodPrefsBody = {
          meals: { days: mealDays.map((day) => [...day]) },
          weekday_max_min: weekday,
          weekend_max_min: weekend,
        };
        await updatePrefs.mutateAsync({ params: { path: { id: workspaceId } }, body });
      } else if (current === "cuisines") {
        const body: FoodPrefsBody = { cuisines_prefer: [...cuisinesPrefer] };
        await updatePrefs.mutateAsync({ params: { path: { id: workspaceId } }, body });
      } else {
        const body: FoodMyPrefsBody = { allergens: [...allergens] };
        await updateMyPrefs.mutateAsync({ params: { path: { id: workspaceId } }, body });
      }
      host.haptic("selection");
      return true;
    } catch (cause) {
      host.haptic("error");
      setError(`Не удалось сохранить: ${describeApiError(cause)}`);
      return false;
    }
  }

  async function finalize(): Promise<boolean> {
    setError(null);
    setBusy(true);
    try {
      if (needsSharedOnboarding(prefs)) {
        const body: FoodPrefsBody = { timezone: browserTimeZone(), onboarded: true };
        await updatePrefs.mutateAsync({ params: { path: { id: workspaceId } }, body });
      }
      if (myPrefs && needsPersonalOnboarding(myPrefs)) {
        const body: FoodMyPrefsBody = { onboarded: true };
        await updateMyPrefs.mutateAsync({ params: { path: { id: workspaceId } }, body });
      }
      host.haptic("success");
      setFinished(true);
      return true;
    } catch (cause) {
      host.haptic("error");
      setError(`Не удалось завершить опрос: ${describeApiError(cause)}`);
      return false;
    } finally {
      setBusy(false);
    }
  }

  async function next(saved: boolean) {
    if (saved && !(await saveStep(step))) {
      return;
    }
    if (last) {
      await finalize();
    } else {
      setIndex(index + 1);
    }
  }

  return (
    <section aria-label="Первый запуск: настройка">
      <p className="page__state">Расскажите о своей кухне — первая неделя подойдёт сразу.</p>
      <div
        className="food-onboarding__progress"
        role="progressbar"
        aria-valuenow={index + 1}
        aria-valuemin={1}
        aria-valuemax={steps.length}
        aria-label={`Шаг ${index + 1} из ${steps.length}`}
      >
        {steps.map((stepId, stepIndex) => (
          <span key={stepId} className={`food-onboarding__seg${stepIndex <= index ? " is-done" : ""}`} aria-hidden="true" />
        ))}
      </div>
      <h2 className="page__subtitle">{STEP_TITLES[step]}</h2>

      {step === "equipment" && (
        <fieldset className="food-prefs__group">
          <legend className="cv-field__label">Посуда, которая у вас есть</legend>
          {EQUIPMENT_OPTIONS.map((code) => (
            <CheckRow
              key={code}
              label={equipmentLabel(code)}
              checked={equipment.includes(code)}
              onChange={() => setEquipment(toggleCode(equipment, code))}
            />
          ))}
        </fieldset>
      )}

      {step === "meals" && (
        <>
          <fieldset className="food-prefs__group">
            <legend className="cv-field__label">Когда готовим по дням недели</legend>
            <MealsByDayEditor value={mealDays} onChange={setMealDays} />
            <p className="cv-field__hint">День без единого приёма — выходной: готовки в этот день подбор не планирует.</p>
          </fieldset>
          <TextField
            label="Времени на готовку в будни, минут"
            inputMode="numeric"
            value={weekdayMax}
            onChange={(event) => setWeekdayMax(event.target.value)}
          />
          <TextField
            label="Времени на готовку в выходные, минут"
            inputMode="numeric"
            value={weekendMax}
            onChange={(event) => setWeekendMax(event.target.value)}
          />
        </>
      )}

      {step === "cuisines" && (
        <fieldset className="food-prefs__group">
          <legend className="cv-field__label">Кухни, которые любите</legend>
          {CUISINE_OPTIONS.map((code) => (
            <CheckRow
              key={code}
              label={cuisineLabel(code)}
              checked={cuisinesPrefer.includes(code)}
              onChange={() => setCuisinesPrefer(toggleCode(cuisinesPrefer, code))}
            />
          ))}
          <p className="cv-field__hint">Нежелательные кухни — в настройках.</p>
        </fieldset>
      )}

      {step === "allergies" && (
        <fieldset className="food-prefs__group">
          <legend className="cv-field__label">Аллергии — блюда с ними не попадут в план</legend>
          {ALLERGEN_CODES.map((code) => (
            <CheckRow
              key={code}
              label={allergenLabel(code)}
              checked={allergens.includes(code)}
              onChange={() => setAllergens(toggleCode(allergens, code))}
            />
          ))}
        </fieldset>
      )}

      {fieldError && <Notice tone="error">{fieldError}</Notice>}
      {error && (
        <Notice tone="error">
          <span>{error}</span>
        </Notice>
      )}

      <div className="food-prefs__actions">
        <Button variant="primary" loading={busy} onClick={() => void next(true)}>
          {last ? "Готово" : "Продолжить"}
        </Button>
        <Button variant="ghost" disabled={busy} onClick={() => void next(false)}>
          Пропустить
        </Button>
      </div>
    </section>
  );
}
