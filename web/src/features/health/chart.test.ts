import { describe, expect, it } from "vitest";

import type { HealthPoint } from "../../api/client";
import { bucketOf, chunksOf, clampView, DAY, isPeriod, limitsOf, MIN_SPAN, monthRows, nearestPoint, panView, scaleOf, ticksOf, zoneAt, zoomView } from "./chart";

const now = new Date("2026-12-27T14:00:00+03:00");
const limits = limitsOf("2024-01-10T09:00:00+03:00", now);
const last = (days: number) => clampView({ start: limits.max - days * DAY, end: limits.max }, limits);

function point(at: string, values: Record<string, [avg: number, count: number]>, above = 0): HealthPoint {
  const stats = Object.fromEntries(Object.entries(values).map(([key, [avg, count]]) => [key, { avg, min: avg, max: avg, count, above: 0 }]));
  return { at, above, count: Math.max(...Object.values(values).map(([, count]) => count)), values: stats };
}

describe("the visible period", () => {
  it("does not leave the diary", () => {
    expect(new Date(limits.max).toISOString()).toBe("2026-12-27T21:00:00.000Z");
    expect(panView(last(30), 10 * DAY, limits)).toEqual(last(30));
    expect(panView(last(30), -5000 * DAY, limits).start).toBe(limits.min);
    expect(clampView({ start: 0, end: limits.max * 2 }, limits)).toEqual({ start: limits.min, end: limits.max });
  });

  it("shows a week of a diary with one reading", () => {
    const young = limitsOf(now.toISOString(), now);
    expect(young.max - young.min).toBe(7 * DAY);
    expect(limitsOf(undefined, now)).toEqual(young);
  });

  it("zooms around the fingers", () => {
    const view = panView(last(30), -200 * DAY, limits);
    const zoomed = zoomView(view, 0.5, 0.25, limits);
    expect(zoomed.end - zoomed.start).toBe(15 * DAY);
    expect(zoomed.start + (zoomed.end - zoomed.start) * 0.25).toBeCloseTo(view.start + 30 * DAY * 0.25);
    const closest = zoomView(view, 0.001, 0.5, limits);
    expect(closest.end - closest.start).toBe(MIN_SPAN);
  });

  it("presses one period button", () => {
    expect(isPeriod(last(30), 30, limits)).toBe(true);
    expect(isPeriod(last(30), 91, limits)).toBe(false);
    expect(isPeriod(last(5000), Infinity, limits)).toBe(true);
    const young = limitsOf(now.toISOString(), now);
    const whole = clampView({ start: 0, end: young.max }, young);
    expect([7, 30, Infinity].map((days) => isPeriod(whole, days, young))).toEqual([false, false, true]);
  });
});

describe("loading", () => {
  it("groups readings by the zoom", () => {
    expect([7, 31, 91, 365, 1000].map((days) => bucketOf(last(days)))).toEqual(["raw", "raw", "day", "week", "month"]);
  });

  it("opens a month with at most three requests", () => {
    const chunks = chunksOf(last(30), limits);
    expect(chunks).toHaveLength(3);
    expect(chunks.map((chunk) => new Date(chunk.from ?? 0).toLocaleDateString("ru-RU"))).toEqual(["01.10.2026", "01.11.2026", "01.12.2026"]);
  });

  it("asks for the same pieces while the view stays in them", () => {
    const view = panView(last(30), -100 * DAY, limits);
    expect(chunksOf(view, limits)).toEqual(chunksOf(panView(view, -DAY, limits), limits));
  });

  it("never cuts a week", () => {
    for (const chunk of chunksOf(last(365), limits)) {
      expect(new Date(chunk.from ?? 0).getDay()).toBe(1);
      expect(new Date(chunk.to ?? 0).getDay()).toBe(1);
    }
    const chunks = chunksOf(last(365), limits);
    expect(chunks[1].from).toBe(chunks[0].to);
    expect(chunks[chunks.length - 1].to).toBeGreaterThanOrEqual(limits.max);
    expect(chunksOf(last(5000), limits)).toEqual([{}]);
  });
});

describe("the value axis", () => {
  it("is constant and grows only for a value that does not fit", () => {
    expect(scaleOf("pressure", [point("2026-12-01", { systolic: [140, 9] })])).toEqual({ min: 60, max: 160, step: 20 });
    expect(scaleOf("pressure", [point("2026-12-01", { systolic: [205, 9] })])).toEqual({ min: 60, max: 220, step: 40 });
    expect(scaleOf("pressure", [point("2026-12-01", { systolic: [140, 9], pulse: [45, 9] })])).toEqual({ min: 60, max: 160, step: 20 });
    expect(scaleOf("glucose", [])).toEqual({ min: 3, max: 11, step: 2 });
    const weight = scaleOf("weight", [point("2026-12-01", { weight: [78.4, 1] })]);
    expect(weight.min).toBeLessThan(78.4);
    expect(weight.max).toBeGreaterThan(78.4);
    expect(ticksOf({ min: 3, max: 11, step: 2 })).toEqual([3, 5, 7, 9, 11]);
  });
});

it("finds the reading under the finger", () => {
  const points = [point("2026-12-01T08:00:00+03:00", { pulse: [70, 1] }), point("2026-12-03T08:00:00+03:00", { pulse: [80, 1] })];
  const at = new Date("2026-12-02T22:00:00+03:00").getTime();
  expect(nearestPoint(points, "raw", at, DAY, now.getTime())).toBe(points[1]);
  expect(nearestPoint(points, "raw", at, DAY / 4, now.getTime())).toBeNull();
});

describe("months", () => {
  it("compares with the month before that has readings", () => {
    const rows = monthRows(
      "pressure",
      [
        point("2026-08-01T00:00:00+03:00", { systolic: [140, 9], diastolic: [90, 9] }, 4),
        point("2026-10-01T00:00:00+03:00", { systolic: [137.4, 8], diastolic: [90.2, 8] }, 2),
        point("2026-11-01T00:00:00+03:00", { systolic: [150, 4], diastolic: [95, 4] }),
        point("2026-12-01T00:00:00+03:00", { systolic: [134, 6], diastolic: [84, 6] }),
      ],
      now,
    );
    expect(rows.map((row) => row.current)).toEqual([true, false, false, false]);
    // Four readings are no trend, neither for the month nor against it.
    expect(rows[0].changes).toEqual([undefined, undefined]);
    expect(rows[1]).toMatchObject({ few: true, changes: [undefined, undefined], adjacent: true });
    expect(rows[2]).toMatchObject({ averages: [137, 90], changes: [-3, 0], adjacent: false, above: 2 });
    expect(rows[3].previous).toBeUndefined();
  });

  it("counts the moments of the blood sugar apart", () => {
    const rows = monthRows(
      "glucose",
      [
        point("2026-11-01T00:00:00+03:00", { fasting: [6.04, 9], after_meal: [7.1, 2] }),
        point("2026-12-01T00:00:00+03:00", { fasting: [5.8, 9], after_meal: [7.4, 9] }),
      ],
      now,
    );
    expect(rows[0].changes).toEqual([-0.2, undefined]);
    expect(rows[0].averages).toEqual([5.8, 7.4]);
  });
});

it("colours a value as it is shown", () => {
  const zones = [
    { line: "systolic", from: 140, zone: "yellow" as const },
    { line: "systolic", from: 160, zone: "red" as const },
  ];
  expect([139.4, 139.5, 159, 160].map((value) => zoneAt(zones, value))).toEqual([undefined, "yellow", "yellow", "red"]);
});
