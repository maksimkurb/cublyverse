import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { AbstractAgent, EventType, type BaseEvent, type RunAgentInput } from "@ag-ui/client";
import { Observable } from "rxjs";
import { beforeAll, describe, expect, it, vi } from "vitest";

vi.mock("../features/craft/data", () => ({
  useCreateWish: () => ({ mutateAsync: vi.fn() }),
  useMarkWishBought: () => ({ mutateAsync: vi.fn() }),
  useShortageToWishlist: () => ({ mutateAsync: vi.fn() }),
  useDeleteWish: () => ({ mutateAsync: vi.fn() }),
  useAdjustCraftStock: () => ({ mutateAsync: vi.fn() }),
}));

import * as agentModule from "./agent";
import { AssistantChat } from "./AssistantChat";
import { inventory } from "./cards/fixtures";

class RO {
  observe() {}
  unobserve() {}
  disconnect() {}
}

type StubCall = { id: string; name: string; args?: string; result?: string; hold?: boolean };

/** What the next run of the stub answers with. */
let next: StubCall[] = [];

/** A stub server: each run makes the tool calls of `next` with their results. */
function stubAgent() {
  return class extends AbstractAgent {
    run(input: RunAgentInput): Observable<BaseEvent> {
      const calls = next;
      return new Observable((s) => {
        const e = (x: object) => s.next(x as BaseEvent);
        e({ type: EventType.RUN_STARTED, threadId: input.threadId, runId: input.runId });
        for (const c of calls) {
          e({ type: EventType.TOOL_CALL_START, toolCallId: c.id, toolCallName: c.name });
          e({ type: EventType.TOOL_CALL_ARGS, toolCallId: c.id, delta: c.args ?? "{}" });
          e({ type: EventType.TOOL_CALL_END, toolCallId: c.id });
          if (!c.hold) {
            e({ type: EventType.TOOL_CALL_RESULT, messageId: `m-${c.id}`, toolCallId: c.id, content: c.result ?? "{}", role: "tool" });
          }
        }
        if (!calls.some((c) => c.hold)) {
          e({ type: EventType.RUN_FINISHED, threadId: input.threadId, runId: input.runId });
          s.complete();
        }
      });
    }
  };
}

async function send(text: string) {
  const input = await screen.findByPlaceholderText("Напишите Куби…");
  await act(async () => {
    fireEvent.change(input, { target: { value: text } });
  });
  await act(async () => {
    fireEvent.click(screen.getByLabelText("Отправить"));
  });
}

async function ask(calls: StubCall[]) {
  next = calls;
  const Agent = stubAgent();
  vi.spyOn(agentModule, "createAssistantAgent").mockImplementation(() => new Agent() as never);
  render(<AssistantChat context={{ screen: "craft", workspaceId: "w", week: "" }} />);
  await send("что на складе");
}

describe("tool results in the chat", () => {
  beforeAll(() => {
    vi.stubGlobal("ResizeObserver", RO);
  });

  it("draws the ready card under a finished answer and keeps the step", async () => {
    await ask([{ id: "c1", name: "craft_inventory_list", result: JSON.stringify(inventory) }]);
    await waitFor(() => expect(document.querySelector(".cv-card")).not.toBeNull());
    expect(screen.getByText("Склад")).toBeTruthy();
    expect(document.querySelectorAll(".cv-chat__tool").length).toBe(1);
  });

  it("draws one card and one step for a read made three times", async () => {
    const result = JSON.stringify(inventory);
    const repeated = '{"repeated":true,"error":"repeated_call"}';
    await ask([
      { id: "r1", name: "craft_inventory_list", result },
      { id: "r2", name: "craft_inventory_list", result: repeated },
      { id: "r3", name: "craft_inventory_list", result: repeated },
    ]);
    await waitFor(() => expect(document.querySelectorAll(".cv-card").length).toBe(1));
    expect(document.querySelectorAll(".cv-chat__tool").length).toBe(1);
  });

  it("shows no read card while the answer still runs, and a write card at once", async () => {
    await ask([
      { id: "r1", name: "craft_inventory_list", result: JSON.stringify(inventory) },
      { id: "w1", name: "profile_token_create", result: '{"name":"t","token":"secret","scopes":[]}' },
      { id: "r2", name: "craft_wishlist_list", hold: true },
    ]);
    await waitFor(() => expect(document.querySelectorAll(".cv-card").length).toBe(1));
    expect(screen.queryByText("Склад")).toBeNull();
    expect(document.querySelectorAll(".cv-chat__tool").length).toBe(2);
  });

  it("keeps the card of an earlier answer while the next one runs", async () => {
    await ask([{ id: "r1", name: "craft_inventory_list", result: JSON.stringify(inventory) }]);
    await waitFor(() => expect(document.querySelectorAll(".cv-card").length).toBe(1));
    next = [{ id: "r2", name: "craft_inventory_list", hold: true }];
    await send("ещё раз");
    await waitFor(() => expect(document.querySelectorAll(".cv-chat__tool").length).toBe(2));
    expect(document.querySelectorAll(".cv-card").length).toBe(1);
  });

  it("keeps the text step while the call runs", async () => {
    await ask([{ id: "c2", name: "craft_inventory_list", hold: true }]);
    await waitFor(() => expect(document.querySelector(".cv-chat__tool")).not.toBeNull());
    expect(document.querySelector(".cv-card")).toBeNull();
    expect(document.querySelector(".cv-chat__tool")?.getAttribute("data-status")).toBe("running");
  });

  it("falls back to the text step for an error, a cut result and an unknown shape", async () => {
    await ask([
      { id: "c3", name: "craft_inventory_list", result: '{"error":"нет доступа"}' },
      { id: "c4", name: "craft_inventory_list", result: '{"stock":[{"item":{"id":"a"}\n[результат обрезан]' },
      { id: "c5", name: "craft_inventory_list", result: '{"unexpected":true}' },
    ]);
    await waitFor(() => expect(document.querySelectorAll(".cv-chat__tool").length).toBe(1));
    expect(document.querySelector(".cv-card")).toBeNull();
  });

  it("leaves tools without a card as text steps", async () => {
    await ask([{ id: "c6", name: "craft_reference", result: '{"categories":[]}' }]);
    await waitFor(() => expect(document.querySelector(".cv-chat__tool")).not.toBeNull());
    expect(document.querySelector(".cv-card")).toBeNull();
  });
});
