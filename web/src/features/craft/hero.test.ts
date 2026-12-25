import { describe, expect, it } from "vitest";

import { makeItem, makeStock } from "../../test/fixtures";
import { pickCraftHero, stockLevel } from "./hero";

const row = (name: string, qty: number) => makeStock({ qty, item: makeItem({ name }) });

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
  it("has nothing to buy when nothing is short", () => {
    expect(pickCraftHero([row("Бисер", 9)])).toMatchObject({ count: 0, mood: "calm", title: "Докупать нечего" });
  });

  it("names what is out before what is low", () => {
    const hero = pickCraftHero([row("Мононить", 3), row("Бисер", 0)]);
    expect(hero).toMatchObject({ count: 2, fill: 0, title: "Докупить 2 материала", text: "Бисер и Мононить" });
  });

  it("counts the rest beyond two names", () => {
    const hero = pickCraftHero([row("А", 1), row("Б", 2), row("В", 3), row("Г", 4), row("Д", 5)]);
    expect(hero).toMatchObject({ title: "Докупить 5 материалов", text: "А, Б и ещё 3", fill: 0.35 });
  });
});
