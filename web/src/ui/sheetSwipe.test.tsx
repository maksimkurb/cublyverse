import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { HostContext } from "../host/HostContext";
import { makeFakeHost } from "../test/fakeHost";
import { Sheet } from "./controls";
import { decideSwipe, shouldCloseSheet, type SheetSwipeGuard, type SwipeStart } from "./sheetSwipe";

const content: SwipeStart = { inHeader: false, contentCloses: true, atTop: true, excluded: false, selecting: false };
const header: SwipeStart = { ...content, inHeader: true, contentCloses: false };

describe("decideSwipe", () => {
  it.each([
    ["content at the top, down", content, 2, 20, "drag"],
    ["the top strip, down", header, 0, 20, "drag"],
    ["content at the top, up", content, 0, -20, "pass"],
    ["sideways", content, 20, 10, "pass"],
    ["first pixels downwards", content, 0, 3, "claim"],
    ["first pixels sideways", content, 3, 1, "wait"],
    ["scrolled down", { ...content, atTop: false }, 0, 20, "pass"],
    ["scrolled down, the top strip", { ...header, atTop: false }, 0, 20, "drag"],
    ["a form sheet", { ...content, contentCloses: false }, 0, 20, "pass"],
    ["an input or slider", { ...content, excluded: true }, 0, 20, "pass"],
    ["selected text", { ...content, selecting: true }, 0, 20, "pass"],
    ["selected text, the top strip", { ...header, selecting: true }, 0, 20, "pass"],
  ] as const)("%s", (_name, start, dx, dy, expected) => {
    expect(decideSwipe(start, dx, dy)).toBe(expected);
  });
});

describe("shouldCloseSheet", () => {
  it.each([
    ["a short slow drag", 60, 0.1, 700, false],
    ["a long drag", 200, 0, 700, true],
    ["a third of a low sheet", 100, 0, 300, true],
    ["a flick", 50, 0.9, 700, true],
    ["a twitch", 12, 0.9, 700, false],
    ["dragged back up", 300, -0.5, 700, false],
  ] as const)("%s", (_name, distance, velocity, height, expected) => {
    expect(shouldCloseSheet(distance, velocity, height)).toBe(expected);
  });
});

describe("Sheet drag", () => {
  afterEach(() => vi.useRealTimers());

  function open(children: React.ReactNode, swipeGuard?: SheetSwipeGuard) {
    vi.useFakeTimers();
    const onClose = vi.fn();
    const host = makeFakeHost();
    const view = render(
      <HostContext.Provider value={host}>
        <Sheet title="Лист" onClose={onClose} swipeGuard={swipeGuard}>
          {children}
        </Sheet>
      </HostContext.Provider>,
    );
    return { onClose, host, view };
  }

  function drag(target: Element, distance = 400) {
    const at = (clientY: number) => ({ identifier: 1, clientX: 100, clientY });
    fireEvent.touchStart(target, { touches: [at(100)], changedTouches: [at(100)] });
    fireEvent.touchMove(target, { touches: [at(100 + distance)], changedTouches: [at(100 + distance)] });
    fireEvent.touchEnd(target, { touches: [], changedTouches: [at(100 + distance)] });
    vi.advanceTimersByTime(200);
  }

  it("closes a sheet without fields by its content", () => {
    const { onClose } = open(<p>текст</p>);
    drag(screen.getByText("текст"));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("closes a form only by the title row", () => {
    const { onClose } = open(
      <>
        <p>текст</p>
        <input aria-label="поле" />
      </>,
    );
    drag(screen.getByText("текст"));
    expect(onClose).not.toHaveBeenCalled();
    drag(screen.getByText("Лист"));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("keeps the content of a chat with an unsent draft", () => {
    const { onClose } = open(
      <>
        <p>ответ</p>
        <textarea aria-label="сообщение" />
      </>,
      "draft",
    );
    fireEvent.change(screen.getByLabelText("сообщение"), { target: { value: "привет" } });
    drag(screen.getByText("ответ"));
    expect(onClose).not.toHaveBeenCalled();
    fireEvent.change(screen.getByLabelText("сообщение"), { target: { value: "" } });
    drag(screen.getByText("ответ"));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("stays while anything in it is scrolled down", () => {
    const { onClose } = open(
      <>
        <p>шапка чата</p>
        <div data-testid="scroller" />
      </>,
    );
    screen.getByTestId("scroller").scrollTop = 40;
    drag(screen.getByText("шапка чата"));
    expect(onClose).not.toHaveBeenCalled();
  });

  it("leaves sliders and sideways rows their own gesture", () => {
    const { onClose } = open(
      <>
        <div role="slider" aria-label="ползунок" aria-valuenow={1} tabIndex={0} />
        <div data-testid="row" style={{ overflowX: "auto" }}>
          <span>метка</span>
        </div>
      </>,
    );
    Object.defineProperty(screen.getByTestId("row"), "scrollWidth", { value: 600 });
    drag(screen.getByRole("slider"));
    drag(screen.getByText("метка"));
    expect(onClose).not.toHaveBeenCalled();
  });

  it("holds the host's swipe gesture and back button while open", () => {
    const release = vi.fn();
    const host = makeFakeHost({ holdVerticalSwipes: vi.fn(() => release) });
    const view = render(
      <HostContext.Provider value={host}>
        <Sheet title="Лист" onClose={() => {}}>
          <p>текст</p>
        </Sheet>
      </HostContext.Provider>,
    );
    expect(host.holdVerticalSwipes).toHaveBeenCalled();
    expect(host.backButton.show).toHaveBeenCalled();
    view.unmount();
    expect(release).toHaveBeenCalled();
    expect(host.backButton.hide).toHaveBeenCalled();
  });
});
