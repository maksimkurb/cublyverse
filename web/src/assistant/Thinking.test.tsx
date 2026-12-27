import { act, fireEvent, render, screen } from "@testing-library/react";
import { AbstractAgent, EventType, type BaseEvent, type RunAgentInput } from "@ag-ui/client";
import { Observable, type Subscriber } from "rxjs";
import { beforeAll, expect, it, vi } from "vitest";

import * as agentModule from "./agent";
import { AssistantChat } from "./AssistantChat";

let stream: Subscriber<BaseEvent>;
const send = (event: object) => act(async () => stream.next(event as BaseEvent));

class Stub extends AbstractAgent {
  run(input: RunAgentInput): Observable<BaseEvent> {
    return new Observable((s) => {
      stream = s;
      s.next({ type: EventType.RUN_STARTED, threadId: input.threadId, runId: input.runId } as BaseEvent);
    });
  }
}

beforeAll(() => {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
});

const think = async (id: string, delta: string) => {
  await send({ type: EventType.REASONING_START, messageId: id });
  await send({ type: EventType.REASONING_MESSAGE_START, messageId: id, role: "reasoning" });
  await send({ type: EventType.REASONING_MESSAGE_CONTENT, messageId: id, delta });
  await send({ type: EventType.REASONING_MESSAGE_END, messageId: id });
  await send({ type: EventType.REASONING_END, messageId: id });
};

it("shows one line while thinking and keeps the thoughts folded", async () => {
  vi.spyOn(agentModule, "createAssistantAgent").mockImplementation(() => new Stub() as never);
  render(<AssistantChat context={{ screen: "week", workspaceId: "w", week: "" }} />);
  const input = await screen.findByPlaceholderText("Напишите Куби…");
  await act(async () => {
    fireEvent.change(input, { target: { value: "поменяй ужин" } });
  });
  await act(async () => {
    fireEvent.click(screen.getByLabelText("Отправить"));
  });

  await think("r1", "сначала посмотрю план");
  expect(await screen.findByText("Размышляю…")).toBeInTheDocument();
  expect(screen.queryByText(/сначала посмотрю план/)).toBeNull();

  await send({ type: EventType.TOOL_CALL_START, toolCallId: "c1", toolCallName: "food_plan_get" });
  await send({ type: EventType.TOOL_CALL_END, toolCallId: "c1" });
  await send({ type: EventType.TOOL_CALL_RESULT, messageId: "m1", toolCallId: "c1", content: "{}", role: "tool" });
  await think("r2", "непонятно, какая неделя");
  expect(screen.getAllByText("Размышляю…")).toHaveLength(1);

  await send({ type: EventType.TEXT_MESSAGE_START, messageId: "t1", role: "assistant" });
  await send({ type: EventType.TEXT_MESSAGE_CONTENT, messageId: "t1", delta: "На какой неделе?" });
  expect(await screen.findByText("На какой неделе?")).toBeInTheDocument();
  expect(screen.queryByText("Размышляю…")).toBeNull();
  const thoughts = screen.getByText("Ход мыслей").closest("details");
  expect(thoughts?.open).toBe(false);
  expect(thoughts).toHaveTextContent("сначала посмотрю план");
  expect(thoughts).toHaveTextContent("непонятно, какая неделя");
});
