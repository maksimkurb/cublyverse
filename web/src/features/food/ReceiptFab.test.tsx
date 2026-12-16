import { fireEvent, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { makeFakeHost } from "../../test/fakeHost";
import { renderWithHost } from "../../test/render";
import { ReceiptFab } from "./ReceiptFab";

vi.mock("./data", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./data")>();
  return {
    ...actual,
    useParseFoodReceipt: vi.fn(() => ({ mutateAsync: vi.fn() })),
    useApplyFoodReceipt: vi.fn(() => ({ mutateAsync: vi.fn() })),
  };
});

function setOnline(value: boolean) {
  Object.defineProperty(window.navigator, "onLine", { value, configurable: true });
}

function scrollToY(y: number) {
  Object.defineProperty(window, "scrollY", { value: y, configurable: true });
  fireEvent.scroll(window);
}

beforeEach(() => {
  vi.clearAllMocks();
  setOnline(true);
  Object.defineProperty(window, "scrollY", { value: 0, configurable: true });
  Object.defineProperty(window.navigator, "mediaDevices", { value: undefined, configurable: true });
});

describe("ReceiptFab", () => {
  it("renders the compact round scan FAB in the shell wrapper", () => {
    const { container } = renderWithHost(<ReceiptFab workspaceId="space-1" />, makeFakeHost());

    const button = screen.getByRole("button", { name: "Сканировать чек" });
    expect(button).toHaveClass("food-scan-fab");
    expect(button).not.toHaveClass("food-scan-fab--hidden");
    expect(button).toHaveAttribute("title", "Сканировать чек");
    expect(container.querySelector(".food-receipt-fab")).not.toBeNull();
  });

  it("opens the lazy receipt scanner sheet on tap", async () => {
    renderWithHost(<ReceiptFab workspaceId="space-1" />, makeFakeHost());

    fireEvent.click(screen.getByRole("button", { name: "Сканировать чек" }));

    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText("Скан чека")).toBeInTheDocument();
    // The scanner UI is there, not just the empty sheet.
    expect(within(dialog).getByLabelText("Или вставьте содержимое QR")).toBeInTheDocument();
  });

  it("is disabled offline with a «нужна сеть» name", () => {
    setOnline(false);
    renderWithHost(<ReceiptFab workspaceId="space-1" />, makeFakeHost());

    const button = screen.getByRole("button", { name: "Сканировать чек (нужна сеть)" });
    expect(button).toBeDisabled();
    expect(button).toHaveAttribute("title", "Сканировать чек (нужна сеть)");
  });

  it("hides on scroll down together with the mic and returns on scroll up", () => {
    renderWithHost(<ReceiptFab workspaceId="space-1" />, makeFakeHost());
    const button = screen.getByRole("button", { name: "Сканировать чек" });

    scrollToY(300);
    expect(button).toHaveClass("food-scan-fab--hidden");
    expect(button).toHaveAttribute("tabindex", "-1");
    expect(button).toHaveAttribute("aria-hidden", "true");

    scrollToY(280);
    expect(button).not.toHaveClass("food-scan-fab--hidden");
    expect(button).not.toHaveAttribute("tabindex");
    expect(button).not.toHaveAttribute("aria-hidden");

    // Back at the very top it is visible again regardless of direction.
    scrollToY(500);
    expect(button).toHaveClass("food-scan-fab--hidden");
    scrollToY(0);
    expect(button).not.toHaveClass("food-scan-fab--hidden");
  });
});
