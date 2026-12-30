import { act, fireEvent, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { makeFakeHost } from "../../test/fakeHost";
import { renderWithHost } from "../../test/render";
import { ToastHost, resetToastsForTests } from "../../ui/toasts";
import { useApplyFoodReceipt, useParseFoodReceipt } from "./data";
import { ReceiptScanner } from "./ReceiptScanner";

vi.mock("./data", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./data")>();
  return {
    ...actual,
    useParseFoodReceipt: vi.fn(() => ({ mutateAsync: vi.fn() })),
    useApplyFoodReceipt: vi.fn(() => ({ mutateAsync: vi.fn() })),
  };
});

const parseMock = vi.mocked(useParseFoodReceipt);
const applyMock = vi.mocked(useApplyFoodReceipt);

beforeEach(() => {
  vi.clearAllMocks();
  resetToastsForTests();
  Object.defineProperty(window.navigator, "mediaDevices", { value: undefined, configurable: true });
});

describe("ReceiptScanner", () => {
  it("parses a pasted QR payload, reviews basic products and adds them to «Дома»", async () => {
    const parse = vi.fn().mockResolvedValue({
      merchant: "MAGNUM",
      date: "2026-12-15T10:00:00",
      total: 1230,
      skipped: 2,
      items: [
        { ingredient_id: "ing-potato", name: "Картофель", raw_name: "Картофель молодой 1 кг", qty: 1, unit: "kg" },
      ],
    });
    const apply = vi.fn().mockResolvedValue({ saved: 1 });
    parseMock.mockReturnValue({ mutateAsync: parse } as unknown as ReturnType<typeof useParseFoodReceipt>);
    applyMock.mockReturnValue({ mutateAsync: apply } as unknown as ReturnType<typeof useApplyFoodReceipt>);
    const host = makeFakeHost();
    const onClose = vi.fn();
    renderWithHost(
      <>
        <ReceiptScanner workspaceId="space-1" onClose={onClose} />
        <ToastHost />
      </>,
      host,
    );

    expect(screen.getByText(/Камера недоступна/)).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Или вставьте содержимое QR"), {
      target: { value: "https://consumer.oofd.kz/ticket?i=1&f=2" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Разобрать" }));

    await waitFor(() => expect(parse).toHaveBeenCalledTimes(1));
    expect(parse.mock.calls[0]?.[0]).toEqual({
      params: { path: { id: "space-1" } },
      body: { qr: "https://consumer.oofd.kz/ticket?i=1&f=2" },
    });
    expect(await screen.findByText("Картофель")).toBeInTheDocument();
    expect(screen.getByText(/в чеке: Картофель молодой 1 кг/)).toBeInTheDocument();
    expect(screen.getByText(/Пропущено позиций: 2/)).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("Количество: Картофель"), { target: { value: "2" } });
    fireEvent.click(screen.getByRole("button", { name: /Добавить в «Дома» \(1\)/ }));

    await waitFor(() => expect(apply).toHaveBeenCalledTimes(1));
    expect(apply.mock.calls[0]?.[0]).toEqual({
      params: { path: { id: "space-1" } },
      body: { items: [{ ingredient_id: "ing-potato", qty: 2, unit: "kg" }] },
    });
    expect(await screen.findByText("Добавлено в «Дома»: 1.")).toBeInTheDocument();
    expect(onClose).toHaveBeenCalled();
  });

  it("reports when no basic cooking products were found", async () => {
    const parse = vi.fn().mockResolvedValue({ merchant: "", date: "", total: null, skipped: 4, items: [] });
    parseMock.mockReturnValue({ mutateAsync: parse } as unknown as ReturnType<typeof useParseFoodReceipt>);
    const host = makeFakeHost();
    renderWithHost(<ReceiptScanner workspaceId="space-1" onClose={vi.fn()} />, host);

    fireEvent.change(screen.getByLabelText("Или вставьте содержимое QR"), { target: { value: "t=1&fn=2&i=3&fp=4" } });
    fireEvent.click(screen.getByRole("button", { name: "Разобрать" }));

    expect(await screen.findByText("Базовых продуктов не нашлось")).toBeInTheDocument();
    expect(screen.getByText(/Пропущено позиций: 4/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Сканировать другой" })).toBeInTheDocument();
  });

  it("shows the parsing status while the receipt is in flight", async () => {
    let resolveParse: (value: unknown) => void = () => {};
    const parse = vi.fn(
      () =>
        new Promise((resolve) => {
          resolveParse = resolve;
        }),
    );
    parseMock.mockReturnValue({ mutateAsync: parse } as unknown as ReturnType<typeof useParseFoodReceipt>);
    const host = makeFakeHost();
    renderWithHost(<ReceiptScanner workspaceId="space-1" onClose={vi.fn()} />, host);

    fireEvent.change(screen.getByLabelText("Или вставьте содержимое QR"), { target: { value: "t=1&fn=2&i=3&fp=4" } });
    fireEvent.click(screen.getByRole("button", { name: "Разобрать" }));

    expect(await screen.findByRole("status")).toHaveTextContent("Читаю чек и проверяю продукты…");
    await act(async () => {
      resolveParse({ merchant: "", date: "", total: null, skipped: 0, items: [] });
    });
    expect(await screen.findByText("Базовых продуктов не нашлось")).toBeInTheDocument();
  });
});
