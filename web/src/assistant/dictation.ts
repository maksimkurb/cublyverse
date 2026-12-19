// Live dictation of the chat composer: assistant-ui's DictationAdapter over
// the server dictation session (`/api/v1/assistant/dictation`). The browser
// captures the microphone as 16 kHz mono PCM and streams it in short chunks;
// every answer carries the live text, which fills the input while the user
// speaks. When the recording ends (a pause after speech, or the button), the
// server recognises the WHOLE recording once more in large windows and that
// text replaces the live one — words clipped at segment borders come back.
// The microphone level is published for the glow above the input.

import type { DictationAdapter } from "@assistant-ui/react";

import { getSessionToken, notifyUnauthorized, refreshSessionToken } from "../auth/session";
import {
  floatToPCM16,
  frameRMS,
  resampleLinear,
  VOICE_SAMPLE_RATE,
  VoiceSilenceTracker,
} from "../features/food/voice";

export const ASSISTANT_DICTATION_URL = "/api/v1/assistant/dictation";

/** Captured audio is sent to the server this often. */
const FLUSH_MS = 500;
/** A pause this long after speech ends the recording. */
const SILENCE_MS = 1600;
/** A recording never runs longer than this (the server caps it at 5 min). */
const MAX_RECORDING_MS = 4.5 * 60_000;

type LevelListener = (level: number) => void;

/** Live microphone level (0..1) of the running dictation. */
export class LevelMeter {
  private listeners = new Set<LevelListener>();
  subscribe(listener: LevelListener): () => void {
    this.listeners.add(listener);
    return () => this.listeners.delete(listener);
  }
  emit(level: number): void {
    this.listeners.forEach((listener) => listener(level));
  }
}

/** Calls to the server dictation session. */
export interface DictationApi {
  start(): Promise<string>;
  /** Appends a PCM chunk; resolves to the live text so far. */
  audio(id: string, pcm: Uint8Array): Promise<string>;
  /** Ends the session; resolves to the final text. */
  finish(id: string): Promise<string>;
  cancel(id: string): void;
}

/** Same-origin API call with the Telegram Bearer token and one 401 retry. */
export function createDictationApi(fetchImpl: typeof fetch = (u, i) => globalThis.fetch(u, i)): DictationApi {
  async function call(path: string, init: RequestInit & { contentType?: string }): Promise<Response> {
    const send = (token: string | null) => {
      const headers = new Headers({ "Content-Type": init.contentType ?? "application/json" });
      if (token) {
        headers.set("Authorization", `Bearer ${token}`);
      }
      return fetchImpl(`${ASSISTANT_DICTATION_URL}${path}`, { ...init, headers });
    };
    const token = getSessionToken();
    let response = await send(token);
    if (response.status === 401) {
      const fresh = token ? await refreshSessionToken() : null;
      if (!fresh) {
        notifyUnauthorized();
        throw new Error("unauthorized");
      }
      response = await send(fresh);
    }
    if (!response.ok) {
      throw new Error(`dictation ${path || "/"}: ${response.status}`);
    }
    return response;
  }
  const text = async (response: Response) => ((await response.json()) as { text?: string }).text?.trim() ?? "";
  return {
    start: async () => ((await (await call("", { method: "POST" })).json()) as { id: string }).id,
    audio: async (id, pcm) =>
      text(
        await call(`/${encodeURIComponent(id)}/audio`, {
          method: "POST",
          body: pcm as BodyInit,
          contentType: `audio/L16; rate=${VOICE_SAMPLE_RATE}; channels=1`,
        }),
      ),
    finish: async (id) => text(await call(`/${encodeURIComponent(id)}/finish`, { method: "POST" })),
    cancel: (id) => {
      void call(`/${encodeURIComponent(id)}`, { method: "DELETE" }).catch(() => undefined);
    },
  };
}

/** Running microphone capture; frames are 16 kHz mono floats. */
export interface PcmCapture {
  stop(): void;
}
export type CaptureFactory = (onFrame: (samples: Float32Array) => void) => Promise<PcmCapture>;

/** Microphone through WebAudio, resampled to 16 kHz. */
export const captureMicrophone: CaptureFactory = async (onFrame) => {
  const stream = await navigator.mediaDevices.getUserMedia({ audio: true });
  const Ctx = window.AudioContext ?? (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
  if (!Ctx) {
    stream.getTracks().forEach((t) => t.stop());
    throw new Error("no AudioContext");
  }
  const ctx = new Ctx();
  const source = ctx.createMediaStreamSource(stream);
  const processor = ctx.createScriptProcessor(4096, 1, 1);
  const mute = ctx.createGain();
  mute.gain.value = 0;
  processor.onaudioprocess = (event) => {
    const input = event.inputBuffer.getChannelData(0);
    onFrame(resampleLinear(new Float32Array(input), ctx.sampleRate, VOICE_SAMPLE_RATE));
  };
  source.connect(processor);
  processor.connect(mute);
  mute.connect(ctx.destination);
  return {
    stop() {
      processor.onaudioprocess = null;
      source.disconnect();
      processor.disconnect();
      mute.disconnect();
      stream.getTracks().forEach((t) => t.stop());
      void ctx.close().catch(() => undefined);
    },
  };
};

export interface DictationOptions {
  meter?: LevelMeter;
  api?: DictationApi;
  capture?: CaptureFactory;
}

/** Streams one utterance to the server and shows the text as it is recognised. */
export function createDictationAdapter({
  meter,
  api = createDictationApi(),
  capture = captureMicrophone,
}: DictationOptions = {}): DictationAdapter {
  return {
    disableInputDuringDictation: true,
    listen() {
      const speechStart = new Set<() => void>();
      const speechEnd = new Set<(r: DictationAdapter.Result) => void>();
      const speech = new Set<(r: DictationAdapter.Result) => void>();
      const tracker = new VoiceSilenceTracker(undefined, SILENCE_MS);
      let pcm: PcmCapture | null = null;
      let flushTimer: ReturnType<typeof setInterval> | null = null;
      let maxTimer: ReturnType<typeof setTimeout> | null = null;
      let buffered: Uint8Array[] = [];
      let queue: Promise<void> = Promise.resolve();
      let sessionId: Promise<string> | null = null;
      let stopped = false;
      let cancelled = false;
      let lastLive = "";
      let finishing: Promise<void> | null = null;
      let spoke = false;

      const session: DictationAdapter.Session = {
        status: { type: "starting" },
        stop: () => finish(),
        cancel: () => {
          cancelled = true;
          void finish();
        },
        onSpeechStart: (cb) => {
          speechStart.add(cb);
          return () => speechStart.delete(cb);
        },
        onSpeechEnd: (cb) => {
          speechEnd.add(cb);
          return () => speechEnd.delete(cb);
        },
        onSpeech: (cb) => {
          speech.add(cb);
          return () => speech.delete(cb);
        },
      };

      const live = (text: string) => {
        if (text && text !== lastLive && !stopped) {
          lastLive = text;
          speech.forEach((cb) => cb({ transcript: text, isFinal: false }));
        }
      };

      const flush = () => {
        if (buffered.length === 0 || !sessionId) {
          return;
        }
        const size = buffered.reduce((n, b) => n + b.length, 0);
        const chunk = new Uint8Array(size);
        let offset = 0;
        for (const part of buffered) {
          chunk.set(part, offset);
          offset += part.length;
        }
        buffered = [];
        const idPromise = sessionId;
        queue = queue
          .then(async () => live(await api.audio(await idPromise, chunk)))
          .catch((error) => console.error("dictation audio", error));
      };

      const release = () => {
        if (flushTimer) clearInterval(flushTimer);
        if (maxTimer) clearTimeout(maxTimer);
        flushTimer = maxTimer = null;
        pcm?.stop();
        pcm = null;
        meter?.emit(0);
      };

      function finish(): Promise<void> {
        finishing ??= (async () => {
          stopped = true;
          release();
          flush();
          await queue;
          const idPromise = sessionId;
          if (!idPromise) {
            session.status = { type: "ended", reason: cancelled ? "cancelled" : "stopped" };
            return;
          }
          let id: string;
          try {
            id = await idPromise;
          } catch (error) {
            session.status = { type: "ended", reason: "error", error };
            return;
          }
          if (cancelled) {
            api.cancel(id);
            session.status = { type: "ended", reason: "cancelled" };
            return;
          }
          try {
            const text = await api.finish(id);
            if (text) {
              speech.forEach((cb) => cb({ transcript: text, isFinal: true }));
              speechEnd.forEach((cb) => cb({ transcript: text }));
            }
            session.status = { type: "ended", reason: "stopped" };
          } catch (error) {
            console.error("dictation finish", error);
            session.status = { type: "ended", reason: "error", error };
          }
        })();
        return finishing;
      }

      void (async () => {
        try {
          sessionId = api.start();
          sessionId.catch(() => undefined);
          pcm = await capture((samples) => {
            if (stopped) return;
            meter?.emit(Math.min(1, frameRMS(samples) * 6));
            if (frameRMS(samples) > 0.02 && !spoke) {
              spoke = true;
              speechStart.forEach((cb) => cb());
            }
            buffered.push(floatToPCM16(samples));
            if (tracker.feed(samples)) {
              void finish();
            }
          });
          if (cancelled || stopped) {
            release();
            return;
          }
          session.status = { type: "running" };
          flushTimer = setInterval(flush, FLUSH_MS);
          maxTimer = setTimeout(() => void finish(), MAX_RECORDING_MS);
        } catch (error) {
          console.error("dictation start", error);
          stopped = true;
          release();
          session.status = { type: "ended", reason: "error", error };
        }
      })();
      return session;
    },
  };
}
