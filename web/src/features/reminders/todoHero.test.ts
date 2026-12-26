import { describe, expect, it } from "vitest";

import { makeTodoList } from "../../test/fixtures";
import { todoListHero, todoListLine, todoOverviewHero } from "./todoHero";

const item = (done: boolean, id = String(Math.random())) => ({ id, text: "Дело", done });
const person = (id: string, name: string) => ({ user_id: id, display_name: name, avatar_url: "" });

describe("to-do hero", () => {
  it("counts what is left over all lists", () => {
    const lists = [
      makeTodoList({ items: [item(true), item(false)] }),
      makeTodoList({ items: [item(false), item(true)] }),
      makeTodoList({ items: [item(true)] }),
    ];
    expect(todoOverviewHero(lists)).toMatchObject({ title: "Осталось 2 дела", text: "в 2 списках", fill: 0.6 });
  });

  it.each([
    [[], "Списков пока нет"],
    [[makeTodoList()], "Дел пока нет"],
    [[makeTodoList({ items: [item(true)] })], "Всё сделано"],
  ])("has a calm title without open items", (lists, title) => {
    expect(todoOverviewHero(lists).title).toBe(title);
  });

  it("describes one list and its other people", () => {
    const list = makeTodoList({
      items: [item(true), item(false)],
      members: [person("me", "Я"), person("a", "Анна"), person("b", "Борис"), person("c", "Вера"), person("d", "Глеб")],
    });
    expect(todoListHero(list)).toMatchObject({ title: "Дача", text: "Осталось 1 из 2", fill: 0.5 });
    expect(todoListLine(list, "me")).toBe("осталось 1 из 2 · Анна, Борис и ещё 2");
  });
});
