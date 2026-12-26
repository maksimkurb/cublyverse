import { describe, expect, it } from "vitest";

import { makeReminder } from "../../test/fixtures";
import { groupReminders, pickHero, shortSchedule, archiveLine, isArchived, sortArchive } from "./hero";

const NOW = new Date("2026-01-11T10:00:00Z");

function pending(at: string) {
  return {
    id: "33333333-3333-4333-8333-333333333333",
    reminder_id: "11111111-1111-4111-8111-111111111111",
    scheduled_at: at,
    first_sent_at: at,
    repeat_count: 1,
    next_repeat_at: null,
    status: "active" as const,
    completed_at: null,
  };
}

describe("pickHero", () => {
  it("is calm without reminders", () => {
    const hero = pickHero([], NOW);
    expect(hero).toMatchObject({ mood: "calm", fill: 0.25, reminderId: null, pending: false });
  });

  it("picks the oldest pending occurrence", () => {
    const hero = pickHero(
      [
        makeReminder({ id: "b", message: "Позже", active_occurrence: pending("2026-01-11T09:00:00Z") }),
        makeReminder({ id: "a", message: "Раньше", active_occurrence: pending("2026-01-11T07:30:00Z") }),
      ],
      NOW,
    );
    expect(hero.reminderId).toBe("a");
    expect(hero.title).toBe("Раньше");
    expect(hero.mood).toBe("wait");
    expect(hero.fill).toBe(0);
    expect(hero.pending).toBe(true);
  });

  it("falls back to the nearest upcoming firing", () => {
    const hero = pickHero(
      [
        makeReminder({ id: "b", message: "Дальше", next_due_at: "2026-01-20T06:30:00Z" }),
        makeReminder({ id: "a", message: "Ближе", next_due_at: "2026-01-12T06:30:00Z" }),
      ],
      NOW,
    );
    expect(hero.reminderId).toBe("a");
    expect(hero.pending).toBe(false);
    expect(hero.title).toBe("Ближе");
  });

  it("ignores disabled reminders for the nearest firing", () => {
    const hero = pickHero([makeReminder({ enabled: false })], NOW);
    expect(hero.reminderId).toBeNull();
  });
});

describe("groupReminders", () => {
  it("groups by the firing day and puts disabled last", () => {
    const groups = groupReminders(
      [
        makeReminder({ id: "a", next_due_at: "2026-01-12T06:30:00Z" }),
        makeReminder({ id: "b", next_due_at: "2026-01-24T06:30:00Z" }),
        makeReminder({ id: "c", enabled: false, next_due_at: "2026-01-12T06:30:00Z" }),
      ],
      NOW,
    );
    expect(groups.map((group) => group.items.map((item) => item.id))).toEqual([["a"], ["b"], ["c"]]);
    expect(groups[groups.length - 1].label).toBe("Выключены");
  });

  it("labels today and tomorrow in Russian", () => {
    const groups = groupReminders(
      [
        makeReminder({ id: "a", next_due_at: "2026-01-11T12:00:00Z" }),
        makeReminder({ id: "b", next_due_at: "2026-01-12T12:00:00Z" }),
      ],
      NOW,
    );
    expect(groups.map((group) => group.label)).toEqual(expect.arrayContaining(["Сегодня", "Завтра"]));
  });
});

describe("shortSchedule", () => {
  it.each([
    [{}, "пн, ср, пт"],
    [{ interval: 2 }, "пн, ср, пт, раз в 2 нед."],
    [{ schedule_kind: "once" as const, schedule_days: [] }, "один раз"],
    [{ schedule_kind: "monthly" as const, schedule_days: [20, 25] }, "20, 25 числа"],
    [
      { schedule_kind: "monthly" as const, schedule_days: [], month_week_position: -1, month_weekday: 5 },
      "последний пт месяца",
    ],
  ])("describes %o", (overrides, expected) => {
    expect(shortSchedule(makeReminder(overrides))).toBe(expected);
  });
});

describe("isArchived", () => {
  const once = { schedule_kind: "once" as const, schedule_days: [], time: "09:30", enabled: false, next_due_at: null };
  // NOW is 2026-01-11; the zone of the fixture is Europe/Moscow.
  it.each([
    ["a past one-time reminder", { ...once, start_date: "2026-01-05" }, true],
    ["a future one-time reminder that is switched off", { ...once, start_date: "2026-01-20" }, false],
    ["a finished one", { finished: true }, true],
    ["a series whose end date has passed", { enabled: false, next_due_at: null, end_kind: "until" as const, end_date: "2026-01-09" }, true],
    ["an endless series that is switched off", { enabled: false, next_due_at: null }, false],
    ["one that is about to fire", { ...once, start_date: "2026-01-05", enabled: true, next_due_at: "2026-01-05T06:30:00Z" }, false],
  ])("%s", (_name, overrides, expected) => {
    expect(isArchived(makeReminder(overrides), NOW)).toBe(expected);
  });

  it("keeps a past reminder in the list while it waits for a confirmation", () => {
    const active_occurrence = { scheduled_at: "2026-01-05T06:30:00Z" } as never;
    expect(isArchived(makeReminder({ ...once, start_date: "2026-01-05", active_occurrence }), NOW)).toBe(false);
  });

  it("uses the clock of the reminder zone", () => {
    const reminder = makeReminder({ ...once, start_date: "2026-01-11", time: "12:00" });
    expect(isArchived(reminder, new Date("2026-01-11T08:59:00Z"))).toBe(false);
    expect(isArchived(reminder, new Date("2026-01-11T09:00:00Z"))).toBe(true);
  });

  it("puts the latest first and names the day", () => {
    const a = makeReminder({ ...once, id: "a", start_date: "2025-12-01" });
    const b = makeReminder({ ...once, id: "b", start_date: "2026-01-05" });
    expect(sortArchive([a, b]).map((item) => item.id)).toEqual(["b", "a"]);
    expect(archiveLine(b)).toBe("5 января 2026 г., один раз");
  });
});
