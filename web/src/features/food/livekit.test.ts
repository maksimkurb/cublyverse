import { afterEach, describe, expect, it, vi } from "vitest";

import { resetSessionState, setSessionRefresher, setSessionToken } from "../../auth/session";
import {
  liveKitErrorText,
  liveKitHttpError,
  liveKitSupported,
  requestLiveKitSession,
} from "./livekit";

const session = {
  url: "wss://livekit.example",
  token: "header.payload.signature",
  room: "cublyverse-space-1-uuid",
  identity: "user-1",
  expires_at: "2026-12-17T10:10:00Z",
};

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

afterEach(() => {
  resetSessionState();
  vi.unstubAllGlobals();
});

describe("requestLiveKitSession", () => {
  it("posts the screen context with the session token and parses the session", async () => {
    setSessionToken("session-token");
    const fetchMock = vi.fn(async () => jsonResponse(session));
    vi.stubGlobal("fetch", fetchMock);

    const result = await requestLiveKitSession({ spaceId: "space-1", screen: "week", week: "2026-12-14" });

    expect(result).toEqual(session);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/v1/workspaces/space-1/food/voice/livekit");
    expect(init.method).toBe("POST");
    expect(JSON.parse(String(init.body))).toEqual({ screen: "week", week: "2026-12-14" });
    const headers = init.headers as Record<string, string>;
    expect(headers.Authorization).toBe("Bearer session-token");
    expect(headers["Content-Type"]).toBe("application/json");
  });

  it("uses the shared assistant endpoint for non-food module screens", async () => {
    const fetchMock = vi.fn(async () => jsonResponse(session));
    vi.stubGlobal("fetch", fetchMock);

    await requestLiveKitSession({
      spaceId: "reminders-space-1",
      screen: "reminders",
      week: "",
      timezone: "Europe/Moscow",
    });
    let [url, init] = fetchMock.mock.calls[0] as unknown as [string, RequestInit];
    expect(url).toBe("/api/v1/assistant/voice/livekit");
    expect(JSON.parse(String(init.body))).toEqual({
      screen: "reminders",
      workspace_id: "reminders-space-1",
      timezone: "Europe/Moscow",
    });

    await requestLiveKitSession({
      spaceId: "",
      screen: "profile",
      week: "",
      timezone: "Asia/Yekaterinburg",
    });
    [url, init] = fetchMock.mock.calls[1] as unknown as [string, RequestInit];
    expect(url).toBe("/api/v1/assistant/voice/livekit");
    expect(JSON.parse(String(init.body))).toEqual({ screen: "profile", timezone: "Asia/Yekaterinburg" });
  });

  it("uses the cookie session without an Authorization header when no token is stored", async () => {
    const fetchMock = vi.fn(async (...args: unknown[]) => {
      void args;
      return jsonResponse(session);
    });
    vi.stubGlobal("fetch", fetchMock);

    await requestLiveKitSession({ spaceId: "space-1", screen: "home", week: "" });

    const init = fetchMock.mock.calls[0]?.[1] as RequestInit;
    expect((init.headers as Record<string, string>).Authorization).toBeUndefined();
  });

  it("refreshes an expired Mini App token once on 401", async () => {
    setSessionToken("old-token");
    const refresher = vi.fn(async () => "fresh-token");
    setSessionRefresher(refresher);
    const fetchMock = vi
      .fn()
      .mockResolvedValueOnce(new Response(null, { status: 401 }))
      .mockResolvedValueOnce(jsonResponse(session));
    vi.stubGlobal("fetch", fetchMock);

    const result = await requestLiveKitSession({ spaceId: "space-1", screen: "shop", week: "2026-12-14" });

    expect(result.room).toBe(session.room);
    expect(refresher).toHaveBeenCalledTimes(1);
    expect(fetchMock).toHaveBeenCalledTimes(2);
    const secondHeaders = (fetchMock.mock.calls[1]?.[1] as RequestInit).headers as Record<string, string>;
    expect(secondHeaders.Authorization).toBe("Bearer fresh-token");
  });

  it("surfaces Russian errors for unconfigured voice and malformed payloads", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => jsonResponse({ code: "unavailable", message: "…" }, 503)));
    await expect(requestLiveKitSession({ spaceId: "space-1", screen: "week", week: "" })).rejects.toThrow(
      "Голос не настроен на сервере",
    );

    vi.stubGlobal("fetch", vi.fn(async () => jsonResponse({ url: "wss://x" })));
    await expect(requestLiveKitSession({ spaceId: "space-1", screen: "week", week: "" })).rejects.toThrow(
      "некорректный ответ",
    );
  });
});

describe("liveKit errors", () => {
  it("maps HTTP statuses to Russian", () => {
    expect(liveKitHttpError(401)).toMatch("Сессия истекла");
    expect(liveKitHttpError(403)).toMatch("недоступен");
    expect(liveKitHttpError(404)).toMatch("не найдено");
    expect(liveKitHttpError(400)).toMatch("Некорректный");
    expect(liveKitHttpError(500)).toMatch("связи");
  });

  it("detects WebRTC and microphone support", () => {
    const rtc = globalThis.RTCPeerConnection;
    const media = navigator.mediaDevices;
    try {
      Object.defineProperty(window, "RTCPeerConnection", {
        value: function FakeRTC() {},
        configurable: true,
        writable: true,
      });
      Object.defineProperty(navigator, "mediaDevices", {
        value: { getUserMedia: vi.fn() },
        configurable: true,
      });
      expect(liveKitSupported()).toBe(true);

      Object.defineProperty(window, "RTCPeerConnection", {
        value: undefined,
        configurable: true,
        writable: true,
      });
      expect(liveKitSupported()).toBe(false);

      Object.defineProperty(window, "RTCPeerConnection", {
        value: function FakeRTC() {},
        configurable: true,
        writable: true,
      });
      Object.defineProperty(navigator, "mediaDevices", {
        value: undefined,
        configurable: true,
      });
      expect(liveKitSupported()).toBe(false);
    } finally {
      Object.defineProperty(window, "RTCPeerConnection", { value: rtc, configurable: true, writable: true });
      Object.defineProperty(navigator, "mediaDevices", { value: media, configurable: true });
    }
  });

  it("maps microphone and connection failures to Russian", () => {
    expect(liveKitErrorText({ name: "NotAllowedError" })).toMatch("Нет доступа к микрофону");
    expect(liveKitErrorText({ name: "NotFoundError" })).toMatch("не найден");
    expect(liveKitErrorText({ name: "NotReadableError" })).toMatch("занят");
    expect(liveKitErrorText(new Error("boom"))).toMatch("Не удалось подключиться");
    expect(liveKitErrorText(new Error("LiveKit doesn't seem to be supported on this browser."))).toMatch("не поддерживает");
    expect(liveKitErrorText(new Error("Пространство не найдено."))).toBe("Пространство не найдено.");
  });
});
