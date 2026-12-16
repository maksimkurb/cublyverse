// Unit tests of the cook-mode pure helpers (story F8-3): timer text rules,
// end-time countdowns, annotated badges, font size and the photo worker.

import { readFileSync } from "node:fs";
import { resolve } from "node:path";

import { describe, expect, it, vi, beforeEach, afterEach } from "vitest";

import {
  clampCookFont,
  cookStepMarks,
  describeCookTimer,
  FOOD_IMAGE_API_PATH,
  foodSwUrl,
  formatCountdown,
  isFoodImageRequest,
  loadCookFont,
  parseCookTimers,
  registerFoodSW,
  remainingSeconds,
  saveCookFont,
  scaleStepRef,
  splitAnnotated,
  stepTimers,
  supportsVibration,
  supportsWakeLock,
  vibrateCookTimer,
  COOK_FONT_DEFAULT,
  COOK_FONT_MAX,
  COOK_FONT_MIN,
} from "./cook";

describe("timer text parsing (DESIGN §13)", () => {
  const cases: Array<[string, number[]]> = [
    ["варить 15 минут", [900]],
    ["тушить 10–15 минут", [900]],
    ["тушить 10-15 минут", [900]],
    ["тушить 10 — 15 минут", [900]],
    ["оставить на полчаса", [1800]],
    ["пол-часа на расстойку", [1800]],
    ["выпекать 1 час", [3600]],
    ["тушить 2 ч", [7200]],
    ["тушить 1,5 часа", [5400]],
    ["варить 5 мин", [300]],
    ["дать постоять 40 сек", []],
    ["2–3 ст. л. муки", []],
    ["нарезать 2 луковицы", []],
    ["жарить 1 час 20 минут", [3600, 1200]],
    ["Варить 15 МИНУТ", [900]],
  ];
  it.each(cases)("finds timers in %s", (text, seconds) => {
    expect(parseCookTimers(text).map((match) => match.seconds)).toEqual(seconds);
  });

  it("takes the larger end of a range", () => {
    expect(parseCookTimers("10–15 минут")[0]).toMatchObject({ seconds: 900, label: "10–15 минут" });
  });

  it("does not match people in «2 человека»", () => {
    expect(parseCookTimers("накормить 2 человека")).toEqual([]);
  });

  it("ignores teaspoons and fractions", () => {
    expect(parseCookTimers("Положить 2 ч. л. какао, 1/4 ч. л. корицы, 2 ч.л. сахара")).toEqual([]);
    expect(parseCookTimers("варить 1/4 часа")).toEqual([]);
  });

  it("reports code point spans", () => {
    const [match] = parseCookTimers("варить 15 минут 🍲");
    expect(match).toMatchObject({ start: 7, end: 15 });
  });
});

describe("step timers from markup", () => {
  it("prefers marked-up timers with labels from the annotated text", () => {
    const step = {
      text: "варить 15 минут",
      text_annotated: "варить 15 минут",
      timers: [{ seconds: 900, span: [7, 15] }],
    };
    expect(stepTimers(step)).toEqual([{ seconds: 900, label: "15 минут", start: 7, end: 15 }]);
  });

  it("falls back to the text when the step is not marked up", () => {
    const step = { text: "тушить полчаса", text_annotated: null, timers: [] };
    expect(stepTimers(step)).toEqual([
      { seconds: 1800, label: "полчаса", start: expect.any(Number), end: expect.any(Number) },
    ]);
  });

  it("drops out-of-range markup spans instead of breaking", () => {
    const step = {
      text: "варить",
      text_annotated: "варить",
      timers: [{ seconds: 60, span: [0, 99] }],
    };
    expect(stepTimers(step)).toEqual([]);
  });
});

describe("end-time countdowns", () => {
  it("derives the remainder from the clock, not from ticks", () => {
    vi.useFakeTimers();
    try {
      const start = new Date("2026-12-13T12:00:00Z").getTime();
      vi.setSystemTime(start);
      const endsAt = Date.now() + 15 * 60 * 1000;
      vi.setSystemTime(start + 61_000);
      expect(remainingSeconds(endsAt, Date.now())).toBe(839);
      vi.setSystemTime(start + 20 * 60 * 1000);
      expect(remainingSeconds(endsAt, Date.now())).toBe(0);
    } finally {
      vi.useRealTimers();
    }
  });

  it("formats MM:SS and H:MM:SS", () => {
    expect(formatCountdown(75)).toBe("01:15");
    expect(formatCountdown(5)).toBe("00:05");
    expect(formatCountdown(3725)).toBe("1:02:05");
  });

  it("describes a timer in Russian", () => {
    expect(describeCookTimer(40)).toBe("40 с");
    expect(describeCookTimer(900)).toBe("15 мин");
    expect(describeCookTimer(3900)).toBe("1 ч 5 мин");
    expect(describeCookTimer(7200)).toBe("2 ч");
  });
});

describe("annotated step badges", () => {
  const line = { qty: 200, qty_max: null, unit: "g", grams: 200, raw: "морковь 200 г", optional: false };

  it("scales a marked-up share to the chosen portions", () => {
    // Half of the line in this step, doubled portions: the full line again.
    expect(scaleStepRef(line, 0.5, 2)).toBe("200 г");
    expect(scaleStepRef(line, 1, 1.5)).toBe("300 г");
  });

  it("falls back to the raw line outside (0, 1]", () => {
    expect(scaleStepRef(line, 0, 2)).toBe("морковь 200 г");
    expect(scaleStepRef({ ...line, qty: null, qty_max: null, optional: true }, 1, 2)).toBe("по вкусу");
  });

  it("never badges a quantity-less line with the ingredient name", () => {
    expect(scaleStepRef({ ...line, qty: null, qty_max: null, raw: "Мука пшеничная", optional: false }, 1, 2)).toBe("—");
    expect(
      scaleStepRef({ ...line, qty: null, qty_max: null, raw: "Мука — примерно 2 стакана", optional: false }, 1, 2),
    ).toBe("примерно 2 стакана");
  });

  it("splits the annotated text into plain and badge pieces", () => {
    const built = cookStepMarks(
      {
        text_annotated: "Натрите: свёкла 300 г, варите 15 минут",
        refs: [{ ingredient_pos: 0, share: 1, span: [9, 20] }],
        timers: [{ seconds: 900, span: [28, 36] }],
      },
      new Map([[0, line]]),
      1,
    );
    expect(built.annotated).toBe(true);
    const segments = splitAnnotated(built.text, built.marks);
    const badges = segments.filter((part) => part.badge !== null);
    expect(badges).toHaveLength(1);
    expect(badges[0]?.badge).toBe("200 г");
    expect(segments.filter((part) => part.timer)).toHaveLength(1);
    // The text survives untouched: badges only add, never replace.
    expect(segments.map((part) => part.text).join("")).toBe(built.text);
  });

  it("drops overlapping and out-of-range marks", () => {
    const segments = splitAnnotated("варить", [
      { start: 0, end: 6, badge: "x", timer: false },
      { start: 0, end: 99, badge: "y", timer: false },
    ]);
    expect(segments.map((part) => part.text).join("")).toBe("варить");
  });
});

describe("cook font size", () => {
  // This jsdom build exposes no `localStorage`; stub it to test the real
  // persistence logic (the helpers degrade to the default without it).
  const store = new Map<string, string>();
  beforeEach(() => {
    store.clear();
    vi.stubGlobal("localStorage", {
      getItem: (key: string) => store.get(key) ?? null,
      setItem: (key: string, value: string) => {
        store.set(key, value);
      },
      removeItem: (key: string) => {
        store.delete(key);
      },
    });
  });
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("clamps to 16–32 px in 2 px steps and remembers the choice", () => {
    expect(clampCookFont(15)).toBe(COOK_FONT_MIN);
    expect(clampCookFont(33)).toBe(COOK_FONT_MAX);
    expect(clampCookFont(17)).toBe(18);
    expect(clampCookFont(Number.NaN)).toBe(COOK_FONT_DEFAULT);
    saveCookFont(24);
    expect(loadCookFont()).toBe(24);
    expect(localStorage.getItem("food.cook.fontSize")).toBe("24");
    saveCookFont(100);
    expect(loadCookFont()).toBe(32);
    localStorage.removeItem("food.cook.fontSize");
    expect(loadCookFont()).toBe(COOK_FONT_DEFAULT);
  });
});

describe("platform fallbacks", () => {
  it("detects missing wake lock, vibration and workers", () => {
    expect(supportsWakeLock()).toBe(false);
    expect(supportsVibration()).toBe(false);
    expect(vibrateCookTimer()).toBe(false);
  });

  it("matches only image proxy requests for the offline photo cache", () => {
    expect(FOOD_IMAGE_API_PATH).toBe("/api/v1/images");
    expect(isFoodImageRequest("https://example.com/api/v1/images?u=abc&s=def")).toBe(true);
    expect(isFoodImageRequest("https://example.com/api/v1/food/recipes")).toBe(false);
    expect(isFoodImageRequest("https://example.com/api/v1/images/extra")).toBe(false);
  });

  it("resolves the worker file under the app base and fails soft", async () => {
    expect(foodSwUrl().endsWith("/food-sw.js")).toBe(true);
    await expect(registerFoodSW()).resolves.toBe(false);
  });
});

describe("photo cache of the shared service worker", () => {
  // Vitest runs with the `web/` root as the working directory. The worker is
  // shared with the PWA app shell (`src/pwa.test.ts`); these assertions cover
  // the cook photo contract only.
  const source = readFileSync(resolve(process.cwd(), "public/food-sw.js"), "utf8");

  it("has no bundler imports", () => {
    expect(source).not.toMatch(/^\s*(import|export)\s/m);
    expect(source).not.toContain("import.meta");
  });

  it("caches the image proxy path first and serves it offline", () => {
    expect(source).toContain("/api/v1/images");
    expect(source).toContain("caches.open");
    expect(source).toContain("cache.match");
    expect(source).toContain("skipWaiting");
    expect(source).toContain("clients.claim");
    // Only GET requests are handled at all.
    expect(source).toContain('request.method !== "GET"');
    // A failed fetch still serves the saved photo when there is one.
    expect(source).toMatch(/catch[\s\S]*cache\.match/);
  });
});
