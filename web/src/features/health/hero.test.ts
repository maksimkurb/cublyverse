import { describe, expect, it } from "vitest";

import { makeDiary, makeReading } from "../../test/healthFixtures";
import { emptyForm, formOf, isWholeValue, parseNumber, readingInput } from "./form";
import { healthHero } from "./hero";

const now = new Date("2026-12-27T14:00:00+03:00");
const urgent = { level: "urgent", title: "Очень высокое", text: "Посидите 5 минут", source: "ВОЗ" } as const;

describe("healthHero", () => {
  it("tells what matters now", () => {
    expect(healthHero(makeDiary(), now).title).toBe("Первый замер");
    expect(healthHero(makeDiary({ mine: false }), now).title).toBe("Записей пока нет");
    const today = makeReading({ measured_at: "2026-12-27T08:00:00+03:00" });
    expect(healthHero(makeDiary({ latest: today }), now)).toMatchObject({ title: "146/88: повышено", text: "Выше нормы ВОЗ 140/90." });
    const old = makeReading({ measured_at: "2026-12-26T08:00:00+03:00" });
    expect(healthHero(makeDiary({ latest: old }), now)).toMatchObject({ title: "Сегодня без замеров", text: "Вчера: 146/88, повышено" });
  });

  it("puts a dangerous reading before the weekly hint", () => {
    const reading = makeReading({ measured_at: "2026-12-27T08:00:00+03:00" });
    const hint = "Покажите записи врачу.";
    expect(healthHero(makeDiary({ latest: reading, hint }), now).text).toBe(hint);
    expect(healthHero(makeDiary({ latest: { ...reading, assessment: urgent }, hint }), now).text).toBe(urgent.text);
  });
});

describe("the form", () => {
  it("reads numbers with a comma and a point", () => {
    expect([" 5,6 ", "5.6", "", "5,", "abc", "-5"].map(parseNumber)).toEqual([5.6, 5.6, null, null, null, null]);
  });

  it("knows when a value is whole", () => {
    expect(["1", "14", "146", "88", "30", "3"].map(isWholeValue)).toEqual([false, false, true, true, true, false]);
  });

  it("asks for what is missing and never guesses the moment", () => {
    expect(readingInput({ ...emptyForm("pressure"), systolic: "146" })).toEqual({ error: expect.stringContaining("нижнее") });
    expect(readingInput({ ...emptyForm("glucose"), glucose: "5,6" })).toEqual({ error: expect.stringContaining("когда") });
    expect(readingInput({ ...emptyForm("pressure"), systolic: "146", diastolic: "88" })).toEqual({
      input: { kind: "pressure", systolic: 146, diastolic: 88, note: "" },
    });
  });

  it("opens a stored reading for a correction", () => {
    const form = formOf(makeReading({ measured_at: "2026-12-27T08:05:00+03:00", pulse: undefined }));
    expect(form).toMatchObject({ systolic: "146", pulse: "", at: "2026-12-27T08:05" });
    expect(readingInput(form)).toMatchObject({ input: { measured_at: "2026-12-27T05:05:00.000Z" } });
  });
});
