import { useState } from "react";

import type { FoodRecipeCard } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { useHost } from "../../host/HostContext";
import { Button, Checkbox, Notice, Sheet, TextAreaField, TextField } from "../../ui/controls";
import { equipmentLabel } from "./catalog";
import { useCreateFoodRecipe, useFoodPrefs, useUpdateFoodRecipe } from "./data";

const EQUIPMENT_OPTIONS = [
  "stove",
  "oven",
  "microwave",
  "multicooker",
  "blender",
  "mixer",
  "kazan",
  "grill",
  "airfryer",
  "pressure_cooker",
  "steamer",
  "deep_fryer",
  "food_processor",
  "wok",
  "bread_maker",
] as const;

/** Splits a textarea into non-empty trimmed lines. */
function splitLines(value: string): string[] {
  return value
    .split("\n")
    .map((line) => line.trim())
    .filter((line) => line !== "");
}

/** Parses an optional integer field; empty means absent. */
function parseOptionalInt(value: string): number | null {
  const trimmed = value.trim().replace(",", ".");
  if (trimmed === "") {
    return null;
  }
  const parsed = Number(trimmed);
  return Number.isInteger(parsed) && parsed > 0 ? parsed : NaN;
}

/**
 * Own-recipe form: title, portions, ingredients as lines, steps, time and
 * equipment. Create omits the equipment when nothing is checked (the server
 * detects it from the text); edit replaces the whole set.
 */
export function OwnRecipeForm({
  workspaceId,
  recipe = null,
  onClose,
  onSaved,
}: {
  workspaceId: string;
  recipe?: FoodRecipeCard | null;
  onClose: () => void;
  onSaved: (recipeId: string) => void;
}) {
  const host = useHost();
  const prefs = useFoodPrefs(workspaceId);
  const create = useCreateFoodRecipe();
  const update = useUpdateFoodRecipe();
  const [title, setTitle] = useState(recipe?.title ?? "");
  const [description, setDescription] = useState(recipe?.description ?? "");
  const [servings, setServings] = useState(String(recipe?.base_servings ?? prefs.data?.servings ?? 4));
  const [totalMin, setTotalMin] = useState(recipe?.total_min === null || recipe?.total_min === undefined ? "" : String(recipe.total_min));
  const [ingredients, setIngredients] = useState((recipe?.ingredients ?? []).map((line) => line.raw).join("\n"));
  const [steps, setSteps] = useState((recipe?.steps ?? []).map((step) => step.text).join("\n"));
  const [equipment, setEquipment] = useState<string[]>(recipe ? [...recipe.equipment] : []);
  const [failed, setFailed] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  function toggleEquipment(code: string, checked: boolean) {
    setEquipment((current) => (checked ? [...current, code] : current.filter((item) => item !== code)));
  }

  async function submit() {
    const name = title.trim();
    const lines = splitLines(ingredients);
    const servingsValue = parseOptionalInt(servings);
    const totalValue = totalMin.trim() === "" ? null : parseOptionalInt(totalMin);
    if (name === "") {
      setFailed("Название обязательно.");
      return;
    }
    if (lines.length === 0) {
      setFailed("Добавьте хотя бы одну строку ингредиентов.");
      return;
    }
    if (servingsValue === null || Number.isNaN(servingsValue) || servingsValue < 1 || servingsValue > 100) {
      setFailed("Порций — число от 1 до 100.");
      return;
    }
    if (totalValue !== null && (Number.isNaN(totalValue) || totalValue < 1 || totalValue > 1440)) {
      setFailed("Время — число минут от 1 до 1440 или пусто.");
      return;
    }
    setBusy(true);
    setFailed(null);
    try {
      if (recipe) {
        const done = await update.mutateAsync({
          params: { path: { id: workspaceId, rid: recipe.id } },
          body: {
            title: name,
            description: description.trim() === "" ? undefined : description.trim(),
            servings: servingsValue,
            ...(totalValue === null ? {} : { total_min: totalValue }),
            ingredients: lines,
            steps: splitLines(steps),
            equipment,
          },
        });
        host.haptic("success");
        onSaved(done.id);
      } else {
        const done = await create.mutateAsync({
          params: { path: { id: workspaceId } },
          body: {
            title: name,
            ...(description.trim() === "" ? {} : { description: description.trim() }),
            servings: servingsValue,
            ...(totalValue === null ? {} : { total_min: totalValue }),
            ingredients: lines,
            ...(splitLines(steps).length === 0 ? {} : { steps: splitLines(steps) }),
            ...(equipment.length === 0 ? {} : { equipment }),
          },
        });
        host.haptic("success");
        onSaved(done.id);
      }
    } catch (cause) {
      host.haptic("error");
      setFailed(describeApiError(cause));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Sheet title={recipe ? "Изменить свой рецепт" : "Новый рецепт"} onClose={onClose}>
      <div className="cv-form">
        {failed !== null && (
          <Notice tone="error">
            <span>{failed}</span>
          </Notice>
        )}
        <TextField label="Название" placeholder="Бабушкины щи" maxLength={200} value={title} onChange={(event) => setTitle(event.target.value)} />
        <TextAreaField label="Описание" hint="Необязательно" value={description} maxLength={5000} onChange={(event) => setDescription(event.target.value)} />
        <TextField label="Порций" inputMode="numeric" value={servings} onChange={(event) => setServings(event.target.value)} />
        <TextField label="Время, мин" hint="Необязательно" inputMode="numeric" value={totalMin} onChange={(event) => setTotalMin(event.target.value)} />
        <TextAreaField
          label="Ингредиенты, каждый с новой строки"
          hint="Например: свекла 300 г, соль по вкусу — распознаются как в каталоге"
          value={ingredients}
          onChange={(event) => setIngredients(event.target.value)}
        />
        <TextAreaField label="Шаги, каждый с новой строки" hint="Необязательно" value={steps} onChange={(event) => setSteps(event.target.value)} />
        <fieldset className="food-equipment">
          <legend className="cv-field__label">Посуда</legend>
          <div className="food-equipment__list" role="group" aria-label="Нужная посуда">
            {EQUIPMENT_OPTIONS.map((code) => (
              <label key={code} className="food-check">
                <Checkbox checked={equipment.includes(code)} onCheckedChange={(checked) => toggleEquipment(code, checked)} aria-label={equipmentLabel(code)} />
                <span>{equipmentLabel(code)}</span>
              </label>
            ))}
          </div>
          <p className="cv-field__hint">Ничего не отмечено — посуда определится из текста.</p>
        </fieldset>
        <Button variant="primary" block loading={busy} onClick={() => void submit()}>
          {recipe ? "Сохранить" : "Добавить рецепт"}
        </Button>
      </div>
    </Sheet>
  );
}
