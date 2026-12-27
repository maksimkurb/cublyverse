import { describe, expect, it } from "vitest";

import { outcomeCards, stepOfRun, type AnswerPart } from "./cardRules";

const call = (toolCallId: string, toolName: string, extra: Partial<AnswerPart> = {}): AnswerPart => ({
  type: "tool-call",
  toolCallId,
  toolName,
  args: {},
  result: { items: [] },
  ...extra,
});

describe("outcomeCards", () => {
  const cases: Array<[string, AnswerPart[], string[]]> = [
    ["one card for equal reads, the latest", [call("a", "food_pantry_list"), call("b", "food_pantry_list")], ["b"]],
    [
      "key order, nulls and empty strings do not matter",
      [
        call("a", "craft_inventory_list", { args: { query: "x", limit: 5 } }),
        call("b", "craft_inventory_list", { args: { limit: 5, query: "x", category: "", max_qty: null } }),
      ],
      ["b"],
    ],
    [
      "different arguments or tools keep their cards",
      [
        call("a", "food_recipe_search", { args: { query: "суп" }, result: { items: [{ id: "1" }] } }),
        call("b", "food_recipe_search", { args: { query: "каша" }, result: { items: [{ id: "2" }] } }),
        call("c", "food_pantry_list"),
      ],
      ["a", "b", "c"],
    ],
    [
      "different arguments with the same data are one card",
      [call("a", "food_pantry_list"), call("b", "food_pantry_list", { args: { limit: 100 } })],
      ["b"],
    ],
    [
      "a failed or repeated call does not replace the good one",
      [call("a", "food_pantry_list"), call("b", "food_pantry_list", { result: { repeated: true, error: "repeated_call" } })],
      ["a"],
    ],
    ["a write in the same area hides the read", [call("a", "food_pantry_list"), call("w", "food_pantry_update")], []],
    [
      "a write elsewhere keeps it",
      [call("a", "food_pantry_list"), call("w", "reminders_create")],
      ["a"],
    ],
    [
      "a failed write keeps it",
      [call("a", "reminders_list"), call("w", "reminders_delete", { result: { error: "нет доступа" } })],
      ["a"],
    ],
    ["a proposal is not a write", [call("a", "food_pantry_list"), call("p", "food_proposal", { result: undefined })], ["a"]],
    [
      "reads the model made for itself have no card",
      [
        call("a", "food_plan_get", { args: { week: "2026-12-21", show: false }, result: { week: "2026-12-21" } }),
        call("b", "food_plan_get", { args: { week: "2026-12-28", show: false }, result: { week: "2026-12-28" } }),
      ],
      [],
    ],
    [
      "a read shown the second time has one card",
      [call("a", "food_pantry_list", { args: { show: false } }), call("b", "food_pantry_list", { args: { show: true } })],
      ["b"],
    ],
    ["no result yet, no card", [call("a", "food_pantry_list", { result: undefined })], []],
  ];
  it.each(cases)("%s", (_name, parts, want) => {
    expect(outcomeCards(parts, false)).toEqual(want);
  });

  it("shows no read card while the answer runs", () => {
    expect(outcomeCards([call("a", "food_pantry_list")], true)).toEqual([]);
  });
});

describe("stepOfRun", () => {
  const label = (part: AnswerPart) => (part.toolName === "card" ? null : (part.toolName ?? null));
  const parts = [
    call("a", "read"),
    { type: "reasoning", text: "…" },
    { ...call("b", "read"), running: true },
    { type: "text", text: "Ответ" },
    call("c", "read"),
    call("d", "card"),
    call("e", "read"),
  ];

  it("keeps the first step of a run, running while any of it does", () => {
    expect(stepOfRun(parts, "a", label)).toEqual({ hidden: false, running: true });
    expect(stepOfRun(parts, "b", label)).toEqual({ hidden: true, running: false });
  });

  it("starts a new line after text or a card", () => {
    expect(stepOfRun(parts, "c", label).hidden).toBe(false);
    expect(stepOfRun(parts, "e", label).hidden).toBe(false);
  });
});
