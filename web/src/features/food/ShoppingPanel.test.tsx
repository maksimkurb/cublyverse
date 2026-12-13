import "fake-indexeddb/auto";

import { fireEvent, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { FoodShoppingLine } from "../../api/client";
import { makeFakeHost } from "../../test/fakeHost";
import { renderWithHost } from "../../test/render";
import {
  useAddFoodShoppingManual,
  useAdjustFoodShoppingManual,
  useDeleteFoodShoppingManual,
  useFoodPrefs,
  useFoodShopping,
  useSetFoodShoppingBought,
  useSetFoodShoppingOverride,
} from "./data";
import { clearFoodQueueForTests, listFoodOps } from "./offline";
import { ShoppingPanel } from "./ShoppingPanel";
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
    useDeleteFoodShoppingManual: vi.fn(() => ({ mutateAsync: vi.fn() })),
    useAdjustFoodShoppingManual: vi.fn(() => ({ mutateAsync: vi.fn() })),
    useSetFoodShoppingOverride: vi.fn(() => ({ mutateAsync: vi.fn() })),
    useSetFoodShoppingBought: vi.fn(() => ({ mutateAsync: vi.fn() })),
  };
});

const prefsMock = vi.mocked(useFoodPrefs);
const shoppingMock = vi.mocked(useFoodShopping);
const addMock = vi.mocked(useAddFoodShoppingManual);
const removeManualMock = vi.mocked(useDeleteFoodShoppingManual);
const adjustManualMock = vi.mocked(useAdjustFoodShoppingManual);
const overrideMock = vi.mocked(useSetFoodShoppingOverride);
const boughtMock = vi.mocked(useSetFoodShoppingBought);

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
  setOnline(true);
  prefsMock.mockReturnValue(castQuery({ timezone: "Europe/Moscow", aisle_order: ["produce", "dairy", "other"] }));
  shoppingMock.mockReturnValue(castQuery({ week: WEEK, lines: [] }));
  for (const hook of [addMock, overrideMock, boughtMock]) {
    hook.mockReturnValue(castMutation(vi.fn().mockResolvedValue({})));
  }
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
    fireEvent.click(screen.getByRole("checkbox", { name: "В магазине" }));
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

  it("hides a row and restores it from «Показать скрытые»", async () => {
    shoppingMock.mockReturnValue(
      castQuery({ week: WEEK, lines: [line({ name: "Морковь" })] }),
    );
    const override = vi.fn().mockResolvedValue({});
    overrideMock.mockReturnValue(castMutation(override));
    const host = makeFakeHost();
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, host);

    fireEvent.click(screen.getByRole("button", { name: "Скрыть Морковь" }));
    await waitFor(() => expect(override).toHaveBeenCalledTimes(1));
    const call = override.mock.calls[0]?.[0] as { body: { hidden: boolean; week: string } };
    expect(call.body.hidden).toBe(true);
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

    expect(screen.getByText(/Для: Борщ/)).toBeInTheDocument();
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

  it("shares the list text in the server format", async () => {
    shoppingMock.mockReturnValue(
      castQuery({
        week: WEEK,
        lines: [
          line({ product_key: "milk", name: "молоко", aisle: "dairy", aisle_name: "Молочка", qty: 700, unit: "г" }),
          line({ product_key: "bread", name: "хлеб", aisle: "other", aisle_name: "Прочее", qty: 1, unit: "" }),
        ],
      }),
    );
    const host = makeFakeHost();
    renderWithHost(<ShoppingPanel workspaceId="space-1" />, host);

    fireEvent.click(screen.getByRole("button", { name: "Поделиться списком" }));
    const head = "Купить, неделя с " + WEEK.slice(8) + "." + WEEK.slice(5, 7);
    const exportBlock = await screen.findByLabelText("Текст списка");
    expect(exportBlock.textContent).toContain(head);
    expect(exportBlock.textContent).toContain("— молоко 700 г");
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
