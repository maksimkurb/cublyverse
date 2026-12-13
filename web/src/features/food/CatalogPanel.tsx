import { useEffect, useState } from "react";

import type { FoodMeal, FoodRecipeSummary } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { Button, Checkbox, EmptyState, Notice, TextField } from "../../ui/controls";
import { Photo } from "../../ui/photo";
import { cuisineLabel, equipmentLabel, haveLine, labelName, ratingLine, variantsLine } from "./catalog";
import { useFoodSearch } from "./data";
import { openRecipe } from "./FoodScreen";
import { OwnRecipeForm } from "./OwnRecipeForm";
import { formatNum } from "./week";

/** Search filters of the catalogue; empty means "no filter". */
interface Filters {
  maxMin: string;
  meal: string;
  cuisine: string;
  fiberHigh: boolean;
  lowFat: boolean;
  haveHome: boolean;
  showAll: boolean;
}

const EMPTY_FILTERS: Filters = {
  maxMin: "",
  meal: "",
  cuisine: "",
  fiberHigh: false,
  lowFat: false,
  haveHome: false,
  showAll: false,
};

const TIME_OPTIONS = ["15", "30", "45", "60"] as const;
const MEAL_OPTIONS: FoodMeal[] = ["breakfast", "lunch", "dinner", "snack"];
const CUISINE_OPTIONS = [
  "russian",
  "kazakh",
  "uzbek",
  "ukrainian",
  "belarusian",
  "georgian",
  "caucasian",
  "european",
  "italian",
  "asian",
] as const;

const PAGE_SIZE = 20;

/** Russian name of a meal slot for the filter. */
function mealFilterLabel(meal: FoodMeal): string {
  switch (meal) {
    case "breakfast":
      return "Завтрак";
    case "lunch":
      return "Обед";
    case "dinner":
      return "Ужин";
    case "snack":
      return "Перекус";
  }
}

/** Merges a new page into the accumulated list, keeping the first copy. */
function mergePages(current: FoodRecipeSummary[], next: FoodRecipeSummary[]): FoodRecipeSummary[] {
  if (current.length === 0) {
    return next;
  }
  const seen = new Set(current.map((item) => item.id));
  const fresh = next.filter((item) => !seen.has(item.id));
  return fresh.length === 0 ? current : [...current, ...fresh];
}

/** One dish group in the search results, with a thumbnail. */
function RecipeRow({ item, onOpen }: { item: FoodRecipeSummary; onOpen: () => void }) {
  return (
    <li className="card food-recipe">
      <button type="button" className="food-recipe__main" aria-label={`Открыть рецепт: ${item.title}`} onClick={onOpen}>
        <span className="food-recipe__thumb">
          <Photo url={item.image_proxy_url} alt={item.title} />
        </span>
        <span className="food-recipe__body">
          <span className="food-recipe__title">{item.title}</span>
          <span className="food-recipe__rating">{ratingLine(item)}</span>
          <span className="food-recipe__meta">
            {item.total_min !== null && item.total_min !== undefined ? `${formatNum(item.total_min)} мин · ` : ""}
            {haveLine(item.have_have, item.have_total)}
          </span>
          {item.labels.length > 0 && (
            <span className="food-recipe__labels">
              {item.labels.map((label) => (
                <span key={label} className="pill g">
                  {labelName(label)}
                </span>
              ))}
            </span>
          )}
          {item.variants_count > 0 && <span className="food-recipe__variants">{variantsLine(item.variants_count)}</span>}
          {item.missing_equipment.length > 0 && (
            <span className="food-recipe__warn">
              Нет посуды: {item.missing_equipment.map(equipmentLabel).join(", ")}
            </span>
          )}
        </span>
      </button>
    </li>
  );
}

/**
 * «Рецепты»: search as you type (debounced, no «Найти» button), filters,
 * «показать все» for other equipment, and the own-recipe form.
 */
export function CatalogPanel({ workspaceId }: { workspaceId: string }) {
  const [q, setQ] = useState("");
  const [debouncedQ, setDebouncedQ] = useState("");
  const [filters, setFilters] = useState<Filters>(EMPTY_FILTERS);
  const [cursor, setCursor] = useState<string | undefined>(undefined);
  const [items, setItems] = useState<FoodRecipeSummary[]>([]);
  const [creating, setCreating] = useState(false);

  // The list updates while typing; the request waits 300 ms after a keystroke.
  useEffect(() => {
    const timer = window.setTimeout(() => setDebouncedQ(q.trim()), 300);
    return () => window.clearTimeout(timer);
  }, [q]);

  const labels = [filters.fiberHigh ? "fiber_high" : null, filters.lowFat ? "low_fat" : null]
    .filter((label) => label !== null)
    .join(",");
  const searchKey = JSON.stringify({
    q: debouncedQ,
    cuisine: filters.cuisine,
    maxMin: filters.maxMin,
    labels,
    meal: filters.meal,
    haveHome: filters.haveHome,
    showAll: filters.showAll,
  });

  // A new query starts from the first page again.
  const [lastKey, setLastKey] = useState(searchKey);
  if (lastKey !== searchKey) {
    setLastKey(searchKey);
    setCursor(undefined);
    setItems([]);
  }

  const search = useFoodSearch(
    workspaceId,
    {
      ...(debouncedQ !== "" ? { q: debouncedQ } : {}),
      ...(filters.cuisine !== "" ? { cuisine: filters.cuisine } : {}),
      ...(filters.maxMin !== "" ? { max_min: Number(filters.maxMin) } : {}),
      ...(labels !== "" ? { labels } : {}),
      ...(filters.meal !== "" ? { meal: filters.meal as FoodMeal } : {}),
      ...(filters.showAll ? { all_equipment: false } : {}),
      ...(filters.haveHome ? { have_min: 0.5 } : {}),
      ...(cursor !== undefined ? { cursor } : {}),
      limit: PAGE_SIZE,
    },
    true,
  );

  useEffect(() => {
    if (search.data) {
      setItems((current) => mergePages(current, search.data?.items ?? []));
    }
  }, [search.data]);

  const hiddenCount = search.data?.hidden_by_equipment ?? 0;

  function update(patch: Partial<Filters>) {
    setFilters((current) => ({ ...current, ...patch }));
  }

  return (
    <div className="food-catalog">
      <form
        className="food-catalog__search"
        role="search"
        aria-label="Поиск рецептов"
        onSubmit={(event) => event.preventDefault()}
      >
        <TextField label="Поиск" placeholder="Борщ или кабачок с курицей" value={q} onChange={(event) => setQ(event.target.value)} />
      </form>

      <div className="food-catalog__filters" role="group" aria-label="Фильтры">
        <select
          className="cv-input cv-input--select food-catalog__select"
          aria-label="Время"
          value={filters.maxMin}
          onChange={(event) => update({ maxMin: event.target.value })}
        >
          <option value="">Время</option>
          {TIME_OPTIONS.map((minutes) => (
            <option key={minutes} value={minutes}>
              до {minutes} мин
            </option>
          ))}
        </select>
        <select
          className="cv-input cv-input--select food-catalog__select"
          aria-label="Приём пищи"
          value={filters.meal}
          onChange={(event) => update({ meal: event.target.value })}
        >
          <option value="">Приём</option>
          {MEAL_OPTIONS.map((meal) => (
            <option key={meal} value={meal}>
              {mealFilterLabel(meal)}
            </option>
          ))}
        </select>
        <select
          className="cv-input cv-input--select food-catalog__select"
          aria-label="Кухня"
          value={filters.cuisine}
          onChange={(event) => update({ cuisine: event.target.value })}
        >
          <option value="">Кухня</option>
          {CUISINE_OPTIONS.map((cuisine) => (
            <option key={cuisine} value={cuisine}>
              {cuisineLabel(cuisine)}
            </option>
          ))}
        </select>
        <label className="food-check">
          <Checkbox checked={filters.fiberHigh} onCheckedChange={(checked) => update({ fiberHigh: checked })} aria-label="Много клетчатки" />
          <span>Много клетчатки</span>
        </label>
        <label className="food-check">
          <Checkbox checked={filters.lowFat} onCheckedChange={(checked) => update({ lowFat: checked })} aria-label="Нежирное" />
          <span>Нежирное</span>
        </label>
        <label className="food-check">
          <Checkbox checked={filters.haveHome} onCheckedChange={(checked) => update({ haveHome: checked })} aria-label="Есть дома хотя бы половина" />
          <span>Есть дома</span>
        </label>
        <label className="food-check">
          <Checkbox checked={filters.showAll} onCheckedChange={(checked) => update({ showAll: checked })} aria-label="Показать рецепты под другую посуду" />
          <span>Показать все</span>
        </label>
      </div>

      {!filters.showAll && hiddenCount > 0 && (
        <p className="page__state" role="status">
          Скрыто из-за посуды: {formatNum(hiddenCount)}. Включите «Показать все», чтобы увидеть их с пометкой.
        </p>
      )}

      {search.isPending && items.length === 0 && (
        <p className="page__state" role="status">
          Ищем рецепты…
        </p>
      )}
      {search.isError && (
        <Notice tone="error">
          <span>Не удалось найти рецепты: {describeApiError(search.error)}</span>
          <Button size="s" onClick={() => void search.refetch()}>
            Повторить
          </Button>
        </Notice>
      )}

      {search.isSuccess && items.length === 0 && (
        <EmptyState title="Ничего не нашлось">
          Попробуйте другой запрос или уберите фильтры.
          <span className="food-empty__action">
            <Button size="s" variant="primary" onClick={() => setCreating(true)}>
              Новый рецепт
            </Button>
          </span>
        </EmptyState>
      )}

      {items.length > 0 && (
        <ul className="card-list" aria-label="Найденные рецепты">
          {items.map((item) => (
            <RecipeRow key={item.id} item={item} onOpen={() => openRecipe(item.id)} />
          ))}
        </ul>
      )}

      {search.data?.next_cursor != null && (
        <Button size="s" loading={search.isFetching} onClick={() => setCursor(search.data?.next_cursor ?? undefined)}>
          Показать ещё
        </Button>
      )}

      <div className="food-catalog__foot">
        <Button size="s" onClick={() => setCreating(true)}>
          Новый рецепт
        </Button>
      </div>

      {creating && (
        <OwnRecipeForm
          workspaceId={workspaceId}
          onClose={() => setCreating(false)}
          onSaved={(recipeId) => {
            setCreating(false);
            openRecipe(recipeId);
          }}
        />
      )}
    </div>
  );
}
