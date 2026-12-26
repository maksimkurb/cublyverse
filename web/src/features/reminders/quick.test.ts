import { describe, expect, it } from "vitest";

import { parseQuickReminder, quickMoments, quickPlan } from "./quick";

// Saturday, 18:10:30.
const now = new Date(2026, 11, 26, 18, 10, 30);
const at = (day: number, hour: number, minute = 0, month = 11, year = 2026) => new Date(year, month, day, hour, minute);

describe("parseQuickReminder", () => {
  it.each([
    ["завтра в 9 позвонить маме", "Позвонить маме", at(27, 9)],
    ["Позвонить маме завтра в 9:30", "Позвонить маме", at(27, 9, 30)],
    ["напомни мне через 20 минут выключить духовку", "Выключить духовку", at(26, 18, 31)],
    ["через час проверить бельё", "Проверить бельё", at(26, 19, 11)],
    ["Полить цветы через полчаса", "Полить цветы", at(26, 18, 41)],
    ["через два дня забрать посылку", "Забрать посылку", at(28, 9)],
    ["в понедельник в 7 вечера бассейн", "Бассейн", at(28, 19)],
    ["в субботу убраться", "Убраться", at(2, 9, 0, 0, 2027)],
    ["5 января в 10 к врачу", "К врачу", at(5, 10, 0, 0, 2027)],
    ["завтра вечером кино", "Кино", at(27, 19)],
    ["позвонить в 21:15", "Позвонить", at(26, 21, 15)],
    ["позвонить в 9", "Позвонить", at(27, 9)],
    ["купить ёлку послезавтра", "Купить ёлку", at(28, 9)],
  ])("reads «%s»", (line, text, moment) => {
    expect(parseQuickReminder(line, now)).toEqual({ text, at: moment, repeats: false });
  });

  it.each(["купить молоко", "купить хлеб в 2 магазинах", "сегодня в 9 позвонить", "позвонить в 25:00", "сегодня купить хлеб"])(
    "leaves «%s» without a time",
    (line) => {
      expect(parseQuickReminder(line, now)).toEqual({ text: line, at: null, repeats: false });
    },
  );

  it.each(["каждый день в 9 пить таблетку", "по будням в 8 зарядка"])("sends «%s» to the form", (line) => {
    expect(parseQuickReminder(line, now)).toEqual({ text: line, at: null, repeats: true });
  });
});

describe("quickMoments", () => {
  it("offers only moments ahead", () => {
    expect(quickMoments(now).map((item) => item.label)).toEqual(["Через час", "Завтра в 9:00"]);
    const noon = new Date(2026, 11, 26, 12, 0);
    expect(quickMoments(noon).map((item) => item.label)).toEqual(["Через час", "Сегодня в 19:00", "Завтра в 9:00"]);
  });
});

it("plans a one-time reminder", () => {
  const result = quickPlan("Позвонить", at(27, 9));
  expect(result.ok && result.plan.primary).toMatchObject({
    message: "Позвонить", schedule_kind: "once", start_date: "2026-12-27", time: "09:00", enabled: true,
  });
});
