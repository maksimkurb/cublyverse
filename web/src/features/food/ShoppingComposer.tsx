import { useRef, useState } from "react";

import type { FoodShoppingManualCreate } from "../../api/client";
import { AskField } from "../../ui/fabs";
import { useIngredientSuggest } from "./IngredientField";
import { parseShoppingText } from "./lists";

/** Suggestions shown above the field: one line, swiped sideways. */
const MAX_SUGGESTIONS = 6;

/**
 * The shopping list is typed into the bottom bar, like a to-do list: Enter
 * adds the text as it is (the server forgives a small typo). Matching products
 * stand in one line above the field and add in one tap, covering nothing.
 */
export function ShoppingComposer({
  workspaceId,
  onAdd,
}: {
  workspaceId: string;
  /** Adds one line; false keeps the text in the field to try again. */
  onAdd: (item: Omit<FoodShoppingManualCreate, "id">) => Promise<boolean>;
}) {
  const [text, setText] = useState("");
  const inputRef = useRef<HTMLInputElement>(null);
  const typed = parseShoppingText(text);
  const { refs } = useIngredientSuggest(workspaceId, typed.name);
  const shown = typed.name === "" ? [] : refs.slice(0, MAX_SUGGESTIONS);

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
      label="Что купить"
      placeholder="Добавить продукт…"
      submitLabel="Добавить в «Купить»"
      inputRef={inputRef}
      value={text}
      maxLength={200}
      onChange={setText}
      onSubmit={() => void add(typed)}
      above={
        shown.length > 0 ? (
          <div className="food-suggest" role="group" aria-label="Подсказки продуктов">
            {shown.map((ref) => (
              <button
                key={ref.id}
                type="button"
                className="food-suggest__chip"
                // Keeps the keyboard open.
                onPointerDown={(event) => event.preventDefault()}
                onClick={() => void add({ ...typed, name: ref.name, ingredient_id: ref.id })}
              >
                {ref.name}
              </button>
            ))}
          </div>
        ) : undefined
      }
    />
  );
}
