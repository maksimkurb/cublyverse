import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { AbstractAgent, EventType, type BaseEvent, type RunAgentInput } from "@ag-ui/client";
import { Observable } from "rxjs";
import { beforeAll, describe, expect, it, vi } from "vitest";

vi.mock("../features/craft/data", () => ({
  useCreateWish: () => ({ mutateAsync: vi.fn() }),
  useMarkWishBought: () => ({ mutateAsync: vi.fn() }),
  useShortageToWishlist: () => ({ mutateAsync: vi.fn() }),
}));

import * as agentModule from "./agent";
import { AssistantChat } from "./AssistantChat";
import { inventory } from "./cards/fixtures";

class RO {
  observe() {}
  unobserve() {}
  disconnect() {}
}

/** A stub server: one run that makes the given tool calls with the given results. */
function stubAgent(calls: Array<{ id: string; name: string; args?: string; result?: string; hold?: boolean }>) {
  return class extends AbstractAgent {
    run(input: RunAgentInput): Observable<BaseEvent> {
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

async function ask(calls: Parameters<typeof stubAgent>[0]) {
  const Agent = stubAgent(calls);
  vi.spyOn(agentModule, "createAssistantAgent").mockImplementation(() => new Agent() as never);
  render(<AssistantChat context={{ screen: "craft", workspaceId: "w", week: "" }} />);
  const input = await screen.findByPlaceholderText("Напишите Куби…");
  await act(async () => {
    fireEvent.change(input, { target: { value: "что на складе" } });
  });
  await act(async () => {
    fireEvent.click(screen.getByLabelText("Отправить"));
  });
}

describe("tool results in the chat", () => {
  beforeAll(() => {
    vi.stubGlobal("ResizeObserver", RO);
  });

  it("draws the ready card for a finished tool call", async () => {
    await ask([{ id: "c1", name: "craft_inventory_list", result: JSON.stringify(inventory) }]);
    await waitFor(() => expect(document.querySelector(".cv-card")).not.toBeNull());
    expect(screen.getByText("Склад")).toBeTruthy();
    expect(document.querySelector(".cv-chat__tool")).toBeNull();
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
    await waitFor(() => expect(document.querySelectorAll(".cv-chat__tool").length).toBe(3));
    expect(document.querySelector(".cv-card")).toBeNull();
  });

  it("leaves tools without a card as text steps", async () => {
    await ask([{ id: "c6", name: "craft_reference", result: '{"categories":[]}' }]);
    await waitFor(() => expect(document.querySelector(".cv-chat__tool")).not.toBeNull());
    expect(document.querySelector(".cv-card")).toBeNull();
  });
});
