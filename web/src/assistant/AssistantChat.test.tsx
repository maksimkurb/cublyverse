import { AbstractAgent, EventType, type BaseEvent, type RunAgentInput } from "@ag-ui/client";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { Observable } from "rxjs";
import { beforeAll, describe, expect, it, vi } from "vitest";

import * as agentModule from "./agent";
import { AssistantChat } from "./AssistantChat";

/** A run that starts and never finishes: Kubi stays «answering». */
class HangingAgent extends AbstractAgent {
  run(input: RunAgentInput): Observable<BaseEvent> {
    return new Observable((s) => {
      s.next({ type: EventType.RUN_STARTED, threadId: input.threadId, runId: input.runId } as BaseEvent);
    });
  }
}

class ResizeObserverStub {
  observe() {}
  unobserve() {}
  disconnect() {}
}

describe("AssistantChat", () => {
  beforeAll(() => {
    vi.stubGlobal("ResizeObserver", ResizeObserverStub);
  });

  it("renders the thread with its composer", async () => {
    render(<AssistantChat context={{ screen: "craft", workspaceId: "w", week: "" }} />);
    expect(await screen.findByPlaceholderText("Напишите Куби…")).toBeTruthy();
  });

  it("puts Kubi's head at the start of the scrolling thread", async () => {
    render(<AssistantChat context={{ screen: "craft", workspaceId: "w", week: "" }} />);
    const greeting = await screen.findByText("Чем могу помочь?");
    const viewport = document.querySelector(".cv-chat__viewport");
    expect(viewport?.firstElementChild).toBe(greeting.closest(".cv-chat__head"));
    expect(screen.queryByRole("status", { name: "Куби отвечает" })).toBeNull();
  });

  it("shows Kubi by the input while the answer is being written", async () => {
    vi.spyOn(agentModule, "createAssistantAgent").mockImplementation(() => new HangingAgent() as never);
    render(<AssistantChat context={{ screen: "craft", workspaceId: "w", week: "" }} />);
    const input = await screen.findByPlaceholderText("Напишите Куби…");
    await act(async () => {
      fireEvent.change(input, { target: { value: "привет" } });
    });
    await act(async () => {
      fireEvent.click(screen.getByLabelText("Отправить"));
    });
    await waitFor(() => expect(screen.getByRole("status", { name: "Куби отвечает" })).toBeTruthy());
    expect(document.querySelector(".cv-chat__composer .cv-chat__state")).not.toBeNull();
  });
});
