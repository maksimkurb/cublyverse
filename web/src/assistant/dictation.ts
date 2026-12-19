// Dictation of the chat composer: assistant-ui's DictationAdapter backed by
// the browser microphone and the server speech-to-text
// (`POST /api/v1/assistant/transcribe`). The utterance is recorded with
// MediaRecorder and recognised when it ends; a pause after speech ends it
// by itself. The microphone level is published for the glow above the input.

import type { DictationAdapter } from "@assistant-ui/react";

import { getSessionToken, notifyUnauthorized, refreshSessionToken } from "../auth/session";

export const ASSISTANT_TRANSCRIBE_URL = "/api/v1/assistant/transcribe";

/** A pause this long after speech ends the recording. */
const SILENCE_MS = 1600;
/** A recording never runs longer than this. */
const MAX_RECORDING_MS = 60_000;
/** RMS level (0..1) above which the input counts as speech. */
const SPEECH_LEVEL = 0.04;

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

function blobToBase64(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(String(reader.result).split(",", 2)[1] ?? "");
    reader.onerror = () => reject(reader.error);
    reader.readAsDataURL(blob);
  });
}

/** Sends the recording to the server STT and returns the recognised text. */
export async function transcribeAudio(audio: Blob, fetchImpl: typeof fetch = (u, i) => globalThis.fetch(u, i)): Promise<string> {
  const payload = JSON.stringify({ audio_base64: await blobToBase64(audio), mime: audio.type || "audio/webm" });
  const send = (token: string | null) => {
    const headers = new Headers({ "Content-Type": "application/json" });
    if (token) {
      headers.set("Authorization", `Bearer ${token}`);
    }
    return fetchImpl(ASSISTANT_TRANSCRIBE_URL, { method: "POST", headers, body: payload });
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
    throw new Error(`transcribe failed: ${response.status}`);
  }
  const data = (await response.json()) as { text?: string };
  return (data.text ?? "").trim();
}

function pickMime(): string | undefined {
  if (typeof MediaRecorder === "undefined") {
    return undefined;
  }
  return ["audio/webm;codecs=opus", "audio/webm", "audio/mp4", "audio/ogg;codecs=opus"].find((m) => MediaRecorder.isTypeSupported(m));
}

export interface DictationOptions {
  meter?: LevelMeter;
  transcribe?: (audio: Blob) => Promise<string>;
}

/** Records one utterance and recognises it on the server. */
export function createDictationAdapter({ meter, transcribe = transcribeAudio }: DictationOptions = {}): DictationAdapter {
  return {
    disableInputDuringDictation: true,
    listen() {
      const speechStart = new Set<() => void>();
      const speechEnd = new Set<(r: DictationAdapter.Result) => void>();
      const speech = new Set<(r: DictationAdapter.Result) => void>();
      let recorder: MediaRecorder | null = null;
      let stream: MediaStream | null = null;
      let audioContext: AudioContext | null = null;
      let timers: ReturnType<typeof setInterval> | null = null;
      let maxTimer: ReturnType<typeof setTimeout> | null = null;
      let cancelled = false;
      let finishing: Promise<void> | null = null;
      const chunks: Blob[] = [];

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

      const release = () => {
        if (timers) clearInterval(timers);
        if (maxTimer) clearTimeout(maxTimer);
        timers = maxTimer = null;
        stream?.getTracks().forEach((t) => t.stop());
        void audioContext?.close().catch(() => undefined);
        stream = null;
        audioContext = null;
        meter?.emit(0);
      };

      const finish = (): Promise<void> => {
        finishing ??= (async () => {
          const rec = recorder;
          if (rec && rec.state !== "inactive") {
            await new Promise<void>((resolve) => {
              rec.addEventListener("stop", () => resolve(), { once: true });
              rec.stop();
            });
          }
          release();
          if (cancelled || chunks.length === 0) {
            session.status = { type: "ended", reason: cancelled ? "cancelled" : "stopped" };
            return;
          }
          try {
            const text = await transcribe(new Blob(chunks, { type: rec?.mimeType || "audio/webm" }));
            if (text) {
              speech.forEach((cb) => cb({ transcript: text, isFinal: true }));
              speechEnd.forEach((cb) => cb({ transcript: text }));
            }
            session.status = { type: "ended", reason: "stopped" };
          } catch (error) {
            console.error("dictation", error);
            session.status = { type: "ended", reason: "error", error };
          }
        })();
        return finishing;
      };

      void (async () => {
        try {
          stream = await navigator.mediaDevices.getUserMedia({ audio: true });
          if (cancelled) {
            release();
            session.status = { type: "ended", reason: "cancelled" };
            return;
          }
          const mime = pickMime();
          recorder = new MediaRecorder(stream, mime ? { mimeType: mime } : undefined);
          recorder.addEventListener("dataavailable", (e) => {
            if (e.data.size > 0) chunks.push(e.data);
          });
          recorder.start(250);
          session.status = { type: "running" };

          const Ctx = window.AudioContext ?? (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
          if (Ctx) {
            audioContext = new Ctx();
            const analyser = audioContext.createAnalyser();
            analyser.fftSize = 512;
            audioContext.createMediaStreamSource(stream).connect(analyser);
            const buf = new Float32Array(analyser.fftSize);
            let spoke = false;
            let quietSince = Date.now();
            timers = setInterval(() => {
              analyser.getFloatTimeDomainData(buf);
              let sum = 0;
              for (const v of buf) sum += v * v;
              const rms = Math.sqrt(sum / buf.length);
              meter?.emit(Math.min(1, rms * 6));
              const now = Date.now();
              if (rms > SPEECH_LEVEL) {
                if (!spoke) {
                  spoke = true;
                  speechStart.forEach((cb) => cb());
                }
                quietSince = now;
              } else if (spoke && now - quietSince > SILENCE_MS) {
                void finish();
              }
            }, 60);
          }
          maxTimer = setTimeout(() => void finish(), MAX_RECORDING_MS);
        } catch (error) {
          console.error("dictation start", error);
          release();
          session.status = { type: "ended", reason: "error", error };
        }
      })();
      return session;
    },
  };
}
