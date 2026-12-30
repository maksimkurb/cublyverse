// Voice input of the «Покушать» module (DESIGN §7, story F9-4).
//
// Pure helpers (MIME probing, SSE parsing, Russian error texts and the
// «было → стало» lines) live here without React so Vitest covers every branch.
// The network call streams `POST /food/voice` through `fetch`, like the live
// stream in `stream.ts`, because the generated client cannot read
// `text/event-stream`.

import { useOptionalUser } from "../../auth/AuthProvider";
import { getSessionToken, refreshSessionToken } from "../../auth/session";
import type { FoodMeal, FoodProposal, FoodProposalOp } from "../../api/client";
import { LEVEL_NAMES } from "./lists";
import { plural } from "./units";
import { dayMonthLabel, formatNeed, mealLabel } from "./week";

/** Screens the food voice request may come from (DESIGN §7, `screen` field). */
export type FoodVoiceScreen = "home" | "week" | "shop" | "catalog" | "cook";

/** Other WebApp modules served by the shared assistant. */
export type AssistantVoiceScreen = "reminders" | "craft" | "profile";

/** Every screen context the shared assistant sheet understands. */
export type VoiceScreen = FoodVoiceScreen | AssistantVoiceScreen;

/** Sample rate of the streamed PCM voice upload (DESIGN §7). */
export const VOICE_SAMPLE_RATE = 16000;

/**
 * Linear-interpolation resampling of mono samples to the target rate.
 * Pure helper of the WebAudio capture path (the Wyoming server accepts the
 * declared rate too, but the streaming endpoint contract is 16 kHz).
 */
export function resampleLinear(input: Float32Array, fromRate: number, toRate: number): Float32Array {
  if (fromRate === toRate || input.length === 0) {
    return new Float32Array(input);
  }
  const ratio = fromRate / toRate;
  const outLength = Math.max(1, Math.round(input.length / ratio));
  const out = new Float32Array(outLength);
  for (let i = 0; i < outLength; i++) {
    const pos = i * ratio;
    const base = Math.floor(pos);
    const frac = pos - base;
    const a = input[base] ?? 0;
    const b = input[Math.min(base + 1, input.length - 1)] ?? a;
    out[i] = a + (b - a) * frac;
  }
  return out;
}

/** RMS level (fraction of full scale) at or above which a frame is speech. */
export const VOICE_SPEECH_RMS = 0.02;

/** Silence after detected speech that ends the recording automatically (2 s). */
export const VOICE_AUTO_STOP_SILENCE_MS = 2000;

/** RMS level of float samples in [-1, 1] as a fraction of full scale. */
export function frameRMS(samples: Float32Array): number {
  if (samples.length === 0) {
    return 0;
  }
  let sum = 0;
  for (const sample of samples) {
    sum += sample * sample;
  }
  return Math.sqrt(sum / samples.length);
}

/**
 * Energy-VAD tracker of the capture path (streaming voice v2): after the
 * first speech frame, this many milliseconds of silence end the recording
 * (auto-stop). Before any speech it never fires, so the user may take their
 * time starting. Fed with the resampled 16 kHz float frames as captured.
 */
export class VoiceSilenceTracker {
  private speechSeen = false;
  private silenceMs = 0;

  constructor(
    private readonly threshold: number = VOICE_SPEECH_RMS,
    private readonly silenceLimitMs: number = VOICE_AUTO_STOP_SILENCE_MS,
    private readonly samplesPerMs: number = VOICE_SAMPLE_RATE / 1000,
  ) {}

  /** Whether any speech frame has been seen since the reset. */
  get heardSpeech(): boolean {
    return this.speechSeen;
  }

  reset(): void {
    this.speechSeen = false;
    this.silenceMs = 0;
  }

  /** Feeds one captured frame; true means stop the recording now. */
  feed(samples: Float32Array): boolean {
    if (frameRMS(samples) >= this.threshold) {
      this.speechSeen = true;
      this.silenceMs = 0;
      return false;
    }
    if (!this.speechSeen) {
      return false;
    }
    this.silenceMs += samples.length / this.samplesPerMs;
    return this.silenceMs >= this.silenceLimitMs;
  }
}

/** Float samples in [-1, 1] to little-endian PCM16 bytes. */
export function floatToPCM16(input: Float32Array): Uint8Array {
  const bytes = new Uint8Array(input.length * 2);
  const view = new DataView(bytes.buffer);
  for (let i = 0; i < input.length; i++) {
    const clamped = Math.max(-1, Math.min(1, input[i] ?? 0));
    view.setInt16(i * 2, Math.round(clamped * 32767), true);
  }
  return bytes;
}

/** Wraps PCM16LE bytes in a minimal WAV container. */
export function encodeWAV(pcm: Uint8Array, sampleRate: number = VOICE_SAMPLE_RATE): Uint8Array {
  const buffer = new ArrayBuffer(44 + pcm.length);
  const view = new DataView(buffer);
  const writeText = (offset: number, text: string) => {
    for (let i = 0; i < text.length; i++) {
      view.setUint8(offset + i, text.charCodeAt(i));
    }
  };
  writeText(0, "RIFF");
  view.setUint32(4, 36 + pcm.length, true);
  writeText(8, "WAVE");
  writeText(12, "fmt ");
  view.setUint32(16, 16, true);
  view.setUint16(20, 1, true);
  view.setUint16(22, 1, true);
  view.setUint32(24, sampleRate, true);
  view.setUint32(28, sampleRate * 2, true);
  view.setUint16(32, 2, true);
  view.setUint16(34, 16, true);
  writeText(36, "data");
  view.setUint32(40, pcm.length, true);
  new Uint8Array(buffer, 44).set(pcm);
  return new Uint8Array(buffer);
}

// Streaming voice v2 has no duration limit: recording ends by the 2 s
// silence auto-stop (VoiceSilenceTracker) or the stop button. The server
// keeps only a 900 s hard safety bound on the stream (`too_long` past it).

/** True while the browser reports a network connection (shared hook). */
export { useOnline as useVoiceOnline } from "./online";

/** Voice is available when the server configured STT and the agent (`GET /me`). */
export function useFoodVoiceAvailable(): boolean {
  return useOptionalUser()?.features?.food_voice === true;
}

/** `MediaRecorder` MIME types, best first; opus in webm keeps the STT happy. */
const VOICE_MIMES = ["audio/webm;codecs=opus", "audio/webm", "audio/mp4"];

/** Picks the first recording MIME the browser supports, or null for text only. */
export function pickVoiceMime(override?: { isTypeSupported?: (mime: string) => boolean }): string | null {
  let supported: ((mime: string) => boolean) | undefined;
  try {
    const global = (globalThis as { MediaRecorder?: { isTypeSupported?: (mime: string) => boolean } }).MediaRecorder;
    supported = override?.isTypeSupported ?? global?.isTypeSupported?.bind(global);
  } catch {
    supported = undefined;
  }
  if (!supported) {
    return null;
  }
  for (const mime of VOICE_MIMES) {
    try {
      if (supported(mime)) {
        return mime;
      }
    } catch {
      // A throwing probe means "not supported": try the next MIME.
    }
  }
  return null;
}

// --- voice request errors ----------------------------------------------------

/** Concise Russian texts for the voice and apply error codes (DESIGN §7). */
const VOICE_ERROR_TEXT: Record<string, string> = {
  voice_disabled: "Голос не настроен на сервере. Попросите владельца включить распознавание и ассистента.",
  stt_failed: "Не удалось распознать речь. Запишите заново или введите текст.",
  agent_failed: "Ассистент недоступен. Попробуйте позже.",
  agent_invalid: "Ассистент ответил непонятно. Попробуйте переформулировать.",
  too_long: "Запись слишком длинная. Запишите короче.",
  rate_limited: "Слишком много голосовых запросов. Подождите немного и попробуйте снова.",
  plan_changed: "План изменился, пока предложение ждало. Обновите неделю и попросите ещё раз.",
  shop_changed: "Список «Купить» изменился. Обновите его и попросите ещё раз.",
  pantry_changed: "Строка «Дома» изменилась или удалена.",
  unsafe_recipe: "Блюдо не подходит кому-то из участников (аллергия).",
  invalid: "Предложение устарело или неверно.",
};

/** Russian text for a voice/apply error code; never an empty string. */
export function voiceErrorText(code: string | null | undefined, fallback?: string | null): string {
  if (code) {
    const known = VOICE_ERROR_TEXT[code];
    if (known) {
      return known;
    }
  }
  const trimmed = fallback?.trim();
  if (trimmed) {
    return trimmed;
  }
  return "Голос не сработал. Попробуйте ещё раз.";
}

// --- voice SSE events --------------------------------------------------------

/** One parsed frame of the `POST /food/voice` answer stream. */
export type FoodVoiceEvent =
  | { kind: "transcript"; text: string }
  | { kind: "proposal"; proposal: FoodProposal }
  | { kind: "reply"; text: string }
  | { kind: "error"; code: string };

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === "object";
}

function asText(value: unknown): string | null {
  return typeof value === "string" ? value : null;
}

/** Parses one voice frame; malformed payloads never break the stream. */
export function parseVoiceEvent(event: string, data: string): FoodVoiceEvent | null {
  let payload: unknown;
  try {
    payload = JSON.parse(data);
  } catch {
    return null;
  }
  if (!isRecord(payload)) {
    return null;
  }
  switch (event) {
    case "transcript":
    case "reply": {
      const text = asText(payload.text);
      return text === null ? null : { kind: event, text };
    }
    case "error": {
      const code = asText(payload.code);
      return code === null ? null : { kind: "error", code };
    }
    case "proposal": {
      if (typeof payload.id !== "string" || !Array.isArray(payload.ops)) {
        return null;
      }
      return { kind: "proposal", proposal: payload as unknown as FoodProposal };
    }
    default:
      return null;
  }
}

/**
 * Splits a voice SSE buffer into complete `event:`/`data:` frames, keeping
 * the tail. Frames may arrive split across chunks.
 */
export function parseVoiceStreamBuffer(buffer: string): { events: FoodVoiceEvent[]; rest: string } {
  const events: FoodVoiceEvent[] = [];
  const parts = buffer.split("\n\n");
  const rest = parts.pop() ?? "";
  for (const part of parts) {
    let event = "";
    const dataLines: string[] = [];
    for (const line of part.split("\n")) {
      if (line.startsWith("event:")) {
        event = line.slice("event:".length).trim();
      } else if (line.startsWith("data:")) {
        dataLines.push(line.slice("data:".length).trimStart());
      }
    }
    if (dataLines.length === 0) {
      continue;
    }
    const parsed = parseVoiceEvent(event, dataLines.join("\n"));
    if (parsed) {
      events.push(parsed);
    }
  }
  return { events, rest };
}

// --- voice request -----------------------------------------------------------

/** Body of `POST /food/voice`: recorded audio or a corrected transcript. */
export type FoodVoiceBody =
  | { audio_base64: string; mime: string; screen: FoodVoiceScreen; week: string }
  | { text: string; screen: FoodVoiceScreen; week: string };

async function voiceFetch(url: string, init: RequestInit, retry401: boolean): Promise<Response> {
  const headers: Record<string, string> = { "Content-Type": "application/json", Accept: "text/event-stream" };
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

/** Russian text for a non-stream voice failure (HTTP status, no SSE frame). */
export function voiceHttpError(status: number): string {
  if (status === 401) {
    return "Сессия истекла — откройте приложение заново.";
  }
  if (status === 404) {
    return "Пространство не найдено.";
  }
  if (status === 400) {
    return "Некорректный запрос. Попробуйте записать заново.";
  }
  return "Нет связи с сервером. Проверьте сеть и попробуйте снова.";
}

/**
 * Posts the voice body and feeds SSE frames to `onEvent`. Throws a Russian
 * `Error` on transport failures; server-side failures arrive as `error` events.
 */
export async function sendFoodVoiceRequest(options: {
  spaceId: string;
  body: FoodVoiceBody;
  signal: AbortSignal;
  onEvent: (event: FoodVoiceEvent) => void;
}): Promise<void> {
  const url = `/api/v1/workspaces/${encodeURIComponent(options.spaceId)}/food/voice`;
  const response = await voiceFetch(url, { method: "POST", body: JSON.stringify(options.body), signal: options.signal }, true);
  if (!response.ok || !response.body) {
    throw new Error(voiceHttpError(response.status));
  }
  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  for (;;) {
    const { done, value } = await reader.read();
    if (done) {
      const { events } = parseVoiceStreamBuffer(`${buffer}\n\n`);
      for (const event of events) {
        options.onEvent(event);
      }
      return;
    }
    buffer += decoder.decode(value, { stream: true });
    const { events, rest } = parseVoiceStreamBuffer(buffer);
    buffer = rest;
    for (const event of events) {
      options.onEvent(event);
    }
  }
}

// --- streaming voice (NDJSON) ------------------------------------------------

/** One parsed line of the `POST /food/voice/stream` answer. */
export type FoodVoiceStreamEvent =
  | { kind: "partial"; text: string }
  | { kind: "transcript"; text: string }
  | { kind: "reasoning"; text: string }
  | { kind: "tool"; name: string; args: string }
  | { kind: "reply_delta"; text: string }
  | { kind: "retry" }
  | { kind: "done"; transcript: string; reply: string; proposal: FoodProposal | null }
  | { kind: "error"; code: string; stage?: string };

/** Parses one NDJSON line of the streaming voice answer. */
export function parseVoiceNDJSONLine(line: string): FoodVoiceStreamEvent | null {
  const trimmed = line.trim();
  if (trimmed === "") {
    return null;
  }
  let payload: unknown;
  try {
    payload = JSON.parse(trimmed);
  } catch {
    return null;
  }
  if (!isRecord(payload)) {
    return null;
  }
  switch (payload.type) {
    case "partial":
    case "transcript":
    case "reply_delta":
    case "reasoning": {
      const text = asText(payload.text);
      return text === null ? null : ({ kind: payload.type, text } as FoodVoiceStreamEvent);
    }
    case "tool": {
      return { kind: "tool", name: asText(payload.name) ?? "", args: asText(payload.args) ?? "" };
    }
    case "retry":
      return { kind: "retry" };
    case "error": {
      const code = asText(payload.code);
      return code === null ? null : { kind: "error", code, stage: asText(payload.stage) ?? undefined };
    }
    case "done": {
      const outcome = payload.outcome;
      if (!isRecord(outcome)) {
        return null;
      }
      const proposal = outcome.proposal;
      return {
        kind: "done",
        transcript: asText(outcome.transcript) ?? "",
        reply: asText(outcome.reply) ?? "",
        proposal:
          isRecord(proposal) && typeof proposal.id === "string" && Array.isArray(proposal.ops)
            ? (proposal as unknown as FoodProposal)
            : null,
      };
    }
    default:
      return null;
  }
}

/**
 * Splits an NDJSON buffer into complete lines, keeping the tail. Frames
 * may arrive split across chunks.
 */
export function parseVoiceNDJSONBuffer(buffer: string): { events: FoodVoiceStreamEvent[]; rest: string } {
  const events: FoodVoiceStreamEvent[] = [];
  const parts = buffer.split("\n");
  const rest = parts.pop() ?? "";
  for (const part of parts) {
    const parsed = parseVoiceNDJSONLine(part);
    if (parsed) {
      events.push(parsed);
    }
  }
  return { events, rest };
}

/**
 * Whether this browser can upload a streaming request body (`fetch` with a
 * `ReadableStream` body and `duplex: "half"`). Probed by constructing a
 * Request: engines without upload streaming throw.
 */
export function canStreamVoiceUpload(): boolean {
  try {
    if (typeof ReadableStream === "undefined") {
      return false;
    }
    const body = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.close();
      },
    });
    new Request("https://example.com", { method: "POST", body, duplex: "half" } as RequestInit & { duplex: string });
    return true;
  } catch {
    return false;
  }
}

/**
 * Streams PCM frames to `POST /food/voice/stream` and feeds NDJSON events
 * to `onEvent`. The body is consumed as the caller enqueues frames; the
 * caller closes it to end the utterance. No 401 retry: a streamed body
 * cannot be replayed — the caller falls back to the one-shot endpoint.
 */
export async function sendFoodVoiceStream(options: {
  spaceId: string;
  screen: FoodVoiceScreen;
  week: string;
  body: ReadableStream<Uint8Array>;
  signal: AbortSignal;
  onEvent: (event: FoodVoiceStreamEvent) => void;
}): Promise<void> {
  const query = new URLSearchParams({ screen: options.screen, week: options.week });
  const url = `/api/v1/workspaces/${encodeURIComponent(options.spaceId)}/food/voice/stream?${query.toString()}`;
  const headers: Record<string, string> = {
    "Content-Type": "audio/L16; rate=16000; channels=1",
    Accept: "application/x-ndjson",
  };
  const token = getSessionToken();
  if (token) {
    headers.Authorization = `Bearer ${token}`;
  }
  const response = await globalThis.fetch(url, {
    method: "POST",
    body: options.body,
    headers,
    signal: options.signal,
    duplex: "half",
  } as RequestInit & { duplex: string });
  if (!response.ok || !response.body) {
    throw new Error(voiceHttpError(response.status));
  }
  const reader = response.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  for (;;) {
    const { done, value } = await reader.read();
    if (done) {
      const { events } = parseVoiceNDJSONBuffer(`${buffer}\n`);
      for (const event of events) {
        options.onEvent(event);
      }
      return;
    }
    buffer += decoder.decode(value, { stream: true });
    const { events, rest } = parseVoiceNDJSONBuffer(buffer);
    buffer = rest;
    for (const event of events) {
      options.onEvent(event);
    }
  }
}

/** Reads an audio blob as base64 (no data-URL prefix) for the voice body. */
export function blobToBase64(blob: Blob): Promise<string> {
  return new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => {
      const url = String(reader.result ?? "");
      const comma = url.indexOf(",");
      resolve(comma >= 0 ? url.slice(comma + 1) : url);
    };
    reader.onerror = () => reject(reader.error ?? new Error("read"));
    reader.readAsDataURL(blob);
  });
}

/** A shopping product key shown to people: «name:соль» is just «соль»; id keys stay as they are. */
function productKeyLabel(key: string | null | undefined, fallback: string): string {
  if (!key) {
    return fallback;
  }
  return key.startsWith("name:") ? key.slice(5) : fallback;
}

/** Display name of a shopping/pantry row: the server fills `name` for ops
 * that only carry an id; a name: key falls back to its text, never a raw id. */
function productName(name: string | null | undefined, key: string | null | undefined, fallback = "позиция"): string {
  const trimmed = name?.trim();
  if (trimmed) {
    return trimmed;
  }
  return productKeyLabel(key, fallback);
}

// --- «было → стало» lines ----------------------------------------------------

const MEAL_FALLBACK: Record<string, string> = {
  breakfast: "Завтрак",
  lunch: "Обед",
  dinner: "Ужин",
  snack: "Перекус",
};

function mealName(slot: string | undefined): string {
  if (!slot) {
    return "слот";
  }
  try {
    return mealLabel(slot as FoodMeal);
  } catch {
    return MEAL_FALLBACK[slot] ?? slot;
  }
}

function dayName(day: string | undefined): string {
  if (!day) {
    return "";
  }
  try {
    return dayMonthLabel(day);
  } catch {
    return day;
  }
}

function recipeName(id: string | null | undefined, titles: Record<string, string>): string {
  if (id === null || id === undefined) {
    return "пусто";
  }
  return titles[id] ?? "другое блюдо";
}

function qtyText(qty: number | null | undefined, unit: string | null | undefined): string {
  if (qty === null || qty === undefined) {
    return "";
  }
  try {
    return ` ${formatNeed(qty, unit ?? null)}`;
  } catch {
    return unit ? ` ${qty} ${unit}` : ` ${qty}`;
  }
}

const FEEDBACK_REASONS: Record<string, string> = {
  fatty: "жирно",
  long: "долго",
  spicy: "остро",
};

function feedbackReason(reason: string | null | undefined): string | null {
  if (!reason) {
    return null;
  }
  const known = FEEDBACK_REASONS[reason];
  if (known) {
    return known;
  }
  if (reason.startsWith("ing:")) {
    return `не люблю ${reason.slice("ing:".length)}`;
  }
  if (reason.startsWith("dislike:")) {
    return `не люблю ${reason.slice("dislike:".length)}`;
  }
  return reason;
}

/**
 * One Russian «было → стало» line per proposal op (DESIGN §7). Recipe titles
 * come from the caller (the card loads them); unknown ids read as
 * «другое блюдо», so the line is never empty.
 */
export function describeProposalOp(op: FoodProposalOp, titles: Record<string, string> = {}): string {
  switch (op.op) {
    case "plan.set": {
      const where = `План, ${dayName(op.day)} ${mealName(op.slot)}`.trim();
      const will = recipeName(op.recipe_id, titles);
      const servings =
        op.servings !== null && op.servings !== undefined
          ? `, ${op.servings} ${plural(op.servings, ["порция", "порции", "порций"])}`
          : "";
      return `${where}: ${recipeName(op.expect_recipe_id ?? null, titles)} → ${will}${servings}`;
    }
    case "plan.clear": {
      const where = `План, ${dayName(op.day)} ${mealName(op.slot)}`.trim();
      return `${where}: ${recipeName(op.expect_recipe_id ?? null, titles)} → убрать`;
    }
    case "shop.add":
      return `Купить: + ${op.name ?? "позиция"}${qtyText(op.qty, op.unit)}`;
    case "shop.set_qty": {
      const qty = op.qty ?? null;
      const shown = qty === null ? "?" : formatNeed(qty, op.unit ?? null);
      return `Купить, ${productName(op.name, op.product_key)}: ${shown}`;
    }
    case "shop.hide":
      return `Купить: убрать ${productName(op.name, op.product_key)} из списка`;
    case "pantry.upsert": {
      const level = op.level ? (LEVEL_NAMES[op.level] ?? op.level) : null;
      return `Дома: ${productName(op.name, null)}${qtyText(op.qty, op.unit)}${level ? ` — ${level}` : ""}`;
    }
    case "pantry.level": {
      const level = op.level ? (LEVEL_NAMES[op.level] ?? op.level) : "отметка";
      return `Дома, ${productName(op.name, null)}: поставить «${level}»`;
    }
    case "feedback.set": {
      const marks: string[] = [];
      if (op.stars !== null && op.stars !== undefined) {
        marks.push(`${op.stars} ★`);
      }
      if (op.never_suggest) {
        marks.push("больше не предлагать");
      }
      const reason = feedbackReason(op.reason);
      if (reason) {
        marks.push(reason);
      }
      const what = op.recipe_id ? (titles[op.recipe_id] ?? "блюдо") : "блюдо";
      return `${what}: ${marks.length > 0 ? marks.join(", ") : "оценка"}`;
    }
    default:
      return op.op || "изменение";
  }
}

// --- voice dialog live protocol (AG-UI subset over LiveKit data) --------------

/** LiveKit data topic for dialog events published by the voice agent. */
export const VOICE_SERVER_TOPIC = "cublyverse.food.voice";
/** LiveKit data topic for text, cancel and proposal controls from the browser. */
export const VOICE_CLIENT_TOPIC = "cublyverse.food.voice.client";

/** One event of the dialog socket: an AG-UI-subset event (DESIGN §7). */
export type FoodVoiceWsEvent =
  | { type: "RUN_STARTED"; threadId?: string; runId?: string }
  | { type: "RUN_FINISHED"; threadId?: string; runId?: string }
  | { type: "RUN_ERROR"; message: string; code?: string }
  | { type: "TEXT_MESSAGE_START"; messageId: string }
  | { type: "TEXT_MESSAGE_CONTENT"; messageId: string; delta: string }
  | { type: "TEXT_MESSAGE_END"; messageId: string }
  | { type: "TOOL_CALL_START"; toolCallId: string; toolCallName: string }
  | { type: "TOOL_CALL_END"; toolCallId: string }
  | { type: "CUSTOM"; name: string; value: unknown };

function wsText(record: Record<string, unknown>, key: string): string | undefined {
  const value = record[key];
  return typeof value === "string" ? value : undefined;
}

/**
 * Parses one dialog socket frame. Unknown event types and malformed
 * payloads return null — the client ignores events it does not know, so
 * the protocol can grow without breaking older clients.
 */
export function parseVoiceWsEvent(data: string): FoodVoiceWsEvent | null {
  let payload: unknown;
  try {
    payload = JSON.parse(data);
  } catch {
    return null;
  }
  if (!isRecord(payload)) {
    return null;
  }
  switch (payload.type) {
    case "RUN_STARTED":
    case "RUN_FINISHED":
      return { type: payload.type, threadId: wsText(payload, "threadId"), runId: wsText(payload, "runId") };
    case "RUN_ERROR": {
      const message = wsText(payload, "message");
      return message === undefined ? null : { type: "RUN_ERROR", message, code: wsText(payload, "code") };
    }
    case "TEXT_MESSAGE_START":
    case "TEXT_MESSAGE_END": {
      const messageId = wsText(payload, "messageId");
      return messageId === undefined ? null : { type: payload.type, messageId };
    }
    case "TEXT_MESSAGE_CONTENT": {
      const messageId = wsText(payload, "messageId");
      const delta = wsText(payload, "delta");
      return messageId === undefined || delta === undefined ? null : { type: "TEXT_MESSAGE_CONTENT", messageId, delta };
    }
    case "TOOL_CALL_START": {
      const toolCallId = wsText(payload, "toolCallId");
      const toolCallName = wsText(payload, "toolCallName");
      return toolCallId === undefined || toolCallName === undefined ? null : { type: "TOOL_CALL_START", toolCallId, toolCallName };
    }
    case "TOOL_CALL_END": {
      const toolCallId = wsText(payload, "toolCallId");
      return toolCallId === undefined ? null : { type: "TOOL_CALL_END", toolCallId };
    }
    case "CUSTOM": {
      const name = wsText(payload, "name");
      return name === undefined ? null : { type: "CUSTOM", name, value: payload.value };
    }
    default:
      return null;
  }
}

// --- dialog chat state ---------------------------------------------------------

export interface VoiceChatToolCall {
  id: string;
  name: string;
  done: boolean;
}

/** One conversation turn: user bubble, activity, assistant bubble, cards. */
export interface VoiceChatTurn {
  id: number;
  userText: string;
  assistantText: string;
  reasoning: string;
  tools: VoiceChatToolCall[];
  proposals: FoodProposal[];
  error?: string;
}

export interface VoiceChatState {
  turns: VoiceChatTurn[];
  live: VoiceChatTurn | null;
  livePartial: string;
  resolvedProposalIds: string[];
  proposalErrors: Record<string, string>;
  nextId: number;
}

/** Fresh dialog state (one per open voice sheet). */
export function initialVoiceChatState(): VoiceChatState {
  return { turns: [], live: null, livePartial: "", resolvedProposalIds: [], proposalErrors: {}, nextId: 1 };
}

function newLiveTurn(state: VoiceChatState, userText: string): VoiceChatTurn {
  return { id: state.nextId, userText, assistantText: "", reasoning: "", tools: [], proposals: [] };
}

function ensureLive(state: VoiceChatState): { live: VoiceChatTurn; nextId: number } {
  if (state.live) {
    return { live: state.live, nextId: state.nextId };
  }
  return { live: newLiveTurn(state, state.livePartial), nextId: state.nextId + 1 };
}

function turnHasContent(turn: VoiceChatTurn): boolean {
  return (
    turn.userText.trim() !== "" ||
    turn.assistantText.trim() !== "" ||
    turn.reasoning.trim() !== "" ||
    turn.tools.length > 0 ||
    turn.proposals.length > 0
  );
}

function finalizeLive(state: VoiceChatState, error?: string): VoiceChatState {
  const extras: VoiceChatTurn[] = [];
  let live = state.live;
  if (!live && state.livePartial.trim() !== "") {
    live = { ...newLiveTurn(state, state.livePartial) };
  }
  if (live) {
    const done: VoiceChatTurn = error ? { ...live, error } : live;
    if (turnHasContent(done)) {
      extras.push(done);
    }
  }
  return {
    ...state,
    turns: extras.length > 0 ? [...state.turns, ...extras] : state.turns,
    live: null,
    livePartial: "",
    nextId: live && !state.live ? state.nextId + 1 : state.nextId,
  };
}

function customText(value: unknown, key: string): string {
  return isRecord(value) ? (wsText(value, key) ?? "") : "";
}

function asProposal(value: unknown): FoodProposal | null {
  return isRecord(value) && typeof value.id === "string" && Array.isArray(value.ops) ? (value as unknown as FoodProposal) : null;
}

/**
 * Pure reducer of the dialog socket events into chat state. Live partials
 * replace the live user bubble wholesale; RUN_FINISHED/RUN_ERROR seal the
 * live turn into the thread; an answered proposal card stays in its turn.
 */
export function reduceVoiceChat(state: VoiceChatState, event: FoodVoiceWsEvent): VoiceChatState {
  switch (event.type) {
    case "RUN_STARTED": {
      // The transcript events precede RUN_STARTED, so a live turn may
      // already hold the user text: it IS this run's turn — keep it
      // (its partial becomes the final user text) instead of sealing it.
      if (state.live) {
        const live = state.live.userText.trim() !== "" || state.livePartial === "" ? state.live : { ...state.live, userText: state.livePartial };
        return { ...state, live, livePartial: "" };
      }
      const live = newLiveTurn(state, state.livePartial);
      return { ...state, live, livePartial: "", nextId: state.nextId + 1 };
    }
    case "TEXT_MESSAGE_START": {
      if (state.live) {
        return state;
      }
      const { live, nextId } = ensureLive(state);
      return { ...state, live, nextId };
    }
    case "TEXT_MESSAGE_CONTENT": {
      const { live, nextId } = state.live
        ? { live: state.live, nextId: state.nextId }
        : ensureLive(state);
      return { ...state, live: { ...live, assistantText: live.assistantText + event.delta }, nextId };
    }
    case "TEXT_MESSAGE_END":
      return state;
    case "TOOL_CALL_START": {
      const { live, nextId } = state.live ? { live: state.live, nextId: state.nextId } : ensureLive(state);
      const at = live.tools.findIndex((tool) => tool.id === event.toolCallId);
      const tools =
        at >= 0
          ? live.tools.map((tool, i) => (i === at ? { ...tool, name: event.toolCallName || tool.name } : tool))
          : [...live.tools, { id: event.toolCallId, name: event.toolCallName, done: false }];
      return { ...state, live: { ...live, tools }, nextId };
    }
    case "TOOL_CALL_END": {
      if (!state.live) {
        return state;
      }
      const tools = state.live.tools.map((tool) => (tool.id === event.toolCallId ? { ...tool, done: true } : tool));
      return { ...state, live: { ...state.live, tools } };
    }
    case "RUN_FINISHED":
      return finalizeLive(state);
    case "RUN_ERROR": {
      if (event.code === "canceled") {
        return finalizeLive(state);
      }
      return finalizeLive(state, event.message);
    }
    case "CUSTOM": {
      switch (event.name) {
        case "transcript_partial": {
          const text = customText(event.value, "text");
          if (!state.live) {
            const { live, nextId } = ensureLive(state);
            return { ...state, live: { ...live, userText: text }, livePartial: text, nextId };
          }
          return { ...state, livePartial: text };
        }
        case "transcript_final": {
          const text = customText(event.value, "text");
          const { live, nextId } = state.live ? { live: state.live, nextId: state.nextId } : ensureLive(state);
          return { ...state, live: { ...live, userText: text }, livePartial: "", nextId };
        }
        case "reasoning": {
          const delta = customText(event.value, "delta") || customText(event.value, "text");
          if (delta === "") {
            return state;
          }
          const { live, nextId } = state.live ? { live: state.live, nextId: state.nextId } : ensureLive(state);
          return { ...state, live: { ...live, reasoning: live.reasoning + delta }, nextId };
        }
        case "proposal": {
          const proposal = asProposal(event.value);
          if (!proposal) {
            return state;
          }
          const { live, nextId } = state.live ? { live: state.live, nextId: state.nextId } : ensureLive(state);
          if (live.proposals.some((p) => p.id === proposal.id)) {
            return state;
          }
          return { ...state, live: { ...live, proposals: [...live.proposals, proposal] }, nextId };
        }
        case "proposal_resolved": {
          const id = customText(event.value, "proposal_id");
          if (id === "") {
            return state;
          }
          // A replaced card goes; an answered one stays and says the result.
          const status = customText(event.value, "status");
          const settle = (turn: VoiceChatTurn): VoiceChatTurn => ({
            ...turn,
            proposals:
              status === "superseded"
                ? turn.proposals.filter((p) => p.id !== id)
                : turn.proposals.map((p) => (p.id === id && status !== "" ? { ...p, status } : p)),
          });
          return {
            ...state,
            turns: state.turns.map(settle),
            live: state.live ? settle(state.live) : null,
            resolvedProposalIds: state.resolvedProposalIds.includes(id) ? state.resolvedProposalIds : [...state.resolvedProposalIds, id],
          };
        }
        case "proposal_error": {
          const id = customText(event.value, "proposal_id");
          const message = customText(event.value, "message") || "Не удалось обработать предложение.";
          if (id === "") {
            return state;
          }
          return { ...state, proposalErrors: { ...state.proposalErrors, [id]: message } };
        }
        default:
          return state;
      }
    }
    default:
      return state;
  }
}

// --- editable proposal card helpers ---------------------------------------------

/** Step of the quantity stepper: halves below 1, whole numbers otherwise. */
export function voiceQtyStep(qty: number | null | undefined): number {
  return qty !== null && qty !== undefined && qty > 0 && qty < 1 ? 0.5 : 1;
}

/** Quantity after one stepper tap; never below zero, null reads as 0. */
export function applyVoiceQtyDelta(qty: number | null | undefined, sign: 1 | -1): number {
  const current = qty ?? 0;
  const next = Math.round((current + sign * voiceQtyStep(qty)) * 100) / 100;
  return Math.max(0, next);
}

