import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ReactElement } from "react";

import { HostContext } from "../../host/HostContext";
import { makeFakeHost } from "../../test/fakeHost";
import type { FoodProposal } from "../../api/client";
import { VoiceMic, VoiceSheet } from "./VoiceSheet";

const hoisted = vi.hoisted(() => {
  class FakeRoom {
    static instances: FakeRoom[] = [];
    static failStartAudio = false;
    static failMic = false;
    handlers = new Map<string, Array<(...args: unknown[]) => void>>();
    options: unknown;
    canPlaybackAudio = true;
    micEnabled = false;
    connect = vi.fn(async (url: string, token: string) => {
      void url;
      void token;
      return undefined;
    });
    disconnect = vi.fn(async () => undefined);
    startAudio = vi.fn(async () => {
      if (FakeRoom.failStartAudio) {
        throw new Error("autoplay blocked");
      }
    });
    localParticipant: {
      identity: string;
      setMicrophoneEnabled: ReturnType<typeof vi.fn>;
      publishData: ReturnType<typeof vi.fn>;
      trackPublications: Map<string, unknown>;
    };
    remoteParticipants = new Map<string, { identity: string; isAgent: boolean }>();

    constructor(options?: unknown) {
      this.options = options;
      const setMicrophoneEnabled = vi.fn(async (enabled: boolean) => {
        if (enabled && FakeRoom.failMic) {
          const err = new Error("denied");
          err.name = "NotAllowedError";
          throw err;
        }
        this.micEnabled = enabled;
        return enabled ? {} : undefined;
      });
      const publishData = vi.fn(async (...args: unknown[]) => {
        void args;
        return undefined;
      });
      this.localParticipant = { identity: "user-1", setMicrophoneEnabled, publishData, trackPublications: new Map() };
      FakeRoom.instances.push(this);
    }

    on(event: string, callback: (...args: unknown[]) => void) {
      const list = this.handlers.get(event) ?? [];
      list.push(callback);
      this.handlers.set(event, list);
      return this;
    }

    emit(event: string, ...args: unknown[]) {
      for (const callback of this.handlers.get(event) ?? []) {
        callback(...args);
      }
    }

    addAgent() {
      const agent = { identity: "agent-1", isAgent: true };
      this.remoteParticipants.set(agent.identity, agent);
      this.emit("participantConnected", agent);
    }
  }
  return {
    FakeRoom,
    livekit: true as boolean,
    getTitle: vi.fn(async (_path: string, init: { params: { path: { rid: string } } }) => ({
      data: { title: `Блюдо ${init.params.path.rid}` },
      error: null,
    })),
    RoomEvent: {
      TrackSubscribed: "trackSubscribed",
      TrackUnsubscribed: "trackUnsubscribed",
      ActiveSpeakersChanged: "activeSpeakersChanged",
      Reconnecting: "reconnecting",
      Reconnected: "reconnected",
      AudioPlaybackStatusChanged: "audioPlaybackStatusChanged",
      Disconnected: "disconnected",
      DataReceived: "dataReceived",
      ParticipantConnected: "participantConnected",
    },
    Track: { Kind: { Audio: "audio", Video: "video" } },
    session: {
      url: "wss://livekit.example",
      token: "header.payload.signature",
      room: "cublyverse-space-1-uuid",
      identity: "user-1",
      expires_at: "2026-12-17T10:10:00Z",
    },
  };
});

vi.mock("livekit-client", () => ({
  Room: hoisted.FakeRoom,
  RoomEvent: hoisted.RoomEvent,
  Track: hoisted.Track,
}));

vi.mock("../../auth/AuthProvider", () => ({
  useOptionalUser: () => ({ id: "user-1", features: { food_voice: true, livekit_voice: hoisted.livekit } }),
}));

vi.mock("../../api/client", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../../api/client")>();
  return { ...actual, api: { GET: hoisted.getTitle } };
});

function renderWithProviders(ui: ReactElement, host = makeFakeHost()) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return {
    host,
    ...render(
      <QueryClientProvider client={client}>
        <HostContext.Provider value={host}>{ui}</HostContext.Provider>
      </QueryClientProvider>,
    ),
  };
}

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

function latestRoom() {
  const room = hoisted.FakeRoom.instances[hoisted.FakeRoom.instances.length - 1];
  if (!room) {
    throw new Error("no LiveKit room created");
  }
  return room;
}

async function markAgentPresent(room: ReturnType<typeof latestRoom>) {
  act(() => {
    room.addAgent();
  });
  await waitFor(() => expect(room.localParticipant.publishData).toBeDefined());
}

function emitServer(room: InstanceType<typeof hoisted.FakeRoom>, value: unknown) {
  act(() => {
    room.emit(
      hoisted.RoomEvent.DataReceived,
      new TextEncoder().encode(JSON.stringify(value)),
      {},
      "reliable",
      "cublyverse.food.voice",
    );
  });
}

function published(room: ReturnType<typeof latestRoom>): Array<Record<string, unknown>> {
  return room.localParticipant.publishData.mock.calls.map((call) => {
    const bytes = call[0] as Uint8Array;
    return JSON.parse(new TextDecoder().decode(bytes)) as Record<string, unknown>;
  });
}

function publishedTopics(room: ReturnType<typeof latestRoom>): string[] {
  return room.localParticipant.publishData.mock.calls.map((call) => (call[1] as { topic?: string } | undefined)?.topic ?? "");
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
    apply_until: "2099-12-16T10:00:00Z",
    purge_at: "2027-01-13T10:00:00Z",
    updated_at: "2026-12-14T10:00:00Z",
    can_undo: false,
    undo_restored: 0,
    undo_skipped: [],
  } as FoodProposal;
}

beforeEach(() => {
  hoisted.livekit = true;
  hoisted.FakeRoom.instances = [];
  hoisted.FakeRoom.failStartAudio = false;
  hoisted.FakeRoom.failMic = false;
  Object.defineProperty(window.navigator, "onLine", { value: true, configurable: true });
  Object.defineProperty(window.navigator, "mediaDevices", {
    value: { getUserMedia: vi.fn().mockResolvedValue({ getTracks: () => [] }) },
    configurable: true,
  });
  Object.defineProperty(window, "RTCPeerConnection", {
    value: function FakeRTCPeerConnection() {},
    configurable: true,
    writable: true,
  });
  vi.stubGlobal("fetch", vi.fn(async () => jsonResponse(hoisted.session)));
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("VoiceMic", () => {
  it("is hidden without livekit_voice and disabled offline", () => {
    hoisted.livekit = false;
    const { unmount } = renderWithProviders(<VoiceMic workspaceId="space-1" screen="week" week="2026-12-14" />);
    expect(screen.queryByRole("button", { name: /Голосовой ввод/ })).not.toBeInTheDocument();
    unmount();
    hoisted.livekit = true;
    Object.defineProperty(window.navigator, "onLine", { value: false, configurable: true });
    renderWithProviders(<VoiceMic workspaceId="space-1" screen="week" week="2026-12-14" />);
    expect(screen.getByRole("button", { name: "Голосовой ввод (нужна сеть)" })).toBeDisabled();
    Object.defineProperty(window.navigator, "onLine", { value: true, configurable: true });
  });

  it("renders a round FAB without the Голосом text", () => {
    renderWithProviders(<VoiceMic workspaceId="space-1" screen="week" week="2026-12-14" variant="fab" />);
    const button = screen.getByRole("button", { name: "Голосовой ввод" });
    expect(button).toHaveClass("voice-mic--fab");
    expect(button).not.toHaveTextContent("Голосом");
  });
});

describe("VoiceSheet over LiveKit", () => {
  it("connects to LiveKit, enables the mic and plays agent audio", async () => {
    renderWithProviders(
      <VoiceSheet workspaceId="space-1" screen="week" week="2026-12-14" currentUserId="user-1" onClose={() => undefined} autoStart />,
    );
    expect(await screen.findByText("Слушаю…")).toBeInTheDocument();
    const fetchMock = globalThis.fetch as unknown as ReturnType<typeof vi.fn>;
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/v1/workspaces/space-1/food/voice/livekit");
    expect(JSON.parse(String(init.body))).toEqual({ screen: "week", week: "2026-12-14" });

    const room = latestRoom();
    expect(room.connect).toHaveBeenCalledWith(hoisted.session.url, hoisted.session.token);
    expect(room.startAudio).toHaveBeenCalled();
    expect(room.localParticipant.setMicrophoneEnabled).toHaveBeenCalledWith(
      true,
      expect.objectContaining({ echoCancellation: true, noiseSuppression: true, autoGainControl: true }),
    );

    const element = document.createElement("audio");
    const play = vi.fn(async () => undefined);
    element.play = play as unknown as HTMLMediaElement["play"];
    element.pause = vi.fn() as unknown as HTMLMediaElement["pause"];
    const track = {
      kind: "audio",
      attach: vi.fn(() => element),
      detach: vi.fn(() => [element]),
    };
    room.emit(hoisted.RoomEvent.TrackSubscribed, track, {}, { identity: "agent-1" });
    await waitFor(() => expect(element.isConnected).toBe(true));
    expect(element.style.display).toBe("none");
    expect(play).toHaveBeenCalled();
    expect(document.querySelector(".food-voice__audio audio")).toBe(element);
  });

  it("shows live transcript, reasoning, streamed answer and proposal card, then accepts an edited proposal over the data channel", async () => {
    renderWithProviders(
      <VoiceSheet workspaceId="space-1" screen="shop" week="2026-12-14" currentUserId="user-1" onClose={() => undefined} autoStart />,
    );
    expect(await screen.findByText("Слушаю…")).toBeInTheDocument();
    const room = latestRoom();
    await markAgentPresent(room);

    emitServer(room, { type: "CUSTOM", name: "transcript_partial", value: { text: "надо купить мо" } });
    expect(await screen.findByText("надо купить мо")).toBeInTheDocument();
    emitServer(room, { type: "CUSTOM", name: "transcript_final", value: { text: "надо купить молоко" } });
    emitServer(room, { type: "RUN_STARTED", threadId: "t1", runId: "r1" });
    emitServer(room, { type: "CUSTOM", name: "reasoning", value: { delta: "смотрю список покупок" } });
    emitServer(room, { type: "TOOL_CALL_START", toolCallId: "c1", toolCallName: "food_propose" });
    emitServer(room, { type: "TOOL_CALL_END", toolCallId: "c1" });
    emitServer(room, { type: "TEXT_MESSAGE_START", messageId: "m1" });
    emitServer(room, { type: "TEXT_MESSAGE_CONTENT", messageId: "m1", delta: "Добавлю молоко." });
    emitServer(room, { type: "CUSTOM", name: "proposal", value: makeShopProposal() });
    emitServer(room, { type: "RUN_FINISHED", threadId: "t1", runId: "r1" });

    expect(await screen.findByText("Добавлю молоко.")).toBeInTheDocument();
    expect(screen.getByText("Размышления")).toBeInTheDocument();
    expect(screen.getByText("смотрю список покупок")).toBeInTheDocument();
    expect(screen.getByText("Предлагаю изменения ✓")).toBeInTheDocument();
    expect(screen.queryByText(/food_propose/)).not.toBeInTheDocument();
    expect(document.querySelector(".cv-stepper__value")?.textContent).toContain("2");

    fireEvent.click(screen.getByRole("button", { name: "Увеличить: молоко" }));
    expect(document.querySelector(".cv-stepper__value")?.textContent).toContain("3");

    expect(screen.getByRole("region", { name: "Добавить в покупки?" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Добавить" }));
    await waitFor(() => {
      const accept = published(room).find((m) => m.type === "accept");
      expect(accept).toBeTruthy();
      const ops = accept?.ops as Array<Record<string, unknown>>;
      expect(accept?.proposal_id).toBe("p-9");
      expect(ops?.[0]?.qty).toBe(3);
      expect(publishedTopics(room)).toContain("cublyverse.food.voice.client");
    });
    emitServer(room, { type: "CUSTOM", name: "proposal_resolved", value: { proposal_id: "p-9", status: "applied" } });
    // The card stays and says what was done.
    expect(await screen.findByRole("region", { name: "Добавлено в покупки" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Добавить" })).not.toBeInTheDocument();
  });

  it("sends initialText as the first turn once connected without enabling the mic", async () => {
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
    await screen.findByText("Микрофон выключен");
    const room = latestRoom();
    // Data packets are not stored by LiveKit: the initial text waits for the
    // dispatched agent participant to appear in the room.
    expect(published(room)).toEqual([]);
    await markAgentPresent(room);
    await waitFor(() => expect(published(room)).toContainEqual({ type: "text", text: "убери гречку в среду" }));
    expect(room.localParticipant.setMicrophoneEnabled).not.toHaveBeenCalledWith(true);
  });

  it("sends typed turns over the data channel and renders the streamed reply", async () => {
    renderWithProviders(
      <VoiceSheet workspaceId="space-1" screen="week" week="2026-12-14" currentUserId="user-1" onClose={() => undefined} />,
    );
    await screen.findByText("Микрофон выключен");
    const room = latestRoom();
    await markAgentPresent(room);
    fireEvent.change(screen.getByLabelText("Текст просьбы"), { target: { value: "что купить?" } });
    fireEvent.click(screen.getByRole("button", { name: "Отправить" }));
    await waitFor(() => expect(published(room)).toContainEqual({ type: "text", text: "что купить?" }));

    emitServer(room, { type: "CUSTOM", name: "transcript_final", value: { text: "что купить?" } });
    emitServer(room, { type: "RUN_STARTED", threadId: "t1", runId: "r1" });
    emitServer(room, { type: "TEXT_MESSAGE_START", messageId: "m1" });
    emitServer(room, { type: "TEXT_MESSAGE_CONTENT", messageId: "m1", delta: "Молоко и яйца." });
    emitServer(room, { type: "TEXT_MESSAGE_END", messageId: "m1" });
    emitServer(room, { type: "RUN_FINISHED", threadId: "t1", runId: "r1" });

    expect(await screen.findByText("Молоко и яйца.")).toBeInTheDocument();
    expect(screen.getAllByText("что купить?").length).toBeGreaterThan(0);
  });

  it("toggles and interrupts the conversation, keeping arrived bubbles", async () => {
    renderWithProviders(
      <VoiceSheet workspaceId="space-1" screen="week" week="2026-12-14" currentUserId="user-1" onClose={() => undefined} autoStart />,
    );
    expect(await screen.findByText("Слушаю…")).toBeInTheDocument();
    const room = latestRoom();
    await markAgentPresent(room);

    fireEvent.click(screen.getByRole("button", { name: "Выключить микрофон" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Включить микрофон" })).toBeInTheDocument());
    expect(screen.getByText("Микрофон выключен")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Включить микрофон" }));
    await waitFor(() =>
      expect(room.localParticipant.setMicrophoneEnabled).toHaveBeenLastCalledWith(
        true,
        expect.objectContaining({ echoCancellation: true }),
      ),
    );

    emitServer(room, { type: "CUSTOM", name: "transcript_final", value: { text: "замени пятницу" } });
    emitServer(room, { type: "RUN_STARTED", threadId: "t1", runId: "r1" });
    emitServer(room, { type: "TEXT_MESSAGE_CONTENT", messageId: "m1", delta: "Заменю." });
    expect(await screen.findByText("Заменю.")).toBeInTheDocument();
    expect(screen.getByText("Отвечаю…")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Остановить" }));
    await waitFor(() => expect(published(room).some((m) => m.type === "cancel")).toBe(true));
    expect(await screen.findByText("Слушаю…")).toBeInTheDocument();
    expect(screen.getByText("Заменю.")).toBeInTheDocument();
  });

  it("keeps the chat usable when the microphone is denied", async () => {
    hoisted.FakeRoom.failMic = true;
    renderWithProviders(
      <VoiceSheet workspaceId="space-1" screen="week" week="2026-12-14" currentUserId="user-1" onClose={() => undefined} autoStart />,
    );
    expect(await screen.findByText(/Нет доступа к микрофону/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Включить микрофон" })).toBeInTheDocument();
    const room = latestRoom();
    await markAgentPresent(room);
    expect(room.disconnect).not.toHaveBeenCalled();
    fireEvent.change(screen.getByLabelText("Текст просьбы"), { target: { value: "что купить?" } });
    fireEvent.click(screen.getByRole("button", { name: "Отправить" }));
    await waitFor(() => expect(published(room)).toContainEqual({ type: "text", text: "что купить?" }));
  });

  it("shows a Russian error and retries a failed LiveKit session", async () => {
    hoisted.FakeRoom.instances = [];
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse({ code: "unavailable", message: "…" }, 503))
      .mockResolvedValueOnce(jsonResponse(hoisted.session));
    vi.stubGlobal("fetch", fetchMock);
    renderWithProviders(
      <VoiceSheet workspaceId="space-1" screen="week" week="2026-12-14" currentUserId="user-1" onClose={() => undefined} autoStart />,
    );
    expect(await screen.findByText("Голос не настроен на сервере. Попросите владельца включить голос.")).toBeInTheDocument();
    expect(hoisted.FakeRoom.instances).toHaveLength(0);
    fireEvent.click(screen.getByRole("button", { name: "Повторить" }));
    expect(await screen.findByText("Слушаю…")).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it("does not request a session while offline", async () => {
    Object.defineProperty(window.navigator, "onLine", { value: false, configurable: true });
    renderWithProviders(
      <VoiceSheet workspaceId="space-1" screen="week" week="2026-12-14" currentUserId="user-1" onClose={() => undefined} autoStart />,
    );
    expect(screen.getByText("Нужна сеть.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Начать разговор" })).toBeDisabled();
    expect(globalThis.fetch).not.toHaveBeenCalled();
  });

  it("explains Telegram Desktop's locked WebRTC/mic APIs without requesting a room", async () => {
    Object.defineProperty(window, "RTCPeerConnection", { value: undefined, configurable: true, writable: true });
    const openExternal = vi.fn();
    const host = makeFakeHost({ kind: "telegram", isTelegram: true, openExternal });
    const fetchMock = vi.fn();
    vi.stubGlobal("fetch", fetchMock);
    renderWithProviders(
      <VoiceSheet workspaceId="space-1" screen="week" week="2026-12-14" currentUserId="user-1" onClose={() => undefined} autoStart />,
      host,
    );

    expect(await screen.findByText(/встроенный браузер отключает микрофон и WebRTC/)).toBeInTheDocument();
    expect(screen.getByText("Голос недоступен")).toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();
    expect(hoisted.FakeRoom.instances).toHaveLength(0);
    fireEvent.click(screen.getByRole("button", { name: "Открыть в браузере" }));
    expect(openExternal).toHaveBeenCalledWith(window.location.href);
    expect(screen.queryByLabelText("Текст просьбы")).not.toBeInTheDocument();
  });

  it("disconnects and detaches audio on unmount", async () => {
    const { unmount } = renderWithProviders(
      <VoiceSheet workspaceId="space-1" screen="week" week="2026-12-14" currentUserId="user-1" onClose={() => undefined} autoStart />,
    );
    expect(await screen.findByText("Слушаю…")).toBeInTheDocument();
    const room = latestRoom();
    unmount();
    expect(room.localParticipant.setMicrophoneEnabled).toHaveBeenLastCalledWith(false);
    expect(room.disconnect).toHaveBeenCalled();
  });
});
