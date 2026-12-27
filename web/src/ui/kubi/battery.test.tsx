import { act, fireEvent, render } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { Kubi } from "./Kubi";
import { AWAKE_MS, kubiReact } from "./motion";
import { paintKubi } from "./painter";

vi.mock("./painter", async (original) => ({ ...(await original<typeof import("./painter")>()), canDraw: () => true, paintKubi: vi.fn() }));

const painted = vi.mocked(paintKubi);
const pass = (ms: number) => act(() => vi.advanceTimersByTime(ms));

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "requestAnimationFrame", "cancelAnimationFrame", "performance", "Date"] });
  vi.spyOn(HTMLCanvasElement.prototype, "getContext").mockImplementation(function (this: HTMLCanvasElement) {
    return { canvas: this } as never;
  });
  painted.mockClear();
});

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("Kubi at rest", () => {
  it("draws once and asks for no frames until it moves", () => {
    const frames = vi.spyOn(window, "requestAnimationFrame");
    render(<Kubi mood="calm" fill={0.5} />);
    pass(2000);
    expect(painted).toHaveBeenCalledTimes(1);
    expect(frames).not.toHaveBeenCalled();
  });

  it("draws a blink twice: shut and open", () => {
    render(<Kubi mood="calm" fill={0.5} />);
    pass(5500);
    expect(painted).toHaveBeenCalledTimes(3);
  });

  it("dozes off without touches, keeps no timers and wakes up on one", () => {
    render(<Kubi mood="calm" fill={0.5} />);
    pass(AWAKE_MS + 10_000);
    expect(painted.mock.lastCall?.[1].frame.eyes).toBe("shut");
    expect(vi.getTimerCount()).toBe(0);
    fireEvent.pointerDown(document.body);
    expect(painted.mock.lastCall?.[1].frame.eyes).toBeUndefined();
    expect(vi.getTimerCount()).toBe(1);
  });

  it("stops asking for frames when a reaction is over", () => {
    render(<Kubi mood="calm" fill={0.5} />);
    act(() => kubiReact("jump"));
    pass(950);
    expect(painted.mock.calls.length).toBeGreaterThan(20);
    const frames = vi.spyOn(window, "requestAnimationFrame");
    pass(1500);
    expect(frames).not.toHaveBeenCalled();
  });

  it("goes on from where it was after a stall instead of jumping over it", () => {
    render(<Kubi mood="calm" fill={0.5} />);
    const frames: FrameRequestCallback[] = [];
    vi.spyOn(window, "requestAnimationFrame").mockImplementation((callback) => frames.push(callback));
    act(() => kubiReact("spin"));
    const next = (now: number) => act(() => frames.pop()?.(now));
    const yaw = () => painted.mock.lastCall?.[1].pose.yaw ?? 0;
    // The first frame comes late: the movement starts with it.
    next(900);
    expect(yaw()).toBe(0);
    next(916);
    const before = yaw();
    next(1700);
    expect(yaw()).toBeGreaterThan(before);
    expect(yaw()).toBeLessThan(10);
  });

  it("does nothing in a hidden page and with reduced motion", () => {
    const hidden = vi.spyOn(document, "hidden", "get").mockReturnValue(true);
    const { unmount } = render(<Kubi mood="cook" fill={0.5} steam tumbling />);
    pass(20_000);
    expect(painted).toHaveBeenCalledTimes(1);
    unmount();
    hidden.mockReturnValue(false);
    vi.stubGlobal("matchMedia", (query: string) => ({ matches: query.includes("reduce"), addEventListener() {}, removeEventListener() {} }));
    render(<Kubi mood="cook" fill={0.5} steam tumbling />);
    pass(20_000);
    expect(painted).toHaveBeenCalledTimes(2);
    expect(vi.getTimerCount()).toBe(0);
  });

  it("raises the level one layer at a time and jumps to it with nobody looking", () => {
    const { rerender } = render(<Kubi mood="calm" fill={0} />);
    rerender(<Kubi mood="calm" fill={0.5} />);
    const layers = () => painted.mock.lastCall?.[1].look.layers;
    expect(layers()).toBe(0);
    pass(200);
    expect(layers()).toBeGreaterThan(0);
    expect(layers()).toBeLessThan(6);
    pass(400);
    expect(layers()).toBe(6);
  });

  it("leaves pictures among others alone", () => {
    render(<Kubi mood="calm" fill={1} still />);
    act(() => kubiReact("jump"));
    pass(20_000);
    expect(painted).toHaveBeenCalledTimes(1);
  });

  describe("a change of the section", () => {
    const wash = () => painted.mock.lastCall?.[1].look.wash;

    it("repaints Kubi of the next screen from the old colour to the new one", () => {
      const first = render(<Kubi mood="calm" fill={0.5} app="reminders" />);
      first.unmount();
      render(<Kubi mood="calm" fill={0.5} app="craft" />);
      expect(painted.mock.lastCall?.[1].look.app).toBe("craft");
      expect(wash()?.app).toBe("reminders");
      const from = wash()?.rows ?? 0;
      pass(300);
      expect(wash()?.rows).toBeGreaterThan(from);
      pass(900);
      expect(wash()).toBeUndefined();
      expect(painted.mock.lastCall?.[1].look.app).toBe("craft");
    });

    it("takes the new colour at once with reduced motion", () => {
      const first = render(<Kubi mood="calm" fill={0.5} app="reminders" />);
      first.unmount();
      vi.stubGlobal("matchMedia", (query: string) => ({ matches: query.includes("reduce"), addEventListener() {}, removeEventListener() {} }));
      render(<Kubi mood="calm" fill={0.5} app="craft" />);
      expect(wash()).toBeUndefined();
    });

    it("does not take the colour of the start screen", () => {
      const before = render(<Kubi mood="calm" fill={0.5} app="craft" />);
      before.unmount();
      const start = render(<Kubi mood="calm" fill={0.5} size={168} />);
      start.unmount();
      render(<Kubi mood="calm" fill={0.5} app="craft" />);
      expect(wash()).toBeUndefined();
    });

    it("does not repaint pictures among others", () => {
      const first = render(<Kubi mood="calm" fill={0.5} app="reminders" />);
      first.unmount();
      render(<Kubi mood="calm" fill={0.5} app="craft" still />);
      expect(wash()).toBeUndefined();
    });
  });
});
