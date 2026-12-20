import { act, render, screen, fireEvent } from "@testing-library/react";
import { AbstractAgent, EventType, type BaseEvent, type RunAgentInput } from "@ag-ui/client";
import { Observable } from "rxjs";
import { beforeAll, expect, it, vi } from "vitest";
import * as mod from "./agent";
import { AssistantChat } from "./AssistantChat";

class RO { observe() {} unobserve() {} disconnect() {} }
let seen: RunAgentInput | null = null;
class Stub extends AbstractAgent {
  run(input: RunAgentInput): Observable<BaseEvent> {
    seen = input;
    return new Observable((s) => { s.next({ type: EventType.RUN_STARTED, threadId: input.threadId, runId: input.runId } as BaseEvent); s.next({ type: EventType.RUN_FINISHED, threadId: input.threadId, runId: input.runId } as BaseEvent); s.complete(); });
  }
}
beforeAll(() => { vi.stubGlobal("ResizeObserver", RO); });
it("declares the card capability without uploading the present schema", async () => {
  vi.spyOn(mod, "createAssistantAgent").mockImplementation(() => new Stub() as never);
  render(<AssistantChat context={{ screen: "craft", workspaceId: "w", week: "" }} />);
  const input = await screen.findByPlaceholderText("Напишите Куби…");
  await act(async () => { fireEvent.change(input, { target: { value: "hi" } }); });
  await act(async () => { fireEvent.click(screen.getByLabelText("Отправить")); });
  await new Promise((r) => setTimeout(r, 300));
  expect(seen?.tools ?? []).toEqual([]);
  expect(mod.withForwardedProps("{}", { screen: "craft", workspaceId: "w", week: "" })).toContain('"capabilities":["present"]');
});
