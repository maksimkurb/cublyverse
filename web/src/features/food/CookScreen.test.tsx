// Component tests of the cook mode (story F8-3): tap zones, equipment,
// badges, timers, ingredients drawer, «Приготовили» flows, offline and the
// wake lock banner.

import "fake-indexeddb/auto";

import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { FoodPlanEntry, FoodRecipeCard } from "../../api/client";
import { makeFakeHost } from "../../test/fakeHost";
import { renderWithHost } from "../../test/render";
import { CookScreen } from "./CookScreen";
import { loadCookRecipe, saveCookRecipe } from "./cookCache";
import { useFoodRecipe, useFoodWriteoff } from "./data";

// Stable spies: the component calls the hook on every render, so the test
// asserts on these instead of per-render instances.
const submits = vi.hoisted(() => ({ cook: vi.fn(async () => undefined), feedback: vi.fn(async () => undefined) }));
const timerApi = vi.hoisted(() => ({
  list: { data: undefined as unknown, dataUpdatedAt: 0 },
  start: vi.fn<(request: unknown) => Promise<unknown>>(async () => undefined),
  cancel: vi.fn<(request: unknown) => Promise<undefined>>(async () => undefined),
  phone: undefined as unknown,
}));

const react = vi.hoisted(() => vi.fn());
vi.mock("../../ui/kubi/motion", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../ui/kubi/motion")>()),
  kubiReact: react,
}));

vi.mock("./data", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./data")>();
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
    useFoodRecipe: vi.fn(() => query(null)),
    useFoodWriteoff: vi.fn(() => query({ items: [] })),
    useCookFoodPlanSlot: () => ({ mutateAsync: submits.cook, isPending: false }),
    useSetFoodFeedback: () => ({ mutateAsync: submits.feedback, isPending: false }),
    useFoodTimers: () => timerApi.list,
    useStartFoodTimer: () => ({ mutateAsync: timerApi.start, isPending: false }),
    useCancelFoodTimer: () => ({ mutateAsync: timerApi.cancel, isPending: false }),
    useFoodTimerPhone: () => query(timerApi.phone),
    useSetFoodTimerPhone: () => ({ mutateAsync: vi.fn(), isPending: false }),
    useSetFoodTimerSpeakers: () => ({ mutateAsync: vi.fn(), isPending: false }),
    useTestFoodTimerPhone: () => ({ mutateAsync: vi.fn(), isPending: false }),
  };
});

vi.mock("../../api/query", () => ({
  $api: {
    useQuery: () => ({ data: undefined, isPending: false, isError: false, isSuccess: true, error: null, refetch: vi.fn() }),
    useMutation: () => ({ mutateAsync: vi.fn(), isPending: false }),
  },
}));

vi.mock("./cookCache", () => ({
  saveCookRecipe: vi.fn(() => Promise.resolve()),
  loadCookRecipe: vi.fn(() => Promise.resolve(null)),
}));

const recipeMock = vi.mocked(useFoodRecipe);
const writeoffMock = vi.mocked(useFoodWriteoff);
const saveMock = vi.mocked(saveCookRecipe);
const loadMock = vi.mocked(loadCookRecipe);

function line(overrides = {}) {
  return {
    pos: 0,
    group_name: null,
    ingredient_id: "ing-1",
    ingredient_name: "морковь",
    raw: "морковь 200 г",
    qty: 200,
    qty_max: null,
    unit: "g",
    grams: 200,
    optional: false,
    is_main: true,
    have: "have" as const,
    display: "200 г",
    ...overrides,
  };
}

function card(): FoodRecipeCard {
  return {
    id: "r-1",
    title: "Борщ",
    description: "",
    image_url: null,
    image_proxy_url: null,
    total_min: 90,
    servings: 4,
    base_servings: 4,
    cuisine: "russian",
    course: [],
    dish_type: "soup",
    protein_kind: "none",
    rating_value: 4.8,
    rating_count: 10,
    views: 100,
    likes: null,
    rating_bayes: 4.7,
    kcal: 120,
    protein: 5,
    fat: 6,
    carbs: 12,
    fiber: 6.8,
    fiber_partial: false,
    labels: [],
    allergens: [],
    all_matched: true,
    source_code: "manual",
    source_name: "Свои",
    source_url: null,
    source_disabled: false,
    source_note: null,
    equipment: ["oven", "stove"],
    missing_equipment: ["stove"],
    ingredients: [line()],
    extra_photos: [],
    steps: [
      {
        pos: 0,
        text: "Варите 15 минут, затем томите 1 час.",
        text_annotated: null,
        refs: [],
        timers: [],
        image_url: null,
        image_proxy_url: null,
      },
      {
        pos: 1,
        text: "Положите морковь.",
        text_annotated: "Положите морковь 100 г.",
        refs: [{ ingredient_pos: 0, share: 0.5, span: [17, 22] }],
        timers: [],
        image_url: null,
        image_proxy_url: null,
      },
    ],
    variants: [],
    variants_count: 0,
    have_have: 1,
    have_total: 1,
    have_share: 1,
    unsafe_for: [],
    warning: null,
    my_stars: null,
    my_never_suggest: false,
    my_reason: null,
    my_note: null,
    feedback: [],
    favorite: false,
  };
}

function entry(): FoodPlanEntry {
  return {
    id: "e-1",
    day: "2026-12-14",
    slot: "dinner",
    recipe_id: "r-1",
    title: "Борщ",
    servings: 6,
    cook_mode: "cook",
    leftover_of: null,
    status: "planned",
    version: 1,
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
  };
}

function pending(data: unknown) {
  return { data, isPending: true, isError: false, isSuccess: false, error: null, refetch: vi.fn() };
}

function failed() {
  return { data: undefined, isPending: false, isError: true, isSuccess: false, error: new Error("offline"), refetch: vi.fn() };
}

function query(data: unknown) {
  return { data, isPending: false, isError: false, isSuccess: true, error: null, refetch: vi.fn() };
}

beforeEach(() => {
  vi.useRealTimers();
  fontStore.clear();
  vi.stubGlobal("localStorage", {
    getItem: (key: string) => fontStore.get(key) ?? null,
    setItem: (key: string, value: string) => {
      fontStore.set(key, value);
    },
    removeItem: (key: string) => {
      fontStore.delete(key);
    },
  });
  Object.defineProperty(window.navigator, "onLine", { value: true, configurable: true });
  recipeMock.mockReturnValue(query(card()) as never);
  writeoffMock.mockReturnValue(query({ items: [] }) as never);
  loadMock.mockResolvedValue(null);
});

afterEach(() => {
  vi.unstubAllGlobals();
});

const fontStore = new Map<string, string>();

describe("cook steps and tap zones", () => {
  it("is rendered next to the app, so no layer of the screen below covers it", () => {
    const { container } = renderWithHost(<CookScreen workspaceId="s" recipeId="r-1" entry={entry()} onClose={() => undefined} />, makeFakeHost());
    const cook = screen.getByRole("dialog", { name: /^Готовим/ });
    expect(container).not.toContainElement(cook);
    expect(cook.parentElement).toBe(document.body);
  });

  it("shows the equipment before the first step, then flips steps at the edges", () => {
    renderWithHost(<CookScreen workspaceId="s" recipeId="r-1" entry={entry()} onClose={() => undefined} />, makeFakeHost());

    expect(screen.getByRole("heading", { name: "Посуда" })).toBeInTheDocument();
    expect(screen.getByText("Духовка")).toBeInTheDocument();
    expect(screen.getByText("Плита (нет дома)")).toBeInTheDocument();

    const next = screen.getAllByRole("button", { name: "Вперёд" });
    fireEvent.click(next[0] as HTMLElement);
    expect(screen.getByText("Шаг 1 из 2")).toBeInTheDocument();

    const prev = screen.getAllByRole("button", { name: "Назад" });
    fireEvent.click(prev[0] as HTMLElement);
    expect(screen.getByRole("heading", { name: "Посуда" })).toBeInTheDocument();
  });

  it("shows «×N» on unmarked steps and scaled badges on marked ones", () => {
    renderWithHost(<CookScreen workspaceId="s" recipeId="r-1" entry={entry()} onClose={() => undefined} />, makeFakeHost());

    fireEvent.click(screen.getAllByRole("button", { name: "Вперёд" })[0] as HTMLElement);
    // Portions 6 of 4: the plain-text step keeps the multiplier badge.
    expect(screen.getByText(/\(×1,5\)/)).toBeInTheDocument();

    fireEvent.click(screen.getAllByRole("button", { name: "Вперёд" })[0] as HTMLElement);
    // Half of the 200 g line at 1.5× portions: 150 g right in the step.
    expect(screen.getByText("150 г")).toBeInTheDocument();
    expect(screen.queryByText(/\(×1,5\)/)).not.toBeInTheDocument();
  });

  it("shows a photo-only step with its photo and still flips through it", () => {
    const withPhotoOnly = card();
    withPhotoOnly.extra_photos = ["/api/v1/images?u=extra"];
    withPhotoOnly.steps = [
      withPhotoOnly.steps[0] as FoodRecipeCard["steps"][number],
      {
        pos: 1,
        text: "",
        text_annotated: null,
        refs: [],
        timers: [],
        image_url: "https://povarenok.ru/photo-only.jpg",
        image_proxy_url: "/api/v1/images?u=photo-only",
      },
      { ...(withPhotoOnly.steps[1] as FoodRecipeCard["steps"][number]), pos: 2 },
    ];
    recipeMock.mockReturnValue(query(withPhotoOnly) as never);
    renderWithHost(<CookScreen workspaceId="s" recipeId="r-1" entry={entry()} onClose={() => undefined} />, makeFakeHost());

    const next = () => fireEvent.click(screen.getAllByRole("button", { name: "Вперёд" })[0] as HTMLElement);
    next(); // equipment → step 1 (the portions hint shows on a text step)
    expect(screen.getByText(/Шаг 1 из 3/)).toBeInTheDocument();
    expect(screen.getByText(/\(×1,5\)/)).toBeInTheDocument();

    next(); // → the photo-only step
    expect(screen.getByText("Шаг 2 из 3")).toBeInTheDocument();
    expect(document.querySelector("img.food-cook__photo")?.getAttribute("src")).toBe("/api/v1/images?u=photo-only");
    // No empty text block and no portions hint on a step without text.
    expect(screen.queryByText(/\(×1,5\)/)).not.toBeInTheDocument();
    // Extra article photos are not shown in cook mode.
    expect(document.querySelector('img[src="/api/v1/images?u=extra"]')).toBeNull();

    next(); // → step 3 still works
    expect(screen.getByText("Шаг 3 из 3")).toBeInTheDocument();
    expect(screen.getByText("150 г")).toBeInTheDocument();
  });

  it("opens the ingredients drawer from any step with scaled quantities", () => {
    renderWithHost(<CookScreen workspaceId="s" recipeId="r-1" entry={entry()} onClose={() => undefined} />, makeFakeHost());

    fireEvent.click(screen.getByRole("button", { name: "Ингредиенты" }));
    const dialog = screen.getByRole("dialog", { name: "Ингредиенты" });
    expect(within(dialog).getByText("300 г")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Закрыть" }));

    fireEvent.click(screen.getByRole("button", { name: "Вперёд" }));
    fireEvent.click(screen.getByRole("button", { name: "Ингредиенты" }));
    expect(screen.getByRole("dialog", { name: "Ингредиенты" })).toBeInTheDocument();
  });
});

describe("cook timers", () => {
  afterEach(() => {
    timerApi.list = { data: undefined, dataUpdatedAt: 0 };
    timerApi.phone = undefined;
  });

  it("asks for the phone on the first timer only, and the timer runs anyway", () => {
    timerApi.phone = { available: true, phones: [{ service: "mobile_app_pixel", name: "Pixel" }], selected: null, speakers: [], selected_speakers: [] };
    const recipe = card();
    recipe.steps = [{ ...recipe.steps[0]!, text: "Варить 15 минут.", text_annotated: null, refs: [], timers: [] }];
    recipeMock.mockReturnValue({ data: recipe, isPending: false, isError: false, error: null, refetch: vi.fn() } as never);
    renderWithHost(<CookScreen workspaceId="w" recipeId="r-1" onClose={vi.fn()} />, makeFakeHost());
    fireEvent.click(screen.getByRole("button", { name: "Вперёд" }));
    fireEvent.click(screen.getByRole("button", { name: "Запустить таймер: 15 мин" }));
    const dialog = screen.getByRole("dialog", { name: "Какой у вас телефон?" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Закрыть" }));
    expect(screen.getByRole("list", { name: "Запущенные таймеры" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Запустить таймер: 15 мин" }));
    expect(screen.queryByRole("dialog", { name: "Какой у вас телефон?" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Выбрать свой телефон" })).toBeInTheDocument();
  });

  it("cancels a timer stopped before the server answered", async () => {
    let answer: (value: unknown) => void = () => undefined;
    timerApi.start.mockImplementationOnce(() => new Promise((resolve) => (answer = resolve)));
    const recipe = card();
    recipe.steps = [{ ...recipe.steps[0]!, text: "Варить 15 минут.", text_annotated: null, refs: [], timers: [] }];
    recipeMock.mockReturnValue({ data: recipe, isPending: false, isError: false, error: null, refetch: vi.fn() } as never);
    renderWithHost(<CookScreen workspaceId="w" recipeId="r-1" onClose={vi.fn()} />, makeFakeHost());
    fireEvent.click(screen.getByRole("button", { name: "Вперёд" }));
    fireEvent.click(screen.getByRole("button", { name: "Запустить таймер: 15 мин" }));
    fireEvent.click(screen.getByRole("button", { name: /^Остановить таймер/ }));
    await act(async () => answer({ id: "t-2" }));
    expect(timerApi.cancel).toHaveBeenCalledWith({ params: { path: { id: "w", timer_id: "t-2" } } });
  });

  it("shows the timers kept on the server and stops them there", () => {
    const now = Date.now();
    timerApi.list = {
      data: {
        server_time: new Date(now).toISOString(),
        timers: [{ id: "t-1", label: "Бульон", seconds: 600, ends_at: new Date(now + 600_000).toISOString(), rung: false }],
      },
      dataUpdatedAt: now,
    };
    recipeMock.mockReturnValue({ data: card(), isPending: false, isError: false, error: null, refetch: vi.fn() } as never);
    renderWithHost(<CookScreen workspaceId="w" recipeId="r-1" onClose={vi.fn()} />, makeFakeHost());
    fireEvent.click(screen.getByRole("button", { name: "Остановить таймер: Бульон" }));
    expect(timerApi.cancel).toHaveBeenCalledWith({ params: { path: { id: "w", timer_id: "t-1" } } });
    expect(screen.queryByText("Бульон")).not.toBeInTheDocument();
  });

  it("runs several end-time timers and keeps them on another step", () => {
    vi.useFakeTimers();
    try {
      vi.setSystemTime(new Date("2026-12-13T12:00:00Z"));
      renderWithHost(<CookScreen workspaceId="s" recipeId="r-1" entry={entry()} onClose={() => undefined} />, makeFakeHost());

      fireEvent.click(screen.getAllByRole("button", { name: "Вперёд" })[0] as HTMLElement);
      fireEvent.click(screen.getByRole("button", { name: "Запустить таймер: 15 мин" }));
      fireEvent.click(screen.getByRole("button", { name: "Запустить таймер: 1 ч" }));
      expect(screen.getByText("15:00")).toBeInTheDocument();

      // The clock rules: 10 minutes pass, 5 minutes stay.
      act(() => {
        vi.advanceTimersByTime(10 * 60 * 1000);
      });
      expect(screen.getByText("05:00")).toBeInTheDocument();

      // Another step stays open: the timers list stays with the screen.
      fireEvent.click(screen.getAllByRole("button", { name: "Вперёд" })[0] as HTMLElement);
      expect(screen.getByText("05:00")).toBeInTheDocument();

      act(() => {
        vi.advanceTimersByTime(5 * 60 * 1000 + 5000);
      });
      expect(screen.getByText("Готов!")).toBeInTheDocument();
      expect(screen.getByRole("alert")).toHaveTextContent("Таймер готов:");
      expect(screen.getByRole("list", { name: "Запущенные таймеры" })).not.toHaveAttribute("aria-live");
    } finally {
      vi.useRealTimers();
    }
  });
});

describe("«Приготовили» flows", () => {
  it("opens the write-off dialog and then the rating for a plan entry", async () => {
    renderWithHost(<CookScreen workspaceId="s" recipeId="r-1" entry={entry()} onClose={() => undefined} />, makeFakeHost());

    fireEvent.click(screen.getByRole("button", { name: "Приготовили" }));
    expect(screen.getByRole("dialog", { name: "Приготовили: Борщ" })).toBeInTheDocument();

    const dialog = screen.getByRole("dialog", { name: "Приготовили: Борщ" });
    fireEvent.click(within(dialog).getByRole("button", { name: "Приготовили" }));
    await waitFor(() => {
      expect(submits.cook).toHaveBeenCalledWith(
        expect.objectContaining({ params: expect.objectContaining({ path: expect.objectContaining({ day: "2026-12-14", slot: "dinner" }) }) }),
      );
    });
    expect(screen.getByRole("dialog", { name: "Как получилось?" })).toBeInTheDocument();
  });

  it("asks only for a rating and a reason outside the plan, without a write-off", async () => {
    renderWithHost(<CookScreen workspaceId="s" recipeId="r-1" entry={null} onClose={() => undefined} />, makeFakeHost());

    fireEvent.click(screen.getByRole("button", { name: "Приготовили" }));
    expect(screen.queryByRole("dialog", { name: "Приготовили: Борщ" })).not.toBeInTheDocument();
    expect(screen.getByText("Как получилось?")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Оценить на 5" }));
    fireEvent.change(screen.getByLabelText("Почему не подошло"), { target: { value: "long" } });
    fireEvent.click(screen.getByRole("button", { name: "Оценить" }));
    await waitFor(() => {
      expect(submits.feedback).toHaveBeenCalledWith(
        expect.objectContaining({ body: expect.objectContaining({ stars: 5, reason: "long" }) }),
      );
    });
    expect(writeoffMock).not.toHaveBeenCalled();
  });

  it("disables «Приготовили» offline with «нужна сеть»", () => {
    Object.defineProperty(window.navigator, "onLine", { value: false, configurable: true });
    renderWithHost(<CookScreen workspaceId="s" recipeId="r-1" entry={entry()} onClose={() => undefined} />, makeFakeHost());

    expect(screen.getByRole("button", { name: "Приготовили" })).toBeDisabled();
    expect(screen.getByText("Нужна сеть")).toBeInTheDocument();
  });
});

describe("offline recipe and fallbacks", () => {
  it("saves the opened recipe and shows it offline after the first opening", async () => {
    const first = renderWithHost(<CookScreen workspaceId="s" recipeId="r-1" entry={entry()} onClose={() => undefined} />, makeFakeHost());
    expect(saveMock).toHaveBeenCalled();
    first.unmount();

    loadMock.mockResolvedValue(card());
    recipeMock.mockReturnValue(failed() as never);
    renderWithHost(<CookScreen workspaceId="s" recipeId="r-1" entry={entry()} onClose={() => undefined} />, makeFakeHost());

    expect(await screen.findByText("Без сети: показан сохранённый рецепт.")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Посуда" })).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: "Вперёд" })[0] as HTMLElement);
    expect(screen.getByText("Шаг 1 из 2")).toBeInTheDocument();
  });

  it("shows the wake lock banner and remembers the font size", () => {
    renderWithHost(<CookScreen workspaceId="s" recipeId="r-1" entry={entry()} onClose={() => undefined} />, makeFakeHost());

    expect(screen.getByText(/Экран может погаснуть/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Больше шрифт" }));
    expect(localStorage.getItem("food.cook.fontSize")).toBe("24");
  });

  it("opens a pending recipe without crashing", () => {
    recipeMock.mockReturnValue(pending(undefined) as never);
    renderWithHost(<CookScreen workspaceId="s" recipeId="r-1" entry={entry()} onClose={() => undefined} />, makeFakeHost());
    expect(screen.getByText("Открываем рецепт…")).toBeInTheDocument();
  });
});

describe("CookScreen: Kubi", () => {
  it("celebrates reaching the last step once", () => {
    react.mockReset();
    renderWithHost(<CookScreen workspaceId="s" recipeId="r-1" entry={entry()} onClose={() => undefined} />, makeFakeHost());
    const step = (key: string) => fireEvent.keyDown(window, { key });

    step("ArrowRight");
    expect(react).not.toHaveBeenCalled();
    step("ArrowRight");
    step("ArrowLeft");
    step("ArrowRight");
    expect(react).toHaveBeenCalledTimes(1);
    expect(react).toHaveBeenCalledWith("celebrate");
  });
});

describe("«Приготовили»: Kubi", () => {
  const cook = () => {
    react.mockReset();
    renderWithHost(<CookScreen workspaceId="s" recipeId="r-1" entry={entry()} onClose={() => undefined} />, makeFakeHost());
    fireEvent.click(screen.getByRole("button", { name: "Приготовили" }));
    fireEvent.click(within(screen.getByRole("dialog", { name: "Приготовили: Борщ" })).getByRole("button", { name: "Приготовили" }));
  };

  it("celebrates a dish marked cooked", async () => {
    cook();
    await waitFor(() => expect(react).toHaveBeenCalledWith("celebrate"));
  });

  it("shakes its head when the mark fails", async () => {
    submits.cook.mockRejectedValueOnce(new Error("boom"));
    cook();
    await waitFor(() => expect(react).toHaveBeenCalledWith("shake"));
    expect(react).toHaveBeenCalledTimes(1);
  });
});
