// What one answer of the assistant shows. A card is an outcome, not a trace of
// the thinking: a read tool shows only its text step while the answer is being
// made, and at the end one card per tool and arguments, the latest; reads that
// brought the same data in spite of different arguments are one card too. A read
// the model made for itself (`show: false`) has no card, and neither has one whose
// area the same answer changed. Cards of writes,
// proposals and new tokens are not decided here: they show at once.

import { isRec, toolResult } from "./cards/shapes";

/** Read tools that have a card, by the area of data they show. Any other tool with a card is a write. */
export const READ_TOOL_AREAS: Readonly<Record<string, string>> = {
  food_pantry_list: "pantry",
  food_shopping_list: "shopping",
  food_recipe_search: "recipes",
  food_recipe_get: "recipes",
  food_plan_get: "plan",
  food_plan_suggest: "plan",
  reminders_list: "reminders",
  reminders_get: "reminders",
  craft_inventory_list: "stock",
  craft_stock_check: "stock",
  craft_catalog_search: "catalog",
  craft_wishlist_list: "wishlist",
  craft_project_list: "projects",
  craft_project_get: "projects",
};

/** The areas a successful write changes. */
const WRITE_AREAS: Readonly<Record<string, readonly string[]>> = {
  food_pantry_update: ["pantry"],
  food_recipe_quick: ["recipes", "plan"],
  reminders_create: ["reminders"],
  reminders_update: ["reminders"],
  reminders_complete: ["reminders"],
  reminders_delete: ["reminders"],
  craft_stock_adjust: ["stock"],
  craft_stock_set: ["stock"],
  craft_stock_remove: ["stock"],
  craft_item_create: ["catalog", "stock"],
  craft_item_update: ["catalog", "stock"],
  craft_item_delete: ["catalog", "stock"],
  craft_item_link: ["catalog", "stock"],
  craft_wishlist_add: ["wishlist"],
  craft_wishlist_add_many: ["wishlist"],
  craft_wishlist_update: ["wishlist"],
  craft_wishlist_remove: ["wishlist"],
  craft_wishlist_mark_bought: ["wishlist", "stock"],
  craft_project_shortage_to_wishlist: ["wishlist"],
  craft_project_create: ["projects"],
  craft_project_set_material: ["projects"],
  craft_project_use_material: ["projects", "stock"],
};

/** The fields of a message part the rules look at. */
export interface AnswerPart {
  type: string;
  toolCallId?: string;
  toolName?: string;
  args?: unknown;
  result?: unknown;
  isError?: boolean;
  text?: string;
}

function succeeded(part: AnswerPart): boolean {
  return part.isError !== true && part.result !== undefined && toolResult(part.result) !== null;
}

/** Arguments with sorted keys and without nulls and empty strings: equal calls read equal. */
function canonical(value: unknown): string {
  if (Array.isArray(value)) {
    return `[${value.map(canonical).join(",")}]`;
  }
  if (isRec(value)) {
    const fields = Object.keys(value)
      .filter((key) => value[key] !== undefined && value[key] !== null && value[key] !== "")
      .sort()
      .map((key) => `${JSON.stringify(key)}:${canonical(value[key])}`);
    return `{${fields.join(",")}}`;
  }
  return JSON.stringify(value) ?? "";
}

/** Splits `show`, the model's word on whether the person should see the read, from the arguments. */
function showOf(args: unknown): { show: boolean; rest: unknown } {
  if (!isRec(args)) {
    return { show: true, rest: args ?? {} };
  }
  const { show, ...rest } = args;
  return { show: show !== false, rest };
}

/** The ids of the read calls that get a card under the answer, in call order. */
export function outcomeCards(parts: readonly AnswerPart[], running: boolean): string[] {
  if (running) {
    return [];
  }
  const written = new Set<string>();
  for (const part of parts) {
    if (part.type === "tool-call" && part.toolName && succeeded(part)) {
      (WRITE_AREAS[part.toolName] ?? []).forEach((area) => written.add(area));
    }
  }
  const latest = new Map<string, { id: string; shows: string }>();
  for (const part of parts) {
    const area = part.type === "tool-call" ? READ_TOOL_AREAS[part.toolName ?? ""] : undefined;
    if (area === undefined || written.has(area) || !succeeded(part)) {
      continue;
    }
    const { show, rest } = showOf(part.args);
    if (!show) {
      continue;
    }
    const key = `${part.toolName} ${canonical(rest)}`;
    const shows = `${part.toolName} ${canonical(toolResult(part.result))}`;
    for (const [other, card] of latest) {
      if (other === key || card.shows === shows) {
        latest.delete(other);
      }
    }
    latest.set(key, { id: part.toolCallId ?? "", shows });
  }
  return [...latest.values()].map((card) => card.id);
}

/**
 * How the text step of a tool call shows among its neighbours: a run of steps
 * with the same label is one line, the first one; it runs while any of them
 * does. `label` answers null for a call that draws something else than a step.
 */
export function stepOfRun(
  parts: readonly (AnswerPart & { running?: boolean })[],
  toolCallId: string,
  label: (part: AnswerPart) => string | null,
): { hidden: boolean; running: boolean } {
  const index = parts.findIndex((part) => part.toolCallId === toolCallId);
  const own = index < 0 ? null : label(parts[index]!);
  if (own === null) {
    return { hidden: false, running: false };
  }
  // Reasoning and blank text between two rounds do not separate the steps.
  const visible = (part: AnswerPart) => part.type !== "reasoning" && !(part.type === "text" && !part.text?.trim());
  const same = (part: AnswerPart) => part.type === "tool-call" && label(part) === own;
  const before = parts.slice(0, index).filter(visible);
  if (before.length > 0 && same(before[before.length - 1]!)) {
    return { hidden: true, running: false };
  }
  let running = false;
  for (const part of parts.slice(index).filter(visible)) {
    if (!same(part)) {
      break;
    }
    running ||= part.running === true;
  }
  return { hidden: false, running };
}
