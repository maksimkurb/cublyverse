import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { AbstractAgent, EventType, type BaseEvent, type RunAgentInput } from "@ag-ui/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { Observable } from "rxjs";
import { afterEach, beforeAll, describe, expect, it, vi } from "vitest";

import * as agentModule from "./agent";
import { AssistantChat } from "./AssistantChat";

class RO {
  observe() {}
  unobserve() {}
  disconnect() {}
}

const proposal = {
  id: "p1",
  author_id: "u1",
  author_name: "Мария",
  source: "voice",
  explanation: "Добавлю в покупки",
  transcript: null,
  ops: [{ op: "shop.add", week: "2026-12-28", name: "Молоко" }],
  memories: [],
  personal_status: "none",
  error: { code: "", reason: "" },
};

/**
 * The server sends the start of the proposal call and its arguments as separate
 * events (httpapi/assistant_chat.go), so they reach the browser apart.
 */
class Stub extends AbstractAgent {
  run(input: RunAgentInput): Observable<BaseEvent> {
    return new Observable((s) => {
      const e = (x: object) => s.next(x as BaseEvent);
      e({ type: EventType.RUN_STARTED, threadId: input.threadId, runId: input.runId });
      e({ type: EventType.TOOL_CALL_START, toolCallId: "proposal-1", toolCallName: "food_proposal" });
      setTimeout(() => {
        e({ type: EventType.TOOL_CALL_ARGS, toolCallId: "proposal-1", delta: JSON.stringify(proposal) });
        e({ type: EventType.TOOL_CALL_END, toolCallId: "proposal-1" });
        e({ type: EventType.TOOL_CALL_RESULT, messageId: "m1", toolCallId: "proposal-1", content: '{"shown":true}', role: "tool" });
        e({ type: EventType.RUN_FINISHED, threadId: input.threadId, runId: input.runId });
        s.complete();
      }, 20);
    });
  }
}

/** The frames of `aguiStream.custom` (httpapi/assistant_chat.go); the server flushes each one on its own. */
function serverStream(input: { threadId: string; runId: string }, args: string): Response {
  const events = [
    { type: "RUN_STARTED", threadId: input.threadId, runId: input.runId },
    { type: "TOOL_CALL_START", toolCallId: "proposal-1", toolCallName: "food_proposal" },
    { type: "TOOL_CALL_ARGS", toolCallId: "proposal-1", delta: args },
    { type: "TOOL_CALL_END", toolCallId: "proposal-1" },
    { type: "TOOL_CALL_RESULT", messageId: "m1", toolCallId: "proposal-1", content: '{"shown":true}', role: "tool" },
    { type: "RUN_FINISHED", threadId: input.threadId, runId: input.runId },
  ];
  const encoder = new TextEncoder();
  const body = new ReadableStream<Uint8Array>({
    async start(controller) {
      for (const event of events) {
        controller.enqueue(encoder.encode(`data: ${JSON.stringify(event)}\n\n`));
        await new Promise((resolve) => setTimeout(resolve, 10));
      }
      controller.close();
    },
  });
  return new Response(body, { headers: { "Content-Type": "text/event-stream" } });
}

async function ask() {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <AssistantChat context={{ screen: "food.shop", workspaceId: "w", week: "" }} />
    </QueryClientProvider>,
  );
  const input = await screen.findByPlaceholderText("Напишите Куби…");
  await act(async () => {
    fireEvent.change(input, { target: { value: "добавь молоко в покупки" } });
  });
  await act(async () => {
    fireEvent.click(screen.getByLabelText("Отправить"));
  });
}

/** The real AG-UI agent over a stubbed network. */
function stubServer(args: unknown) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: unknown, init?: RequestInit) =>
      url === agentModule.ASSISTANT_CHAT_URL
        ? serverStream(JSON.parse(init?.body as string) as { threadId: string; runId: string }, JSON.stringify(args))
        : new Response("{}", { status: 404 }),
    ),
  );
}

describe("food proposal in the chat", () => {
  beforeAll(() => {
    window.ResizeObserver = RO;
  });
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("survives the moment before the proposal arrives and draws the card", async () => {
    vi.spyOn(agentModule, "createAssistantAgent").mockImplementation(() => new Stub() as never);
    await ask();
    await waitFor(() => expect(screen.getByText("Молоко")).toBeTruthy());
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("draws the card from the server stream of the real agent", async () => {
    stubServer(proposal);
    await ask();
    await waitFor(() => expect(screen.getByText("Молоко")).toBeTruthy());
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it.each([
    ["no proposal at all", {}],
    ["a broken operation", { ...proposal, ops: [null] }],
  ])("keeps the chat and says the card failed for %s", async (_name, args) => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    stubServer(args);
    await ask();
    await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("Не получилось показать карточку."));
    expect(screen.getByPlaceholderText("Напишите Куби…")).toBeTruthy();
  });
});
