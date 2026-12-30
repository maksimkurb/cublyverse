import { describe, expect, it } from "vitest";

import type { FoodProposalOp } from "../../api/client";
import { proposalView, proposalWords, undoneTitle } from "./proposalTitles";

const ops = (...names: string[]): FoodProposalOp[] => names.map((op) => ({ op }));
const note = { text: "без лука", tags: [] };

describe("proposalWords", () => {
  it.each([
    [["shop.add"], 0, "Добавить в покупки?", "Добавлено в покупки", "Добавить", "Не добавлено", null],
    [["shop.add", "shop.add"], 0, "Добавить в покупки?", "Добавлено в покупки", "Добавить", "Не добавлено", null],
    [["shop.hide"], 0, "Убрать из покупок?", "Убрано из покупок", "Убрать", "Не убрано", null],
    [["shop.set_qty"], 0, "Изменить количество?", "Количество изменено", "Изменить", "Не изменено", null],
    [["plan.set"], 0, "Поставить в план?", "Поставлено в план", "Поставить", "Не поставлено", null],
    [["plan.clear"], 0, "Убрать из плана?", "Убрано из плана", "Убрать", "Не убрано", null],
    [["pantry.upsert", "pantry.level"], 0, "Обновить «Дома»?", "«Дома» обновлено", "Обновить", "«Дома» не изменено", null],
    [["feedback.set"], 0, "Сохранить оценку?", "Оценка сохранена", "Сохранить", "Оценка не сохранена", null],
    [[], 2, "Запомнить?", "Запомнил", "Запомнить", "Не запомнил", null],
    // Notes beside changes do not rename the card.
    [["shop.add"], 1, "Добавить в покупки?", "Добавлено в покупки", "Добавить", "Не добавлено", null],
    [["shop.add", "plan.set"], 0, "Применить изменения?", "Изменения применены", "Применить", "Не применено", "2 изменения"],
    [["shop.add", "plan.set", "shop.hide", "shop.add"], 1, "Применить изменения?", "Изменения применены", "Применить", "Не применено", "5 изменений"],
    // Another member sees no personal ops: nothing to name or count.
    [[], 0, "Применить изменения?", "Изменения применены", "Применить", "Не применено", null],
    [["something.new"], 0, "Применить изменения?", "Изменения применены", "Применить", "Не применено", "1 изменение"],
  ] as const)("%j with %i notes", (names, notes, ask, done, verb, rejected, count) => {
    const words = proposalWords(ops(...names), Array.from({ length: notes }, () => note));
    expect(words).toEqual({ ask, done, verb, rejected, count });
    expect(words.ask.endsWith("?")).toBe(true);
    expect(words.done.endsWith("?")).toBe(false);
  });
});

describe("proposalView", () => {
  const now = Date.parse("2026-12-14T12:00:00Z");
  const later = "2026-12-15T00:00:00Z";
  it.each([
    ["pending", "none", true, later, "ask"],
    // The chat's snapshot of a fresh proposal carries no status.
    ["", "none", true, later, "ask"],
    ["pending", "none", true, "2026-12-14T11:00:00Z", "expired"],
    ["applied", "none", true, later, "applied"],
    ["applied", "pending", true, later, "personal"],
    ["applied", "pending", false, later, "applied"],
    ["undone", "undone", true, later, "undone"],
    ["undone", "pending", true, later, "personal"],
    ["rejected", "dropped", true, later, "rejected"],
    ["expired", "none", false, later, "expired"],
  ] as const)("%s/%s author=%s until %s", (status, personal, author, until, view) => {
    expect(proposalView({ status, personal_status: personal, apply_until: until }, author, now)).toBe(view);
  });
});

describe("undoneTitle", () => {
  it.each([
    [3, 0, "Возвращено, как было"],
    [0, 0, "Возвращено, как было"],
    [2, 1, "Возвращено не всё"],
    [0, 2, "Вернуть не получилось"],
  ])("restored %i, skipped %i", (restored, skipped, title) => {
    expect(undoneTitle(restored, skipped)).toBe(title);
  });
});
