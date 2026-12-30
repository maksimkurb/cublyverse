import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { FoodMeal, FoodPlanAlternative, FoodRecipeCard, FoodRecipeIngredient, FoodRecipeSummary } from "../../api/client";
import { makeFakeHost } from "../../test/fakeHost";
import { renderWithHost } from "../../test/render";
import {
  useAddFoodFavorite,
  useAddFoodShoppingManual,
  useCreateFoodRecipe,
  useDeleteFoodRecipe,
  useFoodPlan,
  useFoodPrefs,
  useFoodRecipe,
  useFoodSearch,
  useSetFoodFeedback,
  useSetFoodPlanSlot,
  useUpdateFoodRecipe,
} from "./data";
import { currentMonday, zonedToday, weekDays } from "./week";
import { CatalogPanel } from "./CatalogPanel";
import { RecipeView } from "./RecipeView";

vi.mock("./data", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./data")>();
  const query = (data: unknown) => ({
    data,
    isPending: false,
    isError: false,
    isSuccess: true,
    isFetching: false,
    error: null,
    refetch: vi.fn(),
  });
  const mutation = (result: unknown = undefined) => ({
    mutateAsync: vi.fn().mockResolvedValue(result),
    isPending: false,
  });
  return {
    ...actual,
    useFoodSearch: vi.fn(() => query(null)),
    useFoodRecipe: vi.fn(() => query(null)),
    useFoodPrefs: vi.fn(() => query(null)),
    useFoodPlan: vi.fn(() => query({ entries: [], summary: { total: 0, fiber_high: 0, low_fat: 0, fish: 0, legume: 0 } })),
    useSetFoodPlanSlot: vi.fn(mutation),
    useSetFoodFeedback: vi.fn(mutation),
    useAddFoodFavorite: vi.fn(mutation),
    useRemoveFoodFavorite: vi.fn(mutation),
    useAddFoodShoppingManual: vi.fn(mutation),
    useCreateFoodRecipe: vi.fn(mutation),
    useUpdateFoodRecipe: vi.fn(mutation),
    useDeleteFoodRecipe: vi.fn(mutation),
  };
});

const searchMock = vi.mocked(useFoodSearch);
const recipeMock = vi.mocked(useFoodRecipe);
const prefsMock = vi.mocked(useFoodPrefs);
const planMock = vi.mocked(useFoodPlan);

function castQuery<T>(value: unknown): T {
  return {
    data: value,
    isPending: false,
    isError: false,
    isSuccess: true,
    isFetching: false,
    error: null,
    refetch: vi.fn(),
  } as unknown as T;
}

function castMutation<T>(mutateAsync: ReturnType<typeof vi.fn>): T {
  return { mutateAsync, isPending: false } as unknown as T;
}

const TZ = "Europe/Moscow";

function makeSummary(overrides: Partial<FoodRecipeSummary> = {}): FoodRecipeSummary {
  return {
    id: "recipe-1",
    title: "Борщ",
    image_url: null,
    image_proxy_url: "food/placeholder.svg",
    total_min: 60,
    servings: 4,
    cuisine: "russian",
    course: [],
    dish_type: "soup",
    protein_kind: "beef",
    rating_value: 4.8,
    rating_count: 3910,
    views: 412000,
    likes: null,
    rating_bayes: 4.7,
    kcal: 120,
    protein: 8,
    fat: 5,
    carbs: 12,
    fiber: 6.8,
    fiber_partial: false,
    labels: ["fiber_high"],
    source_code: "povarenok",
    source_name: "Поварёнок",
    source_url: "https://example.com/borsch",
    equipment: ["stove"],
    missing_equipment: [],
    have_have: 3,
    have_total: 5,
    have_share: 0.6,
    variants_count: 2,
    ...overrides,
  };
}

function makeIngredient(overrides: Partial<FoodRecipeIngredient> = {}): FoodRecipeIngredient {
  return {
    pos: 0,
    group_name: null,
    ingredient_id: "ing-1",
    ingredient_name: "Свёкла",
    raw: "свекла 350 г",
    qty: 350,
    qty_max: null,
    unit: "g",
    grams: 350,
    optional: false,
    is_main: true,
    have: "have",
    display: "350 г",
    ...overrides,
  };
}

function makeCard(overrides: Partial<FoodRecipeCard> = {}): FoodRecipeCard {
  return {
    id: "recipe-1",
    title: "Борщ",
    description: "",
    image_url: null,
    image_proxy_url: "food/placeholder.svg",
    total_min: 60,
    servings: 4,
    base_servings: 4,
    cuisine: "russian",
    course: [],
    dish_type: "soup",
    protein_kind: "beef",
    rating_value: 4.8,
    rating_count: 3910,
    views: 412000,
    likes: null,
    rating_bayes: 4.7,
    kcal: 120,
    protein: 8,
    fat: 5,
    carbs: 12,
    fiber: 6.8,
    fiber_partial: false,
    labels: ["fiber_high"],
    allergens: [],
    all_matched: true,
    source_code: "povarenok",
    source_name: "Поварёнок",
    source_url: "https://example.com/borsch",
    source_disabled: false,
    source_note: null,
    equipment: ["stove"],
    missing_equipment: [],
    ingredients: [
      makeIngredient({ pos: 0 }),
      makeIngredient({ pos: 1, ingredient_id: "ing-2", ingredient_name: "Морковь", raw: "морковь 180 г", qty: 180, grams: 180, have: "low" }),
      makeIngredient({ pos: 2, ingredient_id: null, ingredient_name: null, raw: "соль по вкусу", qty: null, grams: null, optional: true, have: "none" }),
    ],
    extra_photos: [],
    steps: [
      { pos: 0, text: "Сварите бульон.", text_annotated: null, refs: [], timers: [], image_url: null, image_proxy_url: null },
      { pos: 1, text: "Добавьте овощи.", text_annotated: null, refs: [], timers: [], image_url: null, image_proxy_url: null },
    ],
    variants: [{ id: "recipe-2", title: "Борщ классический", rating_bayes: 4.6, rating_count: 100, source_name: "Поварёнок" }],
    variants_count: 1,
    have_have: 1,
    have_total: 3,
    have_share: 1 / 3,
    unsafe_for: [],
    warning: null,
    my_stars: null,
    my_never_suggest: false,
    my_reason: null,
    my_note: null,
    feedback: [],
    favorite: false,
    ...overrides,
  };
}

function mockPrefs() {
  prefsMock.mockReturnValue(
    castQuery({
      timezone: TZ,
      equipment: ["stove", "oven"],
      meals: { days: [["breakfast", "lunch", "dinner"], ["breakfast", "lunch", "dinner"], ["breakfast", "lunch", "dinner"], ["breakfast", "lunch", "dinner"], ["breakfast", "lunch", "dinner"], ["breakfast", "dinner"], ["breakfast", "dinner"]] },
      servings: 4,
      servings_auto: false,
      weekday_max_min: 45,
      breakfast_max_min: 20,
      agent_planner: false,
      agent_configured: false,
      weekend_max_min: 90,
      cuisines_prefer: [],
      cuisines_avoid: [],
      aisle_order: [],
      onboarded_at: "2026-01-01T00:00:00Z",
      members: [],
    }),
  );
}

function renderPanel() {
  const host = makeFakeHost();
  const rendered = renderWithHost(<CatalogPanel workspaceId="space-1" />, host);
  return { host, ...rendered };
}

function makeCandidate(overrides: Partial<FoodPlanAlternative> = {}): FoodPlanAlternative {
  return {
    recipe_id: "recipe-2",
    title: "Щи",
    total_min: 30,
    servings: 4,
    dish_type: "soup",
    protein_kind: "beef",
    cuisine: null,
    course: [],
    labels: [],
    rating_bayes: 4.5,
    views: 100,
    reasons: ["есть капуста, срок до пт"],
    photo: null,
    ...overrides,
  };
}

function renderChoosePanel(slot: FoodMeal = "lunch", onChoose = vi.fn(), onOpen = vi.fn()) {
  const host = makeFakeHost();
  const rendered = renderWithHost(
    <CatalogPanel
      workspaceId="space-1"
      choose={{ slot, candidates: [makeCandidate()], candidatesError: null, onChoose, onOpen }}
    />,
    host,
  );
  return { host, onChoose, onOpen, ...rendered };
}

beforeEach(() => {
  vi.clearAllMocks();
  vi.useRealTimers();
  window.history.pushState(null, "", "/app/food");
  mockPrefs();
  planMock.mockReturnValue(
    castQuery({ week: currentMonday(TZ), entries: [], summary: { total: 0, fiber_high: 0, low_fat: 0, fish: 0, legume: 0 } }),
  );
  recipeMock.mockReturnValue(castQuery<ReturnType<typeof useFoodRecipe>>(null));
  searchMock.mockReturnValue(
    castQuery({ items: [], next_cursor: null, hidden_by_equipment: 0 }),
  );
});

describe("catalog search", () => {
  it("has no «Найти» button and searches as you type", () => {
    vi.useFakeTimers();
    renderPanel();

    expect(screen.getByLabelText("Поиск рецептов")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Найти" })).toBeNull();

    fireEvent.change(screen.getByLabelText("Поиск рецептов"), { target: { value: "борщ" } });
    fireEvent.click(screen.getByRole("button", { name: "Очистить поиск" }));
    expect(screen.getByLabelText("Поиск рецептов")).toHaveValue("");
    expect(screen.queryByRole("button", { name: "Очистить поиск" })).toBeNull();
    fireEvent.change(screen.getByLabelText("Поиск рецептов"), { target: { value: "борщ" } });
    // The request waits for the typing to pause.
    expect(searchMock).not.toHaveBeenCalledWith("space-1", expect.objectContaining({ q: "борщ" }), true);
    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(searchMock).toHaveBeenCalledWith("space-1", expect.objectContaining({ q: "борщ" }), true);
  });

  it("shows the hidden-by-equipment count and «показать все»", async () => {
    searchMock.mockReturnValue(castQuery({ items: [makeSummary()], next_cursor: null, hidden_by_equipment: 7 }));
    renderPanel();

    expect(await screen.findByText(/Скрыто из-за посуды/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Показать все" }));
    await waitFor(() =>
      expect(searchMock).toHaveBeenCalledWith("space-1", expect.objectContaining({ all_equipment: false }), true),
    );
  });

  it("applies the time, meal and label filters", async () => {
    renderPanel();

    fireEvent.click(screen.getByRole("button", { name: "Время: до 30 минут" }));
    await waitFor(() =>
      expect(searchMock).toHaveBeenCalledWith("space-1", expect.objectContaining({ max_min: 30 }), true),
    );

    fireEvent.click(screen.getByRole("button", { name: "Приём пищи: Ужин" }));
    await waitFor(() =>
      expect(searchMock).toHaveBeenCalledWith("space-1", expect.objectContaining({ meal: "dinner" }), true),
    );

    fireEvent.click(screen.getByRole("button", { name: "Нежирное" }));
    await waitFor(() =>
      expect(searchMock).toHaveBeenCalledWith("space-1", expect.objectContaining({ labels: "low_fat" }), true),
    );

    fireEvent.click(screen.getByRole("button", { name: "Избранные" }));
    await waitFor(() =>
      expect(searchMock).toHaveBeenCalledWith("space-1", expect.objectContaining({ favorites_only: true }), true),
    );

    fireEvent.click(screen.getByRole("button", { name: "Оценённые мной" }));
    await waitFor(() =>
      expect(searchMock).toHaveBeenCalledWith(
        "space-1",
        expect.objectContaining({ favorites_only: true, rated_by_me: true }),
        true,
      ),
    );

    fireEvent.click(screen.getByRole("button", { name: "Свои рецепты" }));
    await waitFor(() =>
      expect(searchMock).toHaveBeenCalledWith(
        "space-1",
        expect.objectContaining({ mine: true }),
        true,
      ),
    );
  });

  it("picks the cuisine in a sheet opened by its chip", async () => {
    renderPanel();

    fireEvent.click(screen.getByRole("button", { name: "Кухня" }));
    fireEvent.click(within(await screen.findByRole("dialog", { name: "Кухня" })).getByRole("button", { name: "Грузинская" }));

    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Кухня: Грузинская" })).toHaveAttribute("aria-pressed", "true");
    await waitFor(() => expect(searchMock).toHaveBeenLastCalledWith("space-1", expect.objectContaining({ cuisine: "georgian" }), true));
  });

  it("loads the next page with «Показать ещё»", async () => {
    searchMock.mockReturnValue(
      castQuery({ items: [makeSummary()], next_cursor: "cursor-1", hidden_by_equipment: 0 }),
    );
    renderPanel();
    expect(await screen.findByText("Борщ")).toBeInTheDocument();

    searchMock.mockReturnValue(
      castQuery({ items: [makeSummary({ id: "recipe-9", title: "Щи" })], next_cursor: null, hidden_by_equipment: 0 }),
    );
    fireEvent.click(screen.getByRole("button", { name: "Показать ещё" }));
    expect(await screen.findByText("Щи")).toBeInTheDocument();
    expect(screen.getByText("Борщ")).toBeInTheDocument();
  });
});

describe("catalog in choose mode", () => {
  it("presets the meal filter, focuses the search and lists planner candidates first", async () => {
    const onChoose = vi.fn();
    const onOpen = vi.fn();
    renderChoosePanel("lunch", onChoose, onOpen);

    expect(screen.getByLabelText("Поиск рецептов")).toBe(document.activeElement);
    expect(screen.getByRole("button", { name: "Приём пищи: Обед" })).toHaveAttribute("aria-pressed", "true");
    expect(await screen.findByText("Щи")).toBeInTheDocument();
    expect(screen.getByText(/есть капуста, срок до пт/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Выбрать: Щи" }));
    expect(onChoose).toHaveBeenCalledWith("recipe-2");
    fireEvent.click(screen.getByRole("button", { name: "Открыть рецепт: Щи" }));
    expect(onOpen).toHaveBeenCalledWith("recipe-2");
  });

  it("«Случайные» loads a new random list over the active filters on every press", async () => {
    renderChoosePanel("dinner");
    expect(await screen.findByText("Щи")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Случайные/ }));
    await waitFor(() =>
      expect(searchMock).toHaveBeenCalledWith(
        "space-1",
        expect.objectContaining({ sort: "random", seed: expect.any(Number), meal: "dinner" }),
        true,
      ),
    );
    const firstSeed = (searchMock.mock.calls.at(-1)?.[1] as { seed?: number }).seed;

    fireEvent.click(screen.getByRole("button", { name: /Случайные/ }));
    await waitFor(() => {
      const seed = (searchMock.mock.calls.at(-1)?.[1] as { seed?: number }).seed;
      expect(seed).not.toBe(firstSeed);
    });
    // The random list replaces the planner candidates.
    expect(screen.queryByText("Щи")).not.toBeInTheDocument();
  });

  it("typing switches from candidates to the search with the preset meal", async () => {
    vi.useFakeTimers();
    renderChoosePanel("breakfast");
    expect(screen.getByText("Щи")).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("Поиск рецептов"), { target: { value: "каша" } });
    act(() => {
      vi.advanceTimersByTime(300);
    });
    expect(searchMock).toHaveBeenCalledWith(
      "space-1",
      expect.objectContaining({ q: "каша", meal: "breakfast" }),
      true,
    );
    expect(screen.queryByText("Щи")).not.toBeInTheDocument();
  });

  it("has no random button in the plain catalogue", () => {
    renderPanel();
    expect(screen.queryByRole("button", { name: /Случайные/ })).not.toBeInTheDocument();
  });
});

async function openRecipeView(card: FoodRecipeCard) {
  recipeMock.mockReturnValue(castQuery(card));
  searchMock.mockReturnValue(castQuery({ items: [makeSummary()], next_cursor: null, hidden_by_equipment: 0 }));
  const panel = renderPanel();
  await screen.findByText("Борщ");
  fireEvent.click(screen.getByRole("button", { name: "Открыть рецепт: Борщ" }));
  expect(window.location.pathname).toBe("/app/food/recipe/recipe-1");
  panel.unmount();
  const host = makeFakeHost();
  renderWithHost(<RecipeView workspaceId="space-1" recipeId="recipe-1" onClose={() => {}} />, host);
  await screen.findByRole("heading", { name: "Борщ" });
  return host;
}

describe("recipe card from the catalog", () => {

  it("opens the card in one tap and scales portions without a new request", async () => {
    const card = makeCard();
    await openRecipeView(card);
    const ingredient = screen.getByText("350 г").closest("li") as HTMLElement;
    expect(within(ingredient).getByRole("img", { name: "Дома: есть" })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Больше порций" }));
    fireEvent.click(screen.getByRole("button", { name: "Больше порций" }));
    // 4 → 6 portions: 350 г becomes 525 г, rounded to 530 г by the shared rules.
    expect(await screen.findByText("530 г")).toBeInTheDocument();
    expect(screen.getByText(/Количества в шагах/)).toBeInTheDocument();
    // Portions scale locally: every card read uses the same fetch arguments.
    const fetches = recipeMock.mock.calls.map((call) => JSON.stringify(call));
    expect(fetches.length).toBeGreaterThan(0);
    expect(new Set(fetches).size).toBe(1);
    expect(fetches[0]).not.toContain("servings");
    // КБЖУ stays per portion.
    expect(screen.getByText("120")).toBeInTheDocument();
    // No extras section without extra photos.
    expect(screen.queryByText("Ещё фото")).not.toBeInTheDocument();
  });

  it("shows step photos, a photo-only step and «Ещё фото» with tap zoom", async () => {
    const card = makeCard({
      steps: [
        { pos: 0, text: "Сварите бульон.", text_annotated: null, refs: [], timers: [], image_url: "https://povarenok.ru/s1.jpg", image_proxy_url: "/api/v1/images?u=step1" },
        { pos: 1, text: "", text_annotated: null, refs: [], timers: [], image_url: "https://povarenok.ru/s2.jpg", image_proxy_url: "/api/v1/images?u=step2" },
        { pos: 2, text: "Подать.", text_annotated: null, refs: [], timers: [], image_url: null, image_proxy_url: null },
      ],
      extra_photos: ["/api/v1/images?u=extra1", "/api/v1/images?u=extra2"],
    });
    await openRecipeView(card);

    // The step photo renders inside its step and zooms on tap.
    const stepPhoto = screen.getByRole("button", { name: "Увеличить фото: Шаг 1" });
    expect(stepPhoto.querySelector("img")?.getAttribute("src")).toBe("/api/v1/images?u=step1");
    expect(screen.getByText("Сварите бульон.")).toBeInTheDocument();
    fireEvent.click(stepPhoto);
    const lightbox = screen.getByRole("dialog", { name: "Фото: Шаг 1" });
    expect(within(lightbox).getByRole("img").getAttribute("src")).toBe("/api/v1/images?u=step1");
    fireEvent.click(lightbox);
    expect(screen.queryByRole("dialog", { name: "Фото: Шаг 1" })).not.toBeInTheDocument();

    // The photo-only step renders its photo with no text gap.
    const photoOnly = screen.getByRole("button", { name: "Увеличить фото: Шаг 2" });
    expect(photoOnly.closest("li")?.textContent?.trim()).toBe("");

    // Extras form their own section after the steps and zoom the same way.
    expect(screen.getByRole("heading", { name: "Ещё фото" })).toBeInTheDocument();
    const extra = screen.getByRole("button", { name: "Увеличить фото: Ещё фото 2" });
    expect(extra.querySelector("img")?.getAttribute("src")).toBe("/api/v1/images?u=extra2");
    fireEvent.click(extra);
    expect(screen.getByRole("dialog", { name: "Фото: Ещё фото 2" })).toBeInTheDocument();
  });

  it("renders marked-up step badges scaled to portions and plain steps as-is", async () => {
    const card = makeCard({
      steps: [
        {
          pos: 0,
          text: "Добавьте свеклу и варите 15 минут.",
          text_annotated: "Добавьте свеклу [175 г] и варите 15 минут.",
          refs: [{ ingredient_pos: 0, share: 0.5, span: [16, 23] }],
          timers: [{ seconds: 900, span: [33, 41] }],
          image_url: null,
          image_proxy_url: null,
        },
        { pos: 1, text: "Добавьте овощи.", text_annotated: null, refs: [], timers: [], image_url: null, image_proxy_url: null },
      ],
    });
    await openRecipeView(card);
    // Half of the 350 g line at the base portions: the badge sits in the step.
    const badge = screen.getByText("180 г", { selector: ".food-step__qty" });
    expect(badge).toHaveClass("food-step__qty");
    // The timer phrase is highlighted only — no timer button in the card.
    expect(screen.getByText("15 минут")).toHaveClass("food-steps__time");
    expect(screen.queryByRole("button", { name: /таймер/i })).not.toBeInTheDocument();
    expect(screen.getByText("Добавьте овощи.")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Больше порций" }));
    fireEvent.click(screen.getByRole("button", { name: "Больше порций" }));
    // 4 → 6 portions: half of 350 г scaled by 1.5 rounds to 260 г.
    expect(await screen.findByText("260 г")).toHaveClass("food-step__qty");
  });

  it("adds the missing lines to the open week with the chosen portions", async () => {
    const mutateAsync = vi.fn().mockResolvedValue({ items: [] });
    vi.mocked(useAddFoodShoppingManual).mockReturnValue(castMutation(mutateAsync));
    await openRecipeView(makeCard());

    fireEvent.click(screen.getByRole("button", { name: "Больше порций" }));
    fireEvent.click(screen.getByRole("button", { name: "Больше порций" }));
    fireEvent.click(screen.getByRole("button", { name: /Добавить недостающее/ }));
    await waitFor(() => expect(mutateAsync).toHaveBeenCalledTimes(1));
    const call = mutateAsync.mock.calls[0]?.[0] as { body: { items: Array<Record<string, unknown>> } };
    // «мало» and «нет» lines only, quantities scaled to 6 portions.
    expect(call.body.items).toHaveLength(2);
    expect(call.body.items[0]).toMatchObject({ ingredient_id: "ing-2", qty: 270 });
    expect(call.body.items[1]).toMatchObject({ name: "соль по вкусу" });
    expect(call.body.items[1]).not.toHaveProperty("qty");
    expect(await screen.findByText(/Добавлено в «Купить»/)).toBeInTheDocument();
  });

  it("shows «уже в покупках» when the dish stands as a cooked dish", async () => {
    const monday = currentMonday(TZ);
    planMock.mockReturnValue(
      castQuery({
        week: monday,
        entries: [
          {
            id: "entry-1",
            day: monday,
            slot: "dinner",
            recipe_id: "recipe-1",
            title: "Борщ",
            servings: 4,
            cook_mode: "cook",
            leftover_of: null,
            status: "planned",
            version: 1,
            off_schedule: false,
            unsafe_for: [],
            missing_equipment: [],
            warning: null,
            kcal: null,
            protein: null,
            fat: null,
            carbs: null,
          },
        ],
        summary: { total: 1, fiber_high: 1, low_fat: 0, fish: 0, legume: 0 },
      }),
    );
    await openRecipeView(makeCard());

    expect(await screen.findByText(/Уже в покупках/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Добавить недостающее/ })).toBeNull();
  });

  it("asks «всё равно поставить» only for an unsafe recipe", async () => {
    const setSlot = vi.fn().mockResolvedValue({});
    vi.mocked(useSetFoodPlanSlot).mockReturnValue(castMutation(setSlot));
    await openRecipeView(makeCard({ unsafe_for: [{ user_id: "user-2", display_name: "Аня" }] }));

    fireEvent.click(screen.getByRole("button", { name: "В план" }));
    const planDialog = await screen.findByRole("dialog", { name: "В план: Борщ" });
    expect(within(planDialog).getByRole("button", { name: "Всё равно поставить" })).toBeInTheDocument();
    expect(within(planDialog).queryByRole("button", { name: "В план" })).toBeNull();

    fireEvent.click(within(planDialog).getByRole("button", { name: "Всё равно поставить" }));
    fireEvent.click(within(planDialog).getByRole("button", { name: "Всё равно поставить" }));
    await waitFor(() =>
      expect(setSlot).toHaveBeenCalledWith(expect.objectContaining({ body: expect.objectContaining({ allow_allergen: true }) })),
    );
  });

  it("places a safe recipe with a plain «В план»", async () => {
    const setSlot = vi.fn().mockResolvedValue({});
    vi.mocked(useSetFoodPlanSlot).mockReturnValue(castMutation(setSlot));
    await openRecipeView(makeCard());

    fireEvent.click(screen.getByRole("button", { name: "В план" }));
    const planDialog = await screen.findByRole("dialog", { name: "В план: Борщ" });
    expect(within(planDialog).queryByRole("button", { name: "Всё равно поставить" })).toBeNull();
    fireEvent.click(within(planDialog).getByRole("button", { name: "В план" }));
    await waitFor(() => expect(setSlot).toHaveBeenCalledTimes(1));
  });

  it("warns that placing replaces the dish in an occupied slot", async () => {
    const monday = currentMonday(TZ);
    planMock.mockReturnValue(
      castQuery({
        week: monday,
        entries: [
          {
            id: "entry-1",
            day: zonedToday(TZ),
            slot: "dinner",
            recipe_id: "recipe-2",
            title: "Плов",
            servings: 4,
            cook_mode: "cook",
            leftover_of: null,
            status: "planned",
            version: 1,
            off_schedule: false,
            unsafe_for: [],
            missing_equipment: [],
            warning: null,
            kcal: null,
            protein: null,
            fat: null,
            carbs: null,
          },
        ],
        summary: { total: 1, fiber_high: 1, low_fat: 0, fish: 0, legume: 0 },
      }),
    );
    await openRecipeView(makeCard());

    fireEvent.click(screen.getByRole("button", { name: "В план" }));
    const planDialog = await screen.findByRole("dialog", { name: "В план: Борщ" });
    expect(within(planDialog).getByText(/Сейчас здесь «Плов»/)).toBeInTheDocument();
    expect(within(planDialog).getByRole("button", { name: "Заменить" })).toBeInTheDocument();
  });

  it("keeps a single lime button on the card", async () => {
    await openRecipeView(makeCard());
    expect(document.querySelectorAll(".cv-btn--primary")).toHaveLength(1);
  });

  it("saves the rating instantly on a star tap and re-saves with reason/never", async () => {
    const save = vi.fn().mockResolvedValue({});
    vi.mocked(useSetFoodFeedback).mockReturnValue(castMutation(save));
    await openRecipeView(makeCard());

    expect(screen.queryByRole("button", { name: "Сохранить оценку" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Оценить на 5" }));
    await waitFor(() =>
      expect(save).toHaveBeenCalledWith({
        params: { path: { id: "space-1", rid: "recipe-1" } },
        body: { stars: 5, never_suggest: false, reason: null, note: null },
      }),
    );

    fireEvent.click(screen.getByRole("checkbox", { name: "Больше не предлагать" }));
    fireEvent.click(screen.getByRole("button", { name: "Жирно" }));
    await waitFor(() =>
      expect(save).toHaveBeenCalledWith({
        params: { path: { id: "space-1", rid: "recipe-1" } },
        body: { stars: 5, never_suggest: true, reason: "fatty", note: null },
      }),
    );
  });

  it("shows reasons only after the first star and keeps «never» disabled before it", async () => {
    const save = vi.fn().mockResolvedValue({});
    vi.mocked(useSetFoodFeedback).mockReturnValue(castMutation(save));
    await openRecipeView(makeCard());

    expect(screen.queryByText(/Сначала поставьте оценку/)).not.toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "Больше не предлагать" })).toHaveAttribute("aria-disabled", "true");
    expect(screen.queryByRole("button", { name: "Жирно" })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Оценить на 5" }));
    await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
    expect(screen.getByRole("checkbox", { name: "Больше не предлагать" })).not.toHaveAttribute("aria-disabled", "true");
    expect(screen.getByRole("button", { name: "Жирно" })).toBeEnabled();
  });

  it("toggles the favourite mark", async () => {
    const add = vi.fn().mockResolvedValue(undefined);
    vi.mocked(useAddFoodFavorite).mockReturnValue(castMutation(add));
    await openRecipeView(makeCard());

    fireEvent.click(screen.getByRole("button", { name: "В избранное" }));
    await waitFor(() =>
      expect(add).toHaveBeenCalledWith({ params: { path: { id: "space-1", rid: "recipe-1" } } }),
    );
  });
});

describe("own recipes", () => {
  it("validates the new-recipe form before sending", async () => {
    const create = vi.fn().mockResolvedValue({ id: "recipe-new" });
    vi.mocked(useCreateFoodRecipe).mockReturnValue(castMutation(create));
    searchMock.mockReturnValue(castQuery({ items: [makeSummary()], next_cursor: null, hidden_by_equipment: 0 }));
    renderPanel();

    fireEvent.click(screen.getByRole("button", { name: "Новый рецепт" }));
    const dialog = await screen.findByRole("dialog", { name: "Новый рецепт" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Добавить рецепт" }));
    expect(await within(dialog).findByText("Название обязательно.")).toBeInTheDocument();
    expect(create).not.toHaveBeenCalled();

    fireEvent.change(within(dialog).getByLabelText("Название"), { target: { value: "Щи" } });
    fireEvent.change(within(dialog).getByLabelText(/Ингредиенты/), { target: { value: "капуста 400 г\nсоль по вкусу" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Добавить рецепт" }));
    await waitFor(() => expect(create).toHaveBeenCalledTimes(1));
    const call = create.mock.calls[0]?.[0] as { body: Record<string, unknown> };
    expect(call.body).toMatchObject({ title: "Щи", servings: 4, ingredients: ["капуста 400 г", "соль по вкусу"] });
    expect(call.body).not.toHaveProperty("equipment");
  });

  it("edits and deletes a manual recipe", async () => {
    const save = vi.fn().mockResolvedValue({ id: "recipe-1" });
    vi.mocked(useUpdateFoodRecipe).mockReturnValue(castMutation(save));
    const remove = vi.fn().mockResolvedValue(undefined);
    vi.mocked(useDeleteFoodRecipe).mockReturnValue(castMutation(remove));
    await openRecipeView(makeCard({ source_code: "manual", source_name: "Свои", source_url: null, equipment: ["stove"] }));

    fireEvent.click(screen.getByRole("button", { name: "Изменить" }));
    const form = await screen.findByRole("dialog", { name: "Изменить свой рецепт" });
    fireEvent.click(within(form).getByRole("button", { name: "Сохранить" }));
    await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
    const call = save.mock.calls[0]?.[0] as { body: Record<string, unknown> };
    expect(call.body).toMatchObject({ title: "Борщ", equipment: ["stove"] });

    fireEvent.click(screen.getByRole("button", { name: "Удалить" }));
    await waitFor(() => expect(remove).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("says everything is home when nothing is missing", async () => {
    const full = makeCard({
      ingredients: [
        makeIngredient({ pos: 0, have: "have" }),
        makeIngredient({ pos: 1, have: "have" }),
      ],
      have_have: 3,
      have_total: 3,
    });
    await openRecipeView(full);

    expect(await screen.findByText(/Всё нужное уже есть дома/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Добавить недостающее/ })).toBeNull();
  });

  it("lists weekend meals for a Saturday slot", async () => {
    prefsMock.mockReturnValue(
      castQuery({
        timezone: TZ,
        equipment: ["stove", "oven"],
        meals: { days: [["breakfast", "lunch", "dinner"], ["breakfast", "lunch", "dinner"], ["breakfast", "lunch", "dinner"], ["breakfast", "lunch", "dinner"], ["breakfast", "lunch", "dinner"], ["breakfast", "dinner"], ["breakfast", "dinner"]] },
        servings: 4,
        servings_auto: false,
        weekday_max_min: 45,
        breakfast_max_min: 20,
      agent_planner: false,
      agent_configured: false,
        weekend_max_min: 90,
        cuisines_prefer: [],
        cuisines_avoid: [],
        aisle_order: [],
        onboarded_at: "2026-01-01T00:00:00Z",
        members: [],
      }),
    );
    await openRecipeView(makeCard());

    fireEvent.click(screen.getByRole("button", { name: "В план" }));
    const planDialog = await screen.findByRole("dialog", { name: "В план: Борщ" });
    const saturday = weekDays(currentMonday(TZ))[5];
    fireEvent.change(within(planDialog).getByLabelText("День"), { target: { value: saturday } });
    const mealSelect = within(planDialog).getByLabelText("Приём пищи") as HTMLSelectElement;
    const options = Array.from(mealSelect.options).map((option) => option.text);
    expect(options).toEqual(["Завтрак", "Ужин"]);
  });
});
