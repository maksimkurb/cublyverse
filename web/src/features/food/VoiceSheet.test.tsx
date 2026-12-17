import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ReactElement } from "react";

import { HostContext } from "../../host/HostContext";
import { makeFakeHost } from "../../test/fakeHost";
import type { FoodProposal } from "../../api/client";
import { VoiceMic, VoiceSheet } from "./VoiceSheet";

const hoisted = vi.hoisted(() => ({
  voice: true as boolean,
  livekit: false as boolean,
  getTitle: vi.fn(async (_path: string, init: { params: { path: { rid: string } } }) => ({
    data: { title: `Блюдо ${init.params.path.rid}` },
    error: null,
  })),
}));

vi.mock("../../auth/AuthProvider", () => ({
  useOptionalUser: () => ({ id: "user-1", features: { food_voice: hoisted.voice, livekit_voice: hoisted.livekit } }),
}));

vi.mock("../../api/client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../api/client")>();
  return { ...actual, api: { GET: hoisted.getTitle } };
});

function renderWithProviders(ui: ReactElement) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const host = makeFakeHost();
  return {
    host,
    ...render(
      <QueryClientProvider client={client}>
        <HostContext.Provider value={host}>{ui}</HostContext.Provider>
      </QueryClientProvider>,
    ),
  };
}

/** `MediaRecorder` stub: emits one chunk on start and finishes on stop. */
class FakeRecorder {
  static isTypeSupported = () => true;
  ondataavailable: ((event: { data: Blob }) => void) | null = null;
  onstop: (() => void) | null = null;
  constructor(
    readonly stream: unknown,
    readonly options?: { mimeType?: string },
  ) {}
  start() {
    this.ondataavailable?.({ data: new Blob(["audio-bytes"], { type: "audio/webm" }) });
  }
  stop() {
    this.onstop?.();
  }
}

function installAudio() {
  (window as unknown as { MediaRecorder?: unknown }).MediaRecorder = FakeRecorder;
  Object.defineProperty(window.navigator, "mediaDevices", {
    value: { getUserMedia: vi.fn().mockResolvedValue({ getTracks: () => [] }) },
    configurable: true,
  });
}

function dropAudio() {
  delete (window as unknown as { MediaRecorder?: unknown }).MediaRecorder;
}

/** Fake dialog socket: records sends, tests drive open/messages/close. */
class FakeWebSocket {
  static instances: FakeWebSocket[] = [];
  onopen: ((event: Event) => void) | null = null;
  onmessage: ((event: MessageEvent) => void) | null = null;
  onerror: ((event: Event) => void) | null = null;
  onclose: ((event: Event) => void) | null = null;
  sent: string[] = [];
  binarySent = 0;

  constructor(
    readonly url: string,
    readonly protocols?: string | string[],
  ) {
    FakeWebSocket.instances.push(this);
  }

  send(data: unknown) {
    if (typeof data === "string") {
      this.sent.push(data);
    } else {
      this.binarySent += 1;
    }
  }

  close() {}

  open() {
    this.onopen?.(new Event("open"));
  }

  fail() {
    this.onerror?.(new Event("error"));
    this.onclose?.(new Event("close"));
  }

  emit(value: unknown) {
    this.onmessage?.({ data: JSON.stringify(value) } as MessageEvent);
  }

  sentJson(): Array<Record<string, unknown>> {
    return this.sent.map((raw) => JSON.parse(raw) as Record<string, unknown>);
  }
}

function lastWs(): FakeWebSocket {
  const ws = FakeWebSocket.instances[FakeWebSocket.instances.length - 1];
  if (!ws) {
    throw new Error("no WebSocket created");
  }
  return ws;
}

function emitWs(value: unknown) {
  act(() => {
    lastWs().emit(value);
  });
}

/** Installs a fake WebAudio capture (48 kHz); returns its context class. */
function installFakeAudioContext() {
  class FakeProcessor {
    onaudioprocess: ((event: { inputBuffer: { getChannelData: (ch: number) => Float32Array } }) => void) | null = null;
    connect() {}
    disconnect() {}
  }
  class FakeAudioContext {
    static lastProcessor: FakeProcessor | null = null;
    sampleRate = 48000;
    destination = {};
    createMediaStreamSource() {
      return { connect() {}, disconnect() {} };
    }
    createScriptProcessor() {
      const processor = new FakeProcessor();
      FakeAudioContext.lastProcessor = processor;
      return processor;
    }
    resume() {
      return Promise.resolve();
    }
    close() {
      return Promise.resolve();
    }
  }
  (window as unknown as { AudioContext?: unknown }).AudioContext = FakeAudioContext;
  return FakeAudioContext;
}

/** Feeds one captured frame (4800 samples at 48 kHz = 100 ms at 16 kHz). */
function feedAudioFrame(ctx: { lastProcessor: { onaudioprocess: ((e: { inputBuffer: { getChannelData: (ch: number) => Float32Array } }) => void) | null } | null }, amplitude: number) {
  act(() => {
    ctx.lastProcessor?.onaudioprocess?.({
      inputBuffer: { getChannelData: () => new Float32Array(4800).fill(amplitude) },
    });
  });
}

function sseResponse(frames: string[]): Response {
  const body = new ReadableStream<Uint8Array>({
    start(controller) {
      const encoder = new TextEncoder();
      for (const frame of frames) {
        controller.enqueue(encoder.encode(frame));
      }
      controller.close();
    },
  });
  return new Response(body, { status: 200, headers: { "Content-Type": "text/event-stream" } });
}

function makeShopProposal(): FoodProposal {
  return {
    id: "p-9",
    workspace_id: "space-1",
    author_id: "user-1",
    author_name: "Аня",
    source: "voice",
    screen: "shop",
    transcript: "надо купить молоко",
    explanation: "Добавлю молоко в список покупок.",
    ops: [{ op: "shop.add", week: "2026-12-14", name: "молоко", qty: 2 }],
    memories: [],
    status: "pending",
    personal_status: "none",
    error: { code: "", op_index: null, reason: "" },
    created_at: "2026-12-14T10:00:00Z",
    apply_until: "2026-12-16T10:00:00Z",
    purge_at: "2027-01-13T10:00:00Z",
    updated_at: "2026-12-14T10:00:00Z",
  } as FoodProposal;
}

beforeEach(() => {
  hoisted.voice = true;
  hoisted.livekit = false;
  Object.defineProperty(window.navigator, "onLine", { value: true, configurable: true });
  FakeWebSocket.instances = [];
  vi.stubGlobal("WebSocket", FakeWebSocket);
  vi.unstubAllGlobals();
  vi.stubGlobal("WebSocket", FakeWebSocket);
  installAudio();
});

describe("VoiceMic", () => {
  it("is hidden without the voice flag and disabled offline", () => {
    hoisted.voice = false;
    const { unmount } = renderWithProviders(<VoiceMic workspaceId="space-1" screen="week" week="2026-12-14" />);
    expect(screen.queryByRole("button", { name: /Голосовой ввод/ })).not.toBeInTheDocument();
    unmount();
    hoisted.voice = true;
    Object.defineProperty(window.navigator, "onLine", { value: false, configurable: true });
    renderWithProviders(<VoiceMic workspaceId="space-1" screen="week" week="2026-12-14" />);
    expect(screen.getByRole("button", { name: "Голосовой ввод (нужна сеть)" })).toBeDisabled();
    Object.defineProperty(window.navigator, "onLine", { value: true, configurable: true });
  });

  it("is visible when only the LiveKit voice flag is enabled", () => {
    hoisted.voice = false;
    hoisted.livekit = true;
    renderWithProviders(<VoiceMic workspaceId="space-1" screen="week" week="2026-12-14" />);
    expect(screen.getByRole("button", { name: "Голосовой ввод" })).toBeInTheDocument();
  });

  it("renders a round FAB without the Голосом text", () => {
    renderWithProviders(<VoiceMic workspaceId="space-1" screen="week" week="2026-12-14" variant="fab" />);
    const button = screen.getByRole("button", { name: "Голосовой ввод" });
    expect(button).toHaveClass("voice-mic--fab");
    expect(button).not.toHaveTextContent("Голосом");
  });
});

describe("VoiceSheet dialog over WebSocket", () => {
  it("keeps the chat dialog over WebSocket when both food_voice and livekit_voice are enabled", () => {
    hoisted.livekit = true;
    renderWithProviders(<VoiceMic workspaceId="space-1" screen="week" week="2026-12-14" />);
    fireEvent.click(screen.getByRole("button", { name: "Голосовой ввод" }));
    const ws = lastWs();
    expect(ws.url).toContain("/api/v1/workspaces/space-1/food/voice/ws");
    expect(screen.queryByRole("button", { name: "Текст и предложения" })).not.toBeInTheDocument();
  });

  it("streams an audio turn, edits the proposal quantity and accepts it over the socket", async () => {
    const FakeAudioContext = installFakeAudioContext();
    const holder = window as unknown as { AudioContext?: unknown };
    try {
      renderWithProviders(<VoiceMic workspaceId="space-1" screen="shop" week="2026-12-14" />);
      fireEvent.click(screen.getByRole("button", { name: "Голосовой ввод" }));
      const ws = lastWs();
      expect(ws.url).toContain("/api/v1/workspaces/space-1/food/voice/ws");
      expect(ws.url).toContain("screen=shop");
      act(() => ws.open());
      expect(await screen.findByRole("button", { name: "Стоп" })).toBeInTheDocument();
      feedAudioFrame(FakeAudioContext, 0.1);
      feedAudioFrame(FakeAudioContext, 0.1);
      feedAudioFrame(FakeAudioContext, 0.1);
      expect(ws.binarySent).toBeGreaterThan(0);
      fireEvent.click(screen.getByRole("button", { name: "Стоп" }));
      expect(ws.sentJson().some((m) => m.type === "stop")).toBe(true);
      expect(await screen.findByText("Думаю…")).toBeInTheDocument();

      emitWs({ type: "CUSTOM", name: "transcript_partial", value: { text: "надо купить мо" } });
      expect(await screen.findByText("надо купить мо")).toBeInTheDocument();
      emitWs({ type: "CUSTOM", name: "transcript_final", value: { text: "надо купить молоко" } });
      emitWs({ type: "RUN_STARTED", threadId: "t1", runId: "r1" });
      emitWs({ type: "CUSTOM", name: "reasoning", value: { delta: "смотрю список покупок" } });
      emitWs({ type: "TOOL_CALL_START", toolCallId: "c1", toolCallName: "food_propose" });
      emitWs({ type: "TOOL_CALL_END", toolCallId: "c1" });
      emitWs({ type: "TEXT_MESSAGE_START", messageId: "m1" });
      emitWs({ type: "TEXT_MESSAGE_CONTENT", messageId: "m1", delta: "Добавлю молоко." });
      emitWs({ type: "CUSTOM", name: "proposal", value: makeShopProposal() });
      emitWs({ type: "RUN_FINISHED", threadId: "t1", runId: "r1" });

      expect(await screen.findByText("Добавлю молоко.")).toBeInTheDocument();
      expect(screen.getByText("Размышления")).toBeInTheDocument();
      expect(screen.getByText(/Предлагаю изменения/)).toBeInTheDocument();
      expect(screen.queryByText(/food_propose/)).not.toBeInTheDocument();
      const badge = document.querySelector(".food-step__qty");
      expect(badge?.textContent).toContain("2");
      fireEvent.click(screen.getByRole("button", { name: "Увеличить: молоко" }));
      expect(document.querySelector(".food-step__qty")?.textContent).toContain("3");

      fireEvent.click(screen.getByRole("button", { name: "Принять всё" }));
      await waitFor(() => {
        const accept = ws.sentJson().find((m) => m.type === "accept");
        expect(accept).toBeTruthy();
        const ops = accept?.ops as Array<Record<string, unknown>>;
        expect(accept?.proposal_id).toBe("p-9");
        expect(ops?.[0]?.qty).toBe(3);
      });
      emitWs({ type: "CUSTOM", name: "proposal_resolved", value: { proposal_id: "p-9", status: "applied" } });
      await waitFor(() => expect(screen.queryByRole("button", { name: "Принять всё" })).not.toBeInTheDocument());
      expect(await screen.findByText("Нажмите микрофон и говорите")).toBeInTheDocument();
    } finally {
      delete holder.AudioContext;
    }
  });

  it("answers the server heartbeat ping with a pong", () => {
    renderWithProviders(
      <VoiceSheet workspaceId="space-1" screen="week" week="2026-12-14" currentUserId="user-1" onClose={() => undefined} />,
    );
    const ws = lastWs();
    act(() => ws.open());
    emitWs({ type: "CUSTOM", name: "ping", value: null });
    expect(ws.sentJson()).toContainEqual({ type: "pong" });
  });

  it("sends initialText (the week «Что изменить?» field) as the first turn on socket open", async () => {
    renderWithProviders(
      <VoiceSheet
        workspaceId="space-1"
        screen="week"
        week="2026-12-14"
        currentUserId="user-1"
        onClose={() => undefined}
        initialText="убери гречку в среду"
      />,
    );
    const ws = lastWs();
    act(() => ws.open());
    expect(ws.sentJson()).toContainEqual({ type: "text", text: "убери гречку в среду" });
  });

  it("sends text turns over the socket and renders the reply bubble", async () => {
    renderWithProviders(
      <VoiceSheet workspaceId="space-1" screen="week" week="2026-12-14" currentUserId="user-1" onClose={() => undefined} />,
    );
    const ws = lastWs();
    act(() => ws.open());
    fireEvent.change(screen.getByLabelText("Текст просьбы"), { target: { value: "что купить?" } });
    fireEvent.click(screen.getByRole("button", { name: "Отправить" }));
    expect(ws.sentJson()).toContainEqual({ type: "text", text: "что купить?" });

    emitWs({ type: "CUSTOM", name: "transcript_final", value: { text: "что купить?" } });
    emitWs({ type: "RUN_STARTED", threadId: "t1", runId: "r1" });
    emitWs({ type: "TEXT_MESSAGE_START", messageId: "m1" });
    emitWs({ type: "TEXT_MESSAGE_CONTENT", messageId: "m1", delta: "Молоко и яйца." });
    emitWs({ type: "TEXT_MESSAGE_END", messageId: "m1" });
    emitWs({ type: "RUN_FINISHED", threadId: "t1", runId: "r1" });

    expect(await screen.findByText("Молоко и яйца.")).toBeInTheDocument();
    // A completed user turn stays a plain full-text bubble: no collapsed
    // preview, no avatar.
    expect(screen.getAllByText("что купить?").length).toBeGreaterThan(0);
    expect(document.querySelector(".food-voice__userwrap, .food-voice__avatar")).toBeNull();
  });

  it("falls back to the one-shot WAV when the socket is down, and keeps the transcript editable after errors", async () => {
    const FakeAudioContext = installFakeAudioContext();
    const holder = window as unknown as { AudioContext?: unknown };
    const proposal = makeShopProposal();
    const fetchMock = vi.fn<(url: string, init?: RequestInit) => Promise<Response>>(async () =>
      sseResponse([
        `event: transcript\ndata: ${JSON.stringify({ text: "надо купить молоко" })}\n\n`,
        `event: proposal\ndata: ${JSON.stringify(proposal)}\n\n`,
      ]),
    );
    vi.stubGlobal("fetch", fetchMock);
    try {
      renderWithProviders(<VoiceMic workspaceId="space-1" screen="shop" week="2026-12-14" />);
      fireEvent.click(screen.getByRole("button", { name: "Голосовой ввод" }));
      const ws = lastWs();
      act(() => ws.fail());
      expect(await screen.findByRole("button", { name: "Стоп" })).toBeInTheDocument();
      feedAudioFrame(FakeAudioContext, 0.1);
      fireEvent.click(screen.getByRole("button", { name: "Стоп" }));
      expect(await screen.findByText("Добавлю молоко в список покупок.")).toBeInTheDocument();
      const sent = JSON.parse(String(fetchMock.mock.calls[0]?.[1]?.body ?? "{}")) as Record<string, unknown>;
      expect(sent.mime).toBe("audio/wav");
      expect(typeof sent.audio_base64).toBe("string");
    } finally {
      delete holder.AudioContext;
    }
  });

  it("auto-stops after 2 s of silence following speech", async () => {
    const FakeAudioContext = installFakeAudioContext();
    const holder = window as unknown as { AudioContext?: unknown };
    try {
      renderWithProviders(<VoiceMic workspaceId="space-1" screen="week" week="2026-12-14" />);
      fireEvent.click(screen.getByRole("button", { name: "Голосовой ввод" }));
      const ws = lastWs();
      act(() => ws.open());
      expect(await screen.findByRole("button", { name: "Стоп" })).toBeInTheDocument();
      for (let i = 0; i < 25; i++) {
        feedAudioFrame(FakeAudioContext, 0);
      }
      expect(screen.getByRole("button", { name: "Стоп" })).toBeInTheDocument();
      feedAudioFrame(FakeAudioContext, 0.5);
      for (let i = 0; i < 19; i++) {
        feedAudioFrame(FakeAudioContext, 0);
      }
      expect(screen.getByRole("button", { name: "Стоп" })).toBeInTheDocument();
      feedAudioFrame(FakeAudioContext, 0);
      await waitFor(() => expect(ws.sentJson().some((m) => m.type === "stop")).toBe(true));
      expect(await screen.findByText("Думаю…")).toBeInTheDocument();
    } finally {
      delete holder.AudioContext;
    }
  });

  it("interrupt sends cancel and keeps the arrived bubbles", async () => {
    const FakeAudioContext = installFakeAudioContext();
    const holder = window as unknown as { AudioContext?: unknown };
    try {
      renderWithProviders(<VoiceMic workspaceId="space-1" screen="week" week="2026-12-14" />);
      fireEvent.click(screen.getByRole("button", { name: "Голосовой ввод" }));
      const ws = lastWs();
      act(() => ws.open());
      expect(await screen.findByRole("button", { name: "Стоп" })).toBeInTheDocument();
      feedAudioFrame(FakeAudioContext, 0.5);
      fireEvent.click(screen.getByRole("button", { name: "Стоп" }));
      emitWs({ type: "CUSTOM", name: "transcript_final", value: { text: "замени пятницу" } });
      emitWs({ type: "RUN_STARTED", threadId: "t1", runId: "r1" });
      emitWs({ type: "TEXT_MESSAGE_CONTENT", messageId: "m1", delta: "Заменю." });
      expect(await screen.findByText("Заменю.")).toBeInTheDocument();
      expect(screen.getByText("Отвечаю…")).toBeInTheDocument();
      fireEvent.click(screen.getByRole("button", { name: "Остановить" }));
      expect(ws.sentJson().some((m) => m.type === "cancel")).toBe(true);
      expect(screen.getByText("Нажмите микрофон и говорите")).toBeInTheDocument();
      expect(screen.getByText("Заменю.")).toBeInTheDocument();
    } finally {
      delete holder.AudioContext;
    }
  });

  it("shows a Russian error and keeps the transcript editable after RUN_ERROR", async () => {
    const FakeAudioContext = installFakeAudioContext();
    const holder = window as unknown as { AudioContext?: unknown };
    try {
      renderWithProviders(<VoiceMic workspaceId="space-1" screen="week" week="2026-12-14" />);
      fireEvent.click(screen.getByRole("button", { name: "Голосовой ввод" }));
      const ws = lastWs();
      act(() => ws.open());
      expect(await screen.findByRole("button", { name: "Стоп" })).toBeInTheDocument();
      feedAudioFrame(FakeAudioContext, 0.5);
      fireEvent.click(screen.getByRole("button", { name: "Стоп" }));
      emitWs({ type: "CUSTOM", name: "transcript_final", value: { text: "замени пятницу" } });
      emitWs({ type: "RUN_ERROR", message: "Ассистент недоступен. Попробуйте позже.", code: "agent_failed" });
      expect(await screen.findByText("Ассистент недоступен. Попробуйте позже.")).toBeInTheDocument();
      fireEvent.click(screen.getByRole("button", { name: "Поправить текст" }));
      expect(screen.getByLabelText("Текст просьбы")).toHaveValue("замени пятницу");
    } finally {
      delete holder.AudioContext;
    }
  });

  it("keeps the thread across turns (a second turn appends new bubbles)", async () => {
    renderWithProviders(
      <VoiceSheet workspaceId="space-1" screen="week" week="2026-12-14" currentUserId="user-1" onClose={() => undefined} />,
    );
    const ws = lastWs();
    act(() => ws.open());
    const turn = (user: string, assistant: string) => {
      fireEvent.change(screen.getByLabelText("Текст просьбы"), { target: { value: user } });
      fireEvent.click(screen.getByRole("button", { name: "Отправить" }));
      emitWs({ type: "CUSTOM", name: "transcript_final", value: { text: user } });
      emitWs({ type: "RUN_STARTED", threadId: "t1", runId: "r1" });
      emitWs({ type: "TEXT_MESSAGE_CONTENT", messageId: "m1", delta: assistant });
      emitWs({ type: "RUN_FINISHED", threadId: "t1", runId: "r1" });
    };
    turn("замени пятницу", "Заменю.");
    expect(await screen.findByText("Заменю.")).toBeInTheDocument();
    turn("а что купить?", "Молоко и яйца.");
    expect(await screen.findByText("Молоко и яйца.")).toBeInTheDocument();
    expect(screen.getByText("Заменю.")).toBeInTheDocument();
    expect(screen.getAllByText(/замени пятницу|а что купить\?/).length).toBeGreaterThan(0);
  });

  it("falls back to text when recording is unavailable", async () => {
    dropAudio();
    renderWithProviders(
      <VoiceSheet workspaceId="space-1" screen="home" week="2026-12-14" currentUserId="user-1" onClose={() => undefined} />,
    );
    const ws = lastWs();
    act(() => ws.open());
    fireEvent.change(screen.getByLabelText("Текст просьбы"), { target: { value: "что купить?" } });
    fireEvent.click(screen.getByRole("button", { name: "Отправить" }));
    expect(ws.sentJson()).toContainEqual({ type: "text", text: "что купить?" });
    installAudio();
  });

  it("shows elapsed time beyond 60 seconds and keeps recording (no cap)", async () => {
    const holder = window as unknown as { AudioContext?: unknown };
    delete holder.AudioContext;
    installAudio();
    vi.useFakeTimers();
    try {
      renderWithProviders(<VoiceMic workspaceId="space-1" screen="week" week="2026-12-14" />);
      fireEvent.click(screen.getByRole("button", { name: "Голосовой ввод" }));
      await act(async () => {
        await vi.advanceTimersByTimeAsync(0);
      });
      expect(screen.getByRole("button", { name: "Стоп" })).toBeInTheDocument();
      act(() => {
        vi.advanceTimersByTime(61_000);
      });
      expect(screen.getByText("1:01")).toBeInTheDocument();
    } finally {
      vi.useRealTimers();
    }
  });
});
