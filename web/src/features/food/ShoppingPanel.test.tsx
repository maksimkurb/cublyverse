import "fake-indexeddb/auto";

import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { FoodShoppingLine } from "../../api/client";
import { makeFakeHost } from "../../test/fakeHost";
import { renderWithHost } from "../../test/render";
import {
  useAddFoodShoppingManual,
  useAddFoodShoppingRecipes,
  useDeleteFoodShoppingManual,
  useFoodIngredients,
  useFoodPrefs,
  useFoodShopping,
  useSetFoodShoppingBought,
  useSetFoodShoppingOverride,
  useRenameFoodShoppingLine,
  useShareFoodShoppingLive,
  useClearFoodShopping,
} from "./data";
import { clearFoodQueueForTests, listFoodOps } from "./offline";
import { ShoppingPanel } from "./ShoppingPanel";
import { ToastHost, resetToastsForTests } from "../../ui/toasts";
import { addWeeksISO, currentMonday } from "./week";

const react = vi.hoisted(() => vi.fn());
vi.mock("../../ui/kubi/motion", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../ui/kubi/motion")>()),
  kubiReact: react,
}));

vi.mock("./stream", () => ({
  useFoodStream: () => undefined,
  useFoodPresence: () => [],
  useFoodToasts: () => [],
  isFoodStreamConnected: () => false,
}));

const WEEK = currentMonday("Europe/Moscow");

vi.mock("./data", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./data")>();
  const query = (data: unknown) => ({
    data,
    isPending: false,
    isError: false,
    isSuccess: true,
    error: null,
    refetch: vi.fn(),
    dataUpdatedAt: 0,
  });
  return {
    ...actual,
    useFoodPrefs: vi.fn(() => query(null)),
    useFoodShopping: vi.fn(() => query(null)),
    useAddFoodShoppingManual: vi.fn(() => ({ mutateAsync: vi.fn() })),
    useAddFoodShoppingRecipes: vi.fn(() => ({ mutateAsync: vi.fn() })),
    useDeleteFoodShoppingManual: vi.fn(() => ({ mutateAsync: vi.fn() })),
    useRenameFoodShoppingLine: vi.fn(() => ({ mutateAsync: vi.fn(), isPending: false })),
    useSetFoodShoppingOverride: vi.fn(() => ({ mutateAsync: vi.fn() })),
    useSetFoodShoppingBought: vi.fn(() => ({ mutateAsync: vi.fn() })),
    useShareFoodShoppingLive: vi.fn(() => ({ mutateAsync: vi.fn() })),
    useClearFoodShopping: vi.fn(() => ({ mutateAsync: vi.fn() })),
    useFoodIngredients: vi.fn(() => query([])),
  };
});

const prefsMock = vi.mocked(useFoodPrefs);
const shoppingMock = vi.mocked(useFoodShopping);
const addMock = vi.mocked(useAddFoodShoppingManual);
const addRecipesMock = vi.mocked(useAddFoodShoppingRecipes);
const removeManualMock = vi.mocked(useDeleteFoodShoppingManual);
const overrideMock = vi.mocked(useSetFoodShoppingOverride);
const renameMock = vi.mocked(useRenameFoodShoppingLine);
const boughtMock = vi.mocked(useSetFoodShoppingBought);
const shareLiveMock = vi.mocked(useShareFoodShoppingLive);
const clearMock = vi.mocked(useClearFoodShopping);
const ingredientsMock = vi.mocked(useFoodIngredients);

void removeManualMock;

function castQuery<T>(value: unknown): T {
  return {
    data: value,
    isPending: false,
    isError: false,
    isSuccess: true,
    error: null,
    refetch: vi.fn(),
    dataUpdatedAt: 0,
  } as unknown as T;
}

function castMutation<T>(mutateAsync: ReturnType<typeof vi.fn>): T {
  return { mutateAsync } as unknown as T;
}

function openEdit(name: string) {
  const escaped = name.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const button = screen.getByRole("button", { name: new RegExp(`^(Куплено|Снять отметку): ${escaped}$`) });
  fireEvent.contextMenu(button);
}

function line(overrides: Partial<FoodShoppingLine> = {}): FoodShoppingLine {
  return {
    product_key: "ing:1",
    name: "Морковь",
    aisle: "produce",
    aisle_name: "Овощи",
    qty: 450,
    unit: "г",
    more: [], no_qty: false,
    sources: [],
    have: "none",
    manual: [],
    bought: false,
    bought_qty: null,
    bought_unit: null,
    hidden: false,
    edited: false,
    ...overrides,
  } as FoodShoppingLine;
}

function setOnline(value: boolean) {
  Object.defineProperty(window.navigator, "onLine", { value, configurable: true });
}

const MILK_SUGGESTIONS = [
  {
    id: "ing-milk",
    name: "Молоко",
    aisle: "dairy",
    default_qty: 1,
    default_unit: "l",
    suggestions: [
      { qty: 1, unit: "l" },
      { qty: 2, unit: "l" },
    ],
  },
];

beforeEach(async () => {
  vi.clearAllMocks();
  await clearFoodQueueForTests();
  resetToastsForTests();
  setOnline(true);
  prefsMock.mockReturnValue(castQuery({ timezone: "Europe/Moscow", aisle_order: ["produce", "dairy", "other"] }));
  shoppingMock.mockReturnValue(castQuery({ week: WEEK, lines: [] }));
  for (const hook of [addMock, addRecipesMock, overrideMock, boughtMock]) {
    hook.mockReturnValue(castMutation(vi.fn().mockResolvedValue({})));
  }
  removeManualMock.mockReturnValue(castMutation(vi.fn().mockResolvedValue({})));
  clearMock.mockReturnValue(castMutation(vi.fn().mockResolvedValue({ cleared: 0 })));
  ingredientsMock.mockReturnValue(castQuery([]));
});

describe("ShoppingPanel", () => {
  it("groups rows by aisle in the space order", () => {
    shoppingMock.mockReturnValue(
      castQuery({
        week: WEEK,
        lines: [
          line({ product_key: "bread", name: "Хлеб", aisle: "other", aisle_name: "Прочее", qty: 1, unit: "" }),
          line({ product_key: "carrot", name: "Морковь", aisle: "produce", aisle_name: "Овощи" }),
        ],
      }),
    );
    const host = makeFakeHost();
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, host);

    const headings = screen.getAllByRole("heading", { level: 2 }).map((heading) => heading.textContent);
    expect(headings.indexOf("Овощи")).toBeLessThan(headings.indexOf("Прочее"));
  });

  it("filters shopping rows by name", () => {
    shoppingMock.mockReturnValue(
      castQuery({
        week: WEEK,
        lines: [
          line({ product_key: "a", name: "Морковь", aisle: "produce", aisle_name: "Овощи" }),
          line({ product_key: "b", name: "Хлеб", aisle: "other", aisle_name: "Прочее", qty: 1, unit: "" }),
        ],
      }),
    );
    const host = makeFakeHost();
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, host);

    const search = screen.getByRole("searchbox", { name: "Поиск в «Купить»" });
    fireEvent.change(search, { target: { value: "хле" } });
    expect(screen.getByText("Хлеб")).toBeInTheDocument();
    expect(screen.queryByText("Морковь")).not.toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: "Овощи" })).not.toBeInTheDocument();

    fireEvent.change(search, { target: { value: "нет такого" } });
    expect(screen.getByText("Ничего не найдено.")).toBeInTheDocument();
  });

  it("has no week pager or per-week navigation", () => {
    const host = makeFakeHost();
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, host);

    expect(screen.queryByRole("group", { name: "Листание недель покупок" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Предыдущая неделя покупок" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Следующая неделя покупок" })).not.toBeInTheDocument();
    expect(screen.queryByText(/неделя с/i)).not.toBeInTheDocument();
  });

  it("hides bought rows in the store mode", () => {
    shoppingMock.mockReturnValue(
      castQuery({
        week: WEEK,
        lines: [
          line({ product_key: "a", name: "Морковь", bought: false }),
          line({ product_key: "b", name: "Хлеб", aisle: "other", aisle_name: "Прочее", bought: true }),
        ],
      }),
    );
    const host = makeFakeHost();
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, host);

    expect(screen.getByText("Хлеб")).toBeInTheDocument();
    expect(screen.queryByTestId("menu-active-dot")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Действия списка" }));
    fireEvent.click(screen.getByRole("menuitemcheckbox", { name: "В магазине" }));
    expect(screen.getByTestId("menu-active-dot")).toBeInTheDocument();
    expect(screen.queryByText("Хлеб")).not.toBeInTheDocument();
    expect(screen.getByText("Морковь")).toBeInTheDocument();
    expect(screen.getByText(/купленное скрыто/)).toBeInTheDocument();
  });

  it("marks a row bought with an op id and no week", async () => {
    shoppingMock.mockReturnValue(
      castQuery({
        week: WEEK,
        lines: [line({ product_key: "ing:1", name: "Морковь" })],
      }),
    );
    const bought = vi.fn().mockResolvedValue({});
    boughtMock.mockReturnValue(castMutation(bought));
    const host = makeFakeHost();
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, host);

    fireEvent.click(screen.getByRole("checkbox", { name: "Куплено: Морковь" }));
    await waitFor(() => expect(bought).toHaveBeenCalledTimes(1));
    const call = bought.mock.calls[0]?.[0] as { body: { bought: boolean; op_id: unknown; week?: unknown } };
    expect(call.body).not.toHaveProperty("week");
    expect(call.body.bought).toBe(true);
    expect(typeof call.body.op_id).toBe("string");
  });

  it("toggles bought by tapping the row and keeps long press for editing", async () => {
    shoppingMock.mockReturnValue(
      castQuery({ week: WEEK, lines: [line({ product_key: "ing:1", name: "Морковь" })] }),
    );
    const bought = vi.fn().mockResolvedValue({});
    boughtMock.mockReturnValue(castMutation(bought));
    const host = makeFakeHost();
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, host);

    fireEvent.click(screen.getByRole("button", { name: "Куплено: Морковь" }));
    await waitFor(() =>
      expect(bought).toHaveBeenCalledWith({
        params: { path: { id: "space-1", key: "ing:1" } },
        body: { bought: true, op_id: expect.any(String) },
      }),
    );
    openEdit("Морковь");
    expect(await screen.findByRole("dialog", { name: "Исправить: Морковь" })).toBeInTheDocument();
  });

  it("toasts «Куплено» with an undo action in the store mode", async () => {
    shoppingMock.mockReturnValue(
      castQuery({
        week: WEEK,
        lines: [line({ product_key: "ing:1", name: "Морковь" })],
      }),
    );
    const bought = vi.fn().mockResolvedValue({});
    boughtMock.mockReturnValue(castMutation(bought));
    const host = makeFakeHost();
    renderWithHost(
      <>
        <ShoppingPanel workspaceId="space-1" />
        <ToastHost />
      </>,
      host,
    );

    fireEvent.click(screen.getByRole("button", { name: "Действия списка" }));
    fireEvent.click(screen.getByRole("menuitemcheckbox", { name: "В магазине" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "Куплено: Морковь" }));
    await waitFor(() => expect(bought).toHaveBeenCalledTimes(1));
    expect(await screen.findByText(/Куплено: Морковь/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Вернуть" }));
    await waitFor(() => expect(bought).toHaveBeenCalledTimes(2));
    const second = bought.mock.calls[1]?.[0] as { body: { bought: boolean } };
    expect(second.body.bought).toBe(false);
  });

  it("has no per-row menu: the row itself opens the edit sheet, which deletes the row", async () => {
    shoppingMock.mockReturnValue(
      castQuery({
        week: WEEK,
        lines: [
          line({
            name: "Морковь",
            manual: [{ id: "m1", name: "Морковь", qty: 450, unit: "г", added_by: "u1", added_by_name: "Аня", origin: "manual" }],
          }),
        ],
      }),
    );
    const remove = vi.fn().mockResolvedValue({});
    removeManualMock.mockReturnValue(castMutation(remove));
    const add = vi.fn().mockResolvedValue({});
    addMock.mockReturnValue(castMutation(add));
    const host = makeFakeHost();
    renderWithHost(<><ShoppingPanel workspaceId="space-1" /><ToastHost /></>, host);

    expect(screen.queryByRole("button", { name: "Действия: Морковь" })).not.toBeInTheDocument();
    openEdit("Морковь");
    fireEvent.click(screen.getByRole("button", { name: "Убрать из списка" }));
    await waitFor(() => expect(remove).toHaveBeenCalledTimes(1));
    expect(remove.mock.calls[0]?.[0]).toEqual({ params: { path: { id: "space-1", mid: "m1" } } });
    expect(host.showConfirm).not.toHaveBeenCalled();
    fireEvent.click(await screen.findByRole("button", { name: "Вернуть" }));
    await waitFor(() => expect(add).toHaveBeenCalledTimes(1));
    const restored = (add.mock.calls[0]?.[0] as { body: { items: unknown[] } }).body.items[0];
    expect(restored).toMatchObject({ name: "Морковь", qty: 450, unit: "г", ingredient_id: "1" });
  });

  it("adds every recipe product from the actions menu for the current week", async () => {
    const addRecipes = vi.fn().mockResolvedValue({ added: 3, skipped: 1 });
    addRecipesMock.mockReturnValue(castMutation(addRecipes));
    const host = makeFakeHost();
    renderWithHost(
      <>
        <ShoppingPanel workspaceId="space-1" />
        <ToastHost />
      </>,
      host,
    );

    expect(screen.queryByRole("button", { name: "Добавить всё для рецептов недели" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Действия списка" }));
    const item = screen.getByRole("menuitem", { name: "Добавить всё для рецептов" });
    expect(item.querySelector(".cv-menu__icon")).not.toBeNull();
    fireEvent.click(item);
    expect(addRecipes).not.toHaveBeenCalled();
    const dialog = await screen.findByRole("dialog", { name: "Добавить всё для рецептов" });
    expect(within(dialog).getByRole("button", { name: /Текущая неделя/ })).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: /Следующая неделя/ })).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: /Текущая неделя/ }));
    await waitFor(() => expect(addRecipes).toHaveBeenCalledTimes(1));
    expect(addRecipes.mock.calls[0]?.[0]).toEqual({
      params: { path: { id: "space-1" } },
      body: { week: WEEK },
    });
    expect(await screen.findByText("Добавлено в «Купить»: 3.")).toBeInTheDocument();
  });

  it("keeps the week deep link as the target of recipe sources, while the add action asks current or next", async () => {
    const addRecipes = vi.fn().mockResolvedValue({ added: 1, skipped: 0 });
    addRecipesMock.mockReturnValue(castMutation(addRecipes));
    const host = makeFakeHost();
    renderWithHost(<ShoppingPanel workspaceId="space-1" initialWeek="2026-12-21" />, host);
    expect(shoppingMock).toHaveBeenCalledWith("space-1", "2026-12-21");

    fireEvent.click(screen.getByRole("button", { name: "Действия списка" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Добавить всё для рецептов" }));
    const dialog = await screen.findByRole("dialog", { name: "Добавить всё для рецептов" });
    fireEvent.click(within(dialog).getByRole("button", { name: /Следующая неделя/ }));
    await waitFor(() =>
      expect(addRecipes).toHaveBeenCalledWith(
        expect.objectContaining({ params: { path: { id: "space-1" } }, body: { week: addWeeksISO(WEEK, 1) } }),
      ),
    );
  });

  it("asks for the current or next week when adding recipe products", async () => {
    const addRecipes = vi.fn().mockResolvedValue({ added: 1, skipped: 0 });
    addRecipesMock.mockReturnValue(castMutation(addRecipes));
    const host = makeFakeHost();
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, host);

    expect(screen.queryByRole("group", { name: "Неделя рецептов" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Действия списка" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Добавить всё для рецептов" }));
    const dialog = await screen.findByRole("dialog", { name: "Добавить всё для рецептов" });
    fireEvent.click(within(dialog).getByRole("button", { name: /Следующая неделя/ }));
    await waitFor(() =>
      expect(addRecipes).toHaveBeenCalledWith(
        expect.objectContaining({ body: { week: addWeeksISO(WEEK, 1) } }),
      ),
    );
  });

  it("shows at-home and recipe-needed annotations on a row", () => {
    shoppingMock.mockReturnValue(
      castQuery({
        week: WEEK,
        lines: [
          line({
            name: "Морковь",
            have: "low",
            sources: [{ recipe_id: "r1", title: "Борщ", day: "2026-12-14" }],
          }),
        ],
      }),
    );
    const host = makeFakeHost();
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, host);

    expect(screen.getByText(/мало дома/)).toHaveClass("food-shop__have");
    expect(screen.queryByText(/Борщ/)).not.toBeInTheDocument();
  });

  it("omits «нет дома» and highlights available stock in the at-home color", () => {
    shoppingMock.mockReturnValue(
      castQuery({
        week: WEEK,
        lines: [
          line({ product_key: "a", name: "Морковь", have: "none" }),
          line({ product_key: "b", name: "Свёкла", have: "have" }),
        ],
      }),
    );
    const host = makeFakeHost();
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, host);

    expect(screen.queryByText(/нет дома/)).not.toBeInTheDocument();
    expect(screen.getByText(/есть дома/)).toHaveClass("food-shop__have");
  });

  it("shows grams as kilograms, steps by 0,1 and saves the chosen unit", async () => {
    shoppingMock.mockReturnValue(castQuery({ week: WEEK, lines: [line({ name: "Морковь", qty: 300, unit: "g", default_unit: "kg" })] }));
    const override = vi.fn().mockResolvedValue({});
    overrideMock.mockReturnValue(castMutation(override));
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, makeFakeHost());

    openEdit("Морковь");
    expect(screen.getByLabelText("Количество")).toHaveValue("0,3");
    expect(screen.getByRole("button", { name: /Единица: кг/ })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Больше: Количество" }));
    expect(screen.getByLabelText("Количество")).toHaveValue("0,4");
    fireEvent.click(screen.getByRole("button", { name: "Сохранить" }));
    await waitFor(() => expect(override).toHaveBeenCalledTimes(1));
    const call = override.mock.calls[0]?.[0] as { body: Record<string, unknown> };
    expect(call.body).toEqual({ qty: 0.4, unit: "kg", hidden: false });
  });

  it("starts a row without a quantity in the product's unit", () => {
    shoppingMock.mockReturnValue(castQuery({ week: WEEK, lines: [line({ name: "Молоко", qty: null, unit: null, default_unit: "l" })] }));
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, makeFakeHost());

    openEdit("Молоко");
    expect(screen.getByRole("button", { name: /Единица: л/ })).toBeInTheDocument();
  });

  it("writes nothing when the sheet is saved unchanged", async () => {
    shoppingMock.mockReturnValue(castQuery({ week: WEEK, lines: [line({ name: "Морковь", qty: 2, unit: "pcs" })] }));
    const override = vi.fn().mockResolvedValue({});
    overrideMock.mockReturnValue(castMutation(override));
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, makeFakeHost());

    openEdit("Морковь");
    fireEvent.click(screen.getByRole("button", { name: "Сохранить" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(override).not.toHaveBeenCalled();
  });

  it("renames the product and puts the new amount on the new row", async () => {
    shoppingMock.mockReturnValue(castQuery({ week: WEEK, lines: [line({ name: "Тарталетка", qty: 2, unit: "pcs" })] }));
    const rename = vi.fn().mockResolvedValue({ product_key: "name:корзинка" });
    const override = vi.fn().mockResolvedValue({});
    renameMock.mockReturnValue(castMutation(rename));
    overrideMock.mockReturnValue(castMutation(override));
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, makeFakeHost());

    openEdit("Тарталетка");
    fireEvent.change(screen.getByLabelText("Название"), { target: { value: "Корзинка" } });
    fireEvent.click(screen.getByRole("button", { name: "Больше: Количество" }));
    fireEvent.click(screen.getByRole("button", { name: "Сохранить" }));
    await waitFor(() => expect(override).toHaveBeenCalledTimes(1));
    expect(rename.mock.calls[0]?.[0]).toMatchObject({ body: { name: "Корзинка" } });
    expect(override.mock.calls[0]?.[0]).toMatchObject({ params: { path: { key: "name:корзинка" } }, body: { qty: 3 } });
  });

  it("shows dish sources and manual authors", () => {
    shoppingMock.mockReturnValue(
      castQuery({
        week: WEEK,
        lines: [
          line({
            name: "Морковь",
            sources: [{ recipe_id: "r1", title: "Борщ", day: "2026-12-14" }],
            manual: [
              {
                id: "m1",
                name: "морковь",
                qty: 2,
                unit: null,
                added_by: "u1",
                added_by_name: "Аня",
                origin: "manual",
              },
            ],
          }),
        ],
      }),
    );
    const host = makeFakeHost();
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, host);

    openEdit("Морковь");
    expect(screen.getByText(/Для: Борщ/)).toBeInTheDocument();
    expect(screen.getByText("Добавил: Аня")).toBeInTheDocument();
  });

  it("shows dish and weekday for recipe parts, and author for custom ones", () => {
    shoppingMock.mockReturnValue(
      castQuery({
        week: WEEK,
        lines: [
          line({
            name: "Бульон — 1,5 л",
            sources: [{ recipe_id: "r1", title: "Щи", day: "2026-12-16" }],
            manual: [
              { id: "m1", name: "Бульон", qty: 1.5, unit: "l", added_by: "u1", added_by_name: "Максим", origin: "recipe" },
            ],
          }),
          line({
            product_key: "name:соль",
            name: "Соль",
            qty: 5,
            unit: "g",
            manual: [
              { id: "m2", name: "Соль", qty: 5, unit: "g", added_by: "u1", added_by_name: "Максим", origin: "manual" },
            ],
          }),
        ],
      }),
    );
    const host = makeFakeHost();
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, host);

    fireEvent.click(screen.getByRole("button", { name: "Изменить строку: Бульон — 1,5 л" }));
    expect(screen.getByText("Для: Щи, ср")).toBeInTheDocument();
  });

  it("adds a manual row with a client-generated id and no week", async () => {
    const add = vi.fn().mockResolvedValue({});
    addMock.mockReturnValue(castMutation(add));
    const host = makeFakeHost();
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, host);

    fireEvent.change(screen.getByLabelText("Что купить"), { target: { value: "хлеб" } });
    fireEvent.click(screen.getByRole("button", { name: "Добавить в «Купить»" }));

    await waitFor(() => expect(add).toHaveBeenCalledTimes(1));
    const call = add.mock.calls[0]?.[0] as { body: { items: Array<Record<string, unknown>> } };
    expect(typeof call.body.items[0]?.id).toBe("string");
    expect(call.body.items[0]?.name).toBe("хлеб");
    expect(call.body.items[0]).not.toHaveProperty("week");
  });

  it("sends the live list to the caller without a confirmation and no week", async () => {
    const send = vi.fn().mockResolvedValue({ empty: false, reached: 1, unreached: [] });
    shareLiveMock.mockReturnValue(castMutation(send));
    const host = makeFakeHost();
    renderWithHost(
      <>
        <ShoppingPanel workspaceId="space-1" />
        <ToastHost />
      </>,
      host,
    );

    fireEvent.click(screen.getByRole("button", { name: "Действия списка" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Отправить живой список себе" }));
    expect(host.showConfirm).not.toHaveBeenCalled();
    await waitFor(() =>
      expect(send).toHaveBeenCalledWith(
        expect.objectContaining({ params: { path: { id: "space-1" } }, body: { audience: "self" } }),
      ),
    );
    expect(await screen.findByText("Отправляем список: 1.")).toBeInTheDocument();
  });

  it("confirms before sending the live list to the family and names who missed it", async () => {
    const send = vi.fn().mockResolvedValue({ empty: false, reached: 1, unreached: ["Аня"] });
    shareLiveMock.mockReturnValue(castMutation(send));
    const host = makeFakeHost();
    renderWithHost(
      <>
        <ShoppingPanel workspaceId="space-1" />
        <ToastHost />
      </>,
      host,
    );

    fireEvent.click(screen.getByRole("button", { name: "Действия списка" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Отправить живой список семье" }));
    expect(host.showConfirm).toHaveBeenCalledWith("Отправить список всей семье?");
    await waitFor(() =>
      expect(send).toHaveBeenCalledWith(
        expect.objectContaining({ params: { path: { id: "space-1" } }, body: { audience: "family" } }),
      ),
    );
    expect(await screen.findByText("Отправляем список: 1. Нет мессенджера: Аня.")).toBeInTheDocument();
  });

  it("names the members a failed live list did not reach", async () => {
    const send = vi.fn().mockResolvedValue({ empty: false, reached: 0, unreached: ["Аня"] });
    shareLiveMock.mockReturnValue(castMutation(send));
    const host = makeFakeHost();
    renderWithHost(
      <>
        <ShoppingPanel workspaceId="space-1" />
        <ToastHost />
      </>,
      host,
    );

    fireEvent.click(screen.getByRole("button", { name: "Действия списка" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Отправить живой список себе" }));
    expect(await screen.findByText("Список не отправлен, нет мессенджера: Аня.")).toBeInTheDocument();
  });

  it("reports an empty live list as a toast", async () => {
    const send = vi.fn().mockResolvedValue({ empty: true, reached: 0, unreached: [] });
    shareLiveMock.mockReturnValue(castMutation(send));
    const host = makeFakeHost();
    renderWithHost(
      <>
        <ShoppingPanel workspaceId="space-1" />
        <ToastHost />
      </>,
      host,
    );

    fireEvent.click(screen.getByRole("button", { name: "Действия списка" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Отправить живой список себе" }));
    expect(await screen.findByText("Список пуст — отправлять нечего.")).toBeInTheDocument();
  });

  it("clears the whole list after a confirmation without a week", async () => {
    const clear = vi.fn().mockResolvedValue({ cleared: 3 });
    clearMock.mockReturnValue(castMutation(clear));
    const host = makeFakeHost();
    renderWithHost(
      <>
        <ShoppingPanel workspaceId="space-1" />
        <ToastHost />
      </>,
      host,
    );

    fireEvent.click(screen.getByRole("button", { name: "Действия списка" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Очистить список" }));
    expect(host.showConfirm).toHaveBeenCalledWith("Очистить список «Купить»? Строки, правки и отметки покупок удалятся.");
    await waitFor(() =>
      expect(clear).toHaveBeenCalledWith(
        expect.objectContaining({ params: { path: { id: "space-1" } } }),
      ),
    );
    expect(clear.mock.calls[0]?.[0]).not.toHaveProperty("body");
    expect(await screen.findByText("Список очищен: 3.")).toBeInTheDocument();
  });

  it("adds a suggested product in one tap, with the typed amount", async () => {
    const add = vi.fn().mockResolvedValue({});
    addMock.mockReturnValue(castMutation(add));
    ingredientsMock.mockImplementation(
      ((_spaceId: string, q: string) => castQuery(q === "мол" ? MILK_SUGGESTIONS : [])) as unknown as typeof useFoodIngredients,
    );
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, makeFakeHost());

    fireEvent.change(screen.getByLabelText("Что купить"), { target: { value: "мол 2 л" } });
    fireEvent.click(await screen.findByRole("button", { name: "Молоко" }));

    await waitFor(() => expect(add).toHaveBeenCalledTimes(1));
    const call = add.mock.calls[0]?.[0] as { body: { items: Array<Record<string, unknown>> } };
    expect(call.body.items[0]).toMatchObject({ ingredient_id: "ing-milk", name: "Молоко", qty: 2, unit: "l" });
    expect(screen.getByLabelText("Что купить")).toHaveValue("");
  });

  it("keeps the text when adding fails", async () => {
    addMock.mockReturnValue(castMutation(vi.fn().mockRejectedValue(new Error("boom"))));
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, makeFakeHost());

    fireEvent.change(screen.getByLabelText("Что купить"), { target: { value: "батон" } });
    fireEvent.click(screen.getByRole("button", { name: "Добавить в «Купить»" }));

    await waitFor(() => expect(screen.getByLabelText("Что купить")).toHaveValue("батон"));
  });

  it("queues an offline bought mark and sends it after reconnect without a week", async () => {
    setOnline(false);
    shoppingMock.mockReturnValue(
      castQuery({ week: WEEK, lines: [line({ product_key: "ing:1", name: "Морковь" })] }),
    );
    const bought = vi.fn().mockResolvedValue({});
    boughtMock.mockReturnValue(castMutation(bought));
    const host = makeFakeHost();
    renderWithHost(
      <>
        <ShoppingPanel workspaceId="space-1" />
        <ToastHost />
      </>,
      host,
    );

    fireEvent.click(screen.getByRole("checkbox", { name: "Куплено: Морковь" }));
    await waitFor(() => expect(screen.getByText(/Без сети: отметка уйдёт/)).toBeInTheDocument());
    const ops = await listFoodOps();
    expect(ops).toHaveLength(1);
    expect(ops[0]?.body).toEqual({ bought: true });
    expect(ops[0]).not.toHaveProperty("week");

    setOnline(true);
    window.dispatchEvent(new Event("online"));
    await waitFor(() => expect(bought).toHaveBeenCalledTimes(1));
    expect((bought.mock.calls[0]?.[0] as { body: Record<string, unknown> }).body).not.toHaveProperty("week");
  });
});

describe("ShoppingPanel: Kubi", () => {
  const show = (lines: FoodShoppingLine[]) => {
    shoppingMock.mockReturnValue(castQuery({ week: WEEK, lines }));
    return renderWithHost(<ShoppingPanel workspaceId="space-1" />, makeFakeHost());
  };
  const mark = () => fireEvent.click(screen.getByRole("checkbox", { name: "Куплено: Морковь" }));

  it("hops for a bought item while others are left", async () => {
    show([line(), line({ product_key: "b", name: "Хлеб" })]);
    mark();
    await waitFor(() => expect(react).toHaveBeenCalledWith("hop"));
  });

  it("celebrates the last item", async () => {
    show([line(), line({ product_key: "b", name: "Хлеб", bought: true })]);
    mark();
    await waitFor(() => expect(react).toHaveBeenCalledWith("celebrate"));
  });

  it("shakes its head, without celebrating, when the mark fails", async () => {
    boughtMock.mockReturnValue(castMutation(vi.fn().mockRejectedValue(new Error("boom"))));
    show([line()]);
    mark();
    await waitFor(() => expect(react).toHaveBeenCalledWith("shake"));
    expect(react).toHaveBeenCalledTimes(1);
  });

  it("stays still when a refetch brings marks from another device", () => {
    const view = show([line()]);
    shoppingMock.mockReturnValue(castQuery({ week: WEEK, lines: [line({ bought: true })] }));
    view.rerender(<ShoppingPanel workspaceId="space-1" />);
    expect(react).not.toHaveBeenCalled();
  });
});
