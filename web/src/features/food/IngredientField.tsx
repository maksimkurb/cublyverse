import { useEffect, useId, useRef, useState } from "react";

import type { FoodIngredientRef, FoodIngredientSuggestion } from "../../api/client";
import { TextField } from "../../ui/controls";
import { useFoodIngredients } from "./data";
import { formatNum } from "./week";
import { unitShort } from "./units";

/** Product name with fuzzy suggestions, and how amounts are read and shown. */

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
