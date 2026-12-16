import { describe, expect, it } from "vitest";

import {
  addDaysISO,
  addWeeksISO,
  browserTimeZone,
  currentMonday,
  dayHeading,
  formatNeed,
  formatNum,
  formatQtyTimes,
  isWeekendDay,
  leftoverLabel,
  mealLabel,
  MEAL_ORDER,
  mondayOfISO,
  parseYMD,
  summaryItems,
  unsafeLabel,
  weekDays,
  weekRangeLabel,
  zonedToday,
} from "./week";

describe("week dates", () => {
  it("finds the Monday of a week", () => {
    expect(mondayOfISO("2026-01-05")).toBe("2026-01-05");
    expect(mondayOfISO("2026-01-07")).toBe("2026-01-05");
    expect(mondayOfISO("2026-01-11")).toBe("2026-01-05");
    expect(mondayOfISO("2026-01-01")).toBe("2025-12-29");
  });

  it("shifts days across month borders", () => {
    expect(addDaysISO("2026-01-31", 1)).toBe("2026-02-01");
    expect(addDaysISO("2026-01-01", -1)).toBe("2025-12-31");
    expect(addWeeksISO("2026-01-05", 1)).toBe("2026-01-12");
    expect(weekDays("2026-01-05")).toHaveLength(7);
    expect(weekDays("2026-01-05")[6]).toBe("2026-01-11");
  });

  it("rejects non-days", () => {
    expect(parseYMD("nope")).toBeNull();
    expect(parseYMD("2026-13-01")).toBeNull();
    expect(parseYMD("2026-02-30")).toBeNull();
    expect(parseYMD("2026-01-05")).toEqual({ year: 2026, month: 1, day: 5 });
  });

  it("marks weekends zone-free", () => {
    expect(isWeekendDay("2026-01-10")).toBe(true);
    expect(isWeekendDay("2026-01-11")).toBe(true);
    expect(isWeekendDay("2026-01-05")).toBe(false);
  });

  it("computes today and Monday in a space time zone", () => {
    // 22:30 UTC is already the next day in Moscow and Vladivostok.
    const late = new Date("2026-12-13T22:30:00Z");
    expect(zonedToday("Europe/Moscow", late)).toBe("2026-12-14");
    expect(zonedToday("America/New_York", late)).toBe("2026-12-13");
    expect(currentMonday("Europe/Moscow", late)).toBe("2026-12-14");
    expect(currentMonday("America/New_York", late)).toBe("2026-12-07");
  });

  it("falls back to a real zone", () => {
    expect(browserTimeZone()).not.toBe("");
  });

  it("labels meals in serving order", () => {
    expect(MEAL_ORDER).toEqual(["breakfast", "lunch", "dinner", "snack"]);
    expect(mealLabel("breakfast")).toBe("Завтрак");
    expect(mealLabel("lunch")).toBe("Обед");
    expect(mealLabel("dinner")).toBe("Ужин");
    expect(mealLabel("snack")).toBe("Перекус");
  });

  it("heads days in Russian", () => {
    expect(dayHeading("2026-01-05")).toContain("Понедельник");
    expect(weekRangeLabel("2026-01-05")).toBe("5–11 янв.");
    expect(weekRangeLabel("2025-12-29")).toBe("29 дек. – 4 янв.");
  });
});

describe("week formatting", () => {
  it("formats numbers in Russian", () => {
    expect(formatNum(1049).replace(/\s/g, " ")).toBe("1 049");
    expect(formatNum(1.5)).toBe("1,5");
    expect(formatNum(3)).toBe("3");
  });

  it("formats write-off amounts", () => {
    expect(formatNeed(450, "г").replace(/\s/g, " ")).toBe("450 г");
    expect(formatNeed(1.5, "кг")).toBe("1,5 кг");
    expect(formatNeed(2, null)).toBe("2");
    expect(formatNeed(null, "г")).toBe("без количества");
    expect(formatQtyTimes(3, "pcs")).toBe("×3");
    expect(formatQtyTimes(3, null)).toBe("×3");
    expect(formatQtyTimes(450, "g")).toBe("450 г");
  });

  it("summarizes the week balance", () => {
    const items = summaryItems({ total: 21, fiber_high: 15, low_fat: 18, fish: 0, legume: 1 });
    expect(items.map((item) => `${item.label}: ${item.text}`)).toEqual([
      "Много клетчатки: 15 из 21",
      "Нежирное: 18 из 21",
      "Рыба: 0 раз",
      "Бобовые: 1 раз",
    ]);
    const plural = summaryItems({ total: 21, fiber_high: 15, low_fat: 18, fish: 2, legume: 5 });
    expect(plural[2]?.text).toBe("2 раза");
    expect(plural[3]?.text).toBe("5 раз");
  });

  it("labels unsafe dishes and leftover days", () => {
    expect(unsafeLabel(["Аня"])).toBe("Небезопасно для: Аня");
    expect(unsafeLabel(["Аня", "Максим"])).toBe("Небезопасно для: Аня, Максим");
    expect(unsafeLabel([])).toBe("Небезопасно для участника");
    expect(unsafeLabel(["  "])).toBe("Небезопасно для участника");
    expect(leftoverLabel(0)).toBe("Без запаса");
    expect(leftoverLabel(1)).toBe("Варим ещё на 1 день");
    expect(leftoverLabel(2)).toBe("Варим ещё на 2 дня");
    expect(leftoverLabel(3)).toBe("Варим ещё на 3 дня");
  });
});
