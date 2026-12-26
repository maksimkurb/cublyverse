import type { Project } from "../../api/client";
import type { KubiMood } from "../../ui/kubi/Kubi";
import { plural } from "../../ui/plural";

/** Threshold of the low-stock filter. */
export const LOW_STOCK_MAX = 5;

export type StockLevel = "none" | "low" | "have";

export function stockLevel(qty: number): StockLevel {
  if (qty <= 0) {
    return "none";
  }
  return qty <= LOW_STOCK_MAX ? "low" : "have";
}

/** How full the cube of a level is drawn. */
export const LEVEL_FILL: Record<StockLevel, number> = { none: 0, low: 0.35, have: 1 };

export interface CraftHero {
  mood: KubiMood;
  fill: number;
  title: string;
  text: string;
  /** Where the hero button leads: one project, the project list or nowhere. */
  target: { kind: "project"; id: string } | { kind: "projects" } | null;
  kubiLabel: string;
}

/** «Серьги»; a name with its own quotes is left as it is. */
const quoted = (project: Project) => (/[«»]/.test(project.name) ? project.name : `«${project.name}»`);

/**
 * The one main thing of the warehouse: whether the projects have everything
 * they need. The bare amount left says nothing without a plan.
 */
export function pickCraftHero(projects: Project[]): CraftHero {
  const planned = projects.filter((project) => project.material_count > 0);
  const short = planned.filter((project) => project.shortage_count > 0);
  if (short.length > 0) {
    const materials = short.reduce((sum, project) => sum + project.material_count, 0);
    const missing = short.reduce((sum, project) => sum + project.shortage_count, 0);
    const names = short.slice(0, 2).map(quoted);
    const rest = short.length - names.length;
    return {
      mood: "worry",
      fill: (materials - missing) / materials,
      title:
        short.length === 1
          ? `Докупить ${missing} ${plural(missing, "материал", "материала", "материалов")}`
          : `Докупить для ${short.length} ${plural(short.length, "проекта", "проектов", "проектов")}`,
      text: short.length === 1 ? `Для проекта ${names[0]}` : `${names.join(", ")}${rest > 0 ? ` и ещё ${rest}` : ""}`,
      target: short.length === 1 ? { kind: "project", id: short[0].id } : { kind: "projects" },
      kubiLabel: "Куби беспокоится: проектам не хватает материалов",
    };
  }
  if (planned.length > 0) {
    return {
      mood: "glad",
      fill: 1,
      title: "Докупать нечего",
      text:
        planned.length === 1
          ? `Проекту ${quoted(planned[0])} всего хватает`
          : `${planned.length} ${plural(planned.length, "проекту", "проектам", "проектам")} всего хватает`,
      target: null,
      kubiLabel: "Куби доволен: проектам всего хватает",
    };
  }
  return {
    mood: "calm",
    fill: 0.5,
    title: projects.length === 0 ? "Что мастерим?" : "Материалы не выбраны",
    text:
      projects.length === 0
        ? "Создайте проект, и Куби скажет, что докупить"
        : "Добавьте их в проект, и Куби скажет, что докупить",
    target: { kind: "projects" },
    kubiLabel: "Куби спокоен",
  };
}
