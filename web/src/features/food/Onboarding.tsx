import { useState } from "react";

import type { FoodMemberPrefs, FoodPlannedMeal, FoodPrefs } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, EmptyState, Notice, TextField } from "../../ui/controls";
import { HeroHeader } from "../../ui/HeroHeader";
import { allergenLabel, cuisineLabel, equipmentLabel } from "./catalog";
import { useUpdateFoodPrefs, useUpdateMyFoodPrefs, type FoodMyPrefsBody, type FoodPrefsBody } from "./data";
import { MealsByDayEditor } from "./MealsByDay";
import { CheckRow } from "./OptionRows";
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

import "../../ui/rows.css";
import "./food.css";
import "./recipe.css";

const SCREEN_TITLE = "Настройка кухни";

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
        <HeroHeader title={SCREEN_TITLE} visual={null}>
          <section aria-label="Настройка завершена" className="kb-stack">
            <EmptyState title="Готово!">Ответы сохранены, их можно изменить в настройках.</EmptyState>
            <Button variant="primary" big block onClick={onDone}>
              Перейти к неделе
            </Button>
          </section>
        </HeroHeader>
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
    <HeroHeader title={SCREEN_TITLE} visual={null}>
      <section aria-label="Первый запуск: настройка">
        <div className="kb-stack">
          <p className="cv-field__hint">Расскажите о своей кухне — первая неделя подойдёт сразу.</p>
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
        </div>
        <h2 className="kb-group">{STEP_TITLES[step]}</h2>

        {step === "equipment" && (
          <>
            <div className="food-block">
              <p className="cv-field__hint">Посуда, которая у вас есть</p>
            </div>
            <ul className="kb-rows" aria-label="Посуда, которая у вас есть">
              {EQUIPMENT_OPTIONS.map((code) => (
                <CheckRow
                  key={code}
                  label={equipmentLabel(code)}
                  checked={equipment.includes(code)}
                  onChange={() => setEquipment(toggleCode(equipment, code))}
                />
              ))}
            </ul>
          </>
        )}

        {step === "meals" && (
          <div className="food-block">
            <p className="cv-field__hint">Когда готовим по дням недели</p>
            <MealsByDayEditor value={mealDays} onChange={setMealDays} />
            <p className="cv-field__hint">День без единого приёма — выходной: готовки в этот день подбор не планирует.</p>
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
          </div>
        )}

        {step === "cuisines" && (
          <>
            <div className="food-block">
              <p className="cv-field__hint">Кухни, которые любите</p>
            </div>
            <ul className="kb-rows" aria-label="Кухни, которые любите">
              {CUISINE_OPTIONS.map((code) => (
                <CheckRow
                  key={code}
                  label={cuisineLabel(code)}
                  checked={cuisinesPrefer.includes(code)}
                  onChange={() => setCuisinesPrefer(toggleCode(cuisinesPrefer, code))}
                />
              ))}
            </ul>
            <div className="food-block">
              <p className="cv-field__hint">Нежелательные кухни — в настройках.</p>
            </div>
          </>
        )}

        {step === "allergies" && (
          <>
            <div className="food-block">
              <p className="cv-field__hint">Аллергии — блюда с ними не попадут в план</p>
            </div>
            <ul className="kb-rows" aria-label="Аллергии">
              {ALLERGEN_CODES.map((code) => (
                <CheckRow
                  key={code}
                  label={allergenLabel(code)}
                  checked={allergens.includes(code)}
                  onChange={() => setAllergens(toggleCode(allergens, code))}
                />
              ))}
            </ul>
          </>
        )}

        <div className="kb-stack">
          {fieldError && <Notice tone="error">{fieldError}</Notice>}
          {error && (
            <Notice tone="error">
              <span>{error}</span>
            </Notice>
          )}
          <Button variant="primary" big block loading={busy} onClick={() => void next(true)}>
            {last ? "Готово" : "Продолжить"}
          </Button>
          <Button block disabled={busy} onClick={() => void next(false)}>
            Пропустить
          </Button>
        </div>
      </section>
    </HeroHeader>
  );
}
