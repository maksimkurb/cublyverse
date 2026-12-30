import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { FoodMemberPrefs, FoodPlan, FoodPlanAlternative, FoodPlanEntry, FoodPrefs, FoodWriteoffPreview } from "../../api/client";
import { makeFakeHost } from "../../test/fakeHost";
import { renderWithHost } from "../../test/render";
import { resetToastsForTests, ToastHost } from "../../ui/toasts";
import {
  useClearFoodPlanSlot,
  useCookFoodPlanSlot,
  useCreateFoodComment,
  useDeleteFoodComment,
  useFoodComments,
  useFoodPlan,
  useFoodPrefs,
  useMyFoodPrefs,
  useGenerateFoodPlan,
  useFoodGenerationJob,
  useCurrentFoodGenerationJob,
  useMoveFoodPlanSlot,
  usePutFoodDinnerOnLunch,
  useReopenFoodPlanSlot,
  useSetFoodFeedback,
  useSetFoodPlanSlot,
  useSkipFoodPlanSlot,
  useSuggestFoodAlternatives,
  useSwapFoodPlanSlot,
  useFoodWriteoff,
} from "./data";
import { currentMonday, dayHeading, weekRangeLabel, zonedToday } from "./week";
import FoodScreen, { shoppingWeekFromQuery } from "./FoodScreen";

vi.mock("./data", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./data")>();
  const mutation = () => ({ mutateAsync: vi.fn().mockResolvedValue(undefined) });
  const query = (data: unknown) => ({
    data,
    isPending: false,
    isError: false,
    isSuccess: true,
    error: null,
    refetch: vi.fn(),
  });
  return {
    ...actual,
    useFoodPrefs: vi.fn(() => query(null)),
    useFoodPlan: vi.fn(() => query(null)),
    useFoodComments: vi.fn(() => query({ items: [] })),
    useFoodWriteoff: vi.fn(() => query(null)),
    useGenerateFoodPlan: vi.fn(mutation),
    useFoodGenerationJob: vi.fn(() => query(null)),
    useCurrentFoodGenerationJob: vi.fn(() => query(undefined)),
    useSetFoodPlanSlot: vi.fn(mutation),
    useClearFoodPlanSlot: vi.fn(mutation),
    useCookFoodPlanSlot: vi.fn(mutation),
    useSkipFoodPlanSlot: vi.fn(mutation),
    usePutFoodDinnerOnLunch: vi.fn(mutation),
    useReopenFoodPlanSlot: vi.fn(mutation),
    useMoveFoodPlanSlot: vi.fn(mutation),
    useSuggestFoodAlternatives: vi.fn(mutation),
    useSwapFoodPlanSlot: vi.fn(mutation),
    useSetFoodFeedback: vi.fn(mutation),
    useCreateFoodComment: vi.fn(mutation),
    useDeleteFoodComment: vi.fn(mutation),
    useUpdateFoodPrefs: vi.fn(mutation),
    useUpdateMyFoodPrefs: vi.fn(mutation),
    useMyFoodPrefs: vi.fn(() => query(null)),
    useFoodIngredients: vi.fn(() => query([])),
    useFoodRecipe: vi.fn(() => query(null)),
    useAddFoodFavorite: vi.fn(mutation),
    useRemoveFoodFavorite: vi.fn(mutation),
    useAddFoodShoppingManual: vi.fn(mutation),
    useCreateFoodRecipe: vi.fn(mutation),
    useUpdateFoodRecipe: vi.fn(mutation),
    useDeleteFoodRecipe: vi.fn(mutation),
    useDeleteMyFoodNote: vi.fn(mutation),
  };
});

vi.mock("../workspaces/selection", () => ({
  useCurrentWorkspace: () => ({ current: { id: "space-1", name: "Семья" } }),
}));
const voiceHoisted = vi.hoisted(() => ({ available: false }));
vi.mock("./livekit", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./livekit")>();
  return { ...actual, useAnyVoiceAvailable: () => voiceHoisted.available };
});
vi.mock("./stream", () => ({
  useFoodStream: () => undefined,
  useFoodPresence: () => [],
  useFoodToasts: () => [],
  isFoodStreamConnected: () => false,
}));
vi.mock("../workspaces/SpaceBar", async () => {
  const React = await import("react");
  return {
    // A marker, so a header that renders the space button again fails loudly.
    SpaceButton: () => React.createElement("button", { type: "button", "aria-label": "Пространство: Семья" }, "Пространство"),
    SpaceState: () => null,
    SpaceControls: () => null,
  };
});
vi.mock("../../api/query", () => ({
  $api: {
    useQuery: () => ({ data: undefined, isPending: false, isError: false, error: null, refetch: vi.fn() }),
  },
}));

const prefsMock = vi.mocked(useFoodPrefs);
const myPrefsMock = vi.mocked(useMyFoodPrefs);
const react = vi.hoisted(() => vi.fn());
vi.mock("../../ui/kubi/motion", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../ui/kubi/motion")>()),
  kubiReact: react,
}));

const planMock = vi.mocked(useFoodPlan);
const commentsMock = vi.mocked(useFoodComments);
const writeoffMock = vi.mocked(useFoodWriteoff);
const generateMock = vi.mocked(useGenerateFoodPlan);
const setSlotMock = vi.mocked(useSetFoodPlanSlot);
const clearSlotMock = vi.mocked(useClearFoodPlanSlot);
const cookMock = vi.mocked(useCookFoodPlanSlot);
const skipMock = vi.mocked(useSkipFoodPlanSlot);
const reopenMock = vi.mocked(useReopenFoodPlanSlot);
const moveMock = vi.mocked(useMoveFoodPlanSlot);
const suggestMock = vi.mocked(useSuggestFoodAlternatives);
const swapMock = vi.mocked(useSwapFoodPlanSlot);
const feedbackMock = vi.mocked(useSetFoodFeedback);
const createCommentMock = vi.mocked(useCreateFoodComment);
const deleteCommentMock = vi.mocked(useDeleteFoodComment);

void useFoodGenerationJob;
void useCurrentFoodGenerationJob;
void clearSlotMock;
void skipMock;
void reopenMock;
void moveMock;
void feedbackMock;
void deleteCommentMock;

const TZ = "Europe/Moscow";
const TODAY = zonedToday(TZ);
const MONDAY = currentMonday(TZ);

function castQuery<T>(value: unknown): T {
  return {
    data: value,
    isPending: false,
    isError: false,
    isSuccess: true,
    error: null,
    refetch: vi.fn(),
  } as unknown as T;
}

function castMutation<T>(mutateAsync: ReturnType<typeof vi.fn>): T {
  return { mutateAsync } as unknown as T;
}

function makeMyPrefs(): FoodMemberPrefs {
  return {
    allergens: [],
    never_ingredients: [],
    dislike_ingredients: [],
    never: [],
    dislike: [],
    notes: [],
    notify: { weekly: false, weekly_at: "sun 18:00", morning: false, morning_at: "08:00" },
    onboarded_at: "2026-01-01T00:00:00Z",
  } as unknown as FoodMemberPrefs;
}

function makePrefs(): FoodPrefs {
  return {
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
  } as unknown as FoodPrefs;
}

let entrySeq = 0;
function makeEntry(overrides: Partial<FoodPlanEntry> = {}): FoodPlanEntry {
  entrySeq += 1;
  return {
    id: `entry-${entrySeq}`,
    day: TODAY,
    slot: "dinner",
    recipe_id: "recipe-1",
    title: "Борщ",
    servings: 4,
    cook_mode: "cook",
    leftover_of: null,
    status: "planned",
    version: 3,
    off_schedule: false,
    unsafe_for: [],
    missing_equipment: [],
    warning: null,
    photo: null,
    kcal: null,
    protein: null,
    fat: null,
    carbs: null,
    alternatives: [],
    ...overrides,
  };
}

function makePlan(entries: FoodPlanEntry[]): FoodPlan {
  return {
    week: MONDAY,
    entries,
    summary: { total: 21, fiber_high: 15, low_fat: 18, fish: 0, legume: 1 },
  };
}

function makeAlternative(overrides: Partial<FoodPlanAlternative> = {}): FoodPlanAlternative {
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

function makeWriteoff(entry: FoodPlanEntry): FoodWriteoffPreview {
  return {
    entry,
    items: [
      {
        pantry_id: "pantry-1",
        name: "Свёкла",
        ingredient_id: "ing-1",
        qty: 500,
        unit: "г",
        level: "have",
        location: "fridge",
        expires_on: null,
        need_qty: 350,
        need_unit: "г",
        action: "subtract",
      },
      {
        pantry_id: "pantry-2",
        name: "Морковь",
        ingredient_id: "ing-2",
        qty: 200,
        unit: "г",
        level: "have",
        location: "fridge",
        expires_on: null,
        need_qty: 180,
        need_unit: "г",
        action: "subtract",
      },
    ],
  };
}

function renderScreen() {
  const host = makeFakeHost();
  renderWithHost(<FoodScreen />, host);
  return host;
}

beforeEach(() => {
  window.history.replaceState(null, "", "/app/food");
  vi.clearAllMocks();
  resetToastsForTests();
  voiceHoisted.available = false;
  entrySeq = 0;
  prefsMock.mockReturnValue(castQuery(makePrefs()));
  planMock.mockReturnValue(castQuery(makePlan([])));
  commentsMock.mockReturnValue(castQuery({ items: [] }));
  writeoffMock.mockReturnValue(castQuery<ReturnType<typeof useFoodWriteoff>>(null));
  for (const hook of [generateMock, setSlotMock, cookMock, suggestMock, createCommentMock]) {
    hook.mockReturnValue(castMutation(vi.fn().mockResolvedValue(undefined)));
  }
  suggestMock.mockReturnValue(castMutation(vi.fn().mockResolvedValue({ entry: null, items: [] })));
});

describe("FoodScreen week", () => {
  it("validates the week of a shopping deep link", () => {
    expect(shoppingWeekFromQuery("2026-12-16")).toBe("2026-12-14");
    expect(shoppingWeekFromQuery("2026-12-14")).toBe("2026-12-14");
    expect(shoppingWeekFromQuery("nope")).toBeNull();
    expect(shoppingWeekFromQuery("2026-02-31")).toBeNull();
    expect(shoppingWeekFromQuery(null)).toBeNull();
  });

  it("shows tabs with the week first", () => {
    renderScreen();

    expect(screen.getByRole("button", { name: "Неделя" })).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByRole("button", { name: "Рецепты" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Купить" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Дома" })).toBeInTheDocument();
    const tabs = screen.getByRole("group", { name: "Раздел" });
    expect(within(tabs).queryByRole("button", { name: "Настройки" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Настройки" })).toBeInTheDocument();
    // The space switcher lives in «Семья и участники», not in the header.
    expect(screen.queryByRole("button", { name: /Пространство/ })).not.toBeInTheDocument();
  });

  it("shows a progress bar while the week is being generated", async () => {
    let resolveGenerate: (value: { entries: never[]; reasons: never[]; week: string; seed: number }) => void = () => undefined;
    const pending = new Promise<{ entries: never[]; reasons: never[]; week: string; seed: number }>((resolve) => {
      resolveGenerate = resolve;
    });
    const mutateAsync = vi.fn().mockReturnValue(pending);
    generateMock.mockReturnValue(castMutation(mutateAsync));
    renderScreen();

    fireEvent.click(screen.getByRole("button", { name: "Собрать неделю" }));

    expect(await screen.findByRole("progressbar", { name: "Собираем неделю…" })).toBeInTheDocument();
    expect(screen.getByText("Собираем неделю…")).toBeInTheDocument();

    // No double submit while pending.
    expect(screen.getByRole("button", { name: "Собрать неделю" })).toBeDisabled();

    resolveGenerate({ entries: [], reasons: [], week: MONDAY, seed: 1 });
    await waitFor(() => expect(screen.queryByRole("progressbar")).not.toBeInTheDocument());
  });

  it("labels a day rebuild as rework in the progress bar", async () => {
    planMock.mockReturnValue(castQuery(makePlan([makeEntry()])));
    let resolveGenerate: (value: { entries: never[]; reasons: never[]; week: string; seed: number }) => void = () => undefined;
    const pending = new Promise<{ entries: never[]; reasons: never[]; week: string; seed: number }>((resolve) => {
      resolveGenerate = resolve;
    });
    const mutateAsync = vi.fn().mockReturnValue(pending);
    generateMock.mockReturnValue(castMutation(mutateAsync));
    renderScreen();

    fireEvent.click(screen.getByRole("button", { name: /Пересобрать/ }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Пересобрать день" }));

    expect(await screen.findByRole("progressbar", { name: "Переделываем день…" })).toBeInTheDocument();

    resolveGenerate({ entries: [], reasons: [], week: MONDAY, seed: 2 });
    await waitFor(() => expect(screen.queryByRole("progressbar")).not.toBeInTheDocument());
  });

  it("offers «Собрать неделю» on an empty week", async () => {
    const mutateAsync = vi.fn().mockResolvedValue({ entries: [], reasons: [], week: MONDAY, seed: 1 });
    generateMock.mockReturnValue(castMutation(mutateAsync));
    renderScreen();

    expect(screen.getByText("Неделя пустая")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Собрать неделю" }));

    await waitFor(() =>
      expect(mutateAsync).toHaveBeenCalledWith({
        params: { path: { id: "space-1" } },
        body: { week: MONDAY, mode: "empty" },
      }),
    );
  });

  it("does not offer building on a past week", () => {
    renderScreen();
    fireEvent.click(screen.getByRole("button", { name: "Предыдущая неделя" }));

    expect(screen.getByText("Неделя пустая")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Собрать неделю" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Пересобрать/ })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Добавить блюдо" })).toBeInTheDocument();

    for (let i = 0; i < 2; i++) {
      fireEvent.click(screen.getByRole("button", { name: "Следующая неделя" }));
      expect(screen.getByRole("button", { name: "Собрать неделю" })).toBeInTheDocument();
      expect(screen.getByRole("button", { name: /Пересобрать/ })).toBeInTheDocument();
    }
  });

  it("shows the summary and rebuilds the week from the sheet", async () => {
    planMock.mockReturnValue(castQuery(makePlan([makeEntry()])));
    const mutateAsync = vi.fn().mockResolvedValue({ entries: [], reasons: [], week: MONDAY, seed: 2 });
    generateMock.mockReturnValue(castMutation(mutateAsync));
    renderScreen();

    expect(screen.getByRole("button", { name: "Открыть рецепт: Ужин: Борщ" })).toBeInTheDocument();
    expect(screen.getByText("15 из 21")).toBeInTheDocument();
    // Rebuilding no longer lives in the week «⋯» menu.
    expect(screen.queryByRole("button", { name: "Действия недели" })).not.toBeInTheDocument();
    expect(screen.queryByText("Собрать заново")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Пересобрать/ }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Неделю" }));
    fireEvent.click(within(dialog).getByRole("button", { name: "Пересобрать неделю" }));
    await waitFor(() =>
      expect(mutateAsync).toHaveBeenCalledWith({
        params: { path: { id: "space-1" } },
        body: { week: MONDAY, mode: "all" },
      }),
    );
  });

  it("formats big numbers in Russian", () => {
    planMock.mockReturnValue(
      castQuery({
        ...makePlan([makeEntry()]),
        summary: { total: 1049, fiber_high: 1000, low_fat: 900, fish: 2, legume: 0 },
      }),
    );
    renderScreen();

    expect(screen.getByText(/1\s000 из 1\s049/)).toBeInTheDocument();
  });

  it("replaces a slot from the actions menu via the recipe search in choose mode", async () => {
    planMock.mockReturnValue(castQuery(makePlan([makeEntry()])));
    const suggest = vi.fn().mockResolvedValue({ entry: makeEntry(), items: [makeAlternative()] });
    suggestMock.mockReturnValue(castMutation(suggest));
    const apply = vi.fn().mockResolvedValue(makeEntry({ recipe_id: "recipe-2", title: "Щи" }));
    setSlotMock.mockReturnValue(castMutation(apply));
    renderScreen();

    fireEvent.click(screen.getByRole("button", { name: "Действия: Борщ" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Заменить" }));

    // The week gives way to the catalogue search in choose mode: heading,
    // focused field, the popular candidates first with their reasons.
    expect(await screen.findByRole("heading", { name: "Заменить: ужин" })).toBeInTheDocument();
    expect(suggest).toHaveBeenCalledWith({
      params: { path: { id: "space-1", day: TODAY, slot: "dinner" } },
      body: { limit: 20 },
    });
    expect(screen.getByLabelText("Поиск рецептов")).toBe(document.activeElement);
    expect(screen.getByRole("button", { name: /Случайные/ })).toBeInTheDocument();
    await waitFor(() => expect(screen.getByText("Щи")).toBeInTheDocument());
    expect(screen.getByText(/есть капуста, срок до пт/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Открыть рецепт: Ужин: Борщ" })).not.toBeInTheDocument();

    // «Варим ещё на N дней» still applies to the new dish.
    fireEvent.click(screen.getByRole("button", { name: "Варим ещё на 2 дня: Щи" }));
    fireEvent.click(screen.getByRole("button", { name: "Выбрать: Щи" }));
    await waitFor(() =>
      expect(apply).toHaveBeenCalledWith({
        params: { path: { id: "space-1", day: TODAY, slot: "dinner" } },
        body: { recipe_id: "recipe-2", leftover_days: 2, version: 3 },
      }),
    );
    // The answer to «did it change?».
    render(<ToastHost />);
    expect(await screen.findByText(/^Ужин, .*: «Щи»\.$/)).toBeInTheDocument();
  });

  it("shows ready-made alternatives as swipeable cards and swaps in one tap", async () => {
    planMock.mockReturnValue(
      castQuery(
        makePlan([
          makeEntry({
            alternatives: [
              { recipe_id: "recipe-2", title: "Щи", total_min: 30, photo: null },
              { recipe_id: "recipe-3", title: "Плов", total_min: null, photo: null },
            ],
          }),
        ]),
      ),
    );
    const swap = vi.fn().mockResolvedValue(makeEntry({ recipe_id: "recipe-2", title: "Щи", version: 4 }));
    swapMock.mockReturnValue(castMutation(swap));
    renderScreen();

    expect(screen.getByRole("button", { name: "Следующий вариант, сейчас 1 из 3" })).toHaveTextContent("ещё 2");
    expect(document.querySelector(".food-swipe__dots")).toBeNull();
    expect(document.querySelectorAll(".food-swipe__track .food-swipe__card")).toHaveLength(3);
    expect(screen.getByRole("button", { name: "Открыть вариант: Щи" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Заменить на: Щи" }));
    await waitFor(() =>
      expect(swap).toHaveBeenCalledWith({
        params: { path: { id: "space-1", day: TODAY, slot: "dinner" } },
        body: { recipe_id: "recipe-2", version: 3 },
      }),
    );
    expect(screen.getByRole("button", { name: "Заменить на: Плов" })).toBeInTheDocument();
  });

  it("uses the shared microphone FAB instead of an inline «Что изменить?» row", () => {
    voiceHoisted.available = true;
    planMock.mockReturnValue(castQuery(makePlan([makeEntry()])));
    renderScreen();

    expect(screen.queryByLabelText("Что изменить в плане?")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Спросить" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Сказать голосом" })).not.toBeInTheDocument();
  });

  it("returns from the replace search to the week with the back button", async () => {
    planMock.mockReturnValue(castQuery(makePlan([makeEntry()])));
    const suggest = vi.fn().mockResolvedValue({ entry: makeEntry(), items: [makeAlternative()] });
    suggestMock.mockReturnValue(castMutation(suggest));
    renderScreen();

    fireEvent.click(screen.getByRole("button", { name: "Действия: Борщ" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Заменить" }));
    expect(await screen.findByRole("heading", { name: "Заменить: ужин" })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Назад" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Открыть рецепт: Ужин: Борщ" })).toBeInTheDocument());
    expect(screen.queryByRole("heading", { name: "Заменить: ужин" })).not.toBeInTheDocument();
  });

  it("opens a recipe of the replace list as its own screen and returns to the list", async () => {
    planMock.mockReturnValue(castQuery(makePlan([makeEntry()])));
    suggestMock.mockReturnValue(castMutation(vi.fn().mockResolvedValue({ entry: makeEntry(), items: [makeAlternative()] })));
    renderScreen();

    fireEvent.click(screen.getByRole("button", { name: "Действия: Борщ" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Заменить" }));
    expect(screen.getByText("Сейчас: Борщ")).toBeInTheDocument();
    // Neither tabs nor days: nothing here leads away from the replacement.
    expect(screen.queryByRole("group", { name: "Раздел" })).not.toBeInTheDocument();
    expect(screen.queryByRole("group", { name: "Дни недели" })).not.toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("Поиск рецептов"), { target: { value: "щ" } });
    fireEvent.change(screen.getByLabelText("Поиск рецептов"), { target: { value: "" } });
    fireEvent.click(await screen.findByRole("button", { name: "Открыть рецепт: Щи" }));
    expect(screen.queryByRole("heading", { name: "Заменить: ужин" })).not.toBeInTheDocument();
    expect(window.location.search).toBe(`?replace=${TODAY}.dinner&view=recipe-2`);

    fireEvent.click(screen.getByRole("button", { name: "Назад" }));
    expect(await screen.findByRole("heading", { name: "Заменить: ужин" })).toBeInTheDocument();
    expect(window.location.search).toBe(`?replace=${TODAY}.dinner`);
    expect(screen.getByRole("button", { name: "Выбрать: Щи" })).toBeInTheDocument();
  });

  it("asks which meal of the shown day a new dish fills", async () => {
    planMock.mockReturnValue(castQuery(makePlan([makeEntry()])));
    suggestMock.mockReturnValue(castMutation(vi.fn().mockResolvedValue({ entry: null, items: [] })));
    renderScreen();

    fireEvent.click(screen.getByRole("button", { name: "Добавить блюдо" }));
    // A filled meal says that its dish goes away.
    expect(await screen.findByRole("button", { name: /^Ужин/ })).toHaveTextContent("Заменит: Борщ");
    fireEvent.click(screen.getByRole("button", { name: /^Завтрак/ }));
    expect(await screen.findByRole("heading", { name: "Добавить: завтрак" })).toBeInTheDocument();
  });

  it("places a snack on demand from the day's snack button", async () => {
    planMock.mockReturnValue(castQuery(makePlan([makeEntry()])));
    const suggest = vi.fn().mockResolvedValue({ entry: null, items: [makeAlternative()] });
    suggestMock.mockReturnValue(castMutation(suggest));
    const apply = vi.fn().mockResolvedValue(makeEntry({ slot: "snack", recipe_id: "recipe-2", title: "Щи" }));
    setSlotMock.mockReturnValue(castMutation(apply));
    renderScreen();

    fireEvent.click(screen.getByRole("button", { name: /перекус/i }));
    expect(await screen.findByRole("heading", { name: "Добавить: перекус" })).toBeInTheDocument();
    await waitFor(() => expect(screen.getByText("Щи")).toBeInTheDocument());
    expect(suggest).toHaveBeenCalledWith({
      params: { path: { id: "space-1", day: TODAY, slot: "snack" } },
      body: { limit: 20 },
    });

    fireEvent.click(screen.getByRole("button", { name: "Выбрать: Щи" }));
    await waitFor(() =>
      expect(apply).toHaveBeenCalledWith({
        params: { path: { id: "space-1", day: TODAY, slot: "snack" } },
        body: { recipe_id: "recipe-2" },
      }),
    );
  });

  it("hides days with no scheduled cooking and no entries from the week strip", async () => {
    const full = ["breakfast", "lunch", "dinner"];
    prefsMock.mockReturnValue(
      castQuery({ ...makePrefs(), meals: { days: [full, full, full, full, full, [], []] } }),
    );
    planMock.mockReturnValue(castQuery(makePlan([])));
    renderScreen();

    expect(await screen.findByRole("button", { name: /Понедельник/ })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Суббота/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Воскресенье/ })).not.toBeInTheDocument();
  });

  it("says the meal and the calories in the one caption of a dish row", () => {
    planMock.mockReturnValue(castQuery(makePlan([makeEntry({ kcal: 519.6, protein: 24 })])));
    renderScreen();

    expect(screen.getByRole("button", { name: "Открыть рецепт: Ужин: Борщ" })).toHaveTextContent("Ужин · 520 ккал");
    expect(screen.queryByText(/Б 24/)).not.toBeInTheDocument();
  });

  it("shows the no-cooking caption on a day off with the snack button kept", async () => {
    prefsMock.mockReturnValue(
      castQuery({ ...makePrefs(), meals: { days: [[], [], [], [], [], [], []] } }),
    );
    planMock.mockReturnValue(castQuery(makePlan([])));
    renderScreen();

    expect(await screen.findByText("В этот день готовки нет")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /перекус/i })).toBeInTheDocument();
  });

  it("sends the selected write-off when cooking", async () => {
    const entry = makeEntry();
    planMock.mockReturnValue(castQuery(makePlan([entry])));
    writeoffMock.mockReturnValue(castQuery(makeWriteoff(entry)));
    const cooked = vi.fn().mockResolvedValue(entry);
    cookMock.mockReturnValue(castMutation(cooked));
    renderScreen();

    fireEvent.click(screen.getByRole("button", { name: "Действия: Борщ" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Приготовили" }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("Свёкла")).toBeInTheDocument();

    fireEvent.click(within(dialog).getByRole("checkbox", { name: "Списать: Морковь" }));
    fireEvent.click(within(dialog).getByRole("button", { name: "Приготовили" }));

    await waitFor(() => expect(cooked).toHaveBeenCalledTimes(1));
    const call = cooked.mock.calls[0]?.[0] as { body: { writeoff: unknown[]; version: number; op_id: unknown } };
    expect(call.body.writeoff).toEqual([{ pantry_id: "pantry-1", action: "subtract", qty: 350 }]);
    expect(call.body.version).toBe(3);
    expect(typeof call.body.op_id).toBe("string");
    // The rating prompt follows the cooked mark.
    expect(await screen.findByText("Как получилось?")).toBeInTheDocument();
  });

  it("leaves a dinner for the next day's lunch and asks before replacing one", async () => {
    const dinner = makeEntry();
    planMock.mockReturnValue(castQuery(makePlan([dinner, makeEntry({ slot: "breakfast", title: "Щи" })])));
    const lunch = makeEntry({ slot: "lunch", title: "Плов", version: 7 });
    const put = vi.fn().mockRejectedValueOnce({ code: "plan_changed", current: lunch }).mockResolvedValue(dinner);
    vi.mocked(usePutFoodDinnerOnLunch).mockReturnValue(castMutation(put));
    const host = renderScreen();
    const confirm = vi.spyOn(host, "showConfirm").mockResolvedValue(true);

    fireEvent.click(screen.getByRole("button", { name: "Действия: Щи" }));
    expect(screen.queryByRole("menuitem", { name: "И на обед следующего дня" })).toBeNull();
    fireEvent.keyDown(document, { key: "Escape" });
    fireEvent.click(screen.getByRole("button", { name: "Действия: Борщ" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "И на обед следующего дня" }));

    await waitFor(() => expect(put).toHaveBeenCalledTimes(2));
    const params = { path: { id: "space-1", day: TODAY } };
    expect(confirm).toHaveBeenCalledWith(expect.stringContaining("Плов"));
    expect(put).toHaveBeenNthCalledWith(1, { params, body: { version: 3 } });
    expect(put).toHaveBeenNthCalledWith(2, { params, body: { version: 3, lunch_version: 7 } });
  });

  it("asks for confirmation first for an unsafe dish", async () => {
    const entry = makeEntry({ unsafe_for: [{ user_id: "user-2", display_name: "Аня" }] });
    planMock.mockReturnValue(castQuery(makePlan([entry])));
    writeoffMock.mockReturnValue(castQuery(makeWriteoff(entry)));
    const cooked = vi.fn().mockResolvedValue(entry);
    cookMock.mockReturnValue(castMutation(cooked));
    renderScreen();

    expect(screen.getByText("Небезопасно для: Аня · Ужин")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Действия: Борщ" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Приготовили" }));

    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/Сначала подтвердите/)).toBeInTheDocument();
    expect(writeoffMock.mock.calls.at(-1)?.[3]).toBe(false);

    fireEvent.click(within(dialog).getByRole("button", { name: "Всё равно приготовлено" }));
    await waitFor(() => expect(within(dialog).getByText("Свёкла")).toBeInTheDocument());
    expect(writeoffMock.mock.calls.at(-1)?.[3]).toBe(true);

    fireEvent.click(within(dialog).getByRole("button", { name: "Приготовили" }));
    await waitFor(() => expect(cooked).toHaveBeenCalledTimes(1));
    const call = cooked.mock.calls[0]?.[0] as { body: Record<string, unknown> };
    expect(call.body.confirm_unsafe).toBe(true);
  });

  it("has no day-comment field or sheet on the week screen", async () => {
    planMock.mockReturnValue(castQuery(makePlan([makeEntry()])));
    commentsMock.mockReturnValue(
      castQuery({
        items: [
          {
            id: "comment-1",
            day: TODAY,
            text: "в пятницу что-нибудь побыстрее",
            author: { user_id: "user-2", display_name: "Аня" },
            created_at: "2026-01-05T10:00:00Z",
          },
        ],
      }),
    );
    renderScreen();

    // The «Пожелание к дню» field (and its sheet) is gone; stored day
    // comments stay in the base but are not shown here any more.
    expect(screen.queryByLabelText("Пожелание к дню")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Комментарий к дню" })).not.toBeInTheDocument();
    expect(screen.queryByText("в пятницу что-нибудь побыстрее")).not.toBeInTheDocument();
  });

  it("shows the week range visibly and the day buttons in a row below the pager", async () => {
    planMock.mockReturnValue(castQuery(makePlan([makeEntry()])));
    renderScreen();

    expect(screen.getByRole("heading", { name: weekRangeLabel(MONDAY) })).toBeInTheDocument();
    const pager = screen.getByRole("group", { name: `Неделя: ${weekRangeLabel(MONDAY)}` });
    expect(within(pager).getByRole("button", { name: "Предыдущая неделя" })).toBeInTheDocument();
    expect(within(pager).getByRole("button", { name: "Следующая неделя" })).toBeInTheDocument();
    const days = screen.getByRole("group", { name: "Дни недели" });
    expect(await within(days).findByRole("button", { name: /Понедельник/ })).toBeInTheDocument();
  });

  it("shows the cluster without a voice FAB when voice is unavailable", () => {
    planMock.mockReturnValue(castQuery(makePlan([makeEntry()])));
    renderScreen();

    expect(screen.queryByRole("button", { name: "Комментарий к дню" })).not.toBeInTheDocument();
    // The current week's «⋯» menu holds nothing any more, so it is not rendered.
    expect(screen.queryByRole("button", { name: "Действия недели" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Голосовой ввод/ })).not.toBeInTheDocument();
    // Receipt scanning is not part of voice: its FAB is still there.
    expect(screen.getByRole("button", { name: "Сканировать чек" })).toBeInTheDocument();
    expect(screen.queryByText("Голосом")).not.toBeInTheDocument();
    expect(screen.queryByLabelText("Что изменить в плане?")).not.toBeInTheDocument();
  });

  it("puts a «Сегодня» button above the dates when away from the current week", async () => {
    planMock.mockReturnValue(castQuery(makePlan([makeEntry()])));
    renderScreen();

    expect(screen.queryByRole("button", { name: "Сегодня" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Действия недели" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Следующая неделя" }));
    const today = screen.getByRole("button", { name: "Сегодня" });
    expect(today.closest(".food-week__top")).not.toBeNull();

    fireEvent.click(today);
    await waitFor(() => expect(screen.queryByRole("button", { name: "Сегодня" })).not.toBeInTheDocument());
  });

  it("highlights only today in the day strip without changing day typography", async () => {
    planMock.mockReturnValue(castQuery(makePlan([makeEntry()])));
    renderScreen();

    const days = await screen.findByRole("group", { name: "Дни недели" });
    const all = within(days).getAllByRole("button");
    const marked = all.filter((day) => day.getAttribute("data-today") === "true");
    expect(marked).toHaveLength(1);
    expect(marked[0]).toHaveAccessibleName(new RegExp(dayHeading(TODAY)));
  });

  it("posts the protein and light presets from the rebuild sheet", async () => {
    const mutateAsync = vi.fn().mockResolvedValue({ entries: [], reasons: [], week: MONDAY, seed: 1 });
    generateMock.mockReturnValue(castMutation(mutateAsync));
    renderScreen();

    fireEvent.click(screen.getByRole("button", { name: /Пересобрать/ }));
    let dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Неделю" }));
    fireEvent.click(within(dialog).getByRole("button", { name: "Белок" }));
    fireEvent.click(within(dialog).getByRole("button", { name: "Пересобрать неделю" }));
    await waitFor(() =>
      expect(mutateAsync).toHaveBeenCalledWith({
        params: { path: { id: "space-1" } },
        body: { week: MONDAY, mode: "empty", balance: "protein" },
      }),
    );

    fireEvent.click(screen.getByRole("button", { name: /Пересобрать/ }));
    dialog = await screen.findByRole("dialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "Лёгкий" }));
    fireEvent.click(within(dialog).getByRole("button", { name: "Пересобрать день" }));
    await waitFor(() =>
      expect(mutateAsync).toHaveBeenCalledWith({
        params: { path: { id: "space-1" } },
        body: { week: MONDAY, mode: "all", balance: "light", day: TODAY },
      }),
    );
  });

  it("rebuilds one day with a balance preset from the sheet", async () => {
    planMock.mockReturnValue(castQuery(makePlan([makeEntry()])));
    const mutateAsync = vi.fn().mockResolvedValue({ entries: [], reasons: [], week: MONDAY, seed: 3 });
    generateMock.mockReturnValue(castMutation(mutateAsync));
    renderScreen();

    fireEvent.click(screen.getByRole("button", { name: /Пересобрать/ }));
    const dialog = await screen.findByRole("dialog");
    // The primary label follows the scope, day first.
    expect(within(dialog).getByRole("button", { name: "Этот день" })).toHaveAttribute("aria-pressed", "true");
    expect(within(dialog).getByRole("button", { name: "Пересобрать день" })).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Клетчатка" }));
    fireEvent.click(within(dialog).getByRole("button", { name: "Пересобрать день" }));
    await waitFor(() =>
      expect(mutateAsync).toHaveBeenCalledWith({
        params: { path: { id: "space-1" } },
        body: { week: MONDAY, mode: "all", balance: "fiber", day: TODAY },
      }),
    );
  });

  it("opens the recipe view from a tile and goes back to the week", async () => {
    window.history.pushState(null, "", "/app/food");
    planMock.mockReturnValue(castQuery(makePlan([makeEntry()])));
    renderScreen();

    fireEvent.click(screen.getByRole("button", { name: "Открыть рецепт: Ужин: Борщ" }));
    expect(window.location.pathname).toBe("/app/food/recipe/recipe-1");
    expect(await screen.findByRole("button", { name: "Назад" })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Назад" }));
    await waitFor(() => expect(window.location.pathname).toBe("/app/food"));
    expect(screen.getByRole("button", { name: "Открыть рецепт: Ужин: Борщ" })).toBeInTheDocument();
  });

  it("shows every meal slot one under another without pulling one out as a hero", () => {
    window.history.pushState(null, "", "/app/food");
    planMock.mockReturnValue(
      castQuery(
        makePlan([
          makeEntry({ slot: "breakfast", title: "Овсянка" }),
          makeEntry({ slot: "dinner", title: "Борщ" }),
        ]),
      ),
    );
    renderScreen();

    expect(screen.queryByRole("region", { name: "Сегодня: Овсянка" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Открыть рецепт: Завтрак: Овсянка" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Открыть рецепт: Ужин: Борщ" })).toBeInTheDocument();
    const mealsList = screen.getByRole("list", { name: "Приёмы пищи" });
    expect(mealsList).toHaveClass("food-meals");
  });

  it("keeps recipe thumbnails out of the day strip", () => {
    window.history.pushState(null, "", "/app/food");
    planMock.mockReturnValue(castQuery(makePlan([makeEntry()])));
    renderScreen();

    expect(screen.queryByRole("button", { name: /Открыть рецепт из недели/ })).not.toBeInTheDocument();
    expect(screen.getByRole("group", { name: "Дни недели" })).toBeInTheDocument();
  });

  it("opens the settings from the gear button", async () => {
    window.history.pushState(null, "", "/app/food");
    myPrefsMock.mockReturnValue(castQuery(makeMyPrefs()));
    renderScreen();

    fireEvent.click(screen.getByRole("button", { name: "Настройки" }));
    expect(window.location.pathname).toBe("/app/food/settings");
    expect(await screen.findByRole("button", { name: /Посуда/ })).toBeInTheDocument();
    // The FAB stack is not part of settings: no receipt scan and no
    // microphone button there.
    expect(screen.queryByRole("button", { name: "Сканировать чек" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Голосовой/ })).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Посуда/ }));
    expect(window.location.pathname).toBe("/app/food/settings/equipment");
  });
});

describe("FoodScreen week: Kubi", () => {
  const generate = (mutateAsync: ReturnType<typeof vi.fn>) => {
    react.mockReset();
    generateMock.mockReturnValue(castMutation(mutateAsync));
    renderScreen();
    fireEvent.click(screen.getByRole("button", { name: "Собрать неделю" }));
  };

  it("lands once the week is put together", async () => {
    generate(vi.fn().mockResolvedValue({ entries: [], reasons: [], week: MONDAY, seed: 1 }));
    await waitFor(() => expect(react).toHaveBeenCalledWith("land"));
    expect(react).toHaveBeenCalledTimes(1);
  });

  it("shakes its head when generation fails", async () => {
    generate(vi.fn().mockRejectedValue(new Error("boom")));
    await waitFor(() => expect(react).toHaveBeenCalledWith("shake"));
    expect(react).not.toHaveBeenCalledWith("land");
  });
});
