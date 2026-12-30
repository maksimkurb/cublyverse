import { lazy, Suspense, useContext, useEffect, useState, type MutableRefObject, type ReactNode } from "react";

import type { FoodMeal, FoodPlanAlternative, FoodRecipeSummary } from "../../api/client";
import { describeApiError } from "../../api/errors";
import { AddButton, Button, Chips, EmptyState, Notice, SearchField, Sheet, Skeleton, type ChipOption } from "../../ui/controls";
import { IconDice } from "../../ui/icons";
import { DishArt, dishKindOf } from "../../ui/kubi/Dish";
import { useMedia, WIDE_QUERY } from "../../ui/media";
import { isPhotoPlaceholder, Photo } from "../../ui/photo";
import { cuisineLabel, equipmentLabel, importStatusLabel, labelName, proteinLabel, ratingLine, variantsLine } from "./catalog";
import { FoodChrome } from "./chrome";
import { useFoodRecipe, useFoodSearch } from "./data";
import { RecipesHero } from "./RecipesHero";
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
import { formatNum, leftoverLabel } from "./week";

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
  mine: boolean;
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
  mine: false,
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
  /** «Впрок»: apply the recipe and plan its leftovers for N following days. */
  onChooseAhead?: (recipeId: string, leftoverDays: number) => void;
  onOpen: (recipeId: string) => void;
  candidates: FoodPlanAlternative[] | null;
  candidatesError: string | null;
  busy?: boolean;
}

/** What «Рецепты» shows, kept by the shell while the panel is unmounted. */
export interface CatalogMemory {
  workspaceId: string;
  q: string;
  filters: Filters;
  cursor: string | undefined;
  items: FoodRecipeSummary[];
  randomSeed: number | null;
}

/** «Выбрать» and the quick «впрок» +1/+2/+3 options, on their own line under the dish. */
function ChooseActions({
  title,
  busy,
  onChoose,
  onChooseAhead,
}: {
  title: string;
  busy: boolean;
  onChoose: () => void;
  onChooseAhead?: ((days: number) => void) | null;
}) {
  return (
    <div className="food-choose-actions">
      <Button disabled={busy} aria-label={`Выбрать: ${title}`} onClick={onChoose}>
        Выбрать
      </Button>
      {onChooseAhead && (
        <>
          <span className="food-choose-ahead__label" aria-hidden="true">
            Впрок
          </span>
          <Chips
            label={`Впрок: ${title}`}
            className="food-choose-ahead"
            columns={3}
            disabled={busy}
            options={[1, 2, 3].map((days) => ({ value: days, label: `+${days} дн.`, ariaLabel: `${leftoverLabel(days)}: ${title}` }))}
            onChange={onChooseAhead}
          />
        </>
      )}
    </div>
  );
}

/** A recipe as a row: round picture, one-line name, one caption; a press anywhere opens it. */
function RecipeItem({
  title,
  image,
  dishType,
  caption,
  wrapCaption = false,
  onOpen,
  actions,
}: {
  title: string;
  image: string | null | undefined;
  dishType?: string | null;
  caption: ReactNode;
  /** A warning or the planner's reasons must not be cut off. */
  wrapCaption?: boolean;
  onOpen: () => void;
  /** Choose mode: what stands under the row. */
  actions?: ReactNode;
}) {
  const row = (
    <>
      <span className="kb-row__lead kb-row__lead--picture food-thumb">
        {isPhotoPlaceholder(image) ? <DishArt kind={dishKindOf(dishType)} /> : <Photo url={image} alt={title} />}
      </span>
      <button type="button" className="kb-row__main food-open" aria-label={`Открыть рецепт: ${title}`} onClick={onOpen}>
        <span className="kb-row__title">{title}</span>
        <span className={wrapCaption ? "kb-row__sub kb-row__sub--wrap" : "kb-row__sub"}>{caption}</span>
      </button>
    </>
  );
  if (!actions) {
    return <li className="kb-row">{row}</li>;
  }
  return (
    <li className="kb-item">
      <div className="kb-row">{row}</div>
      {actions}
    </li>
  );
}

/** One dish group in the search results. */
function RecipeRow({
  item,
  onOpen,
  onChoose,
  onChooseAhead = null,
  busy = false,
}: {
  item: FoodRecipeSummary;
  onOpen: () => void;
  onChoose?: (() => void) | null;
  onChooseAhead?: ((days: number) => void) | null;
  busy?: boolean;
}) {
  const importStatus = importStatusLabel(item.import_status, item.import_step);
  const missing = item.missing_equipment.length > 0;
  const meta = [
    ratingLine(item),
    item.total_min !== null && item.total_min !== undefined ? `${formatNum(item.total_min)} мин` : null,
    item.have_total > 0 ? `дома ${formatNum(item.have_have)} из ${formatNum(item.have_total)}` : null,
    ...item.labels.map(labelName),
    item.variants_count > 0 ? variantsLine(item.variants_count) : null,
  ]
    .filter((part) => part !== null && part !== "")
    .join(" · ");
  // What needs attention stands first, so a long line never cuts it off.
  return (
    <RecipeItem
      title={item.title}
      image={item.image_proxy_url}
      dishType={item.dish_type}
      onOpen={onOpen}
      wrapCaption={missing}
      caption={
        <>
          {importStatus !== null && <span className="food-import__label">{importStatus}</span>}
          {importStatus !== null && (missing || meta !== "") && " · "}
          {missing && <span className="food-recipe__warn">Нет посуды: {item.missing_equipment.map(equipmentLabel).join(", ")}</span>}
          {missing && meta !== "" && " · "}
          {meta}
        </>
      }
      actions={onChoose ? <ChooseActions title={item.title} busy={busy} onChoose={onChoose} onChooseAhead={onChooseAhead} /> : null}
    />
  );
}

/** One planner candidate of a slot in choose mode; tap opens, «Выбрать» applies. */
function CandidateRow({
  item,
  onOpen,
  onChoose,
  onChooseAhead = null,
  busy = false,
}: {
  item: FoodPlanAlternative;
  onOpen: () => void;
  onChoose: () => void;
  onChooseAhead?: ((days: number) => void) | null;
  busy?: boolean;
}) {
  const caption = [
    item.total_min !== null && item.total_min !== undefined ? `${item.total_min} мин` : null,
    proteinLabel(item.protein_kind),
    ...item.reasons,
  ]
    .filter((part) => part !== null && part !== "")
    .join(" · ");
  return (
    <RecipeItem
      title={item.title}
      image={item.photo}
      dishType={item.dish_type}
      onOpen={onOpen}
      wrapCaption={item.reasons.length > 0}
      caption={caption}
      actions={<ChooseActions title={item.title} busy={busy} onChoose={onChoose} onChooseAhead={onChooseAhead} />}
    />
  );
}

/** A filter chip of the catalogue: what it shows and what a press changes. */
interface FilterChip extends ChipOption<string> {
  on: boolean;
  press: () => void;
}

/**
 * «Рецепты»: search as you type (debounced, no «Найти» button), filters,
 * «показать все» for other equipment, and the own-recipe form. In choose
 * mode (`choose` prop) the same screen picks a dish for a plan slot.
 */
export function CatalogPanel({
  workspaceId,
  choose = null,
  memory,
}: {
  workspaceId: string;
  choose?: CatalogChoose | null;
  /** Keeps the search and the loaded list while a recipe is open. */
  memory?: MutableRefObject<CatalogMemory | null>;
}) {
  const [saved] = useState(() => (memory?.current?.workspaceId === workspaceId ? memory.current : null));
  const [q, setQ] = useState(saved?.q ?? "");
  const [debouncedQ, setDebouncedQ] = useState((saved?.q ?? "").trim());
  // Choose mode presets the meal filter for the slot (the backend maps it to
  // the dish types of that meal, sandwiches only at breakfast).
  const [filters, setFilters] = useState<Filters>(
    () => saved?.filters ?? (choose ? { ...EMPTY_FILTERS, meal: choose.slot } : EMPTY_FILTERS),
  );
  const [cursor, setCursor] = useState<string | undefined>(saved?.cursor);
  const [items, setItems] = useState<FoodRecipeSummary[]>(saved?.items ?? []);
  const [creating, setCreating] = useState(false);
  const [randomSeed, setRandomSeed] = useState<number | null>(saved?.randomSeed ?? null);
  const [importing, setImporting] = useState(false);
  const [reviewingId, setReviewingId] = useState<string | null>(null);

  useEffect(() => {
    if (memory) {
      memory.current = { workspaceId, q, filters, cursor, items, randomSeed };
    }
  }, [memory, workspaceId, q, filters, cursor, items, randomSeed]);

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
    mine: filters.mine,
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
    !filters.ratedByMe &&
    !filters.mine;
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
      ...(filters.mine ? { mine: true } : {}),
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

  const [cuisineOpen, setCuisineOpen] = useState(false);
  // A mouse cannot swipe the row: on a wide screen every filter is in sight.
  const wide = useMedia(WIDE_QUERY);

  function toggle(key: "mine" | "favoritesOnly" | "ratedByMe" | "fiberHigh" | "lowFat" | "haveHome" | "showAll", label: string, short = label): FilterChip {
    return {
      value: key,
      label: short,
      ariaLabel: short === label ? undefined : label,
      on: filters[key],
      press: () => update({ [key]: !filters[key] }),
    };
  }

  const ownChips = [toggle("mine", "Свои рецепты", "Свои"), toggle("favoritesOnly", "Избранные"), toggle("ratedByMe", "Оценённые мной")];
  const timeChips: FilterChip[] = TIME_OPTIONS.map((minutes) => ({
    value: `time:${minutes}`,
    label: `До ${minutes} минут`,
    ariaLabel: `Время: до ${minutes} минут`,
    on: filters.maxMin === minutes,
    press: () => update({ maxMin: filters.maxMin === minutes ? "" : minutes }),
  }));
  const mealChips: FilterChip[] = MEAL_OPTIONS.map((meal) => ({
    value: `meal:${meal}`,
    label: mealFilterLabel(meal),
    ariaLabel: `Приём пищи: ${mealFilterLabel(meal)}`,
    on: filters.meal === meal,
    press: () => update({ meal: filters.meal === meal ? "" : meal }),
  }));
  const cuisineChip: FilterChip = {
    value: "cuisine",
    label: filters.cuisine === "" ? "Кухня" : cuisineLabel(filters.cuisine),
    ariaLabel: filters.cuisine === "" ? "Кухня" : `Кухня: ${cuisineLabel(filters.cuisine)}`,
    on: filters.cuisine !== "",
    press: () => setCuisineOpen(true),
  };
  const otherChips = [
    toggle("fiberHigh", "Много клетчатки"),
    toggle("lowFat", "Нежирное"),
    toggle("haveHome", "Есть дома"),
    toggle("showAll", "Показать все"),
  ];
  // In choose mode the preset meal group leads the row, so the preset chip
  // is visible without scrolling the filters sideways.
  const chips =
    choose === null
      ? [...ownChips, ...timeChips, ...mealChips, cuisineChip, ...otherChips]
      : [...mealChips, ...timeChips, cuisineChip, ...ownChips, ...otherChips];
  const chosen = chips.filter((chip) => chip.on).map((chip) => chip.value);

  // The tab (not the replace search) gets the hero and the food tabs.
  const inShell = useContext(FoodChrome).tabs !== null && choose === null;

  const body = (
    <div className="food-catalog">
      {choose === null && (
        <div className="kb-stack">
          <div className="cv-adds">
            <AddButton aria-label="Новый рецепт" onClick={() => setCreating(true)}>
              Рецепт
            </AddButton>
            <AddButton aria-label="Рецепт из ссылки" onClick={() => setImporting(true)}>
              Из ссылки
            </AddButton>
          </div>
        </div>
      )}
      <div className="food-catalog__search" role="search">
        <SearchField label="Поиск рецептов" value={q} onChange={changeQuery} autoFocus={choose !== null}>
          {choose !== null && (
            <button type="button" className="cv-iconbtn" aria-label="Случайные рецепты" title="Случайные рецепты" onClick={shuffleRandom}>
              <IconDice size={20} aria-hidden="true" />
            </button>
          )}
        </SearchField>
      </div>

      <Chips
        label="Фильтры"
        className="food-filters"
        multiple
        wrap={wide}
        options={chips}
        value={chosen}
        onChange={(next) => chips.find((chip) => next.includes(chip.value) !== chip.on)?.press()}
      />

      {!filters.showAll && hiddenCount > 0 && !showCandidates && !candidatesLoading && (
        <p className="food-catalog__note page__state" role="status">
          Скрыто из-за посуды: {formatNum(hiddenCount)}. Включите «Показать все», чтобы увидеть их с пометкой.
        </p>
      )}

      {candidatesLoading && (
        <p className="food-catalog__note page__state" role="status">
          Подбираю замены…
        </p>
      )}
      {candidatesIdle && choose.candidatesError !== null && (
        <div className="food-catalog__note">
          <Notice tone="error">
            <span>Не удалось подобрать замены: {choose.candidatesError}</span>
          </Notice>
        </div>
      )}
      {candidatesIdle && choose.candidates !== null && choose.candidates.length === 0 && (
        <p className="food-catalog__note page__state">Подходящих замен нет — поиск по всем рецептам.</p>
      )}
      {showCandidates && choose.candidates !== null && (
        <ul className="kb-rows kb-rows--picture" aria-label="Подходящие рецепты">
          {choose.candidates.map((item) => (
            <CandidateRow
              key={item.recipe_id}
              item={item}
              busy={choose.busy === true}
              onOpen={() => choose.onOpen(item.recipe_id)}
              onChoose={() => choose.onChoose(item.recipe_id)}
              onChooseAhead={choose.onChooseAhead ? (days) => choose.onChooseAhead?.(item.recipe_id, days) : null}
            />
          ))}
        </ul>
      )}

      {!showCandidates && !candidatesLoading && search.isPending && items.length === 0 && (
        <div className="food-catalog__note">
          <Skeleton rows={4} />
        </div>
      )}
      {!showCandidates && !candidatesLoading && search.isError && (
        <div className="food-catalog__note">
          <Notice tone="error">
            <span>
              Не удалось найти рецепты: {describeApiError(search.error)}{" "}
              <button type="button" className="kb-link" onClick={() => void search.refetch()}>
                Повторить
              </button>
            </span>
          </Notice>
        </div>
      )}

      {!showCandidates && !candidatesLoading && search.isSuccess && items.length === 0 && (
        <div className="food-catalog__note">
          <EmptyState title="Ничего не нашлось">Попробуйте другой запрос или уберите фильтры.</EmptyState>
        </div>
      )}

      {!showCandidates && items.length > 0 && (
        <ul className="kb-rows kb-rows--picture" aria-label="Найденные рецепты">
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
              onChooseAhead={choose?.onChooseAhead ? (days) => choose.onChooseAhead?.(item.id, days) : null}
            />
          ))}
        </ul>
      )}

      {!showCandidates && !candidatesLoading && search.data?.next_cursor != null && (
        <div className="food-catalog__note">
          <button
            type="button"
            className="kb-link"
            disabled={search.isFetching}
            aria-busy={search.isFetching || undefined}
            onClick={() => setCursor(search.data?.next_cursor ?? undefined)}
          >
            Показать ещё
          </button>
        </div>
      )}

      {cuisineOpen && (
        <Sheet title="Кухня" onClose={() => setCuisineOpen(false)}>
          <Chips
            label="Кухня"
            wrap
            value={filters.cuisine}
            options={[{ value: "", label: "Любая" }, ...CUISINE_OPTIONS.map((cuisine) => ({ value: cuisine as string, label: cuisineLabel(cuisine) }))]}
            onChange={(cuisine) => {
              update({ cuisine });
              setCuisineOpen(false);
            }}
          />
        </Sheet>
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

  return inShell ? (
    <RecipesHero workspaceId={workspaceId} first={items[0]}>
      {body}
    </RecipesHero>
  ) : (
    body
  );
}
