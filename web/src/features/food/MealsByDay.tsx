import type { FoodPlannedMeal } from "../../api/client";
import { DAY_FULL_LABELS, DAY_SHORT_LABELS, PLANNED_MEALS, normalizeMealDays, toggleMealDay } from "./prefs";
import { mealLabel } from "./week";

/**
 * Per-day meal schedule editor: seven compact rows (Monday..Sunday), each
 * a button-group of Завтрак/Обед/Ужин toggles. Snack is not scheduled
 * here — it is placed on demand from the week screen. An empty row is a
 * day off («выходной»).
 */
export function MealsByDayEditor({
  value,
  onChange,
}: {
  value: ReadonlyArray<ReadonlyArray<FoodPlannedMeal>>;
  onChange: (next: FoodPlannedMeal[][]) => void;
}) {
  const days = normalizeMealDays(value);
  return (
    <div className="food-mealsdays" role="group" aria-label="Приёмы пищи по дням недели">
      {days.map((meals, index) => (
        <div key={index} className="food-mealsday" role="group" aria-label={`Приёмы пищи: ${DAY_FULL_LABELS[index]}`}>
          <span className="food-mealsday__label">{DAY_SHORT_LABELS[index]}</span>
          <div className="cv-segmented food-mealsday__toggles">
            {PLANNED_MEALS.map((meal) => {
              const pressed = meals.includes(meal);
              return (
                <button
                  key={meal}
                  type="button"
                  className="cv-segmented__item"
                  aria-pressed={pressed}
                  aria-label={`${DAY_FULL_LABELS[index]}: ${mealLabel(meal).toLowerCase()}`}
                  onClick={() => onChange(toggleMealDay(days, index, meal))}
                >
                  {mealLabel(meal)}
                </button>
              );
            })}
          </div>
          {meals.length === 0 && <span className="food-mealsday__off">выходной</span>}
        </div>
      ))}
    </div>
  );
}
