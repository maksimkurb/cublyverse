import "fake-indexeddb/auto";

import { fireEvent, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { FoodShoppingLine } from "../../api/client";
import { api } from "../../api/client";
import { makeFakeHost } from "../../test/fakeHost";
import { renderWithHost } from "../../test/render";
import {
  useAddFoodShoppingManual,
  useAddFoodShoppingRecipes,
  useAdjustFoodShoppingManual,
  useDeleteFoodShoppingManual,
  useFoodIngredients,
  useFoodPrefs,
  useFoodShopping,
  useSetFoodShoppingBought,
  useSetFoodShoppingOverride,
  useShareFoodShoppingWidget,
} from "./data";
import { clearFoodQueueForTests, listFoodOps } from "./offline";
import { ShoppingPanel } from "./ShoppingPanel";
import { ToastHost, resetToastsForTests } from "../../ui/toasts";
import { currentMonday } from "./week";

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
    useAdjustFoodShoppingManual: vi.fn(() => ({ mutateAsync: vi.fn() })),
    useSetFoodShoppingOverride: vi.fn(() => ({ mutateAsync: vi.fn() })),
    useSetFoodShoppingBought: vi.fn(() => ({ mutateAsync: vi.fn() })),
    useShareFoodShoppingWidget: vi.fn(() => ({ mutateAsync: vi.fn() })),
    useFoodIngredients: vi.fn(() => query([])),
  };
});

const prefsMock = vi.mocked(useFoodPrefs);
const shoppingMock = vi.mocked(useFoodShopping);
const addMock = vi.mocked(useAddFoodShoppingManual);
const addRecipesMock = vi.mocked(useAddFoodShoppingRecipes);
const removeManualMock = vi.mocked(useDeleteFoodShoppingManual);
const adjustManualMock = vi.mocked(useAdjustFoodShoppingManual);
const overrideMock = vi.mocked(useSetFoodShoppingOverride);
const boughtMock = vi.mocked(useSetFoodShoppingBought);
const shareWidgetMock = vi.mocked(useShareFoodShoppingWidget);
const ingredientsMock = vi.mocked(useFoodIngredients);

void removeManualMock;
void adjustManualMock;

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

function line(overrides: Partial<FoodShoppingLine> = {}): FoodShoppingLine {
  return {
    product_key: "ing:1",
    name: "Морковь",
    aisle: "produce",
    aisle_name: "Овощи",
    qty: 450,
    unit: "г",
    no_qty: false,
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
  ingredientsMock.mockReturnValue(castQuery([]));
  postMock = vi.spyOn(api, "POST").mockImplementation(
    async () => ({ data: { empty: false, reached: 2, unreached: [], chunks: 1 }, error: undefined }),
  );
});

// Network stub of the share endpoint; recreated every test (restoreMocks).
// eslint-disable-next-line @typescript-eslint/no-explicit-any
let postMock: any;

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

  it("marks a row bought with the week and an op id", async () => {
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
    const call = bought.mock.calls[0]?.[0] as { body: { week: string; bought: boolean; op_id: unknown } };
    expect(call.body.week).toBe(WEEK);
    expect(call.body.bought).toBe(true);
    expect(typeof call.body.op_id).toBe("string");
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
    const host = makeFakeHost();
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, host);

    expect(screen.queryByRole("button", { name: "Действия: Морковь" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Исправить: Морковь" }));
    fireEvent.click(screen.getByRole("button", { name: "Убрать из списка" }));
    await waitFor(() => expect(remove).toHaveBeenCalledTimes(1));
    expect(remove.mock.calls[0]?.[0]).toEqual({ params: { path: { id: "space-1", mid: "m1" } } });
    expect(host.showConfirm).toHaveBeenCalledWith("Убрать «Морковь» из «Купить»?");
  });

  it("adds every recipe product of the week with the button", async () => {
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

    fireEvent.click(screen.getByRole("button", { name: "Добавить всё для рецептов недели" }));
    await waitFor(() => expect(addRecipes).toHaveBeenCalledTimes(1));
    expect(addRecipes.mock.calls[0]?.[0]).toEqual({
      params: { path: { id: "space-1" } },
      body: { week: WEEK },
    });
    expect(await screen.findByText("Добавлено в «Купить»: 3.")).toBeInTheDocument();
  });

  it("shows at-home and recipe-needed annotations on a row", () => {
    shoppingMock.mockReturnValue(
      castQuery({
        week: WEEK,
        lines: [
          line({
            name: "Морковь",
            have: "low",
            sources: [{ recipe_id: "r1", title: "Борщ" }],
          }),
        ],
      }),
    );
    const host = makeFakeHost();
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, host);

    expect(screen.getByText(/мало дома/)).toBeInTheDocument();
    expect(screen.getByText(/нужно для: Борщ/)).toBeInTheDocument();
  });

  it("returns a hidden row to the list from the edit sheet", async () => {
    shoppingMock.mockReturnValue(
      castQuery({ week: WEEK, lines: [line({ name: "Морковь", hidden: true })] }),
    );
    const override = vi.fn().mockResolvedValue({});
    overrideMock.mockReturnValue(castMutation(override));
    const host = makeFakeHost();
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, host);

    fireEvent.click(screen.getByRole("button", { name: "Действия списка" }));
    fireEvent.click(screen.getByRole("menuitemcheckbox", { name: /Показать скрытые/ }));
    fireEvent.click(screen.getByRole("button", { name: "Исправить: Морковь" }));
    expect(screen.queryByRole("button", { name: "Скрыть строку" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Вернуть в список" }));
    await waitFor(() => expect(override).toHaveBeenCalledTimes(1));
    const call = override.mock.calls[0]?.[0] as { body: { hidden: boolean; week: string } };
    expect(call.body.hidden).toBe(false);
    expect(call.body.week).toBe(WEEK);
  });

  it("shows dish sources and manual authors", () => {
    shoppingMock.mockReturnValue(
      castQuery({
        week: WEEK,
        lines: [
          line({
            name: "Морковь",
            sources: [{ recipe_id: "r1", title: "Борщ" }],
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

    expect(screen.getByText(/для: Борщ/)).toBeInTheDocument();
    expect(screen.getByText(/Аня/)).toBeInTheDocument();
  });

  it("adds a manual row with a client-generated id", async () => {
    const add = vi.fn().mockResolvedValue({});
    addMock.mockReturnValue(castMutation(add));
    const host = makeFakeHost();
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, host);

    fireEvent.change(screen.getByLabelText("Что купить"), { target: { value: "хлеб" } });
    fireEvent.click(screen.getByRole("button", { name: "Добавить в «Купить»" }));

    await waitFor(() => expect(add).toHaveBeenCalledTimes(1));
    const call = add.mock.calls[0]?.[0] as { body: { items: Array<{ id: unknown; name: string; week: string }> } };
    expect(typeof call.body.items[0]?.id).toBe("string");
    expect(call.body.items[0]?.name).toBe("хлеб");
    expect(call.body.items[0]?.week).toBe(WEEK);
  });

  it("shares the list with every member after a confirmation", async () => {
    shoppingMock.mockReturnValue(
      castQuery({
        week: WEEK,
        lines: [
          line({ product_key: "milk", name: "молоко", aisle: "dairy", aisle_name: "Молочка", qty: 700, unit: "g" }),
          line({ product_key: "bread", name: "хлеб", aisle: "other", aisle_name: "Прочее", qty: 1, unit: "" }),
        ],
      }),
    );
    const host = makeFakeHost();
    renderWithHost(
      <>
        <ShoppingPanel workspaceId="space-1" />
        <ToastHost />
      </>,
      host,
    );

    fireEvent.click(screen.getByRole("button", { name: "Действия списка" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Поделиться списком" }));
    expect(host.showConfirm).toHaveBeenCalledWith("Отправить список всем участникам?");
    await waitFor(() =>
      expect(postMock).toHaveBeenCalledWith(
        "/workspaces/{id}/food/shopping/share",
        expect.objectContaining({ params: { path: { id: "space-1" } }, body: { week: WEEK } }),
      ),
    );
    expect(await screen.findByText("Отправлено: 2.")).toBeInTheDocument();
  });

  it("names the members the list did not reach", async () => {
    postMock.mockImplementation(
      async () => ({ data: { empty: false, reached: 1, unreached: ["Аня"], chunks: 2 }, error: undefined }),
    );
    const host = makeFakeHost();
    renderWithHost(
      <>
        <ShoppingPanel workspaceId="space-1" />
        <ToastHost />
      </>,
      host,
    );

    fireEvent.click(screen.getByRole("button", { name: "Действия списка" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Поделиться списком" }));
    expect(await screen.findByText("Отправлено: 1. Не дошли до: Аня.")).toBeInTheDocument();
  });

  it("reports an empty list and a rate limit as toasts", async () => {
    postMock.mockImplementation(
      async () => ({ data: { empty: true, reached: 0, unreached: [], chunks: 0 }, error: undefined }),
    );
    const host = makeFakeHost();
    renderWithHost(
      <>
        <ShoppingPanel workspaceId="space-1" />
        <ToastHost />
      </>,
      host,
    );

    fireEvent.click(screen.getByRole("button", { name: "Действия списка" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Поделиться списком" }));
    expect(await screen.findByText("Список пуст — отправлять нечего.")).toBeInTheDocument();

    postMock.mockImplementation(
      async () => ({ data: undefined, error: { code: "rate_limited", message: "Подождите" } }),
    );
    fireEvent.click(screen.getByRole("button", { name: "Действия списка" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Поделиться списком" }));
    expect(await screen.findByText("Список уже отправляли меньше минуты назад, подождите.")).toBeInTheDocument();
  });

  it("sends the widget to the caller without a confirmation", async () => {
    const send = vi.fn().mockResolvedValue({ empty: false, reached: 1, unreached: [], unavailable: false });
    shareWidgetMock.mockReturnValue(castMutation(send));
    const host = makeFakeHost();
    renderWithHost(
      <>
        <ShoppingPanel workspaceId="space-1" />
        <ToastHost />
      </>,
      host,
    );

    fireEvent.click(screen.getByRole("button", { name: "Действия списка" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Отправить виджет себе" }));
    expect(host.showConfirm).not.toHaveBeenCalled();
    await waitFor(() =>
      expect(send).toHaveBeenCalledWith(
        expect.objectContaining({ params: { path: { id: "space-1" } }, body: { week: WEEK, audience: "self" } }),
      ),
    );
    expect(await screen.findByText("Виджет отправлен: 1.")).toBeInTheDocument();
  });

  it("confirms before sending the widget to the family and names who missed it", async () => {
    const send = vi.fn().mockResolvedValue({ empty: false, reached: 1, unreached: ["Аня"], unavailable: false });
    shareWidgetMock.mockReturnValue(castMutation(send));
    const host = makeFakeHost();
    renderWithHost(
      <>
        <ShoppingPanel workspaceId="space-1" />
        <ToastHost />
      </>,
      host,
    );

    fireEvent.click(screen.getByRole("button", { name: "Действия списка" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Отправить виджет семье" }));
    expect(host.showConfirm).toHaveBeenCalledWith("Отправить виджет всей семье?");
    await waitFor(() =>
      expect(send).toHaveBeenCalledWith(
        expect.objectContaining({ params: { path: { id: "space-1" } }, body: { week: WEEK, audience: "family" } }),
      ),
    );
    expect(await screen.findByText("Виджет отправлен: 1. Не дошли до: Аня.")).toBeInTheDocument();
  });

  it("reports Telegram refusing widgets instead of blaming missing bindings", async () => {
    const send = vi
      .fn()
      .mockResolvedValue({ empty: false, reached: 0, unreached: ["Maxim"], unavailable: true });
    shareWidgetMock.mockReturnValue(castMutation(send));
    const host = makeFakeHost();
    renderWithHost(
      <>
        <ShoppingPanel workspaceId="space-1" />
        <ToastHost />
      </>,
      host,
    );

    fireEvent.click(screen.getByRole("button", { name: "Действия списка" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Отправить виджет себе" }));
    expect(
      await screen.findByText("Telegram сейчас не принимает HTML-виджеты. Отправьте список через «Поделиться списком»."),
    ).toBeInTheDocument();
    expect(screen.queryByText(/нет привязанных мессенджеров/)).not.toBeInTheDocument();
  });

  it("names the members a failed widget did not reach", async () => {
    const send = vi.fn().mockResolvedValue({ empty: false, reached: 0, unreached: ["Аня"], unavailable: false });
    shareWidgetMock.mockReturnValue(castMutation(send));
    const host = makeFakeHost();
    renderWithHost(
      <>
        <ShoppingPanel workspaceId="space-1" />
        <ToastHost />
      </>,
      host,
    );

    fireEvent.click(screen.getByRole("button", { name: "Действия списка" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Отправить виджет себе" }));
    expect(await screen.findByText("Виджет не доставлен: Аня.")).toBeInTheDocument();
    expect(screen.queryByText(/нет привязанных мессенджеров/)).not.toBeInTheDocument();
  });

  it("reports an empty widget list as a toast", async () => {
    const send = vi.fn().mockResolvedValue({ empty: true, reached: 0, unreached: [] });
    shareWidgetMock.mockReturnValue(castMutation(send));
    const host = makeFakeHost();
    renderWithHost(
      <>
        <ShoppingPanel workspaceId="space-1" />
        <ToastHost />
      </>,
      host,
    );

    fireEvent.click(screen.getByRole("button", { name: "Действия списка" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "Отправить виджет себе" }));
    expect(await screen.findByText("Список пуст — отправлять нечего.")).toBeInTheDocument();
  });

  it("picks a product with its default amount and sends its id", async () => {
    const add = vi.fn().mockResolvedValue({});
    addMock.mockReturnValue(castMutation(add));
    ingredientsMock.mockImplementation(
      ((_spaceId: string, q: string) =>
        castQuery(
          q.trim() === "мол"
            ? [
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
              ]
            : [],
        )) as unknown as typeof useFoodIngredients,
    );
    const host = makeFakeHost();
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, host);

    fireEvent.change(screen.getByLabelText("Что купить"), { target: { value: "мол" } });
    fireEvent.click(await screen.findByRole("button", { name: "Выбрать Молоко" }));
    // The default amount is preselected; the chip doubles it.
    expect(screen.getByLabelText("Количество")).toHaveValue("1");
    fireEvent.click(screen.getByRole("button", { name: "Взять 2 л" }));
    fireEvent.click(screen.getByRole("button", { name: "Добавить в «Купить»" }));

    await waitFor(() => expect(add).toHaveBeenCalledTimes(1));
    const call = add.mock.calls[0]?.[0] as { body: { items: Array<Record<string, unknown>> } };
    expect(call.body.items[0]).toMatchObject({ ingredient_id: "ing-milk", name: "Молоко", qty: 2, unit: "l" });
  });

  it("queues an offline bought mark and sends it after reconnect", async () => {
    setOnline(false);
    shoppingMock.mockReturnValue(
      castQuery({ week: WEEK, lines: [line({ product_key: "ing:1", name: "Морковь" })] }),
    );
    const bought = vi.fn().mockResolvedValue({});
    boughtMock.mockReturnValue(castMutation(bought));
    const host = makeFakeHost();
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, host);

    fireEvent.click(screen.getByRole("checkbox", { name: "Куплено: Морковь" }));
    await waitFor(() => expect(screen.getByText(/Без сети: отметка уйдёт/)).toBeInTheDocument());
    expect(await listFoodOps()).toHaveLength(1);

    setOnline(true);
    window.dispatchEvent(new Event("online"));
    await waitFor(() => expect(bought).toHaveBeenCalledTimes(1));
  });
});
