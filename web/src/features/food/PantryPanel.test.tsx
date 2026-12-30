import "fake-indexeddb/auto";

import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import type { FoodPantryItem } from "../../api/client";
import { makeFakeHost } from "../../test/fakeHost";
import { renderWithHost } from "../../test/render";
import {
  useAddFoodShoppingManual,
  useAdjustFoodPantry,
  useAdjustFoodShoppingManual,
  useCreateFoodPantry,
  useDeleteFoodPantry,
  useFoodIngredients,
  useFoodPantry,
  useFoodPrefs,
  useFoodShopping,
  useUpdateFoodPantry,
} from "./data";
import { clearFoodQueueForTests, listFoodOps } from "./offline";
import { ToastHost, resetToastsForTests } from "../../ui/toasts";
import { PantryPanel } from "./PantryPanel";
import { addDaysISO, zonedToday } from "./week";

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
    useFoodPantry: vi.fn(() => query(null)),
    useFoodShopping: vi.fn(() => query({ week: "2026-12-14", lines: [] })),
    useFoodIngredients: vi.fn(() => query([])),
    useAddFoodShoppingManual: vi.fn(() => ({ mutateAsync: vi.fn(), isPending: false })),
    useAdjustFoodShoppingManual: vi.fn(() => ({ mutateAsync: vi.fn(), isPending: false })),
    useCreateFoodPantry: vi.fn(() => ({ mutateAsync: vi.fn() })),
    useUpdateFoodPantry: vi.fn(() => ({ mutateAsync: vi.fn() })),
    useAdjustFoodPantry: vi.fn(() => ({ mutateAsync: vi.fn() })),
    useDeleteFoodPantry: vi.fn(() => ({ mutateAsync: vi.fn() })),
  };
});

const prefsMock = vi.mocked(useFoodPrefs);
const pantryMock = vi.mocked(useFoodPantry);
const react = vi.hoisted(() => vi.fn());
vi.mock("../../ui/kubi/motion", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../ui/kubi/motion")>()),
  kubiReact: react,
}));

const createMock = vi.mocked(useCreateFoodPantry);
const updateMock = vi.mocked(useUpdateFoodPantry);
const adjustMock = vi.mocked(useAdjustFoodPantry);
const removeMock = vi.mocked(useDeleteFoodPantry);
const ingredientsMock = vi.mocked(useFoodIngredients);
const addShoppingMock = vi.mocked(useAddFoodShoppingManual);
const adjustShoppingMock = vi.mocked(useAdjustFoodShoppingManual);
const shoppingMock = vi.mocked(useFoodShopping);

void removeMock;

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

function item(overrides: Partial<FoodPantryItem> = {}): FoodPantryItem {
  return {
    id: "p1",
    ingredient_id: "ing-1",
    ingredient_name: "Молоко",
    name: "Молоко",
    qty: 500,
    unit: "г",
    level: "have",
    location: "fridge",
    expires_on: null,
    expiring_soon: false,
    expired: false,
    purchase_id: null,
    updated_at: "2026-12-14T10:00:00Z",
    ...overrides,
  } as FoodPantryItem;
}

function setOnline(value: boolean) {
  Object.defineProperty(window.navigator, "onLine", { value, configurable: true });
}

beforeEach(async () => {
  vi.clearAllMocks();
  resetToastsForTests();
  await clearFoodQueueForTests();
  setOnline(true);
  prefsMock.mockReturnValue(castQuery({ timezone: "Europe/Moscow" }));
  pantryMock.mockReturnValue(castQuery({ items: [] }));
  for (const hook of [createMock, updateMock, adjustMock]) {
    hook.mockReturnValue(castMutation(vi.fn().mockResolvedValue({})));
  }
  shoppingMock.mockReturnValue(castQuery({ week: "2026-12-14", lines: [] }));
  addShoppingMock.mockReturnValue(castMutation(vi.fn().mockResolvedValue({})));
  adjustShoppingMock.mockReturnValue(castMutation(vi.fn().mockResolvedValue({})));
});

describe("PantryPanel", () => {
  it("groups rows by place with Russian titles", () => {
    pantryMock.mockReturnValue(
      castQuery({
        items: [
          item({ id: "a", name: "Хлеб", location: "pantry" }),
          item({ id: "b", name: "Молоко", location: "fridge" }),
          item({ id: "c", name: "Горошек", location: "freezer" }),
        ],
      }),
    );
    const host = makeFakeHost();
    renderWithHost(<><PantryPanel workspaceId="space-1" /><ToastHost /></>, host);

    expect(screen.getByRole("heading", { name: "Холодильник" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Морозилка" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Шкаф" })).toBeInTheDocument();
  });

  it("filters rows by name and hides the quantity for «Нет»", () => {
    pantryMock.mockReturnValue(
      castQuery({
        items: [
          item({ id: "a", name: "Молоко", qty: 500, unit: "г", level: "have", location: "fridge" }),
          item({ id: "b", name: "Свёкла", qty: 2, unit: "шт", level: "out", location: "fridge" }),
        ],
      }),
    );
    const host = makeFakeHost();
    renderWithHost(<><PantryPanel workspaceId="space-1" /><ToastHost /></>, host);

    const search = screen.getByRole("searchbox", { name: "Поиск в «Дома»" });
    fireEvent.change(search, { target: { value: "свек" } });
    expect(screen.getByRole("button", { name: "Изменить: Свёкла" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Изменить: Молоко" })).not.toBeInTheDocument();
    expect(
      within(screen.getByRole("button", { name: "Изменить: Свёкла" })).queryByText("2 шт"),
    ).not.toBeInTheDocument();

    fireEvent.change(search, { target: { value: "нет такого" } });
    expect(screen.getByText("Ничего не найдено.")).toBeInTheDocument();
  });

  it("marks an unrecognised row and keeps expiry notes inside the edit button", () => {
    const today = zonedToday("Europe/Moscow");
    pantryMock.mockReturnValue(
      castQuery({
        items: [
          item({ id: "a", name: "Что-то", ingredient_id: null, ingredient_name: null, expires_on: addDaysISO(today, -6) }),
          item({ id: "b", name: "Молоко", expires_on: today }),
        ],
      }),
    );
    const host = makeFakeHost();
    renderWithHost(<><PantryPanel workspaceId="space-1" /><ToastHost /></>, host);

    const unrecognised = screen.getByText(/не распознано/);
    expect(unrecognised.closest("button")).toHaveAttribute("aria-label", "Изменить: Что-то");
    const expired = screen.getByText(/просрочено/);
    expect(expired.closest("button")).toHaveAttribute("aria-label", "Изменить: Что-то");
    
    const button = unrecognised.closest("button") as HTMLElement;
    expect(within(button).getByText(/^до /)).toBeInTheDocument();
    expect(expired).toHaveClass("badge", "badge--danger");
    expect(screen.getByText("скоро испортится")).toHaveClass("badge--warn");
    fireEvent.click(unrecognised);
    expect(screen.getByRole("dialog", { name: "Изменить: Что-то" })).toBeInTheDocument();
  });

  it("sends marks with an op id; the edit sheet takes the quantity as a simple number", async () => {
    pantryMock.mockReturnValue(castQuery({ items: [item({ id: "p1", name: "Молоко", level: "have" })] }));
    const update = vi.fn().mockResolvedValue({});
    updateMock.mockReturnValue(castMutation(update));
    const host = makeFakeHost();
    renderWithHost(<><PantryPanel workspaceId="space-1" /><ToastHost /></>, host);

    expect(screen.queryByRole("button", { name: "Действия: Молоко" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Отметка: Есть/ }));
    await waitFor(() => expect(update).toHaveBeenCalledTimes(1));
    const markCall = update.mock.calls[0]?.[0] as { body: { level: string; op_id: unknown } };
    expect(markCall.body.level).toBe("low");
    expect(typeof markCall.body.op_id).toBe("string");

    fireEvent.click(screen.getByRole("button", { name: "Изменить: Молоко" }));
    expect(screen.queryByRole("button", { name: "Больше: Молоко" })).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Количество"), { target: { value: "501" } });
    expect(screen.getByLabelText("Количество")).toHaveValue("501");
    fireEvent.click(screen.getByRole("button", { name: "Сохранить" }));
    await waitFor(() => expect(update).toHaveBeenCalledTimes(2));
    const saveCall = update.mock.calls[1]?.[0] as { body: { qty: number; op_id: unknown } };
    expect(saveCall.body.qty).toBe(501);
    expect(typeof saveCall.body.op_id).toBe("string");
  });

  it("adds a row with a client-generated id", async () => {
    const create = vi.fn().mockResolvedValue({});
    createMock.mockReturnValue(castMutation(create));
    const host = makeFakeHost();
    renderWithHost(<><PantryPanel workspaceId="space-1" /><ToastHost /></>, host);

    fireEvent.change(screen.getByLabelText("Что дома"), { target: { value: "кефир" } });
    fireEvent.click(screen.getByRole("button", { name: "Добавить в «Дома»" }));

    await waitFor(() => expect(create).toHaveBeenCalledTimes(1));
    const call = create.mock.calls[0]?.[0] as { body: { id: unknown; name: string } };
    expect(typeof call.body.id).toBe("string");
    expect(call.body.name).toBe("кефир");
  });

  const suggestKefir = () =>
    ingredientsMock.mockImplementation(
      ((_spaceId: string, q: string) =>
        castQuery(
          q.trim().startsWith("кеф")
            ? [{ id: "ing-kefir", name: "Кефир", aisle: "dairy", default_qty: 1, default_unit: "l", suggestions: [] }]
            : [],
        )) as unknown as typeof useFoodIngredients,
    );

  const addedBody = async (text: string, submit: string | RegExp) => {
    const create = vi.fn().mockResolvedValue({});
    createMock.mockReturnValue(castMutation(create));
    suggestKefir();
    renderWithHost(<PantryPanel workspaceId="space-1" />, makeFakeHost());
    fireEvent.change(screen.getByLabelText("Что дома"), { target: { value: text } });
    fireEvent.click(await screen.findByRole("button", { name: submit }));
    await waitFor(() => expect(create).toHaveBeenCalledTimes(1));
    return (create.mock.calls[0]?.[0] as { body: Record<string, unknown> }).body;
  };

  it("adds a suggestion with the usual amount it shows", async () => {
    expect(await addedBody("кеф", "Кефир · 1 л")).toMatchObject({ ingredient_id: "ing-kefir", name: "Кефир", qty: 1, unit: "l" });
  });

  it("sends a typed number without a unit, from a suggestion too", async () => {
    const body = await addedBody("кеф 2", "Кефир");
    expect(body).toMatchObject({ ingredient_id: "ing-kefir", qty: 2 });
    expect(body).not.toHaveProperty("unit");
  });

  it("reads a typed amount and unit from the bottom field", async () => {
    expect(await addedBody("кефир 500 мл", "Добавить в «Дома»")).toMatchObject({ name: "кефир", qty: 500, unit: "ml" });
  });

  it("preselects the product's unit for a row without a quantity", () => {
    pantryMock.mockReturnValue(castQuery({ items: [item({ qty: null, unit: null, default_unit: "l" })] }));
    renderWithHost(<PantryPanel workspaceId="space-1" />, makeFakeHost());
    fireEvent.click(screen.getByRole("button", { name: "Изменить: Молоко" }));
    expect(screen.getByRole("button", { name: /Единица: л/ })).toBeInTheDocument();
  });

  it("keeps a row's own unit among the choices and sends no unit for an untouched amount", async () => {
    pantryMock.mockReturnValue(castQuery({ items: [item({ id: "p1", qty: 2, unit: "bunch", default_unit: "g" })] }));
    const update = vi.fn().mockResolvedValue({});
    updateMock.mockReturnValue(castMutation(update));
    renderWithHost(<PantryPanel workspaceId="space-1" />, makeFakeHost());
    fireEvent.click(screen.getByRole("button", { name: "Изменить: Молоко" }));
    fireEvent.click(screen.getByRole("button", { name: "Сохранить" }));
    await waitFor(() => expect(update).toHaveBeenCalledTimes(1));
    expect((update.mock.calls[0]?.[0] as { body: unknown }).body).not.toHaveProperty("unit");

    fireEvent.click(screen.getByRole("button", { name: "Изменить: Молоко" }));
    for (const shown of [/Единица: пуч/, /Единица: г/, /Единица: кг/, /Единица: шт/]) {
      fireEvent.click(screen.getByRole("button", { name: shown }));
    }
    expect(screen.getByRole("button", { name: /Единица: пуч/ })).toBeInTheDocument();
    expect(screen.getByLabelText("Количество")).toHaveValue("2");
  });

  it("shows an offline row as entered and sends it after reconnect", async () => {
    setOnline(false);
    setOnline(false);
    const create = vi.fn().mockResolvedValue({});
    createMock.mockReturnValue(castMutation(create));
    const host = makeFakeHost();
    renderWithHost(<><PantryPanel workspaceId="space-1" /><ToastHost /></>, host);

    expect(screen.getByText(/Без сети/)).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Что дома"), { target: { value: "кефир" } });
    fireEvent.click(screen.getByRole("button", { name: "Добавить в «Дома»" }));

    expect(await screen.findByText("ожидает отправки")).toBeInTheDocument();
    const ops = await listFoodOps();
    expect(ops).toHaveLength(1);

    setOnline(true);
    window.dispatchEvent(new Event("online"));
    await waitFor(() => expect(create).toHaveBeenCalledTimes(1));
  });

  it("queues an offline mark and applies it after reconnect in order", async () => {
    setOnline(false);
    const update = vi.fn().mockResolvedValue({});
    updateMock.mockReturnValue(castMutation(update));
    const host = makeFakeHost();
    renderWithHost(<><PantryPanel workspaceId="space-1" /><ToastHost /></>, host);

    pantryMock.mockReturnValue(castQuery({ items: [item({ id: "p1", name: "Молоко", level: "have" })] }));
    // Re-render with the row while offline: the queue collects the mark.
    renderWithHost(<><PantryPanel workspaceId="space-1" /><ToastHost /></>, makeFakeHost());

    const lowButtons = screen.getAllByRole("button", { name: /Отметка: Есть/ });
    fireEvent.click(lowButtons[0] as HTMLElement);
    await waitFor(() => expect(screen.getAllByText(/Без сети: отметка уйдёт/).length).toBeGreaterThan(0));
    expect(await listFoodOps()).toHaveLength(1);

    setOnline(true);
    window.dispatchEvent(new Event("online"));
    await waitFor(() => expect(update).toHaveBeenCalled());
  });

  it("reports removing an already deleted row", async () => {
    pantryMock.mockReturnValue(castQuery({ items: [item({ id: "p1", name: "Молоко" })] }));
    const remove = vi.fn().mockRejectedValue({ code: "row_deleted", message: "row_deleted" });
    removeMock.mockReturnValue(castMutation(remove));
    const host = makeFakeHost();
    renderWithHost(<><PantryPanel workspaceId="space-1" /><ToastHost /></>, host);

    fireEvent.click(screen.getByRole("button", { name: "Изменить: Молоко" }));
    fireEvent.click(screen.getByRole("button", { name: "Убрать из «Дома»" }));
    expect(await screen.findByText("Строка удалена.")).toBeInTheDocument();
  });

  it("removes a row from the edit sheet at once and puts it back on «Вернуть»", async () => {
    pantryMock.mockReturnValue(castQuery({ items: [item({ id: "p1", name: "Молоко", unit: "g", level: "low" })] }));
    const remove = vi.fn().mockResolvedValue({});
    const create = vi.fn().mockResolvedValue({});
    const update = vi.fn().mockResolvedValue({});
    removeMock.mockReturnValue(castMutation(remove));
    createMock.mockReturnValue(castMutation(create));
    updateMock.mockReturnValue(castMutation(update));
    const host = makeFakeHost();
    renderWithHost(<><PantryPanel workspaceId="space-1" /><ToastHost /></>, host);

    fireEvent.click(screen.getByRole("button", { name: "Изменить: Молоко" }));
    fireEvent.click(screen.getByRole("button", { name: "Убрать из «Дома»" }));
    expect(host.showConfirm).not.toHaveBeenCalled();
    await waitFor(() => expect(remove).toHaveBeenCalledTimes(1));
    const call = remove.mock.calls[0]?.[0] as { params: { path: { id: string; pid: string } } };
    expect(call.params.path).toEqual({ id: "space-1", pid: "p1" });

    fireEvent.click(await screen.findByRole("button", { name: "Вернуть" }));
    await waitFor(() => expect(update).toHaveBeenCalledTimes(1));
    expect((create.mock.calls[0]?.[0] as { body: unknown }).body).toMatchObject({ name: "Молоко", qty: 500, unit: "g", level: "low", location: "fridge", ingredient_id: "ing-1" });
    expect((update.mock.calls[0]?.[0] as { body: unknown }).body).toMatchObject({ clear: ["expires_on"] });
  });

  it("renders quantities in Russian format", () => {
    pantryMock.mockReturnValue(castQuery({ items: [item({ name: "Молоко", qty: 1000, unit: "г" })] }));
    const host = makeFakeHost();
    renderWithHost(<><PantryPanel workspaceId="space-1" /><ToastHost /></>, host);
    expect(screen.getByText("1 кг")).toBeInTheDocument();
  });

  it("adds low or out products to «Купить» from the pantry actions menu", async () => {
    pantryMock.mockReturnValue(
      castQuery({
        items: [
          item({ id: "p1", name: "Молоко", level: "low", qty: 500, unit: "г" }),
          item({ id: "p2", name: "Кефир", level: "out", qty: 0, unit: "мл" }),
        ],
      }),
    );
    const add = vi.fn().mockResolvedValue({});
    addShoppingMock.mockReturnValue(castMutation(add));
    const host = makeFakeHost();
    renderWithHost(<><PantryPanel workspaceId="space-1" /><ToastHost /></>, host);

    fireEvent.click(screen.getByRole("button", { name: "Действия «Дома»" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "В «Купить»: чего мало" }));
    await waitFor(() => expect(add).toHaveBeenCalledTimes(1));
    const call = add.mock.calls[0]?.[0] as { body: { items: Array<Record<string, unknown>> } };
    expect(call.body.items).toHaveLength(1);
    expect(call.body.items[0]).toMatchObject({ name: "Молоко", qty: 500, unit: "г" });

    fireEvent.click(screen.getByRole("button", { name: "Действия «Дома»" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "В «Купить»: чего нет" }));
    await waitFor(() => expect(add).toHaveBeenCalledTimes(2));
    const outCall = add.mock.calls[1]?.[0] as { body: { items: Array<Record<string, unknown>> } };
    expect(outCall.body.items[0]).toMatchObject({ name: "Кефир" });
    expect(outCall.body.items[0]).not.toHaveProperty("qty");
  });

  it("asks per conflicting product whether to merge or add on top", async () => {
    pantryMock.mockReturnValue(castQuery({ items: [item({ id: "p1", name: "Молоко", level: "low" })] }));
    shoppingMock.mockReturnValue(
      castQuery({
        week: "2026-12-14",
        lines: [{ product_key: "ing:ing-1", manual: [], sources: [] }],
      }),
    );
    const add = vi.fn().mockResolvedValue({});
    addShoppingMock.mockReturnValue(castMutation(add));
    const host = makeFakeHost();
    renderWithHost(<><PantryPanel workspaceId="space-1" /><ToastHost /></>, host);

    fireEvent.click(screen.getByRole("button", { name: "Действия «Дома»" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "В «Купить»: чего мало" }));
    expect(await screen.findByRole("dialog", { name: "Уже в «Купить»" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Объединить" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Добавить сверху" }));
    await waitFor(() => expect(add).toHaveBeenCalledTimes(1));
  });

  it("lists several conflicting products and resolves them all at once", async () => {
    pantryMock.mockReturnValue(
      castQuery({
        items: [
          item({ id: "p1", name: "Молоко", level: "low" }),
          item({ id: "p2", name: "Хлеб", level: "low" }),
        ],
      }),
    );
    shoppingMock.mockReturnValue(
      castQuery({
        week: "2026-12-14",
        lines: [
          { product_key: "ing:ing-1", name: "Молоко", manual: [], sources: [] },
          { product_key: "name:хлеб", name: "Хлеб", manual: [], sources: [] },
        ],
      }),
    );
    const add = vi.fn().mockResolvedValue({});
    addShoppingMock.mockReturnValue(castMutation(add));
    const host = makeFakeHost();
    renderWithHost(<><PantryPanel workspaceId="space-1" /><ToastHost /></>, host);

    fireEvent.click(screen.getByRole("button", { name: "Действия «Дома»" }));
    fireEvent.click(screen.getByRole("menuitem", { name: "В «Купить»: чего мало" }));
    const dialog = await screen.findByRole("dialog", { name: "Уже в «Купить»" });
    expect(within(dialog).getByRole("button", { name: "Объединить: Молоко" })).toBeInTheDocument();
    expect(within(dialog).getByRole("button", { name: "Добавить сверху: Хлеб" })).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "Добавить всё" }));
    await waitFor(() => expect(add).toHaveBeenCalledTimes(1));
    const call = add.mock.calls[0]?.[0] as { body: { items: Array<Record<string, unknown>> } };
    expect(call.body.items.map((entry) => entry.name)).toEqual(["Молоко", "Хлеб"]);
  });

  it("leaves receipt scanning to the shell FAB: no scan button inside «Дома»", () => {
    const host = makeFakeHost();
    renderWithHost(<><PantryPanel workspaceId="space-1" /><ToastHost /></>, host);

    expect(screen.queryByRole("button", { name: /Сканировать чек/ })).not.toBeInTheDocument();
  });
});

describe("PantryPanel: Kubi", () => {
  const addRow = (create: ReturnType<typeof vi.fn>) => {
    react.mockReset();
    createMock.mockReturnValue(castMutation(create));
    renderWithHost(<PantryPanel workspaceId="space-1" />, makeFakeHost());
    fireEvent.change(screen.getByLabelText("Что дома"), { target: { value: "кефир" } });
    fireEvent.click(screen.getByRole("button", { name: "Добавить в «Дома»" }));
  };

  it("catches the drop when a product is added", async () => {
    addRow(vi.fn().mockResolvedValue({}));
    await waitFor(() => expect(react).toHaveBeenCalledWith("drop"));
  });

  it("shakes its head when adding fails", async () => {
    addRow(vi.fn().mockRejectedValue(new Error("boom")));
    await waitFor(() => expect(react).toHaveBeenCalledWith("shake"));
    expect(react).not.toHaveBeenCalledWith("drop");
  });
});
