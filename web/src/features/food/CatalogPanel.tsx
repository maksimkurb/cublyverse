import { lazy, Suspense, useEffect, useState } from "react";

import type { FoodMeal, FoodPlanAlternative, FoodRecipeSummary } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { Button, EmptyState, Notice, TextField } from "../../ui/controls";
import { Photo } from "../../ui/photo";
import { cuisineLabel, equipmentLabel, haveLine, importStatusLabel, labelName, proteinLabel, ratingLine, variantsLine } from "./catalog";
import { useFoodRecipe, useFoodSearch } from "./data";
import { openRecipe } from "./FoodScreen";
import { OwnRecipeForm } from "./OwnRecipeForm";

// The link-import sheet is lazy: it only loads with «Из ссылки» (food chunk budget).
const RecipeImportForm = lazy(() =>
  import("./RecipeImportForm").then((m) => ({ default: m.RecipeImportForm })),
);

/** Loads a recipe card and opens the check screen (own-recipe form) for it. */
function RecipeReviewForm({
  workspaceId,
  recipeId,
  onClose,
  onSaved,
}: {
  workspaceId: string;
  recipeId: string;
  onClose: () => void;
  onSaved: (recipeId: string) => void;
}) {
  const card = useFoodRecipe(workspaceId, recipeId);
  if (card.data) {
    return <OwnRecipeForm workspaceId={workspaceId} recipe={card.data} onClose={onClose} onSaved={onSaved} />;
  }
  return null;
}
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
  favoritesOnly: boolean;
  ratedByMe: boolean;
}

const EMPTY_FILTERS: Filters = {
  maxMin: "",
  meal: "",
  cuisine: "",
  fiberHigh: false,
  lowFat: false,
  haveHome: false,
  showAll: false,
  favoritesOnly: false,
  ratedByMe: false,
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

/**
 * Choose mode of the catalogue (replacing a plan slot): the meal filter is
 * preset for the slot, tapping a row opens the recipe in choose mode and
 * «Выбрать» applies it at once. `candidates` are the planner's ranked
 * replacements for the slot (null while they load); with an empty query and
 * untouched preset filters they fill the list instead of the plain search.
 */
export interface CatalogChoose {
  slot: FoodMeal;
  onChoose: (recipeId: string) => void;
  onOpen: (recipeId: string) => void;
  candidates: FoodPlanAlternative[] | null;
  candidatesError: string | null;
  busy?: boolean;
}

/** One dish group in the search results, with a thumbnail. */
function RecipeRow({ item, onOpen, onChoose, busy = false }: { item: FoodRecipeSummary; onOpen: () => void; onChoose?: (() => void) | null; busy?: boolean }) {
  const meta = [
    ratingLine(item),
    item.total_min !== null && item.total_min !== undefined ? `${formatNum(item.total_min)} мин` : null,
    haveLine(item.have_have, item.have_total),
    ...item.labels.map(labelName),
    item.variants_count > 0 ? variantsLine(item.variants_count) : null,
  ]
    .filter((part) => part !== null && part !== "")
    .join(" · ");
  return (
    <li className={onChoose ? "card food-recipe food-recipe--choose" : "card food-recipe"}>
      <button type="button" className="food-recipe__main" aria-label={`Открыть рецепт: ${item.title}`} onClick={onOpen}>
        <span className="food-recipe__thumb">
          <Photo url={item.image_proxy_url} alt={item.title} />
        </span>
        <span className="food-recipe__body">
          <span className="food-recipe__title">{item.title}</span>
          <span className="food-recipe__meta">{meta}</span>
          {importStatusLabel(item.import_status, item.import_step) !== null && (
            <span className="food-import__label">{importStatusLabel(item.import_status, item.import_step)}</span>
          )}
          {item.missing_equipment.length > 0 && (
            <span className="food-recipe__warn">
              Нет посуды: {item.missing_equipment.map(equipmentLabel).join(", ")}
            </span>
          )}
        </span>
      </button>
      {onChoose && (
        <Button size="s" disabled={busy} aria-label={`Выбрать: ${item.title}`} onClick={onChoose}>
          Выбрать
        </Button>
      )}
    </li>
  );
}

/** One planner candidate of a slot in choose mode; tap opens, «Выбрать» applies. */
function CandidateRow({ item, onOpen, onChoose, busy = false }: { item: FoodPlanAlternative; onOpen: () => void; onChoose: () => void; busy?: boolean }) {
  const meta = [
    item.total_min !== null && item.total_min !== undefined ? `${item.total_min} мин` : null,
    proteinLabel(item.protein_kind),
  ]
    .filter((part) => part !== null && part !== "")
    .join(" · ");
  const reasons = item.reasons.join(" · ");
  return (
    <li className="card food-recipe food-recipe--choose">
      <button type="button" className="food-recipe__main" aria-label={`Открыть рецепт: ${item.title}`} onClick={onOpen}>
        <span className="food-recipe__thumb">
          <Photo url={item.photo} alt={item.title} />
        </span>
        <span className="food-recipe__body">
          <span className="food-recipe__title">{item.title}</span>
          <span className="food-recipe__meta">{meta}</span>
          {reasons !== "" && <span className="food-candidate__reasons">{reasons}</span>}
        </span>
      </button>
      <Button size="s" disabled={busy} aria-label={`Выбрать: ${item.title}`} onClick={onChoose}>
        Выбрать
      </Button>
    </li>
  );
}

/** One single-select chip group of the filter row; tapping the active chip clears it. */
function ChipGroup({
  label,
  options,
  value,
  onChange,
}: {
  label: string;
  options: ReadonlyArray<{ value: string; label: string }>;
  value: string;
  onChange: (value: string) => void;
}) {
  return (
    <span className="food-filters__group" role="group" aria-label={label}>
      {options.map((option) => (
        <button
          key={option.value}
          type="button"
          className="cv-btn cv-btn--s"
          aria-pressed={value === option.value}
          aria-label={`${label}: ${option.label}`}
          onClick={() => onChange(value === option.value ? "" : option.value)}
        >
          {option.label}
        </button>
      ))}
    </span>
  );
}

/** One independent toggle chip. */
function ToggleChip({
  label,
  pressed,
  onChange,
}: {
  label: string;
  pressed: boolean;
  onChange: (pressed: boolean) => void;
}) {
  return (
    <button
      type="button"
      className="cv-btn cv-btn--s"
      aria-pressed={pressed}
      onClick={() => onChange(!pressed)}
    >
      {label}
    </button>
  );
}

/**
 * «Рецепты»: search as you type (debounced, no «Найти» button), filters,
 * «показать все» for other equipment, and the own-recipe form. In choose
 * mode (`choose` prop) the same screen picks a dish for a plan slot.
 */
export function CatalogPanel({ workspaceId, choose = null }: { workspaceId: string; choose?: CatalogChoose | null }) {
  const [q, setQ] = useState("");
  const [debouncedQ, setDebouncedQ] = useState("");
  // Choose mode presets the meal filter for the slot (the backend maps it to
  // the dish types of that meal, sandwiches only at breakfast).
  const [filters, setFilters] = useState<Filters>(() => (choose ? { ...EMPTY_FILTERS, meal: choose.slot } : EMPTY_FILTERS));
  const [cursor, setCursor] = useState<string | undefined>(undefined);
  const [items, setItems] = useState<FoodRecipeSummary[]>([]);
  const [creating, setCreating] = useState(false);
  const [randomSeed, setRandomSeed] = useState<number | null>(null);
  const [importing, setImporting] = useState(false);
  const [reviewingId, setReviewingId] = useState<string | null>(null);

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
    favoritesOnly: filters.favoritesOnly,
    ratedByMe: filters.ratedByMe,
    sort: randomSeed !== null ? "random" : null,
    seed: randomSeed,
  });

  // A new query starts from the first page again.
  const [lastKey, setLastKey] = useState(searchKey);
  if (lastKey !== searchKey) {
    setLastKey(searchKey);
    setCursor(undefined);
    setItems([]);
  }

  // In choose mode an untouched preset list starts from the planner's
  // candidates for the slot; any typing, filter change or «Случайные»
  // switches to the plain search over the same filters.
  const filtersArePreset =
    choose !== null &&
    filters.meal === choose.slot &&
    filters.maxMin === "" &&
    filters.cuisine === "" &&
    !filters.fiberHigh &&
    !filters.lowFat &&
    !filters.haveHome &&
    !filters.showAll &&
    !filters.favoritesOnly &&
    !filters.ratedByMe;
  const candidatesIdle = choose !== null && debouncedQ === "" && randomSeed === null && filtersArePreset;
  const candidatesLoading = candidatesIdle && choose.candidates === null && choose.candidatesError === null;
  const showCandidates = candidatesIdle && choose.candidates !== null && choose.candidates.length > 0;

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
      ...(filters.favoritesOnly ? { favorites_only: true } : {}),
      ...(filters.ratedByMe ? { rated_by_me: true } : {}),
      ...(randomSeed !== null ? { sort: "random" as const, seed: randomSeed } : {}),
      ...(cursor !== undefined ? { cursor } : {}),
      limit: PAGE_SIZE,
    },
    !showCandidates && !candidatesLoading,
  );

  useEffect(() => {
    if (search.data) {
      setItems((current) => mergePages(current, search.data?.items ?? []));
    }
  }, [search.data]);

  const hiddenCount = search.data?.hidden_by_equipment ?? 0;

  function update(patch: Partial<Filters>) {
    setFilters((current) => ({ ...current, ...patch }));
    setRandomSeed(null);
  }

  function changeQuery(value: string) {
    setQ(value);
    setRandomSeed(null);
  }

  /** A fresh seed per press: a new shuffled list over the active filters. */
  function shuffleRandom() {
    setRandomSeed(Math.floor(Math.random() * 2147483647));
  }

  // In choose mode the preset meal group leads the row, so the preset chip
  // is visible without scrolling the filters sideways.
  const timeFilters = (
    <ChipGroup
      label="Время"
      options={TIME_OPTIONS.map((minutes) => ({ value: minutes, label: `до ${minutes}` }))}
      value={filters.maxMin}
      onChange={(value) => update({ maxMin: value })}
    />
  );
  const mealFilters = (
    <ChipGroup
      label="Приём пищи"
      options={MEAL_OPTIONS.map((meal) => ({ value: meal, label: mealFilterLabel(meal) }))}
      value={filters.meal}
      onChange={(value) => update({ meal: value })}
    />
  );

  return (
    <div className="food-catalog">
      <form
        className="food-catalog__search"
        role="search"
        aria-label="Поиск рецептов"
        onSubmit={(event) => event.preventDefault()}
      >
        <span className="food-catalog__field">
          <TextField
            label="Поиск"
            placeholder="Борщ или кабачок с курицей"
            value={q}
            autoFocus={choose !== null}
            onChange={(event) => changeQuery(event.target.value)}
          />
        </span>
        {choose !== null && (
          <Button size="s" className="food-catalog__random" onClick={shuffleRandom}>
            ↻ Случайные
          </Button>
        )}
      </form>

      <div className="food-filters" role="group" aria-label="Фильтры">
        {choose !== null && mealFilters}
        {timeFilters}
        {choose === null && mealFilters}
        <select
          className="cv-input cv-input--select food-filters__select"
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
        <ToggleChip label="Много клетчатки" pressed={filters.fiberHigh} onChange={(pressed) => update({ fiberHigh: pressed })} />
        <ToggleChip label="Избранное" pressed={filters.favoritesOnly} onChange={(pressed) => update({ favoritesOnly: pressed })} />
        <ToggleChip label="Оценённые мной" pressed={filters.ratedByMe} onChange={(pressed) => update({ ratedByMe: pressed })} />
        <ToggleChip label="Нежирное" pressed={filters.lowFat} onChange={(pressed) => update({ lowFat: pressed })} />
        <ToggleChip label="Есть дома" pressed={filters.haveHome} onChange={(pressed) => update({ haveHome: pressed })} />
        <ToggleChip label="Показать все" pressed={filters.showAll} onChange={(pressed) => update({ showAll: pressed })} />
      </div>

      {!filters.showAll && hiddenCount > 0 && !showCandidates && !candidatesLoading && (
        <p className="page__state" role="status">
          Скрыто из-за посуды: {formatNum(hiddenCount)}. Включите «Показать все», чтобы увидеть их с пометкой.
        </p>
      )}

      {candidatesLoading && (
        <p className="page__state" role="status">
          Подбираю замены…
        </p>
      )}
      {candidatesIdle && choose.candidatesError !== null && (
        <Notice tone="error">
          <span>Не удалось подобрать замены: {choose.candidatesError}</span>
        </Notice>
      )}
      {candidatesIdle && choose.candidates !== null && choose.candidates.length === 0 && (
        <p className="page__state">Подходящих замен нет — поиск по всем рецептам.</p>
      )}
      {showCandidates && choose.candidates !== null && (
        <ul className="card-list" aria-label="Подходящие рецепты">
          {choose.candidates.map((item) => (
            <CandidateRow
              key={item.recipe_id}
              item={item}
              busy={choose.busy === true}
              onOpen={() => choose.onOpen(item.recipe_id)}
              onChoose={() => choose.onChoose(item.recipe_id)}
            />
          ))}
        </ul>
      )}

      {!showCandidates && !candidatesLoading && search.isPending && items.length === 0 && (
        <p className="page__state" role="status">
          Ищем рецепты…
        </p>
      )}
      {!showCandidates && !candidatesLoading && search.isError && (
        <Notice tone="error">
          <span>Не удалось найти рецепты: {describeApiError(search.error)}</span>
          <Button size="s" onClick={() => void search.refetch()}>
            Повторить
          </Button>
        </Notice>
      )}

      {!showCandidates && !candidatesLoading && search.isSuccess && items.length === 0 && (
        <EmptyState title="Ничего не нашлось">
          Попробуйте другой запрос или уберите фильтры.
          {choose === null && (
            <span className="food-empty__action">
              <Button size="s" variant="primary" onClick={() => setCreating(true)}>
                Новый рецепт
              </Button>
            </span>
          )}
        </EmptyState>
      )}

      {!showCandidates && items.length > 0 && (
        <ul className="card-list" aria-label="Найденные рецепты">
          {items.map((item) => (
            <RecipeRow
              key={item.id}
              item={item}
              busy={choose?.busy === true}
              onOpen={() =>
                choose
                  ? choose.onOpen(item.id)
                  : item.import_status === "awaiting_review"
                    ? setReviewingId(item.id)
                    : openRecipe(item.id)
              }
              onChoose={choose ? () => choose.onChoose(item.id) : null}
            />
          ))}
        </ul>
      )}

      {!showCandidates && !candidatesLoading && search.data?.next_cursor != null && (
        <Button size="s" loading={search.isFetching} onClick={() => setCursor(search.data?.next_cursor ?? undefined)}>
          Показать ещё
        </Button>
      )}

      {choose === null && (
        <div className="food-catalog__foot">
          <Button size="s" onClick={() => setCreating(true)}>
            Новый рецепт
          </Button>
          <Button size="s" onClick={() => setImporting(true)}>
            Из ссылки
          </Button>
        </div>
      )}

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
      {importing && (
        <Suspense fallback={null}>
          <RecipeImportForm
            workspaceId={workspaceId}
            onClose={() => setImporting(false)}
            onReview={(recipeId) => {
              setImporting(false);
              setReviewingId(recipeId);
            }}
            onManual={() => {
              setImporting(false);
              setCreating(true);
            }}
          />
        </Suspense>
      )}
      {reviewingId !== null && (
        <RecipeReviewForm
          workspaceId={workspaceId}
          recipeId={reviewingId}
          onClose={() => setReviewingId(null)}
          onSaved={(recipeId) => {
            setReviewingId(null);
            openRecipe(recipeId);
          }}
        />
      )}
    </div>
  );
}
