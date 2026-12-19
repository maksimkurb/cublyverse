// LiveKit voice helpers of the «Покушать» module (DESIGN §7): our backend
// mints a short-lived room token (`POST /food/voice/livekit`), the browser
// joins the room with the official livekit-client and talks to the voice
// agent directly through the SFU. Pure helpers live here so Vitest can cover
// the session request and Russian errors without a real LiveKit server.

import { useOptionalUser } from "../../auth/AuthProvider";
import { getSessionToken, refreshSessionToken } from "../../auth/session";
import type { VoiceScreen } from "./voice";

/** Answer of `POST /workspaces/{id}/food/voice/livekit`. */
export interface FoodLiveKitSession {
  url: string;
  token: string;
  room: string;
  identity: string;
  expires_at: string;
}

/** LiveKit voice is available when the server configured the SFU (`GET /me`). */
export function useLiveKitVoiceAvailable(): boolean {
  return useOptionalUser()?.features?.livekit_voice === true;
}

/** Voice is only the LiveKit room: WebSocket voice is gone. */
export function useAnyVoiceAvailable(): boolean {
  return useLiveKitVoiceAvailable();
}

/** Russian text for a non-OK LiveKit session answer. */
export function liveKitHttpError(status: number): string {
  if (status === 401) {
    return "Сессия истекла — откройте приложение заново.";
  }
  if (status === 403) {
    return "Голосовой ввод недоступен для этого действия.";
  }
  if (status === 404) {
    return "Пространство не найдено.";
  }
  if (status === 400) {
    return "Некорректный запрос. Попробуйте ещё раз.";
  }
  if (status === 503) {
    return "Голос не настроен на сервере. Попросите владельца включить голос.";
  }
  return "Нет связи с сервером. Проверьте сеть и попробуйте снова.";
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === "object";
}

function asSession(value: unknown): FoodLiveKitSession | null {
  if (!isRecord(value)) {
    return null;
  }
  const fields: Array<keyof FoodLiveKitSession> = ["url", "token", "room", "identity", "expires_at"];
  for (const field of fields) {
    if (typeof value[field] !== "string" || value[field] === "") {
      return null;
    }
  }
  return {
    url: value.url as string,
    token: value.token as string,
    room: value.room as string,
    identity: value.identity as string,
    expires_at: value.expires_at as string,
  };
}

async function liveKitFetch(url: string, init: RequestInit, retry401: boolean): Promise<Response> {
  const headers: Record<string, string> = { "Content-Type": "application/json", Accept: "application/json" };
  const token = getSessionToken();
  if (token) {
    headers.Authorization = `Bearer ${token}`;
  }
  let response = await globalThis.fetch(url, { ...init, headers });
  if (response.status === 401 && token && retry401) {
    const fresh = await refreshSessionToken();
    if (fresh) {
      headers.Authorization = `Bearer ${fresh}`;
      response = await globalThis.fetch(url, { ...init, headers });
    }
  }
  return response;
}

/**
 * Requests a fresh LiveKit session (room + token) from the backend. Uses the
 * existing session token/cookie and refreshes a Mini App Bearer token once on
 * `401`, like the legacy voice fetch.
 */
function isAssistantScreen(screen: VoiceScreen): screen is "reminders" | "craft" | "profile" {
  return screen === "reminders" || screen === "craft" || screen === "profile";
}

function browserTimeZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "";
  } catch {
    return "";
  }
}

export async function requestLiveKitSession(options: {
  spaceId: string;
  screen: VoiceScreen;
  week: string;
  /** Browser IANA time zone, sent to the cross-module assistant endpoint. */
  timezone?: string;
  signal?: AbortSignal;
}): Promise<FoodLiveKitSession> {
  const assistant = isAssistantScreen(options.screen);
  const url = assistant
    ? "/api/v1/assistant/voice/livekit"
    : `/api/v1/workspaces/${encodeURIComponent(options.spaceId)}/food/voice/livekit`;
  const body: Record<string, unknown> = assistant
    ? {
        screen: options.screen,
        ...(options.spaceId ? { workspace_id: options.spaceId } : {}),
        ...(options.week ? { week: options.week } : {}),
        ...((options.timezone ?? browserTimeZone()) ? { timezone: options.timezone ?? browserTimeZone() } : {}),
      }
    : { screen: options.screen, week: options.week };
  const response = await liveKitFetch(
    url,
    {
      method: "POST",
      body: JSON.stringify(body),
      signal: options.signal,
    },
    true,
  );
  if (!response.ok) {
    throw new Error(liveKitHttpError(response.status));
  }
  let payload: unknown;
  try {
    payload = await response.json();
  } catch {
    throw new Error("Сервер вернул некорректный ответ. Попробуйте ещё раз.");
  }
  const session = asSession(payload);
  if (!session) {
    throw new Error("Сервер вернул некорректный ответ. Попробуйте ещё раз.");
  }
  return session;
}

function errorName(cause: unknown): string {
  if (cause !== null && typeof cause === "object" && "name" in cause) {
    return String((cause as { name?: unknown }).name ?? "");
  }
  return "";
}

/**
 * Whether this webview exposes WebRTC and microphone capture. Telegram Desktop
 * (WebKitGTK) injects a policy that locks RTCPeerConnection, mediaDevices and
 * getUserMedia in every Mini App, so LiveKit cannot run there; detect it before
 * requesting a room token and show a clear message instead.
 */
export function liveKitSupported(): boolean {
  if (typeof window === "undefined" || typeof navigator === "undefined") {
    return false;
  }
  const rtc = (window as unknown as { RTCPeerConnection?: unknown }).RTCPeerConnection;
  const media = (navigator as Navigator & { mediaDevices?: { getUserMedia?: unknown } }).mediaDevices;
  return typeof rtc === "function" && typeof media?.getUserMedia === "function";
}

/** Russian text for a microphone or LiveKit connection failure. */
export function liveKitErrorText(cause: unknown): string {
  const name = errorName(cause);
  if (name === "NotAllowedError" || name === "SecurityError") {
    return "Нет доступа к микрофону. Разрешите доступ в настройках браузера.";
  }
  if (name === "NotFoundError" || name === "OverconstrainedError") {
    return "Микрофон не найден на этом устройстве.";
  }
  if (name === "NotReadableError") {
    return "Микрофон занят другим приложением. Закройте его и попробуйте снова.";
  }
  if (cause instanceof Error && /doesn't seem to be supported|not supported/i.test(cause.message)) {
    return "Этот браузер не поддерживает голосовую связь (WebRTC).";
  }
  if (cause instanceof Error && /[А-Яа-яЁё]/.test(cause.message)) {
    return cause.message;
  }
  return "Не удалось подключиться к голосовому серверу. Проверьте сеть и попробуйте снова.";
}

type LiveKitModule = typeof import("livekit-client");

let liveKitModule: Promise<LiveKitModule> | null = null;

/**
 * Loads livekit-client on demand, so the food chunk and even the legacy voice
 * sheet do not carry it; a failed load is retried on the next attempt.
 */
export function loadLiveKitClient(): Promise<LiveKitModule> {
  if (!liveKitModule) {
    liveKitModule = import("livekit-client").catch((cause: unknown) => {
      liveKitModule = null;
      throw cause;
    });
  }
  return liveKitModule;
}
