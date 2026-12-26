import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { attachHeroSnap, heroSnap, type HeroPosition, type HeroRest } from "./heroSnap";

const at = (scrolled: number, extra: Partial<HeroPosition> = {}): HeroPosition => ({
  scrolled,
  travel: 400,
  reach: 2000,
  fits: true,
  ...extra,
});

describe("heroSnap", () => {
  const cases: Array<[string, HeroPosition, HeroRest, HeroRest | null]> = [
    ["stays open", at(0), "open", null],
    ["stays collapsed", at(400), "collapsed", null],
    ["leaves the list below the head alone", at(430), "collapsed", null],
    ["a small move up goes back", at(40), "open", "open"],
    ["a clear move up goes on", at(100), "open", "collapsed"],
    ["a small move down goes back", at(370), "collapsed", "collapsed"],
    ["a clear move down goes on", at(300), "collapsed", "open"],
    ["a low head needs less", at(35, { travel: 120 }), "open", "collapsed"],
    ["a page too short to collapse opens", at(100, { reach: 200 }), "open", "open"],
    ["a head taller than the screen is read by scrolling", at(200, { fits: false }), "open", null],
  ];
  it.each(cases)("%s", (_name, position, from, want) => {
    expect(heroSnap(position, from)).toBe(want);
  });
});

describe("attachHeroSnap", () => {
  let scrolled = 0;
  let detach = () => {};
  const scrollTo = vi.fn();
  const touch = (type: string, fingers: number) => {
    const event = new Event(type);
    Object.defineProperty(event, "touches", { value: Array(fingers) });
    window.dispatchEvent(event);
  };
  const scroll = (to: number) => {
    scrolled = to;
    window.dispatchEvent(new Event("scroll"));
  };

  beforeEach(() => {
    vi.useFakeTimers();
    vi.stubGlobal("scrollTo", scrollTo);
    scrollTo.mockClear();
    scrolled = 0;
    detach = attachHeroSnap(() => at(scrolled), () => false);
  });
  afterEach(() => {
    detach();
    vi.useRealTimers();
    vi.unstubAllGlobals();
    document.body.innerHTML = "";
  });

  it("waits for the finger to leave, then finishes the move", () => {
    touch("touchstart", 1);
    scroll(150);
    vi.advanceTimersByTime(1000);
    expect(scrollTo).not.toHaveBeenCalled();
    touch("touchend", 0);
    vi.advanceTimersByTime(100);
    expect(scrollTo).toHaveBeenCalledWith({ top: 250, behavior: "smooth" });
  });

  it("does not finish a scroll of the keyboard or the app", () => {
    scroll(150);
    vi.advanceTimersByTime(1000);
    window.dispatchEvent(new Event("wheel"));
    window.dispatchEvent(new Event("keydown"));
    scroll(160);
    vi.advanceTimersByTime(1000);
    expect(scrollTo).not.toHaveBeenCalled();
  });

  it("leaves the page alone while a field is being filled in", () => {
    document.body.innerHTML = "<input>";
    document.querySelector("input")!.focus();
    window.dispatchEvent(new Event("wheel"));
    scroll(150);
    vi.advanceTimersByTime(1000);
    expect(scrollTo).not.toHaveBeenCalled();
  });
});
