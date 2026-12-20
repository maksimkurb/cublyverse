// Streaming speech of the assistant answers: the text is cut into sentences
// as it streams in, every sentence is requested from `POST /assistant/speak`
// and the raw PCM16 that comes back is scheduled on a Web Audio timeline chunk
// by chunk, so the voice starts at the first chunk of the first sentence while
// the model is still writing. The on/off choice is kept in localStorage.

import { useSyncExternalStore } from "react";

const STORAGE_KEY = "cv.assistant.speak";
const CHANGE_EVENT = "cv:speak-change";

function readSpeakEnabled(): boolean {
  try {
    return window.localStorage.getItem(STORAGE_KEY) === "1";
  } catch {
    return false;
  }
}

/** Remembers the choice and tells the mounted hooks. */
export function setSpeakEnabled(on: boolean): void {
  try {
    window.localStorage.setItem(STORAGE_KEY, on ? "1" : "0");
  } catch {
    // Private mode: the choice then lasts until the page closes.
  }
  window.dispatchEvent(new Event(CHANGE_EVENT));
}

/** The saved on/off state of the voice replies. */
export function useSpeakEnabled(): boolean {
  return useSyncExternalStore(
    (listener) => {
      window.addEventListener(CHANGE_EVENT, listener);
      window.addEventListener("storage", listener);
      return () => {
        window.removeEventListener(CHANGE_EVENT, listener);
        window.removeEventListener("storage", listener);
      };
    },
    readSpeakEnabled,
    () => false,
  );
}

/** Drops what a voice should not read: markdown marks, links, emoji. */
export function cleanForSpeech(text: string): string {
  return text
    .replace(/```[\s\S]*?```/g, " ")
    .replace(/!?\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/https?:\/\/\S+/g, " ")
    .replace(/[`*_#>~|]/g, "")
    .replace(/^\s*[-•]\s+/gm, "")
    .replace(/\p{Extended_Pictographic}/gu, "")
    .replace(/\s+/g, " ")
    .trim();
}

const SENTENCE_END = /[.!?…]+["»)”]*(?=\s)|\n+/g;
const SOFT_LIMIT = 220;

/**
 * Cuts a growing text into sentences. `push` gets the whole text so far and
 * returns the sentences that became complete since the last call; `flush`
 * returns the rest once the text has ended.
 */
export class SentenceSplitter {
  private done = 0;

  push(text: string): string[] {
    const out: string[] = [];
    const rest = text.slice(this.done);
    SENTENCE_END.lastIndex = 0;
    let cut = 0;
    let match: RegExpExecArray | null;
    while ((match = SENTENCE_END.exec(rest)) !== null) {
      const end = match.index + match[0].length;
      const piece = rest.slice(cut, end);
      cut = end;
      out.push(piece);
    }
    // A very long run without a full stop is cut at the last comma.
    const tail = rest.slice(cut);
    if (tail.length > SOFT_LIMIT) {
      const comma = tail.lastIndexOf(", ");
      if (comma > 40) {
        out.push(tail.slice(0, comma + 1));
        cut += comma + 1;
      }
    }
    this.done += cut;
    return out.map(cleanForSpeech).filter((piece) => /[\p{L}\p{N}]/u.test(piece));
  }

  flush(text: string): string[] {
    const rest = cleanForSpeech(text.slice(this.done));
    this.done = text.length;
    return /[\p{L}\p{N}]/u.test(rest) ? [rest] : [];
  }

  /** Marks the text as already handled (it will not be spoken). */
  consume(text: string): void {
    this.done = text.length;
  }

  reset(): void {
    this.done = 0;
  }
}

interface Utterance {
  /** Decoded audio not yet scheduled. */
  chunks: Float32Array[];
  rate: number;
  done: boolean;
  controller: AbortController;
}

type FetchLike = (input: string, init?: RequestInit) => Promise<Response>;

function pcm16ToFloat(bytes: Uint8Array): Float32Array {
  const view = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  const out = new Float32Array(Math.floor(bytes.byteLength / 2));
  for (let i = 0; i < out.length; i += 1) {
    out[i] = view.getInt16(i * 2, true) / 32768;
  }
  return out;
}

/** Plays sentences one after another; the audio of each one streams in. */
export class SpeechPlayer {
  private ctx: AudioContext | null = null;
  private queue: Utterance[] = [];
  private nextStart = 0;
  private sources = new Set<AudioBufferSourceNode>();
  private readonly doFetch: FetchLike;
  private readonly url: string;

  constructor(options: { fetch?: FetchLike; url?: string } = {}) {
    this.doFetch = options.fetch ?? ((input, init) => fetch(input, init));
    this.url = options.url ?? "/api/v1/assistant/speak";
  }

  /** Creates or wakes the audio context; call it from a user gesture. */
  unlock(): void {
    if (typeof window === "undefined") {
      return;
    }
    if (!this.ctx) {
      const Ctor = window.AudioContext ?? (window as unknown as { webkitAudioContext?: typeof AudioContext }).webkitAudioContext;
      if (!Ctor) {
        return;
      }
      this.ctx = new Ctor();
    }
    if (this.ctx.state === "suspended") {
      void this.ctx.resume();
    }
  }

  /** Queues a sentence; its audio is requested right away (prefetch). */
  speak(text: string): void {
    this.unlock();
    if (!this.ctx) {
      return;
    }
    const utterance: Utterance = { chunks: [], rate: 24000, done: false, controller: new AbortController() };
    this.queue.push(utterance);
    void this.load(text, utterance);
  }

  /** Stops the voice and forgets what was queued. */
  stop(): void {
    for (const utterance of this.queue) {
      utterance.controller.abort();
    }
    this.queue = [];
    for (const source of this.sources) {
      try {
        source.onended = null;
        source.stop();
      } catch {
        // Already ended.
      }
    }
    this.sources.clear();
    this.nextStart = 0;
  }

  /** True while something is queued or still playing. */
  get busy(): boolean {
    return this.queue.length > 0 || this.sources.size > 0;
  }

  private async load(text: string, utterance: Utterance): Promise<void> {
    try {
      const response = await this.doFetch(this.url, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ text }),
        signal: utterance.controller.signal,
      });
      if (!response.ok || !response.body) {
        throw new Error(`speak ${response.status}`);
      }
      utterance.rate = Number(response.headers.get("X-Audio-Rate")) || 24000;
      const reader = response.body.getReader();
      let carry: Uint8Array | null = null;
      for (;;) {
        const { value, done } = await reader.read();
        if (done) {
          break;
        }
        let bytes = value;
        if (carry) {
          const joined = new Uint8Array(carry.length + bytes.length);
          joined.set(carry);
          joined.set(bytes, carry.length);
          bytes = joined;
          carry = null;
        }
        if (bytes.length % 2 === 1) {
          carry = bytes.slice(bytes.length - 1);
          bytes = bytes.slice(0, bytes.length - 1);
        }
        if (bytes.length > 0) {
          utterance.chunks.push(pcm16ToFloat(bytes));
          this.pump();
        }
      }
    } catch (error) {
      if (!utterance.controller.signal.aborted) {
        console.error("assistant speech", error);
      }
    } finally {
      utterance.done = true;
      this.pump();
    }
  }

  /** Schedules the arrived audio of the head utterance; drops finished ones. */
  private pump(): void {
    const ctx = this.ctx;
    if (!ctx) {
      return;
    }
    for (;;) {
      const head = this.queue[0];
      if (!head) {
        return;
      }
      while (head.chunks.length > 0) {
        const samples = head.chunks.shift() as Float32Array;
        const buffer = ctx.createBuffer(1, samples.length, head.rate);
        buffer.copyToChannel(samples as Float32Array<ArrayBuffer>, 0);
        const source = ctx.createBufferSource();
        source.buffer = buffer;
        source.connect(ctx.destination);
        const at = Math.max(ctx.currentTime + 0.03, this.nextStart);
        source.start(at);
        this.nextStart = at + buffer.duration;
        this.sources.add(source);
        source.onended = () => this.sources.delete(source);
      }
      if (!head.done) {
        return;
      }
      this.queue.shift();
    }
  }
}
