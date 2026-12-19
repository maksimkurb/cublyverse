import { useEffect, useId, useRef, useState } from "react";

import type { FoodIngredientRef, FoodIngredientSuggestion } from "../../api/client";
import { Button, SelectField, TextField } from "../../ui/controls";
import { useFoodIngredients } from "./data";
import { formatNum } from "./week";
import { lookupUnit, unitOptions, unitShort } from "./units";

/**
 * Ingredient picker of the «Дома» and «Купить» add forms (WebApp rework,
 * item 13): a combobox with fuzzy suggestions, quick quantity chips from the
 * server-side defaults, and a unit group button. Free text stays allowed;
 * picking a product pins its `ingredient_id` and preselects the default
 * amount.
 */

/** Decimal input with a comma: undefined means empty, NaN means invalid. */
export function parseQtyInput(raw: string): number | undefined {
  const trimmed = raw.trim();
  if (trimmed === "") {
    return undefined;
  }
  const value = Number(trimmed.replace(",", "."));
  return Number.isFinite(value) && value >= 0 ? value : NaN;
}

/** Debounced dictionary lookup for the combobox. */
export function useIngredientSuggest(workspaceId: string, q: string): { refs: FoodIngredientRef[]; loading: boolean } {
  const [debounced, setDebounced] = useState(q);
  useEffect(() => {
    const timer = window.setTimeout(() => setDebounced(q), 300);
    return () => window.clearTimeout(timer);
  }, [q]);
  const trimmed = debounced.trim();
  const found = useFoodIngredients(workspaceId, trimmed, trimmed !== "");
  return { refs: found.data ?? [], loading: found.isFetching };
}

/** Russian hint of a suggestion: «1 л», «10 шт». */
export function suggestionLabel(chip: Pick<FoodIngredientSuggestion, "qty" | "unit">): string {
  const shown = chip.unit ? unitShort(chip.unit) : "";
  return shown !== "" ? `${formatNum(chip.qty)} ${shown}` : formatNum(chip.qty);
}

/** Quick quantity chips; `immediate` turns each chip into a one-tap add. */
export function QtyChips({
  suggestions,
  onPick,
  qty,
  unit,
  immediate = false,
  disabled = false,
}: {
  suggestions: FoodIngredientSuggestion[];
  onPick: (chip: FoodIngredientSuggestion) => void;
  qty?: string;
  unit?: string;
  immediate?: boolean;
  disabled?: boolean;
}) {
  if (suggestions.length === 0) {
    return null;
  }
  return (
    <div className="cv-qtychips" role="group" aria-label="Быстрое количество">
      {suggestions.map((chip, index) => (
        <button
          key={`${chip.qty}-${chip.unit}-${index}`}
          type="button"
          className="cv-btn cv-btn--s"
          aria-pressed={immediate ? undefined : qty !== undefined && Number(qty) === chip.qty && unit === chip.unit}
          aria-label={immediate ? `Добавить ${suggestionLabel(chip)}` : `Взять ${suggestionLabel(chip)}`}
          disabled={disabled}
          onClick={() => onPick(chip)}
        >
          {suggestionLabel(chip)}
        </button>
      ))}
    </div>
  );
}

/** Sensible quick suggestions when the dictionary has no defaults: шт / г / кг / л. */
export const FALLBACK_QUICK_SUGGESTIONS: FoodIngredientSuggestion[] = [
  { qty: 1, unit: "pcs" },
  { qty: 500, unit: "g" },
  { qty: 1, unit: "kg" },
  { qty: 1, unit: "l" },
];

/** Quick chips of a picked product, or the derived fallback for free text. */
export function quickSuggestionsFor(ref: FoodIngredientRef | null): FoodIngredientSuggestion[] {
  if (ref && ref.suggestions.length > 0) {
    return ref.suggestions;
  }
  if (ref && ref.default_qty !== null && ref.default_qty !== undefined && ref.default_unit) {
    return [{ qty: ref.default_qty, unit: ref.default_unit }];
  }
  return FALLBACK_QUICK_SUGGESTIONS;
}

/**
 * Step of the −/+ quantity buttons. Mass and volume quantities scale with the
 * current number (1 → 10 → 50 → 100), while count units always step by one.
 */
export function qtyStep(unit: string, current = 0): number {
  const trimmed = unit.trim();
  const code = trimmed === "" ? "" : (lookupUnit(trimmed) ?? trimmed);
  if (code !== "g" && code !== "kg" && code !== "ml" && code !== "l") {
    return 1;
  }
  const value = Number.isFinite(current) ? Math.abs(current) : 0;
  if (value < 10) {
    return 1;
  }
  if (value < 100) {
    return 10;
  }
  if (value < 500) {
    return 50;
  }
  return 100;
}

function formatQtyValue(value: number): string {
  const rounded = Math.round(value * 100) / 100;
  return Number.isInteger(rounded) ? String(rounded) : String(rounded).replace(".", ",");
}

/** Applies one ± step to a quantity input string, never going below zero. */
export function stepQtyValue(current: string, unit: string, direction: 1 | -1): string {
  const parsed = parseQtyInput(current);
  const base = parsed === undefined || Number.isNaN(parsed) ? 0 : parsed;
  return formatQtyValue(Math.max(0, base + direction * qtyStep(unit, base)));
}

/**
 * Quantity input with «−» and «+» buttons on its sides. The step follows the
 * unit and current magnitude: mass/volume scale 1 → 10 → 50 → 100, counts
 * stay at 1.
 */
export function QtyStepperField({
  label,
  value,
  unit,
  placeholder,
  hideLabel = false,
  onChange,
}: {
  label: string;
  value: string;
  unit: string;
  placeholder?: string;
  hideLabel?: boolean;
  onChange: (value: string) => void;
}) {
  const id = useId();
  return (
    <div className="cv-field">
      <label className={hideLabel ? "cv-sr-only" : "cv-field__label"} htmlFor={id}>
        {label}
      </label>
      <div className="cv-qty-stepper">
        <Button
          size="s"
          variant="ghost"
          className="cv-qty-stepper__step"
          aria-label={`Меньше: ${label}`}
          onClick={() => onChange(stepQtyValue(value, unit, -1))}
        >
          −
        </Button>
        <input
          id={id}
          className="cv-input cv-qty-stepper__input"
          inputMode="decimal"
          value={value}
          placeholder={placeholder}
          onChange={(event) => onChange(event.target.value)}
        />
        <Button
          size="s"
          variant="ghost"
          className="cv-qty-stepper__step"
          aria-label={`Больше: ${label}`}
          onClick={() => onChange(stepQtyValue(value, unit, 1))}
        >
          +
        </Button>
      </div>
    </div>
  );
}

/** Unit dropdown: г/кг/мл/л/шт plus the row's unit when it is another one. */
export function UnitField({
  label,
  value,
  onChange,
  hideLabel = false,
}: {
  label: string;
  value: string;
  onChange: (code: string) => void;
  hideLabel?: boolean;
}) {
  return (
    <SelectField label={label} value={value} hideLabel={hideLabel} onChange={(event) => onChange(event.target.value)}>
      <option value="">Без единицы</option>
      {unitOptions(value).map((option) => (
        <option key={option.value} value={option.value}>
          {option.label}
        </option>
      ))}
    </SelectField>
  );
}

/**
 * Product name with a suggestion dropdown. The whole row is the tap target
 * with a clear «+» affordance (item 9); Escape closes, arrows move, Enter
 * picks, free text stays.
 */
export function IngredientNameField({
  workspaceId,
  label,
  placeholder,
  name,
  onName,
  onPick,
  hideLabel = false,
}: {
  workspaceId: string;
  label: string;
  placeholder: string;
  name: string;
  onName: (name: string) => void;
  onPick: (ref: FoodIngredientRef) => void;
  hideLabel?: boolean;
}) {
  const { refs, loading } = useIngredientSuggest(workspaceId, name);
  const listId = `${useId()}-suggest`;
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(0);
  const boxRef = useRef<HTMLDivElement>(null);
  const shown = open && name.trim() !== "" && refs.length > 0;

  useEffect(() => {
    setActive(0);
    if (refs.length > 0 && name.trim() !== "") {
      setOpen(true);
    }
  }, [refs, name]);

  useEffect(() => {
    function onPointer(event: PointerEvent) {
      if (boxRef.current && !boxRef.current.contains(event.target as Node)) {
        setOpen(false);
      }
    }
    window.addEventListener("pointerdown", onPointer);
    return () => window.removeEventListener("pointerdown", onPointer);
  }, []);

  function pick(ref: FoodIngredientRef) {
    setOpen(false);
    onPick(ref);
  }

  return (
    <div className="cv-combo" ref={boxRef}>
      <TextField
        label={label}
        hideLabel={hideLabel}
        value={name}
        maxLength={200}
        placeholder={placeholder}
        autoComplete="off"
        role="combobox"
        aria-expanded={shown}
        aria-controls={listId}
        aria-activedescendant={shown ? `${listId}-${active}` : undefined}
        onChange={(event) => onName(event.target.value)}
        onFocus={() => {
          if (refs.length > 0) {
            setOpen(true);
          }
        }}
        onKeyDown={(event) => {
          if (event.key === "Escape") {
            setOpen(false);
          } else if (event.key === "ArrowDown" && shown) {
            event.preventDefault();
            setActive((current) => (current + 1) % refs.length);
          } else if (event.key === "ArrowUp" && shown) {
            event.preventDefault();
            setActive((current) => (current - 1 + refs.length) % refs.length);
          } else if (event.key === "Enter" && shown) {
            const ref = refs[active];
            if (ref) {
              event.preventDefault();
              pick(ref);
            }
          }
        }}
      />
      {shown && (
        <ul className="cv-combo__list" id={listId} role="listbox" aria-label="Подсказки продуктов">
          {refs.map((ref, index) => (
            <li key={ref.id} role="option" id={`${listId}-${index}`} aria-selected={index === active}>
              <button
                type="button"
                className="cv-combo__item"
                aria-selected={index === active}
                aria-label={`Выбрать ${ref.name}`}
                onMouseDown={(event) => event.preventDefault()}
                onClick={() => pick(ref)}
                onMouseEnter={() => setActive(index)}
              >
                <span className="cv-combo__plus" aria-hidden="true">
                  +
                </span>
                <span className="cv-combo__name">{ref.name}</span>
                {ref.default_qty !== null && ref.default_qty !== undefined && ref.default_unit ? (
                  <span className="cv-combo__hint">
                    {suggestionLabel({ qty: ref.default_qty, unit: ref.default_unit })}
                  </span>
                ) : loading ? (
                  <span className="cv-combo__hint">…</span>
                ) : null}
              </button>
            </li>
          ))}
        </ul>
      )}
    </div>
  );
}
