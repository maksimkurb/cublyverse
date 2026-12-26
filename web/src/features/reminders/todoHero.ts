import type { TodoList } from "../../api/client";
import type { KubiMood } from "../../ui/kubi/Kubi";
import { plural } from "../../ui/plural";

/** The main thing of the to-do screens, as pure functions of the lists. */
export interface TodoHero {
  mood: KubiMood;
  /** Kubi fill 0..1: the share of done items. */
  fill: number;
  title: string;
  text: string;
}

function count(lists: TodoList[]) {
  const items = lists.flatMap((list) => list.items);
  const done = items.filter((item) => item.done).length;
  return { total: items.length, done, left: items.length - done };
}

const things = (number: number) => `${number} ${plural(number, "дело", "дела", "дел")}`;

/** Every list together. */
export function todoOverviewHero(lists: TodoList[]): TodoHero {
  const { total, done, left } = count(lists);
  if (lists.length === 0) {
    return { mood: "calm", fill: 0.25, title: "Списков пока нет", text: "Заведите список и позовите в него людей" };
  }
  if (total === 0) {
    return { mood: "calm", fill: 0.25, title: "Дел пока нет", text: "Откройте список и добавьте первое" };
  }
  if (left === 0) {
    return { mood: "glad", fill: 1, title: "Всё сделано", text: "Можно отдохнуть" };
  }
  const open = lists.filter((list) => list.items.some((item) => !item.done)).length;
  return {
    mood: "calm",
    fill: done / total,
    title: `Осталось ${things(left)}`,
    text: `в ${open} ${plural(open, "списке", "списках", "списках")}`,
  };
}

/** One open list. */
export function todoListHero(list: TodoList): TodoHero {
  const { total, done, left } = count([list]);
  const text = total === 0 ? "Пока пусто" : left === 0 ? "Всё сделано" : `Осталось ${left} из ${total}`;
  return { mood: total > 0 && left === 0 ? "glad" : "calm", fill: total === 0 ? 0.25 : done / total, title: list.title, text };
}

/** Second line of a list row: what is left and who shares it. */
export function todoListLine(list: TodoList, userId: string): string {
  const { total, left } = count([list]);
  const state = total === 0 ? "пусто" : left === 0 ? "всё сделано" : `осталось ${left} из ${total}`;
  const people = todoPeopleLine(list, userId);
  return people ? `${state} · ${people}` : state;
}

/** Names of the other people of a list, shortened: «Анна, Борис и ещё 2». */
export function todoPeopleLine(list: TodoList, userId: string): string {
  const names = list.members.filter((member) => member.user_id !== userId).map((member) => member.display_name);
  return names.length > 3 ? `${names.slice(0, 2).join(", ")} и ещё ${names.length - 2}` : names.join(", ");
}
