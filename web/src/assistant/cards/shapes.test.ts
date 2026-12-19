import { describe, expect, it } from "vitest";

import * as fx from "./fixtures";
import { parseBatch, parseRecipe, parseShopping, parseToken, toReminder, toolResult } from "./shapes";

describe("toolResult", () => {
  it("accepts parsed JSON and a JSON string", () => {
    expect(toolResult({ a: 1 })).toEqual({ a: 1 });
    expect(toolResult('{"a":1}')).toEqual({ a: 1 });
  });

  it("rejects a tool error, a cut result, plain text and non-objects", () => {
    expect(toolResult({ error: "boom" })).toBeNull();
    expect(toolResult('{"error":"boom"}')).toBeNull();
    expect(toolResult('{"results":[{"ref":"a"}\n[результат обрезан]')).toBeNull();
    expect(toolResult("not json")).toBeNull();
    expect(toolResult([1, 2])).toBeNull();
    expect(toolResult(undefined)).toBeNull();
    expect(toolResult(null)).toBeNull();
  });
});

describe("parsers tolerate missing and unknown fields", () => {
  it("batch rows", () => {
    const rows = parseBatch({ results: [{ ref: "x", status: "added", surprise: 1 }, 5, null] });
    expect(rows).toHaveLength(1);
    expect(rows[0]).toMatchObject({ ref: "x", status: "added", qty: 0, unit: "", imageUrl: "" });
    expect(parseBatch(fx.stockCheck)).toHaveLength(4);
  });

  it("recipe: structured steps, text steps and a missing title", () => {
    expect(parseRecipe({ id: "x" })).toBeNull();
    expect(parseRecipe(fx.recipeGet)?.steps).toHaveLength(12);
    expect(parseRecipe({ title: "T", steps: ["а\nб", "в"] })?.steps).toEqual(["а", "б", "в"]);
  });

  it("reminder with offset time and without optional parts", () => {
    expect(toReminder({})).toBeNull();
    const r = toReminder(fx.reminder);
    expect(r).toMatchObject({ message: "Выпить таблетку", repeat: "weekly", weekdays: ["mon", "wed", "fri"], enabled: true });
    expect(toReminder({ message: "x" })).toMatchObject({ repeat: "once", repeatMinutes: 10, enabled: true });
  });

  it("shopping lines and the token", () => {
    expect(parseShopping(fx.shopping)).toHaveLength(3);
    expect(parseToken({})).toBeNull();
    expect(parseToken(fx.tokenCreated)).toMatchObject({ token: "cv_pat_ab12cdef0123456789", name: "Скрипт" });
  });
});
