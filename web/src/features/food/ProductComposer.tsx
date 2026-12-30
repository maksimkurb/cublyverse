import { useRef, useState } from "react";

import type { FoodIngredientRef, FoodShoppingManualCreate } from "../../api/client";
import { Chips } from "../../ui/controls";
import { AskField } from "../../ui/fabs";
import { suggestionLabel, useIngredientSuggest } from "./IngredientField";
import { parseShoppingText } from "./lists";

/** Suggestions shown above the field: one line, swiped sideways. */
const MAX_SUGGESTIONS = 6;

/**
 * «Купить» and «Дома» are typed into the bottom bar, like a to-do list: Enter
 * adds the text as it is (the server forgives a small typo). Matching products
 * stand in one line above the field and add in one tap, covering nothing.
 */
export function ProductComposer({
  workspaceId,
  label,
  placeholder,
  submitLabel,
  withAmount = false,
  onAdd,
}: {
  workspaceId: string;
  /** Accessible name of the field. */
  label: string;
  placeholder: string;
  submitLabel: string;
  /**
   * «Дома»: a suggestion also carries the usual amount of the product, shown on
   * it, when the text has no number of its own.
   */
  withAmount?: boolean;
  /** Adds one line; false keeps the text in the field to try again. */
  onAdd: (item: Omit<FoodShoppingManualCreate, "id">) => Promise<boolean>;
}) {
  const [text, setText] = useState("");
  const inputRef = useRef<HTMLInputElement>(null);
  const typed = parseShoppingText(text);
  const { refs } = useIngredientSuggest(workspaceId, typed.name);
  const shown = typed.name === "" ? [] : refs.slice(0, MAX_SUGGESTIONS);

  /** Only an amount the chip shows is ever sent. */
  function usualAmount(ref: FoodIngredientRef) {
    return withAmount && typed.qty === undefined && ref.default_qty !== null && ref.default_unit
      ? { qty: ref.default_qty, unit: ref.default_unit }
      : undefined;
  }

  async function add(item: Omit<FoodShoppingManualCreate, "id">) {
    const before = text;
    // The field is free for the next product at once.
    setText("");
    inputRef.current?.focus();
    if (!(await onAdd(item))) {
      setText((now) => now || before);
    }
  }

  return (
    <AskField
      label={label}
      placeholder={placeholder}
      submitLabel={submitLabel}
      inputRef={inputRef}
      value={text}
      maxLength={200}
      onChange={setText}
      onSubmit={() => void add(typed)}
      above={
        shown.length > 0 ? (
          // Keeps the keyboard open.
          <div onPointerDown={(event) => event.preventDefault()}>
            <Chips
              label="Подсказки продуктов"
              options={shown.map((ref) => {
                const amount = usualAmount(ref);
                return { value: ref.id, label: amount ? `${ref.name} · ${suggestionLabel(amount)}` : ref.name };
              })}
              onChange={(id) => {
                const ref = shown.find((each) => each.id === id);
                if (ref) {
                  void add({ ...typed, ...usualAmount(ref), name: ref.name, ingredient_id: ref.id });
                }
              }}
            />
          </div>
        ) : undefined
      }
    />
  );
}
