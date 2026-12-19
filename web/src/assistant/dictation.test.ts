import { describe, expect, it, vi } from "vitest";

import { createDictationAdapter, type DictationApi, type PcmCapture } from "./dictation";

function loud(n = 1600): Float32Array {
  return new Float32Array(n).fill(0.3);
}

describe("dictation adapter", () => {
  it("shows live text while streaming and replaces it with the final text", async () => {
    vi.useFakeTimers();
    const sent: number[] = [];
    const api: DictationApi = {
      start: async () => "s1",
      audio: async (_id, pcm) => {
        sent.push(pcm.length);
        return `live${sent.length}`;
      },
      finish: async () => "полный текст",
      cancel: vi.fn(),
    };
    let push: (s: Float32Array) => void = () => undefined;
    const stop = vi.fn();
    const capture = async (onFrame: (s: Float32Array) => void): Promise<PcmCapture> => {
      push = onFrame;
      return { stop };
    };
    const session = createDictationAdapter({ api, capture }).listen();
    const events: Array<[string, boolean | undefined]> = [];
    session.onSpeech((r) => events.push([r.transcript, r.isFinal]));
    const ended = vi.fn();
    session.onSpeechEnd(ended);

    await vi.advanceTimersByTimeAsync(0);
    push(loud());
    await vi.advanceTimersByTimeAsync(600);
    push(loud());
    await vi.advanceTimersByTimeAsync(600);
    expect(events.map((e) => e[0])).toEqual(["live1", "live2"]);
    expect(events.every((e) => e[1] === false)).toBe(true);
    expect(sent.every((n) => n === 3200)).toBe(true);

    await session.stop();
    expect(events.at(-1)).toEqual(["полный текст", true]);
    expect(ended).toHaveBeenCalledWith({ transcript: "полный текст" });
    expect(stop).toHaveBeenCalled();
    expect(session.status).toEqual({ type: "ended", reason: "stopped" });
    vi.useRealTimers();
  });

  it("a pause after speech ends the recording by itself", async () => {
    vi.useFakeTimers();
    const finish = vi.fn(async () => "готово");
    const api: DictationApi = { start: async () => "s1", audio: async () => "", finish, cancel: vi.fn() };
    let push: (s: Float32Array) => void = () => undefined;
    const capture = async (onFrame: (s: Float32Array) => void): Promise<PcmCapture> => {
      push = onFrame;
      return { stop: () => undefined };
    };
    createDictationAdapter({ api, capture }).listen();
    await vi.advanceTimersByTimeAsync(0);
    push(loud());
    for (let i = 0; i < 20; i++) push(new Float32Array(1600)); // 2 s of silence
    await vi.advanceTimersByTimeAsync(100);
    expect(finish).toHaveBeenCalledTimes(1);
    vi.useRealTimers();
  });

  it("cancel drops the server session without a final pass", async () => {
    const api: DictationApi = { start: async () => "s1", audio: async () => "", finish: vi.fn(), cancel: vi.fn() };
    const capture = async (): Promise<PcmCapture> => ({ stop: () => undefined });
    const session = createDictationAdapter({ api, capture }).listen();
    await Promise.resolve();
    session.cancel();
    await vi.waitFor(() => expect(api.cancel).toHaveBeenCalledWith("s1"));
    expect(api.finish).not.toHaveBeenCalled();
  });
});
