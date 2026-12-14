import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { ReactElement } from "react";

import { HostContext } from "../../host/HostContext";
import { makeFakeHost } from "../../test/fakeHost";
import type { FoodProposal } from "../../api/client";
import { VoiceMic, VoiceSheet } from "./VoiceSheet";
import { useApplyFoodProposal } from "./data";

const hoisted = vi.hoisted(() => ({
  voice: true as boolean,
  getTitle: vi.fn(async (_path: string, init: { params: { path: { rid: string } } }) => ({
    data: { title: `Блюдо ${init.params.path.rid}` },
    error: null,
  })),
}));

vi.mock("../../auth/AuthProvider", () => ({
  useOptionalUser: () => ({ id: "user-1", features: { food_voice: hoisted.voice } }),
}));

vi.mock("../../api/client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../api/client")>();
  return { ...actual, api: { GET: hoisted.getTitle } };
});

vi.mock("./data", async (importOriginal) => {
  const actual = await importOriginal<typeof import("./data")>();
  const mutation = () => ({ mutateAsync: vi.fn().mockResolvedValue({}), isPending: false });
  return {
    ...actual,
    useApplyFoodProposal: vi.fn(mutation),
    useRejectFoodProposal: vi.fn(mutation),
    useApplyFoodProposalPersonal: vi.fn(mutation),
    useDropFoodProposalPersonal: vi.fn(mutation),
  };
});

const applyMock = vi.mocked(useApplyFoodProposal);

function makeProposal(): FoodProposal {
  return {
    id: "p-9",
    workspace_id: "space-1",
    author_id: "user-1",
    author_name: "Аня",
    source: "voice",
    screen: "week",
    transcript: "замени пятницу",
    explanation: "Заменю ужин пятницы на плов.",
    ops: [{ op: "plan.set", day: "2026-12-18", slot: "dinner", recipe_id: "recipe-2", expect_recipe_id: null, servings: 2 }],
    memories: [{ text: "плов нравится", tags: [] }],
    status: "pending",
    personal_status: "none",
    error: { code: "", op_index: null, reason: "" },
    created_at: "2026-12-14T10:00:00Z",
    apply_until: "2026-12-16T10:00:00Z",
    purge_at: "2027-01-13T10:00:00Z",
    updated_at: "2026-12-14T10:00:00Z",
  };
}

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

beforeEach(() => {
  hoisted.voice = true;
  installAudio();
  vi.unstubAllGlobals();
  const holder = window as unknown as { MediaRecorder?: unknown };
  if (!holder.MediaRecorder) {
    installAudio();
  }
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
});

describe("VoiceMic fab variant", () => {
  it("renders a round FAB without the Голосом text", () => {
    renderWithProviders(<VoiceMic workspaceId="space-1" screen="week" week="2026-12-14" variant="fab" />);
    const button = screen.getByRole("button", { name: "Голосовой ввод" });
    expect(button).toHaveClass("voice-mic--fab");
    expect(button).not.toHaveTextContent("Голосом");
  });
});

describe("VoiceSheet", () => {
  it("records, shows the transcript first and confirms the proposal", async () => {
    const proposal = makeProposal();
    const fetchMock = vi.fn<(url: string, init: RequestInit) => Promise<Response>>(async () =>
      sseResponse([
        `event: transcript\ndata: ${JSON.stringify({ text: "замени пятницу" })}\n\n`,
        `event: proposal\ndata: ${JSON.stringify(proposal)}\n\n`,
      ]),
    );
    vi.stubGlobal("fetch", fetchMock);
    const apply = vi.fn().mockResolvedValue({});
    applyMock.mockReturnValue({ mutateAsync: apply, isPending: false } as unknown as ReturnType<typeof useApplyFoodProposal>);
    renderWithProviders(<VoiceMic workspaceId="space-1" screen="week" week="2026-12-14" />);
    fireEvent.click(screen.getByRole("button", { name: "Голосовой ввод" }));
    // The sheet opens idle (thread empty, orb hint); the big mic starts the turn.
    expect(screen.getByText("Нажмите микрофон и говорите")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Начать запись" }));
    expect(await screen.findByRole("button", { name: "Стоп" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Стоп" }));
    // The transcript arrives as the user bubble with the proposal card at the turn end.
    expect((await screen.findAllByText("замени пятницу")).some((node) => node.classList.contains("food-voice__bubble--user"))).toBe(true);
    expect(await screen.findByText("План, 18 дек. Ужин: пусто → Блюдо recipe-2, 2 порции")).toBeInTheDocument();
    const sent = JSON.parse(String(fetchMock.mock.calls[0]?.[1]?.body ?? "{}")) as Record<string, unknown>;
    expect(typeof sent.audio_base64).toBe("string");
    expect(sent.mime).toBe("audio/webm;codecs=opus");
    fireEvent.click(screen.getByRole("button", { name: "Применить" }));
    await waitFor(() => expect(apply).toHaveBeenCalledWith({
      params: { path: { id: "space-1", pid: "p-9" } },
      body: { skip_memories: [] },
    }));
    // Applying the proposal keeps the sheet open (back to the idle orb, ready
    // for the next turn) instead of closing it.
    await waitFor(() => expect(screen.queryByRole("button", { name: "Стоп" })).not.toBeInTheDocument());
    expect(screen.getByRole("button", { name: "Начать запись" })).toBeInTheDocument();
    expect(screen.getByText("Нажмите микрофон и говорите")).toBeInTheDocument();
  });

  it("shows recognition errors in Russian and resends corrected text", async () => {
    const fetchMock = vi.fn<(url: string, init: RequestInit) => Promise<Response>>(async () => sseResponse([`event: error\ndata: ${JSON.stringify({ code: "stt_failed" })}\n\n`]));
    vi.stubGlobal("fetch", fetchMock);
    renderWithProviders(
      <VoiceSheet workspaceId="space-1" screen="shop" week="2026-12-14" currentUserId="user-1" onClose={() => undefined} />,
    );
    fireEvent.click(screen.getByRole("button", { name: "Начать запись" }));
    expect(await screen.findByRole("button", { name: "Стоп" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Стоп" }));
    expect(await screen.findByText("Не удалось распознать речь. Запишите заново или введите текст.")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Записать заново" }));
    expect(await screen.findByRole("button", { name: "Стоп" })).toBeInTheDocument();
  });

  it("falls back to text when recording is unavailable", async () => {
    dropAudio();
    const replyFetch = vi.fn<(url: string, init: RequestInit) => Promise<Response>>(async () => sseResponse([`event: reply\ndata: ${JSON.stringify({ text: "Ничего менять не нужно." })}\n\n`]));
    vi.stubGlobal("fetch", replyFetch);
    renderWithProviders(
      <VoiceSheet workspaceId="space-1" screen="home" week="2026-12-14" currentUserId="user-1" onClose={() => undefined} />,
    );
    expect(await screen.findByText(/Запись не поддерживается/)).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Текст просьбы"), { target: { value: "что купить?" } });
    fireEvent.click(screen.getByRole("button", { name: "Отправить" }));
    expect(await screen.findByText("Ничего менять не нужно.")).toBeInTheDocument();
    const sent = JSON.parse(String(replyFetch.mock.calls[0]?.[1]?.body ?? "{}")) as Record<string, unknown>;
    expect(sent.text).toBe("что купить?");
    expect(sent.audio_base64).toBeUndefined();
    installAudio();
  });

  it("streams PCM with live partials when WebAudio is available", async () => {
    const holder = window as unknown as { AudioContext?: unknown };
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
    holder.AudioContext = FakeAudioContext;
    const frame = () => {
      FakeAudioContext.lastProcessor?.onaudioprocess?.({
        inputBuffer: { getChannelData: () => new Float32Array(4800).fill(0.1) },
      });
    };

    const proposal = makeProposal();
    const releaseRef: { fn: (() => void) | null } = { fn: null };
    const encoder = new TextEncoder();
    const fetchMock = vi.fn<(url: string, init: RequestInit) => Promise<Response>>((url) => {
      if (!url.includes("/food/voice/stream")) {
        return Promise.reject(new Error(`unexpected url ${url}`));
      }
      const body = new ReadableStream<Uint8Array>({
        start(controller) {
          controller.enqueue(encoder.encode(`${JSON.stringify({ type: "partial", text: "замени пят" })}\n`));
          releaseRef.fn = () => {
            controller.enqueue(
              encoder.encode(
                [
                  JSON.stringify({ type: "transcript", text: "замени пятницу" }),
                  JSON.stringify({ type: "reply_delta", text: "Заменю." }),
                  JSON.stringify({ type: "done", outcome: { transcript: "замени пятницу", reply: "Заменю.", proposal } }),
                ].join("\n") + "\n",
              ),
            );
            controller.close();
          };
        },
      });
      return Promise.resolve(new Response(body, { status: 200, headers: { "Content-Type": "application/x-ndjson" } }));
    });
    vi.stubGlobal("fetch", fetchMock);
    try {
      renderWithProviders(<VoiceMic workspaceId="space-1" screen="week" week="2026-12-14" />);
      fireEvent.click(screen.getByRole("button", { name: "Голосовой ввод" }));
      fireEvent.click(screen.getByRole("button", { name: "Начать запись" }));
      // The cumulative partial renders inside the live user bubble.
      expect(await screen.findByText("замени пят")).toBeInTheDocument();
      frame();
      fireEvent.click(screen.getByRole("button", { name: "Стоп" }));
      releaseRef.fn?.();
      expect(await screen.findByText("План, 18 дек. Ужин: пусто → Блюдо recipe-2, 2 порции")).toBeInTheDocument();
      expect(String(fetchMock.mock.calls[0]?.[0])).toContain("/food/voice/stream");
    } finally {
      delete holder.AudioContext;
    }
  });

  it("renders reasoning/tool feed lines and keeps the transcript editable after a stream error", async () => {
    const holder = window as unknown as { AudioContext?: unknown };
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
    holder.AudioContext = FakeAudioContext;
    const encoder = new TextEncoder();
    const releases: Array<() => void> = [];
    const fetchMock = vi.fn<(url: string, init: RequestInit) => Promise<Response>>((url) => {
      if (!url.includes("/food/voice/stream")) {
        return Promise.reject(new Error(`unexpected url ${url}`));
      }
      const body = new ReadableStream<Uint8Array>({
        start(controller) {
          const emit = (lines: string[]) => controller.enqueue(encoder.encode(lines.join("\n") + "\n"));
          releases.push(() =>
            emit([
              JSON.stringify({ type: "transcript", text: "замени пятницу" }),
              JSON.stringify({ type: "reasoning", text: "смотрю контекст" }),
              JSON.stringify({ type: "tool", name: "food_plan", args: `{"day":"2026-12-18"}` }),
            ]),
          );
          releases.push(() => {
            emit([JSON.stringify({ type: "error", stage: "agent", code: "agent_failed" })]);
            controller.close();
          });
        },
      });
      return Promise.resolve(new Response(body, { status: 200, headers: { "Content-Type": "application/x-ndjson" } }));
    });
    vi.stubGlobal("fetch", fetchMock);
    try {
      renderWithProviders(<VoiceMic workspaceId="space-1" screen="week" week="2026-12-14" />);
      fireEvent.click(screen.getByRole("button", { name: "Голосовой ввод" }));
      // The mic flow starts listening as soon as the sheet opens.
      expect(await screen.findByRole("button", { name: "Стоп" })).toBeInTheDocument();
      FakeAudioContext.lastProcessor?.onaudioprocess?.({
        inputBuffer: { getChannelData: () => new Float32Array(4800).fill(0.1) },
      });
      fireEvent.click(screen.getByRole("button", { name: "Стоп" }));
      releases[0]?.();
      expect(await screen.findByText(/смотрю контекст/)).toBeInTheDocument();
      expect(screen.getByText(/⚙ food_plan/)).toBeInTheDocument();
      releases[1]?.();
      expect(await screen.findByText(/Этап: агент/)).toBeInTheDocument();
      // The transcript survived the agent-stage failure and stays editable.
      fireEvent.click(screen.getByRole("button", { name: "Поправить текст" }));
      expect(await screen.findByLabelText("Текст просьбы")).toHaveValue("замени пятницу");
    } finally {
      delete holder.AudioContext;
    }
  });

  it("falls back to the one-shot WAV when the stream upload fails", async () => {
    const holder = window as unknown as { AudioContext?: unknown };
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
    holder.AudioContext = FakeAudioContext;

    const proposal = makeProposal();
    const fetchMock = vi.fn<(url: string, init: RequestInit) => Promise<Response>>((url) => {
      if (url.includes("/food/voice/stream")) {
        return Promise.reject(new TypeError("duplex is not supported"));
      }
      return Promise.resolve(
        sseResponse([
          `event: transcript\ndata: ${JSON.stringify({ text: "замени пятницу" })}\n\n`,
          `event: proposal\ndata: ${JSON.stringify(proposal)}\n\n`,
        ]),
      );
    });
    vi.stubGlobal("fetch", fetchMock);
    try {
      renderWithProviders(<VoiceMic workspaceId="space-1" screen="week" week="2026-12-14" />);
      fireEvent.click(screen.getByRole("button", { name: "Голосовой ввод" }));
      fireEvent.click(screen.getByRole("button", { name: "Начать запись" }));
      expect(await screen.findByRole("button", { name: "Стоп" })).toBeInTheDocument();
      await waitFor(() => expect(FakeAudioContext.lastProcessor).not.toBeNull());
      FakeAudioContext.lastProcessor?.onaudioprocess?.({
        inputBuffer: { getChannelData: () => new Float32Array(4800).fill(0.1) },
      });
      fireEvent.click(screen.getByRole("button", { name: "Стоп" }));
      expect(await screen.findByText("План, 18 дек. Ужин: пусто → Блюдо recipe-2, 2 порции")).toBeInTheDocument();
      const oneShot = fetchMock.mock.calls.find(([url]) => url.includes("/food/voice") && !url.includes("/stream"));
      const sent = JSON.parse(String(oneShot?.[1]?.body ?? "{}")) as Record<string, unknown>;
      expect(sent.mime).toBe("audio/wav");
      expect(typeof sent.audio_base64).toBe("string");
    } finally {
      delete holder.AudioContext;
    }
  });

  it("auto-stops after 2 s of silence following speech and closes the upload", async () => {
    const FakeAudioContext = installFakeAudioContext();
    const holder = window as unknown as { AudioContext?: unknown };
    const proposal = makeProposal();
    const encoder = new TextEncoder();
    const releases: Array<() => void> = [];
    let uploadClosed = false;
    const fetchMock = vi.fn<(url: string, init: RequestInit) => Promise<Response>>((url, init) => {
      if (!url.includes("/food/voice/stream")) {
        return Promise.reject(new Error(`unexpected url ${url}`));
      }
      // Drain the upload body: its close proves the stream was closed.
      const body = init.body as ReadableStream<Uint8Array>;
      void (async () => {
        const reader = body.getReader();
        for (;;) {
          const { done } = await reader.read();
          if (done) {
            uploadClosed = true;
            break;
          }
        }
      })();
      const responseBody = new ReadableStream<Uint8Array>({
        start(controller) {
          const emit = (line: unknown) => controller.enqueue(encoder.encode(JSON.stringify(line) + "\n"));
          emit({ type: "partial", text: "замени" });
          releases.push(() => emit({ type: "partial", text: "замени пятницу" }));
          releases.push(() => {
            emit({ type: "transcript", text: "замени пятницу" });
            emit({ type: "done", outcome: { transcript: "замени пятницу", reply: "Заменю.", proposal } });
            controller.close();
          });
        },
      });
      return Promise.resolve(new Response(responseBody, { status: 200, headers: { "Content-Type": "application/x-ndjson" } }));
    });
    vi.stubGlobal("fetch", fetchMock);
    try {
      renderWithProviders(<VoiceMic workspaceId="space-1" screen="week" week="2026-12-14" />);
      fireEvent.click(screen.getByRole("button", { name: "Голосовой ввод" }));
      fireEvent.click(screen.getByRole("button", { name: "Начать запись" }));
      expect(await screen.findByRole("button", { name: "Стоп" })).toBeInTheDocument();
      // Silence before any speech never auto-stops (2.5 s of it here).
      for (let i = 0; i < 25; i++) {
        feedAudioFrame(FakeAudioContext, 0);
      }
      expect(screen.getByRole("button", { name: "Стоп" })).toBeInTheDocument();
      // Speech, then 1.9 s of silence: still recording.
      feedAudioFrame(FakeAudioContext, 0.5);
      for (let i = 0; i < 19; i++) {
        feedAudioFrame(FakeAudioContext, 0);
      }
      expect(screen.getByRole("button", { name: "Стоп" })).toBeInTheDocument();
      // The 20th silent frame completes 2.0 s: auto-stop without a tap.
      feedAudioFrame(FakeAudioContext, 0);
      expect(await screen.findByText("Думаю…")).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Стоп" })).not.toBeInTheDocument();
      await waitFor(() => expect(uploadClosed).toBe(true));
      // Cumulative partials replace the live bubble wholesale.
      expect(await screen.findByText("замени")).toBeInTheDocument();
      act(() => releases[0]?.());
      expect(await screen.findByText("замени пятницу")).toBeInTheDocument();
      expect(screen.queryByText("замени")).not.toBeInTheDocument();
      act(() => releases[1]?.());
      expect(await screen.findByText("План, 18 дек. Ужин: пусто → Блюдо recipe-2, 2 порции")).toBeInTheDocument();
    } finally {
      delete holder.AudioContext;
    }
  });

  it("shows elapsed time beyond 60 seconds and keeps recording (no cap)", async () => {
    const holder = window as unknown as { AudioContext?: unknown };
    delete holder.AudioContext;
    installAudio();
    const fetchMock = vi.fn<(url: string, init: RequestInit) => Promise<Response>>(async () => {
      throw new Error("recording must not stop at 60 s");
    });
    vi.stubGlobal("fetch", fetchMock);
    vi.useFakeTimers();
    try {
      renderWithProviders(<VoiceMic workspaceId="space-1" screen="week" week="2026-12-14" />);
      fireEvent.click(screen.getByRole("button", { name: "Голосовой ввод" }));
      fireEvent.click(screen.getByRole("button", { name: "Начать запись" }));
      // Let the getUserMedia promise resolve and the recorder start.
      await act(async () => {
        await vi.advanceTimersByTimeAsync(0);
      });
      expect(screen.getByRole("button", { name: "Стоп" })).toBeInTheDocument();
      act(() => {
        vi.advanceTimersByTime(61_000);
      });
      // The small timer under the orb shows elapsed time only (no «/ 1:00» cap).
      expect(screen.getByText("1:01")).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Стоп" })).toBeInTheDocument();
      expect(fetchMock).not.toHaveBeenCalled();
    } finally {
      vi.useRealTimers();
    }
  });

  it("shows a Russian text when the server is unreachable", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response("no", { status: 500 })));
    renderWithProviders(
      <VoiceSheet workspaceId="space-1" screen="week" week="2026-12-14" currentUserId="user-1" onClose={() => undefined} />,
    );
    fireEvent.click(screen.getByRole("button", { name: "Начать запись" }));
    expect(await screen.findByRole("button", { name: "Стоп" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Стоп" }));
    expect(await screen.findByText("Нет связи с сервером. Проверьте сеть и попробуйте снова.")).toBeInTheDocument();
  });

  it("goes idle → recording with the listening orb state and label", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => sseResponse([`event: reply\ndata: ${JSON.stringify({ text: "Хорошо." })}\n\n`])),
    );
    renderWithProviders(
      <VoiceSheet workspaceId="space-1" screen="week" week="2026-12-14" currentUserId="user-1" onClose={() => undefined} />,
    );
    // The sheet renders in a portal: query the document, not the render container.
    expect(document.querySelector(".food-voice__orb--idle")).not.toBeNull();
    expect(screen.getByText("Нажмите микрофон и говорите")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Начать запись" }));
    expect(await screen.findByRole("button", { name: "Стоп" })).toBeInTheDocument();
    expect(document.querySelector(".food-voice__orb--listening")).not.toBeNull();
    expect(screen.getByText("Слушаю…")).toBeInTheDocument();
  });

  it("streams reply_delta into the assistant bubble (answering orb) and interrupt aborts the fetch", async () => {
    const FakeAudioContext = installFakeAudioContext();
    const holder = window as unknown as { AudioContext?: unknown };
    const encoder = new TextEncoder();
    const releases: Array<() => void> = [];
    let capturedSignal: AbortSignal | null = null;
    const fetchMock = vi.fn<(url: string, init: RequestInit) => Promise<Response>>((url, init) => {
      if (!url.includes("/food/voice/stream")) {
        return Promise.reject(new Error(`unexpected url ${url}`));
      }
      capturedSignal = init.signal ?? null;
      const body = new ReadableStream<Uint8Array>({
        start(controller) {
          const emit = (line: unknown) => controller.enqueue(encoder.encode(JSON.stringify(line) + "\n"));
          releases.push(() => emit({ type: "transcript", text: "замени пятницу" }));
          releases.push(() => emit({ type: "reply_delta", text: "Заменю." }));
        },
      });
      return Promise.resolve(new Response(body, { status: 200, headers: { "Content-Type": "application/x-ndjson" } }));
    });
    vi.stubGlobal("fetch", fetchMock);
    try {
      renderWithProviders(<VoiceMic workspaceId="space-1" screen="week" week="2026-12-14" />);
      fireEvent.click(screen.getByRole("button", { name: "Голосовой ввод" }));
      fireEvent.click(screen.getByRole("button", { name: "Начать запись" }));
      expect(await screen.findByRole("button", { name: "Стоп" })).toBeInTheDocument();
      feedAudioFrame(FakeAudioContext, 0.5);
      fireEvent.click(screen.getByRole("button", { name: "Стоп" }));
      // Silence-stop moved the orb to the thinking state.
      expect(await screen.findByText("Думаю…")).toBeInTheDocument();
      act(() => releases[0]?.());
      expect(await screen.findByText("замени пятницу")).toBeInTheDocument();
      act(() => releases[1]?.());
      // reply_delta streams token-by-token into the assistant bubble.
      expect(await screen.findByText("Заменю.")).toBeInTheDocument();
      expect(screen.getByText("Отвечаю…")).toBeInTheDocument();
      expect(document.querySelector(".food-voice__orb--answering")).not.toBeNull();
      // Interrupt: the square stop aborts the in-flight fetch and keeps both
      // bubbles in the thread, back at the idle orb.
      fireEvent.click(screen.getByRole("button", { name: "Остановить" }));
      await waitFor(() => expect(capturedSignal?.aborted).toBe(true));
      expect(screen.getByText("Нажмите микрофон и говорите")).toBeInTheDocument();
      expect(screen.getByText("замени пятницу")).toBeInTheDocument();
      expect(screen.getByText("Заменю.")).toBeInTheDocument();
    } finally {
      delete holder.AudioContext;
    }
  });

  it("keeps the thread across turns: a second utterance appends a new bubble pair", async () => {
    const proposal = makeProposal();
    let calls = 0;
    const fetchMock = vi.fn<(url: string, init: RequestInit) => Promise<Response>>(async () => {
      calls += 1;
      if (calls === 1) {
        return sseResponse([
          `event: transcript\ndata: ${JSON.stringify({ text: "замени пятницу" })}\n\n`,
          `event: proposal\ndata: ${JSON.stringify(proposal)}\n\n`,
        ]);
      }
      return sseResponse([
        `event: transcript\ndata: ${JSON.stringify({ text: "а что купить?" })}\n\n`,
        `event: reply\ndata: ${JSON.stringify({ text: "Молоко и яйца." })}\n\n`,
      ]);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWithProviders(<VoiceMic workspaceId="space-1" screen="week" week="2026-12-14" />);
    fireEvent.click(screen.getByRole("button", { name: "Голосовой ввод" }));
    fireEvent.click(screen.getByRole("button", { name: "Начать запись" }));
    expect(await screen.findByRole("button", { name: "Стоп" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Стоп" }));
    expect(await screen.findByText("План, 18 дек. Ужин: пусто → Блюдо recipe-2, 2 порции")).toBeInTheDocument();
    // Second turn from the idle orb: new bubbles append, the first turn
    // (including its proposal card) stays in the thread.
    fireEvent.click(screen.getByRole("button", { name: "Начать запись" }));
    expect(await screen.findByRole("button", { name: "Стоп" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Стоп" }));
    expect((await screen.findAllByText("а что купить?")).some((node) => node.classList.contains("food-voice__bubble--user"))).toBe(true);
    expect(await screen.findByText("Молоко и яйца.")).toBeInTheDocument();
    expect(screen.getAllByText("замени пятницу").length).toBeGreaterThan(0);
    expect(screen.getByText("План, 18 дек. Ужин: пусто → Блюдо recipe-2, 2 порции")).toBeInTheDocument();
  });
});
