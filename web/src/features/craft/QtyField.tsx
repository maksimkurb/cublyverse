import { Chips, Stepper } from "../../ui/controls";
import { stepQty, unitDisplay } from "./format";

/** The weights beads are usually bought and used by. */
const GRAM_STEPS = [-50, -10, -5, 5, 10, 50];
const GRAM_OPTIONS = GRAM_STEPS.map((delta) => ({ value: delta, label: delta > 0 ? `+${delta}` : `−${-delta}` }));

/**
 * A quantity with − and + beside it; grams also get buttons for the usual
 * weights. Nothing is saved until the form is.
 */
export function QtyField({
  label,
  unit,
  value,
  disabled,
  onChange,
}: {
  label: string;
  unit: string;
  value: string;
  disabled?: boolean;
  onChange: (value: string) => void;
}) {
  const step = (delta: number) => onChange(stepQty(value, delta));
  return (
    <div className="qty-field">
      <Stepper
        label={label}
        value={value}
        disabled={disabled}
        decrementLabel="Уменьшить на 1"
        incrementLabel="Увеличить на 1"
        unit={unit}
        units={[{ value: unit, label: unitDisplay(unit) }]}
        step={1}
        onChange={onChange}
        onUnitChange={() => {}}
      />
      {unitDisplay(unit) === "г" && (
        <Chips label="Изменить на несколько граммов" columns={GRAM_OPTIONS.length} options={GRAM_OPTIONS} disabled={disabled} onChange={step} />
      )}
    </div>
  );
}
