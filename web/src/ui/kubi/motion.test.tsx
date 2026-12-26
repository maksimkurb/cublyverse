import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { Kubi } from "./Kubi";
import { KUBI_REACTIONS, kubiReact } from "./motion";

const svg = (name: string) => screen.getByRole("img", { name });
const playing = (name: string) => svg(name).getAttribute("data-r");

function reducedMotion() {
  vi.stubGlobal("matchMedia", (query: string) => ({ matches: query.includes("reduce"), addEventListener() {}, removeEventListener() {} }));
}

function placeAt(element: Element, left: number, top: number) {
  element.getBoundingClientRect = () => ({ left, top, right: left + 100, bottom: top + 100, width: 100, height: 100 }) as DOMRect;
}

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
});

describe("Kubi reactions", () => {
  it("plays on the newest Kubi only and ends by itself", () => {
    render(
      <>
        <Kubi mood="calm" fill={0.5} label="первый" />
        <Kubi mood="calm" fill={0.5} label="второй" />
      </>,
    );
    kubiReact("jump");
    expect(playing("первый")).toBeNull();
    expect(playing("второй")).toBe("jump");
    act(() => vi.advanceTimersByTime(KUBI_REACTIONS.jump));
    expect(playing("второй")).toBeNull();
  });

  it("prefers the Kubi inside the dialog on top", () => {
    render(
      <>
        <div role="dialog">
          <Kubi mood="calm" fill={0.5} label="в шторке" />
        </div>
        <Kubi mood="calm" fill={0.5} label="под шторкой" />
      </>,
    );
    kubiReact("shake");
    expect(playing("в шторке")).toBe("shake");
    expect(playing("под шторкой")).toBeNull();
  });

  it("hands a running reaction over when its Kubi closes", () => {
    const { rerender } = render(
      <>
        <Kubi mood="calm" fill={0.5} label="экран" />
        <Kubi mood="calm" fill={0.5} label="форма" />
      </>,
    );
    kubiReact("nod");
    rerender(<Kubi mood="calm" fill={0.5} label="экран" />);
    expect(playing("экран")).toBe("nod");
  });

  it("leaves no timers or listeners after unmount", () => {
    const remove = vi.spyOn(document, "removeEventListener");
    const { unmount } = render(<Kubi mood="calm" fill={0.5} label="куби" />);
    kubiReact("celebrate");
    unmount();
    expect(vi.getTimerCount()).toBe(0);
    expect(remove.mock.calls.map(([type]) => type)).toEqual(expect.arrayContaining(["click", "visibilitychange"]));
    remove.mockRestore();
  });

  it("does not move with reduced motion", () => {
    reducedMotion();
    render(<Kubi mood="calm" fill={0.5} label="куби" />);
    placeAt(svg("куби"), 0, 0);
    kubiReact("jump");
    fireEvent.click(document.body, { clientX: 50, clientY: 50 });
    expect(playing("куби")).toBeNull();
  });

  it("pauses its loops in a hidden page", () => {
    const hidden = vi.spyOn(document, "hidden", "get").mockReturnValue(true);
    render(<Kubi mood="calm" fill={0.5} label="куби" />);
    fireEvent(document, new Event("visibilitychange"));
    expect(svg("куби").hasAttribute("data-paused")).toBe(true);
    kubiReact("jump");
    expect(playing("куби")).toBeNull();
    hidden.mockReturnValue(false);
    fireEvent(document, new Event("visibilitychange"));
    expect(svg("куби").hasAttribute("data-paused")).toBe(false);
    hidden.mockRestore();
  });

  it("answers a tap on it and gets dizzy after many quick ones", () => {
    render(
      <>
        <Kubi mood="calm" fill={0.5} label="куби" />
        <button type="button">Кнопка</button>
      </>,
    );
    placeAt(svg("куби"), 0, 0);
    const tap = (target: Element, x = 50) => fireEvent.click(target, { clientX: x, clientY: 50 });

    tap(screen.getByRole("button"));
    tap(document.body, 500);
    expect(playing("куби")).toBeNull();

    tap(document.body);
    expect(["giggle", "spin", "boing"]).toContain(playing("куби"));
    for (let i = 0; i < 4; i += 1) {
      tap(document.body);
    }
    expect(playing("куби")).toBe("dizzy");
    tap(document.body);
    expect(playing("куби")).toBe("dizzy");
    // Still not a focus stop.
    expect(svg("куби").getAttribute("tabindex")).toBeNull();
  });

  it("sloshes only when the level changes and rolls while asked to", () => {
    const { rerender } = render(<Kubi mood="calm" fill={0.2} label="куби" />);
    expect(svg("куби").hasAttribute("data-slosh")).toBe(false);
    rerender(<Kubi mood="calm" fill={0.8} label="куби" tumbling />);
    expect(svg("куби").hasAttribute("data-slosh")).toBe(true);
    expect(svg("куби").hasAttribute("data-tumble")).toBe(true);
    act(() => vi.advanceTimersByTime(2000));
    expect(svg("куби").hasAttribute("data-slosh")).toBe(false);
  });
});
