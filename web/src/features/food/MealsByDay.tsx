import type { FoodPlannedMeal } from "../../api/client";
import { Chips } from "../../ui/controls";
import { DAY_FULL_LABELS, DAY_SHORT_LABELS, PLANNED_MEALS, normalizeMealDays } from "./prefs";
import { mealLabel } from "./week";

/**
 * Per-day meal schedule editor: seven compact rows (Monday..Sunday), each
 * with Завтрак/Обед/Ужин chips. Snack is not scheduled here — it is placed on
 * demand from the week screen. An empty row is a day off; it stays visually
 * empty without an extra label.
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
        <div key={index} className="food-mealsday">
          <span className="food-mealsday__label" aria-hidden="true">
            {DAY_SHORT_LABELS[index]}
          </span>
          <Chips
            multiple
            columns={3}
            label={`Приёмы пищи: ${DAY_FULL_LABELS[index]}`}
            value={meals}
            options={PLANNED_MEALS.map((meal) => ({
              value: meal,
              label: mealLabel(meal),
              ariaLabel: `${DAY_FULL_LABELS[index]}: ${mealLabel(meal).toLowerCase()}`,
            }))}
            onChange={(next) => onChange(days.map((day, at) => (at === index ? next : day)))}
          />
        </div>
      ))}
    </div>
  );
}
