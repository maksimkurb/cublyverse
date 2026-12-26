import { describe, expect, it } from "vitest";

import { makeProject } from "../../test/fixtures";
import { pickCraftHero, stockLevel } from "./hero";

const project = (name: string, material_count: number, shortage_count: number) =>
  makeProject({ id: name, name, material_count, shortage_count, materials: [] });

describe("stockLevel", () => {
  it.each([
    [0, "none"],
    [0.5, "low"],
    [5, "low"],
    [6, "have"],
  ])("reads %s as %s", (qty, level) => {
    expect(stockLevel(qty)).toBe(level);
  });
});

describe("pickCraftHero", () => {
  it("leads to the only project that lacks materials", () => {
    expect(pickCraftHero([project("Серьги", 4, 3), project("Колье", 2, 0)])).toMatchObject({
      mood: "worry",
      fill: 0.25,
      title: "Докупить 3 материала",
      text: "Для проекта «Серьги»",
      target: { kind: "project", id: "Серьги" },
    });
  });

  it("counts the projects when several lack materials", () => {
    expect(pickCraftHero([project("А", 1, 1), project("Б", 2, 1), project("В", 1, 1)])).toMatchObject({
      title: "Докупить для 3 проектов",
      text: "«А», «Б» и ещё 1",
      target: { kind: "projects" },
    });
  });

  it("has nothing to buy when every project is covered", () => {
    expect(pickCraftHero([project("Серьги", 2, 0)])).toMatchObject({
      title: "Докупать нечего",
      text: "Проекту «Серьги» всего хватает",
      target: null,
    });
    expect(pickCraftHero([project("А", 2, 0), project("Б", 1, 0)]).text).toBe("2 проектам всего хватает");
  });

  it("does not call an empty plan complete", () => {
    expect(pickCraftHero([])).toMatchObject({ title: "Что мастерим?", target: { kind: "projects" } });
    expect(pickCraftHero([project("Серьги", 0, 0)])).toMatchObject({ title: "Материалы не выбраны" });
  });
});
