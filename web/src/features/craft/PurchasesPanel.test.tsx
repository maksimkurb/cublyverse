import { fireEvent, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { makeFakeHost } from "../../test/fakeHost";
import { makeItem, makeWish, makeWishLink, makeWorkspace } from "../../test/fixtures";
import { renderWithHost } from "../../test/render";
import { resetToastsForTests, ToastHost } from "../../ui/toasts";
import PurchasesPanel from "./PurchasesPanel";
import {
  useAddWishLink,
  useCraftCatalog,
  useCreateWish,
  useDeleteWish,
  useMarkWishBought,
  useRemoveWishLink,
  useUpdateWish,
  useWishes,
} from "./data";

vi.mock("./data", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./data")>();
  return {
    ...actual,
    useWishes: vi.fn(),
    useCraftCatalog: vi.fn(),
    useCreateWish: vi.fn(),
    useUpdateWish: vi.fn(),
    useDeleteWish: vi.fn(),
    useAddWishLink: vi.fn(),
    useRemoveWishLink: vi.fn(),
    useMarkWishBought: vi.fn(),
  };
});

const wishesMock = vi.mocked(useWishes);
const catalogMock = vi.mocked(useCraftCatalog);
const createMock = vi.mocked(useCreateWish);
const updateMock = vi.mocked(useUpdateWish);
const deleteMock = vi.mocked(useDeleteWish);
const addLinkMock = vi.mocked(useAddWishLink);
const removeLinkMock = vi.mocked(useRemoveWishLink);
const boughtMock = vi.mocked(useMarkWishBought);

function queryResult(overrides: Record<string, unknown>) {
  return {
    data: undefined,
    isPending: false,
    isError: false,
    isSuccess: true,
    error: null,
    refetch: vi.fn(),
    ...overrides,
  } as never;
}

type MutationStub = { mutateAsync: ReturnType<typeof vi.fn> };

const react = vi.hoisted(() => vi.fn());
vi.mock("../../ui/kubi/motion", async (importOriginal) => ({
  ...(await importOriginal<typeof import("../../ui/kubi/motion")>()),
  kubiReact: react,
}));

function mutation(result: unknown = undefined): MutationStub {
  return { mutateAsync: vi.fn().mockResolvedValue(result) };
}

beforeEach(() => {
  vi.clearAllMocks();
  wishesMock.mockReturnValue(queryResult({ data: [] }));
  catalogMock.mockReturnValue(queryResult({ data: [] }));
  createMock.mockReturnValue(mutation() as never);
  updateMock.mockReturnValue(mutation() as never);
  deleteMock.mockReturnValue(mutation() as never);
  addLinkMock.mockReturnValue(mutation() as never);
  removeLinkMock.mockReturnValue(mutation() as never);
  boughtMock.mockReturnValue(mutation(makeWish({ status: "bought" })) as never);
});

describe("PurchasesPanel", () => {
  it("groups entries by status and opens shop links in a new tab", () => {
    wishesMock.mockReturnValue(
      queryResult({
        data: [
          makeWish(),
          makeWish({
            id: "22222222-2222-4222-8222-222222222222",
            title: "Лента атласная",
            catalog_item_id: "",
            item: undefined,
            qty_wanted: null,
            priority: 0,
            note: "",
            status: "ordered",
            links: [],
          }),
        ],
      }),
    );

    renderWithHost(<PurchasesPanel workspaceId={makeWorkspace().id} />);

    expect(screen.getByRole("heading", { name: /Хочу купить/ })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: /Заказано/ })).toBeInTheDocument();
    expect(screen.getByText("Лента атласная")).toBeInTheDocument();
    expect(screen.getByText("очень важно")).toBeInTheDocument();
    expect(screen.getByText(/3 шт · 1 магазин/)).toBeInTheDocument();
    // The note and the shops are in the sheet of the entry.
    expect(screen.queryByText("на подарок")).not.toBeInTheDocument();
    expect(screen.queryByRole("link")).not.toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Изменить: Жемчуг айвори 2 мм" }));
    const link = screen.getByRole("link", { name: /Магазин бусин/ });
    expect(link).toHaveAttribute("href", "https://shop.example/beads");
    expect(link).toHaveAttribute("target", "_blank");
    expect(link.getAttribute("rel")).toContain("noopener");
    expect(link.getAttribute("rel")).toContain("noreferrer");
    expect(screen.getByText("12,5 RUB")).toBeInTheDocument();
    expect(screen.getByText("в наличии")).toBeInTheDocument();
    expect(screen.getByLabelText("Заметка")).toHaveValue("на подарок");
  });

  it("removes a shop link at once and adds it back from the toast", async () => {
    resetToastsForTests();
    const remove = mutation();
    removeLinkMock.mockReturnValue(remove as never);
    const add = mutation(makeWishLink());
    addLinkMock.mockReturnValue(add as never);
    wishesMock.mockReturnValue(queryResult({ data: [makeWish()] }));
    renderWithHost(
      <>
        <PurchasesPanel workspaceId={makeWorkspace().id} />
        <ToastHost />
      </>,
    );

    fireEvent.click(screen.getByRole("button", { name: "Изменить: Жемчуг айвори 2 мм" }));
    fireEvent.click(screen.getByRole("button", { name: "Удалить ссылку: Магазин бусин" }));
    await waitFor(() => expect(screen.queryByRole("link", { name: /Магазин бусин/ })).not.toBeInTheDocument());
    expect(remove.mutateAsync).toHaveBeenCalledTimes(1);

    fireEvent.click(await screen.findByRole("button", { name: "Вернуть", hidden: true }));
    await waitFor(() => expect(add.mutateAsync).toHaveBeenCalledTimes(1));
    expect(add.mutateAsync.mock.calls[0][0].body).toEqual({
      url: "https://shop.example/beads",
      shop_name: "Магазин бусин",
      price: 12.5,
      currency: "RUB",
      in_stock: true,
    });
    expect(await screen.findByRole("link", { name: /Магазин бусин/ })).toBeInTheDocument();
  });

  it("asks before it deletes an entry", async () => {
    const remove = mutation();
    deleteMock.mockReturnValue(remove as never);
    wishesMock.mockReturnValue(queryResult({ data: [makeWish()] }));
    const host = makeFakeHost();
    renderWithHost(<PurchasesPanel workspaceId={makeWorkspace().id} />, host);

    fireEvent.click(screen.getByRole("button", { name: "Изменить: Жемчуг айвори 2 мм" }));
    fireEvent.click(screen.getByRole("button", { name: "Удалить запись" }));

    await waitFor(() => expect(remove.mutateAsync).toHaveBeenCalledTimes(1));
    expect(host.showConfirm).toHaveBeenCalledTimes(1);
  });

  it("edits the quantity, note and status of an entry", async () => {
    const update = mutation(makeWish({ status: "ordered" }));
    updateMock.mockReturnValue(update as never);
    wishesMock.mockReturnValue(queryResult({ data: [makeWish()] }));

    renderWithHost(<PurchasesPanel workspaceId={makeWorkspace().id} />);

    fireEvent.click(screen.getByRole("button", { name: "Изменить: Жемчуг айвори 2 мм" }));
    fireEvent.change(screen.getByLabelText("Сколько нужно"), { target: { value: "5" } });
    fireEvent.change(screen.getByLabelText("Статус"), { target: { value: "ordered" } });
    fireEvent.click(screen.getByRole("button", { name: "Сохранить" }));

    await waitFor(() => expect(update.mutateAsync).toHaveBeenCalledTimes(1));
    expect(update.mutateAsync.mock.calls[0][0]).toMatchObject({
      params: { path: { id: makeWorkspace().id, wish_id: makeWish().id } },
      body: { qty_wanted: 5, priority: 2, note: "на подарок", status: "ordered" },
    });
  });

  it("marks an entry bought with the chosen stock behaviour", async () => {
    const bought = mutation(makeWish({ status: "bought" }));
    boughtMock.mockReturnValue(bought as never);
    wishesMock.mockReturnValue(queryResult({ data: [makeWish()] }));

    renderWithHost(<PurchasesPanel workspaceId={makeWorkspace().id} />);

    fireEvent.click(screen.getByRole("checkbox", { name: "Куплено: Жемчуг айвори 2 мм" }));
    expect(screen.getByText(/перейдёт в статус «Куплено»/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("checkbox"));
    fireEvent.click(screen.getByRole("button", { name: "Отметить купленным" }));

    await waitFor(() => expect(bought.mutateAsync).toHaveBeenCalledTimes(1));
    expect(bought.mutateAsync.mock.calls[0][0]).toMatchObject({
      params: { path: { id: makeWorkspace().id, wish_id: makeWish().id } },
      body: { add_to_stock: false },
    });
  });

  it("adds a catalogue item with a quantity and a priority", async () => {
    const create = mutation(makeWish());
    createMock.mockReturnValue(create as never);
    catalogMock.mockReturnValue(queryResult({ data: [makeItem()] }));

    renderWithHost(<PurchasesPanel workspaceId={makeWorkspace().id} />);

    fireEvent.click(screen.getByRole("button", { name: "Добавить в закупки" }));
    fireEvent.click(await screen.findByRole("button", { name: "Выбрать: Жемчуг айвори 2 мм" }));
    fireEvent.change(screen.getByLabelText("Сколько нужно"), { target: { value: "2" } });
    fireEvent.change(screen.getByLabelText("Приоритет"), { target: { value: "1" } });
    fireEvent.click(screen.getByRole("button", { name: "Добавить" }));

    await waitFor(() => expect(create.mutateAsync).toHaveBeenCalledTimes(1));
    expect(create.mutateAsync.mock.calls[0][0]).toMatchObject({
      params: { path: { id: makeWorkspace().id } },
      body: { catalog_item_id: makeItem().id, qty_wanted: 2, priority: 1, note: "" },
    });
  });
});

describe("PurchasesPanel: Kubi", () => {
  const buy = () => {
    react.mockReset();
    wishesMock.mockReturnValue(queryResult({ data: [makeWish()] }));
    renderWithHost(<PurchasesPanel workspaceId={makeWorkspace().id} />);
    fireEvent.click(screen.getByRole("checkbox", { name: "Куплено: Жемчуг айвори 2 мм" }));
    fireEvent.click(screen.getByRole("button", { name: "Отметить купленным" }));
  };

  it("catches the drop after a purchase is marked bought", async () => {
    buy();
    await waitFor(() => expect(react).toHaveBeenCalledWith("drop"));
  });

  it("shakes its head when that fails", async () => {
    boughtMock.mockReturnValue({ mutateAsync: vi.fn().mockRejectedValue(new Error("boom")) } as never);
    buy();
    await waitFor(() => expect(react).toHaveBeenCalledWith("shake"));
    expect(react).toHaveBeenCalledTimes(1);
  });
});
