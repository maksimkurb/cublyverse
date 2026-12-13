import { describe, expect, it } from "vitest";

import {
  AISLE_OPTIONS,
  ALLERGEN_CODES,
  CUISINE_OPTIONS,
  EQUIPMENT_OPTIONS,
  WEEKDAY_OPTIONS,
  aisleLabel,
  formatWeeklyAt,
  isValidTime,
  moveAisle,
  needsOnboarding,
  needsPersonalOnboarding,
  needsSharedOnboarding,
  parseWeeklyAt,
  toggleCode,
  weekdayLabel,
  weekdayShortLabel,
  weeklyAtLabel,
} from "./prefs";

describe("food prefs helpers", () => {
  it("holds the reference lists without the neutral cuisine", () => {
    expect(EQUIPMENT_OPTIONS).toHaveLength(15);
    expect(ALLERGEN_CODES).toHaveLength(14);
    expect(CUISINE_OPTIONS).not.toContain("other");
    expect(AISLE_OPTIONS).toContain("produce");
    expect(WEEKDAY_OPTIONS.map((day) => day.value)).toEqual(["mon", "tue", "wed", "thu", "fri", "sat", "sun"]);
  });

  it("names aisles and weekdays in Russian", () => {
    expect(aisleLabel("produce")).toBe("Овощи и фрукты");
    expect(aisleLabel("unknown-code")).toBe("unknown-code");
    expect(weekdayLabel("sun")).toBe("Воскресенье");
    expect(weekdayShortLabel("wed")).toBe("ср");
    expect(weeklyAtLabel("sun 18:00")).toBe("вс 18:00");
    expect(weeklyAtLabel("garbage")).toBe("garbage");
  });

  it("parses and builds the weekly schedule", () => {
    expect(parseWeeklyAt("sun 18:00")).toEqual({ weekday: "sun", time: "18:00" });
    expect(parseWeeklyAt("funday 18:00")).toBeNull();
    expect(parseWeeklyAt("sun 25:00")).toBeNull();
    expect(parseWeeklyAt("sun 1800")).toBeNull();
    expect(formatWeeklyAt("wed", "19:30")).toBe("wed 19:30");
    expect(isValidTime("08:00")).toBe(true);
    expect(isValidTime("8:00")).toBe(false);
    expect(isValidTime("24:00")).toBe(false);
    expect(isValidTime("23:60")).toBe(false);
  });

  it("detects which half of the questionnaire still waits", () => {
    expect(needsSharedOnboarding({ onboarded_at: null } as never)).toBe(true);
    expect(needsSharedOnboarding({ onboarded_at: "2026-01-01T00:00:00Z" } as never)).toBe(false);
    expect(needsSharedOnboarding(null)).toBe(false);
    expect(needsSharedOnboarding(undefined)).toBe(false);
    expect(needsPersonalOnboarding({ onboarded_at: null } as never)).toBe(true);
    expect(needsPersonalOnboarding({ onboarded_at: "2026-01-01T00:00:00Z" } as never)).toBe(false);
    expect(needsPersonalOnboarding(null)).toBe(false);
    expect(
      needsOnboarding({ onboarded_at: "2026-01-01T00:00:00Z" } as never, { onboarded_at: null } as never),
    ).toBe(true);
    expect(
      needsOnboarding({ onboarded_at: "2026-01-01T00:00:00Z" } as never, { onboarded_at: "2026-01-01T00:00:00Z" } as never),
    ).toBe(false);
  });

  it("toggles codes and moves aisles", () => {
    expect(toggleCode(["stove"], "oven")).toEqual(["stove", "oven"]);
    expect(toggleCode(["stove", "oven"], "stove")).toEqual(["oven"]);
    expect(moveAisle(["bread", "dairy", "other"], "dairy", -1)).toEqual(["dairy", "bread", "other"]);
    expect(moveAisle(["bread", "dairy", "other"], "bread", -1)).toEqual(["bread", "dairy", "other"]);
    expect(moveAisle(["bread", "dairy", "other"], "other", 1)).toEqual(["bread", "dairy", "other"]);
    expect(moveAisle(["bread", "dairy", "other"], "missing", 1)).toEqual(["bread", "dairy", "other"]);
  });
});
