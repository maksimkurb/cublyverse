import { describe, expect, it } from "vitest";

import { browserTimezone, convertClock, reminderLocalTime } from "./zone";

describe("browserTimezone", () => {
  it("returns the zone of the browser", () => {
    // vite.config.ts pins the test clock.
    expect(browserTimezone()).toBe("Europe/Moscow");
  });
});

describe("convertClock", () => {
  const winter = new Date("2026-12-08T12:00:00Z");
  const summer = new Date("2027-07-01T12:00:00Z");

  it("keeps the time in the same zone", () => {
    expect(convertClock("09:30", "Europe/Moscow", "Europe/Moscow", winter)).toBe("09:30");
  });

  it("moves the wall clock between zones", () => {
    expect(convertClock("09:00", "UTC", "Europe/Saratov", winter)).toBe("13:00");
    expect(convertClock("09:00", "Europe/Saratov", "Asia/Almaty", winter)).toBe("10:00");
  });

  it("wraps around midnight", () => {
    expect(convertClock("01:00", "Europe/Moscow", "UTC", winter)).toBe("22:00");
    expect(convertClock("23:30", "UTC", "Asia/Kolkata", winter)).toBe("05:00");
  });

  it("follows daylight saving time at the given instant", () => {
    expect(convertClock("09:00", "Europe/Berlin", "UTC", winter)).toBe("08:00");
    expect(convertClock("09:00", "Europe/Berlin", "UTC", summer)).toBe("07:00");
  });

  it("leaves bad input as it is", () => {
    expect(convertClock("9:00", "UTC", "Europe/Moscow", winter)).toBe("9:00");
    expect(convertClock("09:00", "Mars/Olympus", "Europe/Moscow", winter)).toBe("09:00");
  });
});

describe("reminderLocalTime", () => {
  it("converts at the next firing", () => {
    const reminder = { time: "09:00", timezone: "Europe/Berlin", next_due_at: "2027-07-01T07:00:00Z" };
    expect(reminderLocalTime(reminder, "UTC")).toBe("07:00");
  });

  it("uses the browser zone by default", () => {
    const reminder = { time: "09:00", timezone: "UTC", next_due_at: null };
    expect(reminderLocalTime(reminder)).toBe("12:00");
  });
});
