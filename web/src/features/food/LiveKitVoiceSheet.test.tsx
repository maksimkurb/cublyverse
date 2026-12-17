import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { ReactElement } from "react";

import { HostContext } from "../../host/HostContext";
import { makeFakeHost } from "../../test/fakeHost";
import { LiveKitVoiceSheet } from "./LiveKitVoiceSheet";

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
      trackPublications: Map<string, unknown>;
    };

    constructor(options?: unknown) {
      this.options = options;
      const setMicrophoneEnabled = vi.fn(async (enabled: boolean) => {
        if (FakeRoom.failMic) {
          const err = new Error("denied");
          err.name = "NotAllowedError";
          throw err;
        }
        this.micEnabled = enabled;
        return enabled ? {} : undefined;
      });
      this.localParticipant = { identity: "user-1", setMicrophoneEnabled, trackPublications: new Map() };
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
  }
  return {
    FakeRoom,
    RoomEvent: {
      TrackSubscribed: "trackSubscribed",
      TrackUnsubscribed: "trackUnsubscribed",
      ActiveSpeakersChanged: "activeSpeakersChanged",
      Reconnecting: "reconnecting",
      Reconnected: "reconnected",
      AudioPlaybackStatusChanged: "audioPlaybackStatusChanged",
      Disconnected: "disconnected",
    },
    Track: { Kind: { Audio: "audio", Video: "video" } },
    session: {
      url: "wss://livekit.example",
      token: "header.payload.signature",
      room: "room-123",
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
  useOptionalUser: () => ({ id: "user-1", features: { food_voice: false, livekit_voice: true } }),
}));

function renderSheet(ui: ReactElement) {
  const host = makeFakeHost();
  return render(
    <HostContext.Provider value={host}>{ui}</HostContext.Provider>,
  );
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

function makeRemoteTrack() {
  const element = document.createElement("audio");
  const play = vi.fn(async () => undefined);
  element.play = play as unknown as HTMLMediaElement["play"];
  element.pause = vi.fn() as unknown as HTMLMediaElement["pause"];
  const track = {
    kind: "audio",
    attach: vi.fn(() => element),
    detach: vi.fn(() => [element]),
  };
  return { track, element, play };
}

beforeEach(() => {
  hoisted.FakeRoom.instances = [];
  hoisted.FakeRoom.failStartAudio = false;
  hoisted.FakeRoom.failMic = false;
  Object.defineProperty(window.navigator, "onLine", { value: true, configurable: true });
  Object.defineProperty(window.navigator, "mediaDevices", {
    value: { getUserMedia: vi.fn().mockResolvedValue({ getTracks: () => [] }) },
    configurable: true,
  });
  vi.stubGlobal("fetch", vi.fn(async () => jsonResponse(hoisted.session)));
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("LiveKitVoiceSheet", () => {
  it("connects on open, publishes the mic, plays agent audio, toggles the mic and cleans up on close", async () => {
    const onLegacy = vi.fn();
    const { unmount } = renderSheet(
      <LiveKitVoiceSheet
        workspaceId="space-1"
        screen="week"
        week="2026-12-14"
        autoStart
        onClose={() => undefined}
        onUseLegacy={onLegacy}
      />,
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
    expect(room.localParticipant.setMicrophoneEnabled).toHaveBeenCalledWith(true);

    const { track, element, play } = makeRemoteTrack();
    room.emit(hoisted.RoomEvent.TrackSubscribed, track, {}, { identity: "agent-1" });
    await waitFor(() => expect(element.isConnected).toBe(true));
    expect(element.style.display).toBe("none");
    expect(play).toHaveBeenCalled();
    expect(document.querySelector(".food-voice__audio audio")).toBe(element);

    room.emit(hoisted.RoomEvent.ActiveSpeakersChanged, [{ identity: "agent-1" }]);
    expect(await screen.findByText("Ассистент отвечает…")).toBeInTheDocument();
    room.emit(hoisted.RoomEvent.ActiveSpeakersChanged, [{ identity: "user-1" }]);
    expect(await screen.findByText("Слушаю…")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Выключить микрофон" }));
    await waitFor(() => expect(screen.getByRole("button", { name: "Включить микрофон" })).toBeInTheDocument());
    expect(room.localParticipant.setMicrophoneEnabled).toHaveBeenLastCalledWith(false);
    expect(screen.getByText("Микрофон выключен")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Включить микрофон" }));
    await waitFor(() => expect(room.localParticipant.setMicrophoneEnabled).toHaveBeenLastCalledWith(true));

    unmount();
    expect(room.localParticipant.setMicrophoneEnabled).toHaveBeenLastCalledWith(false);
    expect(room.disconnect).toHaveBeenCalled();
    expect(element.isConnected).toBe(false);
    expect(onLegacy).not.toHaveBeenCalled();
  });

  it("shows an unlock button when browser audio playback is blocked", async () => {
    hoisted.FakeRoom.failStartAudio = true;
    renderSheet(
      <LiveKitVoiceSheet
        workspaceId="space-1"
        screen="week"
        week="2026-12-14"
        autoStart
        onClose={() => undefined}
        onUseLegacy={() => undefined}
      />,
    );

    expect(await screen.findByText(/заблокировал воспроизведение/)).toBeInTheDocument();
    hoisted.FakeRoom.failStartAudio = false;
    fireEvent.click(screen.getByRole("button", { name: "Включить звук" }));
    await waitFor(() => expect(screen.queryByText(/заблокировал воспроизведение/)).not.toBeInTheDocument());
    expect(latestRoom().startAudio.mock.calls.length).toBeGreaterThan(1);
  });

  it("shows a Russian error when the microphone is denied and switches to the legacy dialog", async () => {
    hoisted.FakeRoom.failMic = true;
    const onLegacy = vi.fn();
    renderSheet(
      <LiveKitVoiceSheet
        workspaceId="space-1"
        screen="week"
        week="2026-12-14"
        autoStart
        onClose={() => undefined}
        onUseLegacy={onLegacy}
      />,
    );

    expect(await screen.findByText(/Нет доступа к микрофону/)).toBeInTheDocument();
    expect(latestRoom().disconnect).toHaveBeenCalled();
    fireEvent.click(screen.getByRole("button", { name: "Текст и предложения" }));
    expect(onLegacy).toHaveBeenCalledTimes(1);
  });

  it("shows a server error and retries on demand", async () => {
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse({ code: "unavailable", message: "…" }, 503))
      .mockResolvedValueOnce(jsonResponse(hoisted.session));
    vi.stubGlobal("fetch", fetchMock);
    renderSheet(
      <LiveKitVoiceSheet
        workspaceId="space-1"
        screen="week"
        week="2026-12-14"
        autoStart
        onClose={() => undefined}
        onUseLegacy={() => undefined}
      />,
    );

    expect(await screen.findByText("Голос не настроен на сервере. Попросите владельца включить голос.")).toBeInTheDocument();
    expect(hoisted.FakeRoom.instances).toHaveLength(0);
    fireEvent.click(screen.getAllByRole("button", { name: "Повторить" })[0]!);
    expect(await screen.findByText("Слушаю…")).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });

  it("does not request a session while offline", async () => {
    Object.defineProperty(window.navigator, "onLine", { value: false, configurable: true });
    renderSheet(
      <LiveKitVoiceSheet
        workspaceId="space-1"
        screen="week"
        week="2026-12-14"
        autoStart
        onClose={() => undefined}
        onUseLegacy={() => undefined}
      />,
    );

    expect(screen.getByText("Нужна сеть.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Начать разговор" })).toBeDisabled();
    expect(globalThis.fetch).not.toHaveBeenCalled();
  });
});
